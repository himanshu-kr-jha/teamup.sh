package mailbox

// MS-9: mail to noreply@ gets the automatic reply, once for each sender,
// through the vacation response the engine runs for that account.

import (
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

const noreplyAnswer = "This address does not read replies."

func TestNoreplyAnswersOnce(t *testing.T) {
	w := newWorld(t)
	w.domain()
	w.turnOn()
	// noreply@ needs sending open: the port-25 test reaches the world's greeter.
	if p, err := w.setup.Port25Test(w.ctx(), w.org.ID, w.mia); err != nil || p.State != "open" {
		t.Fatalf("test sending: %v %+v", err, p)
	}
	if s, err := w.setup.SetNoreply(w.ctx(), w.org.ID, w.mia, true); err != nil || !s.NoreplyOn {
		t.Fatalf("switch noreply@ on: %v %+v", err, s)
	}
	w.jobs()
	mp := mailtest.Mailpit(t)

	asker := "asker-" + strings.ToLower(uuid.NewString()[:8]) + "@outside.test"
	// One message, answered, before the next: the engine records that it
	// answered a sender only once the message is delivered, so two messages
	// taken in at the same moment can both be answered (Stalwart's Sieve
	// vacation reads the record, then writes it after delivery). A person
	// writing twice is never that quick; the test was, and failed on CI.
	mailtest.DeliverMsg(t, mailtest.Msg{From: asker, To: "noreply@" + w.domainName, Subject: "first question", Verdict: mailtest.Ham})
	msg := mp.To(asker, noreplyAnswer)
	mailtest.DeliverMsg(t, mailtest.Msg{From: asker, To: "noreply@" + w.domainName, Subject: "second question", Verdict: mailtest.Ham})
	raw := string(mp.Raw(msg.ID))
	if body := bodyText(t, raw); !strings.Contains(body, "Reply to the person who wrote to you, or sign in to TeamUp.") {
		t.Errorf("the reply says what to do: %q\n%s", body, raw)
	}
	if !strings.Contains(strings.ToLower(raw), "noreply@"+w.domainName) {
		t.Errorf("the reply comes from noreply@:\n%s", raw)
	}
	// A third message, later, still gets no second answer.
	time.Sleep(3 * time.Second)
	mailtest.DeliverMsg(t, mailtest.Msg{From: asker, To: "noreply@" + w.domainName, Subject: "third question", Verdict: mailtest.Ham})
	time.Sleep(5 * time.Second)
	if n := mp.Count(asker, noreplyAnswer); n != 1 {
		t.Errorf("the sender was answered %d times, want once", n)
	}

	// Another sender is answered in their turn.
	other := "other-" + strings.ToLower(uuid.NewString()[:8]) + "@outside.test"
	mailtest.DeliverMsg(t, mailtest.Msg{From: other, To: "noreply@" + w.domainName, Subject: "hello", Verdict: mailtest.Ham})
	mp.To(other, noreplyAnswer)
}

// bodyText is a single-part message's body as text, its transfer encoding
// (the engine writes base64) undone.
func bodyText(t *testing.T, raw string) string {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("read the reply: %v", err)
	}
	r := m.Body
	switch strings.ToLower(strings.TrimSpace(m.Header.Get("Content-Transfer-Encoding"))) {
	case "base64":
		// The decoder skips the line breaks the body is wrapped with.
		r = base64.NewDecoder(base64.StdEncoding, m.Body)
	case "quoted-printable":
		r = quotedprintable.NewReader(m.Body)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("decode the reply's body: %v", err)
	}
	return strings.TrimSpace(string(b))
}
