package chat

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// Message search had no route at all: the frontend declared an endpoint that
// was never built. The schema already carries the generated tsvector column.
func TestSearchFindsMatchingMessages(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	for _, body := range []string{
		"the deployment pipeline is broken again",
		"lunch is at noon",
		"we should document the deployment steps",
	} {
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, body, nil, nil, false); err != nil {
			t.Fatalf("seed message: %v", err)
		}
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "deployment"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected both deployment messages, got %d", len(results))
	}
	for _, r := range results {
		if r.ChannelName == "" || r.UserName == "" {
			t.Errorf("a result needs its channel and author to be useful: %+v", r)
		}
		if r.Highlight == "" {
			t.Errorf("a result should carry a highlighted snippet: %+v", r)
		}
	}
}

// Stemming: "documented" should find "document".
func TestSearchMatchesWordStems(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "we should document the steps", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "documenting"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("stemmed search should match, got %d results", len(results))
	}
}

// The searcher must only ever see channels they can read.
func TestSearchOnlyReturnsReadableChannels(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outsider@example.test", "member")

	private := testsupport.SeedChannel(t, pool, org, "private", org.OwnerID)
	if _, err := svc.SendMessage(ctx, org.ID, private, org.OwnerID, "confidential runway numbers", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mine, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "runway"})
	if err != nil {
		t.Fatalf("search as member: %v", err)
	}
	if len(mine) != 1 {
		t.Errorf("a member should find their own channel's message, got %d", len(mine))
	}

	theirs, err := svc.SearchMessages(ctx, org.ID, outsider, SearchQuery{Text: "runway"})
	if err != nil {
		t.Fatalf("search as outsider: %v", err)
	}
	if len(theirs) != 0 {
		t.Errorf("a non-member must not find a private channel's messages, got %d", len(theirs))
	}

	// Section 1, criterion 20: the same with a date range set.
	from, to := todayRange()
	dated := url.Values{"q": {"runway"}, "dateFrom": {from}, "dateTo": {to}}
	if got := searchHTTP(t, asMember(t, svc, org.ID.String(), org.OwnerID.String()), dated); len(got.Results) != 1 {
		t.Errorf("with dates, a member should still find it, got %d", len(got.Results))
	}
	if got := searchHTTP(t, asMember(t, svc, org.ID.String(), outsider.String()), dated); len(got.Results) != 0 {
		t.Errorf("with dates, a non-member found a private channel's message: %+v", got.Results)
	}
}

func TestSearchIncludesPublicChannelsForNonMembers(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "reader@example.test", "member")

	name := "announcements"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create public: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "all hands on friday", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, outsider, SearchQuery{Text: "hands"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("public channels should be searchable organization-wide, got %d", len(results))
	}
}

func TestSearchNeverCrossesOrganizations(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)

	ch := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
	if _, err := svc.SendMessage(ctx, theirs.ID, ch, theirs.OwnerID, "their secret plans", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, mine.ID, mine.OwnerID, SearchQuery{Text: "secret"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("search leaked another organization's messages: %+v", results)
	}

	// Section 1, criterion 20: the same with a date range set.
	from, to := todayRange()
	got := searchHTTP(t, asMember(t, svc, mine.ID.String(), mine.OwnerID.String()),
		url.Values{"q": {"secret"}, "dateFrom": {from}, "dateTo": {to}})
	if len(got.Results) != 0 {
		t.Errorf("with dates, search leaked another organization's messages: %+v", got.Results)
	}
}

func TestSearchCanBeNarrowedToAChannelAndAuthor(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mate := testsupport.SeedUser(t, pool, org, "mate@example.test", "member")
	a := testsupport.SeedChannel(t, pool, org, "alpha", org.OwnerID, mate)
	b := testsupport.SeedChannel(t, pool, org, "beta", org.OwnerID, mate)

	if _, err := svc.SendMessage(ctx, org.ID, a, org.OwnerID, "release notes for alpha", nil, nil, false); err != nil {
		t.Fatalf("seed a: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, b, mate, "release notes for beta", nil, nil, false); err != nil {
		t.Fatalf("seed b: %v", err)
	}

	inA, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "release", ChannelID: &a})
	if err != nil {
		t.Fatalf("channel filter: %v", err)
	}
	if len(inA) != 1 || inA[0].ChannelID != a {
		t.Errorf("channel filter wrong: %+v", inA)
	}

	byMate, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "release", UserID: &mate})
	if err != nil {
		t.Fatalf("author filter: %v", err)
	}
	if len(byMate) != 1 || byMate[0].UserID != mate {
		t.Errorf("author filter wrong: %+v", byMate)
	}
}

func TestSearchExcludesDeletedMessages(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	msg, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "regrettable thing", nil, nil, false)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	results, _ := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "regrettable"})
	if len(results) != 0 {
		t.Errorf("a deleted message must not be searchable, got %d", len(results))
	}
}

func TestSearchWithEmptyQueryReturnsNothing(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)

	results, err := svc.SearchMessages(context.Background(), org.ID, org.OwnerID, SearchQuery{Text: "   "})
	if err != nil {
		t.Fatalf("empty search should not error: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("an empty query should match nothing, got %d", len(results))
	}
}

func TestSearchIsPaged(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	for i := 0; i < 5; i++ {
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "repeated keyword here", nil, nil, false); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	page, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "keyword", Limit: 2})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(page) != 2 {
		t.Errorf("limit ignored, got %d", len(page))
	}

	second, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "keyword", Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("offset search: %v", err)
	}
	if len(second) != 2 {
		t.Errorf("offset page wrong size: %d", len(second))
	}
	if len(page) > 0 && len(second) > 0 && page[0].ID == second[0].ID {
		t.Error("the second page should not repeat the first")
	}
	_ = uuid.Nil

	// Section 1, criterion 4: thirty matches, read 25 at a time, say whether
	// more exist and never repeat one.
	for i := 5; i < 30; i++ {
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "repeated keyword here", nil, nil, false); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	first := searchHTTP(t, r, url.Values{"q": {"keyword"}, "limit": {"25"}})
	if len(first.Results) != 25 {
		t.Errorf("first page: got %d results, want 25", len(first.Results))
	}
	if first.HasMore == nil || !*first.HasMore {
		t.Errorf("first page: hasMore should be true, got %v", first.HasMore)
	}
	rest := searchHTTP(t, r, url.Values{"q": {"keyword"}, "limit": {"25"}, "offset": {"25"}})
	if len(rest.Results) != 5 {
		t.Errorf("second page: got %d results, want 5", len(rest.Results))
	}
	if rest.HasMore == nil || *rest.HasMore {
		t.Errorf("second page: hasMore should be false, got %v", rest.HasMore)
	}
	seen := map[uuid.UUID]bool{}
	for _, r := range first.Results {
		seen[r.ID] = true
	}
	for _, r := range rest.Results {
		if seen[r.ID] {
			t.Errorf("message %s is on both pages", r.ID)
		}
	}
}

// ts_headline does not escape the content it highlights, so HTML delimiters
// would hand user-authored markup to the browser verbatim.
func TestSearchHighlightDoesNotEmitHTML(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		`<script>alert("xss")</script> deployment notes`, nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "deployment"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one result, got %d", len(results))
	}
	if strings.Contains(results[0].Highlight, "<mark>") {
		t.Error("highlights must not be HTML")
	}
	if !strings.Contains(results[0].Highlight, HighlightStart) {
		t.Errorf("expected the sentinel delimiter, got %q", results[0].Highlight)
	}

	// Section 1, criterion 20: the same with a date range set.
	from, to := todayRange()
	got := searchHTTP(t, asMember(t, svc, org.ID.String(), org.OwnerID.String()),
		url.Values{"q": {"deployment"}, "dateFrom": {from}, "dateTo": {to}})
	if len(got.Results) != 1 {
		t.Fatalf("with dates: expected one result, got %d", len(got.Results))
	}
	if strings.Contains(got.Results[0].Highlight, "<mark>") || !strings.Contains(got.Results[0].Highlight, HighlightStart) {
		t.Errorf("with dates the highlight must still be the sentinel, not HTML: %q", got.Results[0].Highlight)
	}
}

// ── Forgiving search ──────────────────────────────────────────────────────

// Full-text search only matches whole words, so a typo found nothing at all.
func TestSearchToleratesATypo(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		"the deployment finished cleanly", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "deploment"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) == 0 {
		t.Error("a single letter missing found nothing")
	}
}

// And a fragment of a word, which whole-word matching also misses.
func TestSearchMatchesPartOfAWord(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		"look at the authentication middleware", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "authent"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) == 0 {
		t.Error("part of a word found nothing")
	}
}

// Typo matches fill in when the exact ones are few; they do not crowd them.
// Matching every message against every misspelling of the word was the
// expensive part of search, so it now runs only when the exact and part-word
// matches do not fill the first page (owner decision, 27 Dec 2026).
func TestSearchShowsTypoMatchesOnlyWhenExactOnesDoNotFillAPage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	send := func(text string) uuid.UUID {
		t.Helper()
		m, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, text, nil, nil, false)
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
		return m.ID
	}

	typo := send("the vestibulm shard is back")
	for i := 0; i < 3; i++ {
		send("vestibulum migration ran clean")
	}

	few, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "vestibulum"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(few) != 4 {
		t.Fatalf("three exact matches and one typo: got %d results", len(few))
	}
	if few[3].ID != typo {
		t.Errorf("the typo match should come after the exact ones, got order %v", resultIDs(few))
	}

	for i := 0; i < 30; i++ {
		send("vestibulum migration ran clean")
	}
	for offset := 0; offset < 50; offset += 25 {
		page, _, err := svc.SearchMessagesPage(ctx, org.ID, org.OwnerID,
			SearchQuery{Text: "vestibulum", Limit: 25, Offset: offset})
		if err != nil {
			t.Fatalf("search at %d: %v", offset, err)
		}
		for _, r := range page {
			if r.ID == typo {
				t.Errorf("33 exact matches fill a page, but the typo match is shown at offset %d", offset)
			}
		}
	}
}

// Exact matches and the typo matches after them page as one list.
func TestSearchPagesAcrossExactAndTypoMatches(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	exact := map[uuid.UUID]bool{}
	for i := 0; i < 20; i++ {
		m, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "vestibulum migration ran clean", nil, nil, false)
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
		exact[m.ID] = true
	}
	for i := 0; i < 10; i++ {
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "the vestibulm shard is back", nil, nil, false); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	first, more, err := svc.SearchMessagesPage(ctx, org.ID, org.OwnerID, SearchQuery{Text: "vestibulum", Limit: 25})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first) != 25 || !more {
		t.Fatalf("first page: got %d results, more=%v; want 25 and more", len(first), more)
	}
	for i, r := range first {
		if (i < 20) != exact[r.ID] {
			t.Fatalf("the 20 exact matches should come first, then typo ones; got %v", resultIDs(first))
		}
	}
	rest, more, err := svc.SearchMessagesPage(ctx, org.ID, org.OwnerID, SearchQuery{Text: "vestibulum", Limit: 25, Offset: 25})
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(rest) != 5 || more {
		t.Fatalf("second page: got %d results, more=%v; want 5 and no more", len(rest), more)
	}
	seen := map[uuid.UUID]bool{}
	for _, r := range append(first, rest...) {
		if seen[r.ID] {
			t.Errorf("message %s is shown twice", r.ID)
		}
		seen[r.ID] = true
	}
}

// Messages written in the same instant still page without repeats or gaps:
// the order falls back to the id when everything else ties.
func TestSearchPagesThroughTiesWithoutRepeats(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (org_id, channel_id, user_id, content, created_at, kind)
		SELECT $1, $2, $3, 'identical keyword message', TIMESTAMPTZ '2026-12-01 10:00:00+00', 'user'
		FROM generate_series(1, 60)
	`, org.ID, ch, org.OwnerID); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seen := map[uuid.UUID]bool{}
	for offset := 0; offset < 60; offset += 7 {
		page, _, err := svc.SearchMessagesPage(ctx, org.ID, org.OwnerID,
			SearchQuery{Text: "keyword", Limit: 7, Offset: offset})
		if err != nil {
			t.Fatalf("search at %d: %v", offset, err)
		}
		for _, r := range page {
			if seen[r.ID] {
				t.Errorf("message %s is on two pages", r.ID)
			}
			seen[r.ID] = true
		}
	}
	if len(seen) != 60 {
		t.Errorf("paging through 60 tied matches showed %d of them", len(seen))
	}
}

func resultIDs(rs []SearchResult) []uuid.UUID {
	ids := make([]uuid.UUID, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	return ids
}

// Being forgiving must not mean matching everything.
func TestSearchStillMissesSomethingUnrelated(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		"the deployment finished cleanly", nil, nil, false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "quarterly budget"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("matched something unrelated: %+v", results)
	}
}

// An exact hit should still come first.
func TestAnExactMatchOutranksAnApproximateOne(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		"deploymentation notes", nil, nil, false); err != nil {
		t.Fatalf("seed approximate: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID,
		"deployment", nil, nil, false); err != nil {
		t.Fatalf("seed exact: %v", err)
	}

	results, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "deployment"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) < 2 {
		t.Fatalf("expected both, got %d", len(results))
	}
	if results[0].Content != "deployment" {
		t.Errorf("the exact match should be first, got %q", results[0].Content)
	}
}

// ── File search ───────────────────────────────────────────────────────────

func seedSharedFile(t *testing.T, pool *pgxpool.Pool, orgID, channelID, uploader uuid.UUID, filename string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO attachments (id, org_id, uploaded_by, category, ref_id, object_key,
		                         filename, content_type, size_bytes, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'chat', $3, $4, $5, 'application/pdf', 100, NOW())
		RETURNING id
	`, orgID, uploader, channelID.String(), "key/"+uuid.New().String(), filename).Scan(&id); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	return id
}

func TestFilesCanBeFoundByName(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	seedSharedFile(t, pool, org.ID, ch, org.OwnerID, "Q3-budget-review.pdf")
	seedSharedFile(t, pool, org.ID, ch, org.OwnerID, "holiday-photos.zip")

	results, err := svc.SearchFiles(ctx, org.ID, org.OwnerID, SearchQuery{Text: "budget"})
	if err != nil {
		t.Fatalf("search files: %v", err)
	}
	if len(results) != 1 || results[0].Filename != "Q3-budget-review.pdf" {
		t.Fatalf("wrong files: %+v", results)
	}
	if results[0].ChannelName != "general" {
		t.Errorf("a result should say where it came from, got %q", results[0].ChannelName)
	}

	// Forgiving here too.
	typo, err := svc.SearchFiles(ctx, org.ID, org.OwnerID, SearchQuery{Text: "budgt"})
	if err != nil {
		t.Fatalf("search files: %v", err)
	}
	if len(typo) == 0 {
		t.Error("a typo in a filename found nothing")
	}
}

// A file shared in a private channel belongs to that channel.
func TestFileSearchRespectsWhoCanSeeTheChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outsider-files@example.test", "member")

	private := "private"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &private, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	seedSharedFile(t, pool, org.ID, ch.ID, org.OwnerID, "salary-bands.pdf")

	mine, err := svc.SearchFiles(ctx, org.ID, org.OwnerID, SearchQuery{Text: "salary"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(mine) != 1 {
		t.Errorf("a member of the channel cannot find its file: %+v", mine)
	}

	theirs, err := svc.SearchFiles(ctx, org.ID, outsider, SearchQuery{Text: "salary"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(theirs) != 0 {
		t.Errorf("somebody outside the channel found its file: %+v", theirs)
	}
}

func TestFileSearchNeverCrossesOrganizations(t *testing.T) {
	svc, pool := newService(t)
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)

	ch := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
	seedSharedFile(t, pool, theirs.ID, ch, theirs.OwnerID, "their-secret-plan.pdf")

	results, err := svc.SearchFiles(context.Background(), mine.ID, mine.OwnerID, SearchQuery{Text: "secret"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("found another organization's file: %+v", results)
	}
}

// ── Product gaps, December: search opens the message (section 1) ─────────

type searchHit struct {
	ID           uuid.UUID  `json:"id"`
	ChannelID    uuid.UUID  `json:"channelId"`
	Content      string     `json:"content"`
	Highlight    string     `json:"highlight"`
	CreatedAt    time.Time  `json:"createdAt"`
	ThreadRootID *uuid.UUID `json:"threadRootId"`
}

type searchAnswer struct {
	Results []searchHit `json:"results"`
	HasMore *bool       `json:"hasMore"`
	raw     map[string]any
}

// searchRaw asks GET /api/search/messages as the router's caller.
func searchRaw(t *testing.T, r *gin.Engine, q url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/search/messages?"+q.Encode(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func searchHTTP(t *testing.T, r *gin.Engine, q url.Values) searchAnswer {
	t.Helper()
	w := searchRaw(t, r, q)
	if w.Code != http.StatusOK {
		t.Fatalf("search %v: got %d %s", q, w.Code, w.Body.String())
	}
	var out searchAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out.raw)
	return out
}

// todayRange is a range around now, as the client sends a "today" filter.
func todayRange() (string, string) {
	now := time.Now().UTC()
	return now.Add(-24 * time.Hour).Format(time.RFC3339Nano), now.Add(24 * time.Hour).Format(time.RFC3339Nano)
}

// Section 1, criterion 1.
func TestSearchSaysWhichThreadAReplyIsIn(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	root, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "the zeppelin plan", nil, nil, false)
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	reply, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "a zeppelin reply", &root.ID, nil, false)
	if err != nil {
		t.Fatalf("reply: %v", err)
	}

	got := searchHTTP(t, asMember(t, svc, org.ID.String(), org.OwnerID.String()), url.Values{"q": {"zeppelin"}})
	if len(got.Results) != 2 {
		t.Fatalf("want the root and the reply, got %d", len(got.Results))
	}
	var rawResults []map[string]any
	if rs, ok := got.raw["results"].([]any); ok {
		for _, r := range rs {
			if m, ok := r.(map[string]any); ok {
				rawResults = append(rawResults, m)
			}
		}
	}
	for i, hit := range got.Results {
		switch hit.ID {
		case reply.ID:
			if hit.ThreadRootID == nil || *hit.ThreadRootID != root.ID {
				t.Errorf("the reply should carry threadRootId %s, got %v", root.ID, hit.ThreadRootID)
			}
		case root.ID:
			if i < len(rawResults) {
				if _, has := rawResults[i]["threadRootId"]; has {
					t.Errorf("a top-level hit carries no threadRootId, got %v", rawResults[i]["threadRootId"])
				}
			}
		default:
			t.Errorf("an unexpected hit: %+v", hit)
		}
	}
}

// Section 1, criterion 2.
func TestSearchCanBeNarrowedToADateRange(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	middle := time.Now().UTC().AddDate(0, 0, -5).Truncate(24 * time.Hour)
	from := middle                                    // start of the middle day
	to := middle.Add(24*time.Hour - time.Millisecond) // end of the middle day
	at := func(content string, when time.Time) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, org.ID, ch, org.OwnerID, content, when).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", content, err)
		}
		return id
	}
	at("marmalade on the day before", middle.AddDate(0, 0, -1).Add(12*time.Hour))
	at("marmalade on the day after", middle.AddDate(0, 0, 1).Add(12*time.Hour))
	justBefore := at("marmalade one millisecond early", from.Add(-time.Millisecond))
	justAfter := at("marmalade one millisecond late", to.Add(time.Millisecond))
	inside := map[uuid.UUID]bool{
		at("marmalade at the first instant", from):        true,
		at("marmalade at noon", middle.Add(12*time.Hour)): true,
		at("marmalade at the last instant", to):           true,
	}

	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	all := searchHTTP(t, r, url.Values{"q": {"marmalade"}})
	if len(all.Results) != 7 {
		t.Fatalf("precondition: all seven match without dates, got %d", len(all.Results))
	}
	got := searchHTTP(t, r, url.Values{
		"q":        {"marmalade"},
		"dateFrom": {from.Format("2006-01-02T15:04:05.000Z07:00")},
		"dateTo":   {to.Format("2006-01-02T15:04:05.000Z07:00")},
	})
	if len(got.Results) != len(inside) {
		t.Errorf("want only the middle day's %d messages, got %d", len(inside), len(got.Results))
	}
	for _, hit := range got.Results {
		if !inside[hit.ID] {
			t.Errorf("outside the range: %q at %s", hit.Content, hit.CreatedAt)
		}
		if hit.ID == justBefore || hit.ID == justAfter {
			t.Errorf("a message one millisecond outside a bound came back: %q", hit.Content)
		}
	}
}

// Section 1, criterion 3.
func TestSearchRefusesAnImpossibleDateRange(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())

	fields := func(w *httptest.ResponseRecorder) map[string]string {
		var body struct {
			Error  string            `json:"error"`
			Fields map[string]string `json:"fields"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return body.Fields
	}

	w := searchRaw(t, r, url.Values{"q": {"anything"}, "dateFrom": {"last tuesday"}})
	if w.Code != http.StatusBadRequest {
		t.Errorf("a malformed dateFrom: want 400, got %d %s", w.Code, w.Body.String())
	}
	if fields(w)["dateFrom"] == "" {
		t.Errorf("a malformed dateFrom should be named in fields.dateFrom: %s", w.Body.String())
	}

	w = searchRaw(t, r, url.Values{"q": {"anything"}, "dateTo": {"2026-13-45"}})
	if w.Code != http.StatusBadRequest || fields(w)["dateTo"] == "" {
		t.Errorf("a malformed dateTo: want 400 with fields.dateTo, got %d %s", w.Code, w.Body.String())
	}

	w = searchRaw(t, r, url.Values{
		"q":        {"anything"},
		"dateFrom": {"2026-12-10T00:00:00Z"},
		"dateTo":   {"2026-12-01T23:59:59.999Z"},
	})
	if w.Code != http.StatusBadRequest {
		t.Errorf("dateFrom after dateTo: want 400, got %d %s", w.Code, w.Body.String())
	}
	f := fields(w)
	if f["dateFrom"] == "" && f["dateTo"] == "" {
		t.Errorf("dateFrom after dateTo should name dateFrom or dateTo: %s", w.Body.String())
	}
}
