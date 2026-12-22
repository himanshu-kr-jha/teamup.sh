package webmail

// MR-9 and MR-10: the engine's events, posted to the events route signed as
// the engine signs them, send mail.changed to the mailbox's owner only, and
// notify as the owner's level says.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// level sets a person's notification level through the route.
func (w *world) level(user uuid.UUID, level string) {
	w.t.Helper()
	var p Prefs
	w.must(http.StatusOK, user, http.MethodPut, "/api/mail/prefs", map[string]any{"level": level}, &p)
	if p.Level != level {
		w.t.Fatalf("the level is %q, want %q", p.Level, level)
	}
}

// fromInside is a message Ravi sends Asha from his own mailbox, as a mail
// app does, so its sender is on the organization's verified domain.
func (w *world) fromInside() mailhost.Email {
	w.t.Helper()
	s := subject("from inside")
	if err := mailtest.Submit(w.t, w.address(w.ravi), w.appPassword(w.ravi), w.address(w.ravi), w.address(w.asha), s); err != nil {
		w.t.Fatalf("Ravi sends Asha a message: %v", err)
	}
	return w.arrived(w.asha, s)
}

// pushesTo is the notifications sent to a person so far.
func (w *world) pushesTo(user uuid.UUID) []pushed {
	var out []pushed
	for _, p := range w.notes.pushes() {
		for _, u := range p.users {
			if u == user {
				out = append(out, p)
			}
		}
	}
	return out
}

// MR-9: a delivery event sends mail.changed to the owner with the new
// unread count, and nothing to anybody else.
func TestDeliveryEventReachesOwnerOnly(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(e, w.address(w.asha), false)
	frames := w.hub.frames()
	if len(frames) != 1 {
		t.Fatalf("one frame: %+v", frames)
	}
	f := frames[0]
	if f.user != w.asha.String() || f.msg.Type != EventChanged {
		t.Fatalf("mail.changed to Asha: %s %s", f.user, f.msg.Type)
	}
	var p struct {
		BoxID  string `json:"boxId"`
		Unread int    `json:"unread"`
	}
	if err := json.Unmarshal(f.msg.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.BoxID != w.box(w.asha).String() || p.Unread != 2 {
		t.Errorf("her mailbox with two unread: %+v", p)
	}
	for _, f := range frames {
		if f.user != w.asha.String() {
			t.Errorf("nothing to anybody else: %s", f.user)
		}
	}
	// An address nobody here has changes nothing.
	w.event(e, "nobody@"+w.domainName, false)
	if n := len(w.hub.frames()); n != 1 {
		t.Errorf("no frame for an address without a mailbox: %d", n)
	}
}

// MR-10: with level inside, mail from a verified domain notifies and mail
// from outside does not.
func TestNotifyInsideOnly(t *testing.T) {
	w := newWorld(t)
	outside := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(outside, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 0 {
		t.Fatalf("mail from outside does not notify by default: %+v", got)
	}
	inside := w.fromInside()
	w.event(inside, w.address(w.asha), false)
	got := w.pushesTo(w.asha)
	if len(got) != 1 {
		t.Fatalf("mail from Ravi notifies: %+v", got)
	}
	p := got[0].push
	if p.Title != "Mail from Ravi Kumar" && p.Title != "Mail from "+w.address(w.ravi) {
		t.Errorf("the title names the sender: %q", p.Title)
	}
	if p.Body != inside.Subject {
		t.Errorf("the body is the subject: %q", p.Body)
	}
	if p.Data["kind"] != KindNew || p.Data["boxId"] != w.box(w.asha).String() || p.Data["threadId"] != inside.ThreadID {
		t.Errorf("and it opens the conversation: %+v", p.Data)
	}
	if len(w.pushesTo(w.ravi)) != 0 {
		t.Error("nobody else is told")
	}
}

// MR-10: with all, mail from inside and outside both notify.
func TestNotifyAll(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelAll)
	outside := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(outside, w.address(w.asha), false)
	inside := w.fromInside()
	w.event(inside, w.address(w.asha), false)
	got := w.pushesTo(w.asha)
	if len(got) != 2 {
		t.Fatalf("both notify: %+v", got)
	}
	if got[0].push.Title != "Mail from Bob Okafor" || got[0].push.Body != outside.Subject {
		t.Errorf("the outside one: %+v", got[0].push)
	}
}

// MR-10: with none, neither notifies; the badge still moves.
func TestNotifyNone(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelNone)
	outside := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(outside, w.address(w.asha), false)
	inside := w.fromInside()
	w.event(inside, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 0 {
		t.Errorf("nothing notifies: %+v", got)
	}
	if n := len(w.hub.frames()); n != 2 {
		t.Errorf("the screens still hear of both: %d frames", n)
	}
}

// MR-10: spam never notifies, whatever the level.
func TestSpamNeverNotifies(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelAll)
	spam := w.deliver(w.asha, "body-word.eml", mailtest.EML{Verdict: mailtest.Spam})
	if f := w.folderOf(w.asha, spam.ID); f != "junk" {
		t.Fatalf("it lands in Junk, not %s", f)
	}
	w.event(spam, w.address(w.asha), true)
	// Even an event that did not say spam: the message is in Junk.
	w.event(spam, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 0 {
		t.Errorf("spam never notifies: %+v", got)
	}
}

// MR-10: three messages in one conversation within 5 minutes notify once;
// after 5 quiet minutes the next one notifies again.
func TestBurstNotifiesOnce(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelAll)
	one := w.deliver(w.asha, "thread-1.eml", mailtest.EML{Subject: "Quarterly plan"})
	two := w.deliver(w.asha, "thread-2.eml", mailtest.EML{Subject: "Re: Quarterly plan"}, one.ID)
	if one.ThreadID != two.ThreadID {
		t.Fatalf("one conversation: %s %s", one.ThreadID, two.ThreadID)
	}
	w.event(one, w.address(w.asha), false)
	w.now = w.now.Add(2 * time.Minute)
	w.event(two, w.address(w.asha), false)
	w.now = w.now.Add(2 * time.Minute)
	w.event(two, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 1 {
		t.Fatalf("one notification for the burst: %+v", got)
	}
	w.now = w.now.Add(6 * time.Minute)
	w.event(two, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 2 {
		t.Errorf("and one again after five quiet minutes: %d", len(got))
	}
	other := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(other, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 3 {
		t.Errorf("another conversation notifies on its own: %d", len(got))
	}
}

// MR-10: the notification is not in GET /api/notifications.
func TestMailIsNotInTheBell(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelAll)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.event(e, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 1 {
		t.Fatalf("it notified: %+v", got)
	}
	list, err := w.notes.real.ListNotifications(w.ctx(), w.asha.String(), false, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("nothing in the bell: %+v", list)
	}
}
