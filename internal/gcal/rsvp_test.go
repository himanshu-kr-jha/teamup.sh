package gcal

// An answer to a TeamUp meeting (Yes / Maybe / No, 2 January 2027) reaches the
// copy of it in the person's Google Calendar: a No frees the time there and
// says so, a Maybe says so and keeps it busy, and taking the answer back puts
// the event back as it was.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/testsupport"
)

func TestAnAnswerReachesGoogleCalendar(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice@example.test", "member")
	bob := testsupport.SeedUser(t, pool, org, "bob@example.test", "member")
	g := newFakeGoogle(t)
	ctx := context.Background()

	s, err := NewService(pool, Config{ClientID: "id", ClientSecret: "secret", TokenKey: "a-token-key-long-enough", BaseURL: "https://teamup.example", Endpoint: g.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	cal := calendar.NewService(pool)
	connect(t, s, org.ID, alice)

	day := time.Now().Add(48 * time.Hour).Truncate(time.Hour)
	m, _, err := cal.ScheduleMeeting(ctx, org.ID, bob, "Planning", day, day.Add(time.Hour), []uuid.UUID{alice})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if got := g.ours(m.ID); got == nil || got["summary"] != "Planning" || got["transparency"] == "transparent" {
		t.Fatalf("before answering: %+v", got)
	}

	answer := func(a string) map[string]any {
		t.Helper()
		if _, err := cal.Respond(ctx, org.ID, m.ID, alice, a); err != nil {
			t.Fatal(err)
		}
		if err := s.Sync(ctx, alice); err != nil {
			t.Fatal(err)
		}
		return g.ours(m.ID)
	}

	if got := answer("no"); got["summary"] != "Declined: Planning" || got["transparency"] != "transparent" {
		t.Errorf("after No: %+v", got)
	}
	if got := answer("maybe"); got["summary"] != "Maybe: Planning" || got["transparency"] == "transparent" {
		t.Errorf("after Maybe: %+v", got)
	}
	if got := answer("yes"); got["summary"] != "Planning" || got["transparency"] == "transparent" {
		t.Errorf("after Yes: %+v", got)
	}
}
