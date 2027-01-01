package chat

// A mail shared into a conversation (TeamUp Mail, stage 6): its card is the
// message's content as JSON, so whatever reads a message's words has to read
// the card's instead: mentions (a card names nobody), notifications and
// search.

import (
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestMailCardMentionsNobody(t *testing.T) {
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	n := &recordingNotifier{}
	svc.SetNotifier(n)
	org := testsupport.SeedOrg(t, pool)
	ravi := testsupport.SeedUser(t, pool, org, "ravi@example.com", "member")
	ch := testsupport.SeedChannel(t, pool, org, "sales", org.OwnerID, ravi)

	card := MailCard{From: "Priya <priya@outside.test>", Subject: "Ask @ravi about this", Date: "2026-12-24T09:00:00Z", Excerpt: "cc @ravi please"}
	if _, err := svc.SendMailCard(context.Background(), org.ID, ch, org.OwnerID, card, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := n.mentioned(); len(got) != 0 {
		t.Errorf("a mail's words are the sender's, not a mention by whoever shared it: %v", got)
	}
}

func TestMailCardNotificationSaysMail(t *testing.T) {
	if got := cardSummary(`{"from":"Priya","subject":"Quarterly figures","date":"","excerpt":"x"}`); got != "Mail: Quarterly figures" {
		t.Errorf("a card's notification reads as the screens do: %q", got)
	}
	if got := cardSummary(`not a card`); got != "Mail" {
		t.Errorf("a card that cannot be read is still a mail: %q", got)
	}
}

func TestSearchFindsAMailCardByItsWords(t *testing.T) {
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "sales", org.OwnerID)
	ctx := context.Background()
	card := MailCard{From: "Priya <priya@outside.test>", Subject: "Quarterly figures", Date: "2026-12-24T09:00:00Z",
		Excerpt: "The northern region came in below the forecast."}
	if _, err := svc.SendMailCard(ctx, org.ID, ch, org.OwnerID, card, nil, false); err != nil {
		t.Fatal(err)
	}
	got, err := svc.SearchMessages(ctx, org.ID, org.OwnerID, SearchQuery{Text: "northern"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("the card is found by a word of its excerpt: %+v", got)
	}
	r := got[0]
	if r.Content != "Mail: Quarterly figures" || r.Kind != KindMailCard {
		t.Errorf("a found card reads as the screens show it: %q %q", r.Content, r.Kind)
	}
	if !strings.Contains(r.Highlight, "northern") || strings.Contains(r.Highlight, `"excerpt"`) || strings.Contains(r.Highlight, "{") {
		t.Errorf("the highlight is the card's words, not its JSON: %q", r.Highlight)
	}
}
