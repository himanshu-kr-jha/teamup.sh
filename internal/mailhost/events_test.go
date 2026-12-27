package mailhost_test

// MD-17: the engine's events are taken only with a matching signature; and
// a real event from Stalwart reaches the hook port, signed.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

const batch = `{"events":[{"id":"1","createdAt":"2026-12-20T05:40:46Z","type":"delivery.delivered","data":{"from":"noreply@example.com","to":"a@example.org"}}]}`

func postEvents(t *testing.T, signature string, handled *int) int {
	t.Helper()
	h := mailhost.EventHandler("the-secret", func(_ context.Context, events []mailhost.Event) { *handled += len(events) })
	req := httptest.NewRequest(http.MethodPost, "/internal/mail/events", strings.NewReader(batch))
	if signature != "" {
		req.Header.Set(mailhost.SignatureHeader, signature)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestEventWithoutSignatureIsRefused(t *testing.T) {
	handled := 0
	if code := postEvents(t, "", &handled); code != http.StatusUnauthorized {
		t.Errorf("MD-17: no X-Signature answers 401, got %d", code)
	}
	if handled != 0 {
		t.Errorf("MD-17: and nothing is processed")
	}
	if code := postEvents(t, mailhost.Sign("the-secret", []byte(batch)), &handled); code != http.StatusOK || handled != 1 {
		t.Errorf("the right signature is taken: %d, %d handled", code, handled)
	}
}

func TestEventWithWrongSignatureIsRefused(t *testing.T) {
	handled := 0
	for _, sig := range []string{
		mailhost.Sign("another-secret", []byte(batch)),
		mailhost.Sign("the-secret", []byte(batch+" ")),
		"not base64 at all",
	} {
		if code := postEvents(t, sig, &handled); code != http.StatusUnauthorized {
			t.Errorf("MD-17: signature %q answers 401, got %d", sig, code)
		}
	}
	if handled != 0 {
		t.Errorf("MD-17: nothing is processed")
	}
}

func TestStalwartPostsSignedEvents(t *testing.T) {
	c := mailtest.Engine(t)
	const secret = "events-test-secret"
	mailtest.WithServerSettings(t, c, func() {
		// The listener checks every post's signature: an event reaches the
		// test only if the engine signed it with the declared key. It listens
		// under the settings lock, as the hook port is shared by every test
		// package.
		h := mailtest.ListenForEvents(t, secret, nil)
		decl := mailhost.DefaultDeclaration()
		decl.EventsURL, decl.EventsSecret = h.URL, secret
		if _, err := c.Apply(ctx(t), decl); err != nil {
			t.Fatal(err)
		}
		d := mailtest.Domain(t, c)
		if _, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "eve", DomainID: d.ID}}}); err != nil {
			t.Fatal(err)
		}
		to := "eve@" + d.Name
		mailtest.Deliver(t, to, "signed "+d.Name)
		// A message taken before the engine has the webhook loaded raises an
		// event nobody hears; a later one is posted.
		e := h.Await(t, time.Minute, func(e mailhost.Event) bool { return slices.Contains(e.Fields().Recipients(), to) },
			func() { mailtest.Deliver(t, to, "signed again "+d.Name) })
		if !strings.HasPrefix(e.Type, "message-ingest.") {
			t.Errorf("a delivered message is an ingest event: %s", e.Type)
		}
	})
}
