package chat

// Acceptance tests for product-gaps-dec section 1, server side: reading history
// around a found message, and forward a day at a time. Written before the
// build, from the spec alone, so they go through HTTP as the web client does.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

type dayMessage struct {
	ID        uuid.UUID  `json:"id"`
	ChannelID uuid.UUID  `json:"channelId"`
	Content   string     `json:"content"`
	ReplyTo   *uuid.UUID `json:"replyTo"`
	CreatedAt time.Time  `json:"createdAt"`
}

type dayPage struct {
	Messages []dayMessage `json:"messages"`
	HasMore  *bool        `json:"hasMore"`
	HasNewer *bool        `json:"hasNewer"`
}

// seedAt writes a top-level message (or a reply) at an exact time.
func seedAt(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, channel, author uuid.UUID, content string, at time.Time, replyTo *uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO messages (org_id, channel_id, user_id, content, created_at, reply_to)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		org.ID, channel, author, content, at, replyTo).Scan(&id); err != nil {
		t.Fatalf("seed message %q: %v", content, err)
	}
	return id
}

// readDay asks for a channel's history with the given query, as the chat page does.
func readDay(t *testing.T, r *gin.Engine, channel uuid.UUID, q url.Values) (int, dayPage, string) {
	t.Helper()
	q.Set("unit", "day")
	if q.Get("tz") == "" {
		q.Set("tz", "UTC")
	}
	req := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.String()+"/messages?"+q.Encode(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var page dayPage
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s: %v", w.Body.String(), err)
		}
	}
	return w.Code, page, w.Body.String()
}

func around(id uuid.UUID) url.Values { return url.Values{"around": {id.String()}} }

func after(m dayMessage) url.Values {
	return url.Values{"after": {m.CreatedAt.Format(time.RFC3339Nano)}, "afterId": {m.ID.String()}}
}

func before(m dayMessage) url.Values {
	return url.Values{"before": {m.CreatedAt.Format(time.RFC3339Nano)}, "beforeId": {m.ID.String()}}
}

// utcDay is midnight UTC, days back from today.
func utcDay(daysBack int) time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -daysBack)
}

func sameUTCDay(a, b time.Time) bool {
	a, b = a.UTC(), b.UTC()
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func ascending(ms []dayMessage) bool {
	for i := 1; i < len(ms); i++ {
		if ms[i].CreatedAt.Before(ms[i-1].CreatedAt) {
			return false
		}
	}
	return true
}

func holds(ms []dayMessage, id uuid.UUID) bool {
	for _, m := range ms {
		if m.ID == id {
			return true
		}
	}
	return false
}

func isTrue(b *bool) bool { return b != nil && *b }

// Section 1, criterion 5.
func TestHistoryAroundAMessageIsItsDay(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	// Forty days of history, two messages a day; three on the day of the target.
	var target uuid.UUID
	for back := 40; back >= 1; back-- {
		day := utcDay(back)
		seedAt(t, pool, org, ch, org.OwnerID, fmt.Sprintf("day %d morning", back), day.Add(9*time.Hour), nil)
		seedAt(t, pool, org, ch, org.OwnerID, fmt.Sprintf("day %d evening", back), day.Add(18*time.Hour), nil)
		if back == 30 {
			target = seedAt(t, pool, org, ch, org.OwnerID, "the one we are looking for", day.Add(12*time.Hour), nil)
		}
	}

	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	code, page, body := readDay(t, r, ch, around(target))
	if code != http.StatusOK {
		t.Fatalf("around: got %d %s", code, body)
	}
	if len(page.Messages) != 3 {
		t.Errorf("want exactly the target's day (3 messages), got %d", len(page.Messages))
	}
	for _, m := range page.Messages {
		if !sameUTCDay(m.CreatedAt, utcDay(30)) {
			t.Errorf("a message from another day came back: %q at %s", m.Content, m.CreatedAt)
		}
	}
	if !holds(page.Messages, target) {
		t.Error("the target is not in the answer")
	}
	if !ascending(page.Messages) {
		t.Error("the day should come oldest first")
	}
	if !isTrue(page.HasMore) {
		t.Errorf("older days exist, so hasMore should be true: %v", page.HasMore)
	}
	if !isTrue(page.HasNewer) {
		t.Errorf("newer days exist, so hasNewer should be true: %v", page.HasNewer)
	}
}

// Section 1, criterion 6.
func TestHistoryAroundAMessageOnABusyDayStillHoldsIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "busy", org.OwnerID)

	// 700 messages a minute apart on one day, and nothing on any other.
	day := utcDay(3)
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
		SELECT $1, $2, $3, 'busy ' || i, $4::timestamptz + (i || ' minutes')::interval
		FROM generate_series(1, 700) AS i`, org.ID, ch, org.OwnerID, day.Add(30*time.Minute)); err != nil {
		t.Fatalf("seed busy day: %v", err)
	}
	var target uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM messages WHERE channel_id = $1 AND content = 'busy 450'`, ch).Scan(&target); err != nil {
		t.Fatalf("find the 450th: %v", err)
	}

	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	code, page, body := readDay(t, r, ch, around(target))
	if code != http.StatusOK {
		t.Fatalf("around: got %d %s", code, body)
	}
	if len(page.Messages) == 0 || len(page.Messages) > MaxDayMessages {
		t.Fatalf("want between 1 and %d messages, got %d", MaxDayMessages, len(page.Messages))
	}
	if !holds(page.Messages, target) {
		t.Fatal("the window does not hold the target")
	}
	if !ascending(page.Messages) {
		t.Error("the window should come oldest first")
	}

	seen := map[uuid.UUID]int{}
	for _, m := range page.Messages {
		seen[m.ID]++
	}
	// Older from the window's first message, until nothing older remains.
	oldest := page.Messages[0]
	for i := 0; i < 10; i++ {
		code, older, body := readDay(t, r, ch, before(oldest))
		if code != http.StatusOK {
			t.Fatalf("older: got %d %s", code, body)
		}
		if len(older.Messages) == 0 {
			break
		}
		for _, m := range older.Messages {
			seen[m.ID]++
		}
		oldest = older.Messages[0]
		if !isTrue(older.HasMore) {
			break
		}
	}
	// Newer from the window's last message, until nothing newer remains.
	newest := page.Messages[len(page.Messages)-1]
	for i := 0; i < 10; i++ {
		code, newer, body := readDay(t, r, ch, after(newest))
		if code != http.StatusOK {
			t.Fatalf("newer: got %d %s", code, body)
		}
		if len(newer.Messages) == 0 {
			break
		}
		if !ascending(newer.Messages) {
			t.Error("a newer page should come oldest first")
		}
		for _, m := range newer.Messages {
			seen[m.ID]++
		}
		newest = newer.Messages[len(newer.Messages)-1]
		if !isTrue(newer.HasNewer) {
			break
		}
	}

	if len(seen) != 700 {
		t.Errorf("paging both ways from the window reached %d of the day's 700 messages", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("message %s came back %d times", id, n)
			break
		}
	}
}

// Section 1, criterion 7.
func TestHistoryReadsForwardADayAtATime(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	// Days 5, 3 and 1 back have messages; days 4 and 2 are empty.
	for _, back := range []int{5, 3, 1} {
		for h := 9; h <= 11; h++ {
			seedAt(t, pool, org, ch, org.OwnerID, fmt.Sprintf("day %d at %d", back, h), utcDay(back).Add(time.Duration(h)*time.Hour), nil)
		}
	}
	firstOfDay5 := seedAt(t, pool, org, ch, org.OwnerID, "day 5 early", utcDay(5).Add(8*time.Hour), nil)

	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	code, day5, body := readDay(t, r, ch, around(firstOfDay5))
	if code != http.StatusOK || len(day5.Messages) == 0 {
		t.Fatalf("around: got %d %s", code, body)
	}

	code, next, body := readDay(t, r, ch, after(day5.Messages[len(day5.Messages)-1]))
	if code != http.StatusOK {
		t.Fatalf("after day 5: got %d %s", code, body)
	}
	if len(next.Messages) != 3 {
		t.Errorf("after day 5 comes day 3's three messages, got %d", len(next.Messages))
	}
	for _, m := range next.Messages {
		if !sameUTCDay(m.CreatedAt, utcDay(3)) {
			t.Errorf("after day 5 should skip the empty day 4 and give day 3, got %q at %s", m.Content, m.CreatedAt)
		}
	}
	if !ascending(next.Messages) {
		t.Error("oldest first")
	}
	if !isTrue(next.HasNewer) {
		t.Errorf("day 1 is newer, so hasNewer should be true: %v", next.HasNewer)
	}
	if len(next.Messages) == 0 {
		return
	}

	code, last, body := readDay(t, r, ch, after(next.Messages[len(next.Messages)-1]))
	if code != http.StatusOK {
		t.Fatalf("after day 3: got %d %s", code, body)
	}
	if len(last.Messages) != 3 {
		t.Errorf("after day 3 comes day 1's three messages, got %d", len(last.Messages))
	}
	for _, m := range last.Messages {
		if !sameUTCDay(m.CreatedAt, utcDay(1)) {
			t.Errorf("after day 3 should give day 1, got %q at %s", m.Content, m.CreatedAt)
		}
	}
	if last.HasNewer == nil || *last.HasNewer {
		t.Errorf("day 1 is the newest, so hasNewer should be false: %v", last.HasNewer)
	}
}

// Section 1, criterion 8.
func TestHistoryAroundAReplyIsItsRootsDay(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	root := seedAt(t, pool, org, ch, org.OwnerID, "the root", utcDay(10).Add(10*time.Hour), nil)
	seedAt(t, pool, org, ch, org.OwnerID, "same day as the root", utcDay(10).Add(11*time.Hour), nil)
	reply := seedAt(t, pool, org, ch, org.OwnerID, "a late reply", utcDay(2).Add(10*time.Hour), &root)
	seedAt(t, pool, org, ch, org.OwnerID, "yesterday", utcDay(1).Add(10*time.Hour), nil)

	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	code, page, body := readDay(t, r, ch, around(reply))
	if code != http.StatusOK {
		t.Fatalf("around a reply: got %d %s", code, body)
	}
	if !holds(page.Messages, root) {
		t.Errorf("the answer should be the root's day, holding the root: %+v", page.Messages)
	}
	for _, m := range page.Messages {
		if !sameUTCDay(m.CreatedAt, utcDay(10)) {
			t.Errorf("a message from another day: %q at %s", m.Content, m.CreatedAt)
		}
		if m.ReplyTo != nil {
			t.Errorf("day history holds top-level messages only, got the reply %q", m.Content)
		}
	}
}

// Section 1, criterion 9.
func TestHistoryAroundIsRefusedWhereTheMessageCannotBeRead(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "reader-around@example.test", "member")

	general := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, reader)
	seedAt(t, pool, org, general, org.OwnerID, "an ordinary day", utcDay(1).Add(9*time.Hour), nil)
	private := testsupport.SeedChannel(t, pool, org, "payroll", org.OwnerID)
	secret := seedAt(t, pool, org, private, org.OwnerID, "salary bands for everybody", utcDay(5).Add(9*time.Hour), nil)
	theirs := testsupport.SeedChannel(t, pool, other, "theirs", other.OwnerID)
	foreign := seedAt(t, pool, other, theirs, other.OwnerID, "another organization's words", utcDay(5).Add(9*time.Hour), nil)
	gone, err := svc.SendMessage(ctx, org.ID, general, reader, "regretted at once", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.DeleteMessage(ctx, gone.ID, reader); err != nil {
		t.Fatalf("delete: %v", err)
	}

	r := asMember(t, svc, org.ID.String(), reader.String())
	for _, tc := range []struct {
		name    string
		message uuid.UUID
		leak    string
	}{
		{"a private channel's message, asked for through a channel the caller reads", secret, "salary"},
		{"another organization's message", foreign, "another organization"},
		{"a deleted message", gone.ID, "regretted"},
		{"a message that never existed", uuid.New(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, body := readDay(t, r, general, around(tc.message))
			if code != http.StatusNotFound {
				t.Errorf("want 404, got %d %s", code, body)
			}
			if tc.leak != "" && strings.Contains(body, tc.leak) {
				t.Errorf("the refusal says something about the message: %s", body)
			}
		})
	}

	// Through the private channel itself the membership check answers first,
	// and still says nothing about the message.
	code, _, body := readDay(t, r, private, around(secret))
	if code != http.StatusNotFound && code != http.StatusForbidden {
		t.Errorf("a channel the caller is not in: want 403 or 404, got %d %s", code, body)
	}
	if strings.Contains(body, "salary") {
		t.Errorf("the refusal leaks the message: %s", body)
	}
}
