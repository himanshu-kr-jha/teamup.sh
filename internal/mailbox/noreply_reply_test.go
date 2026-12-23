package mailbox

// MS-9: mail to noreply@ gets the automatic reply, once for each sender,
// through the vacation response the engine runs for that account.

import (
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
	for _, subject := range []string{"first question", "second question"} {
		mailtest.DeliverMsg(t, mailtest.Msg{From: asker, To: "noreply@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	}
	msg := mp.To(asker, noreplyAnswer)
	raw := string(mp.Raw(msg.ID))
	if !strings.Contains(raw, "Reply to the person who wrote to you, or sign in to TeamUp.") {
		t.Errorf("the reply says what to do:\n%s", raw)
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
