package webmail

// Send later: a draft scheduled for a time is kept on the server and sent by
// the scheduler through the usual send, at that time, after a restart too; the
// Scheduled folder lists what waits, with Cancel and Send now. Only with Mail
// on, and only for the mailbox's own writers.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

func (w *world) schedule(user uuid.UUID, path, id string, at time.Time) *Scheduled {
	w.t.Helper()
	var out Scheduled
	w.must(http.StatusCreated, user, http.MethodPost, path+"/drafts/"+id+"/schedule", map[string]any{"sendAt": at}, &out)
	return &out
}

func (w *world) scheduledList(user uuid.UUID, path string) []Scheduled {
	w.t.Helper()
	var out struct {
		Scheduled []Scheduled `json:"scheduled"`
	}
	w.must(http.StatusOK, user, http.MethodGet, path+"/scheduled", nil, &out)
	return out.Scheduled
}

func TestSendLaterWaitsAndThenSendsThroughTheUsualSend(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	to := outside("fay")
	subj := subject("Later please")
	d := w.draft(w.asha, DraftBody{To: []string{to}, Subject: subj, HTML: "<p>In the morning</p>"})
	at := w.now.Add(time.Hour).Truncate(time.Second)

	got := w.schedule(w.asha, w.boxPath(w.asha), d.ID, at)
	if got.ID.String() == "" || !got.SendAt.Equal(at) || got.Subject != subj || len(got.To) != 1 || got.To[0] != to {
		t.Fatalf("the schedule answers what waits: %+v", got)
	}
	list := w.scheduledList(w.asha, w.boxPath(w.asha))
	if len(list) != 1 || list[0].DraftID != d.ID {
		t.Fatalf("Scheduled lists the message: %+v", list)
	}

	// Not due: the scheduler sends nothing.
	if n := w.svc.SendDue(w.ctx()); n != 0 {
		t.Fatalf("sent %d before its time", n)
	}
	// Due, as after a restart with the row still there: it goes.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_scheduled SET send_at = $2 WHERE id = $1`, got.ID, w.now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := w.svc.SendDue(w.ctx()); n != 1 {
		t.Fatalf("sent %d when one was due", n)
	}
	pit.RawTo(to, subj)
	if len(w.scheduledList(w.asha, w.boxPath(w.asha))) != 0 {
		t.Errorf("a sent message still waits in Scheduled")
	}
	if len(withSubject(w.inFolder(w.asha, "drafts"), subj)) != 0 {
		t.Errorf("the draft stayed after the scheduled send")
	}
}

func TestCancelKeepsTheDraftAndSendNowSendsAtOnce(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	subjA, subjB := subject("Cancel me"), subject("Now please")
	a := w.draft(w.asha, DraftBody{To: []string{outside("gil")}, Subject: subjA, HTML: "<p>a</p>"})
	toB := outside("hal")
	b := w.draft(w.asha, DraftBody{To: []string{toB}, Subject: subjB, HTML: "<p>b</p>"})
	sa := w.schedule(w.asha, w.boxPath(w.asha), a.ID, w.now.Add(2*time.Hour))
	sb := w.schedule(w.asha, w.boxPath(w.asha), b.ID, w.now.Add(3*time.Hour))

	w.must(http.StatusNoContent, w.asha, http.MethodDelete, w.boxPath(w.asha)+"/scheduled/"+sa.ID.String(), nil, nil)
	if len(withSubject(w.inFolder(w.asha, "drafts"), subjA)) != 1 {
		t.Errorf("a cancelled message is back to being a draft")
	}
	var sent Sent
	w.must(http.StatusOK, w.asha, http.MethodPost, w.boxPath(w.asha)+"/scheduled/"+sb.ID.String()+"/send", nil, &sent)
	if sent.ID == "" {
		t.Errorf("Send now answers the message sent: %+v", sent)
	}
	pit.RawTo(toB, subjB)
	if got := w.scheduledList(w.asha, w.boxPath(w.asha)); len(got) != 0 {
		t.Errorf("Scheduled after cancel and send now: %+v", got)
	}
}

func TestScheduledIsTheMailboxWritersAlone(t *testing.T) {
	w := newWorld(t)
	d := w.draft(w.asha, DraftBody{To: []string{outside("ike")}, Subject: subject("Mine"), HTML: "<p>x</p>"})
	s := w.schedule(w.asha, w.boxPath(w.asha), d.ID, w.now.Add(time.Hour))

	// Ravi cannot see, cancel or send Asha's, through her mailbox or his.
	if rec := w.raw(w.ravi, http.MethodGet, w.boxPath(w.asha)+"/scheduled", nil); rec.Code != http.StatusNotFound {
		t.Errorf("Ravi listed Asha's scheduled mail: %d", rec.Code)
	}
	for _, path := range []string{w.boxPath(w.asha), w.boxPath(w.ravi)} {
		if rec := w.raw(w.ravi, http.MethodDelete, path+"/scheduled/"+s.ID.String(), nil); rec.Code != http.StatusNotFound {
			t.Errorf("Ravi cancelled Asha's scheduled mail through %s: %d", path, rec.Code)
		}
		if rec := w.raw(w.ravi, http.MethodPost, path+"/scheduled/"+s.ID.String()+"/send", nil); rec.Code != http.StatusNotFound {
			t.Errorf("Ravi sent Asha's scheduled mail through %s: %d", path, rec.Code)
		}
	}
	// Another organization's owner, through the service, finds nothing.
	other := testsupport.SeedOrg(t, w.pool)
	if err := w.svc.CancelScheduled(context.Background(), other.ID, other.OwnerID, w.box(w.asha), s.ID); !apperrors.IsCode(err, apperrors.CodeNotFound) {
		t.Errorf("another organization cancelled it: %v", err)
	}
	if len(w.scheduledList(w.asha, w.boxPath(w.asha))) != 1 {
		t.Errorf("Asha's scheduled mail is gone")
	}
}

func TestSendLaterRefusesATimeGoneOrTooFar(t *testing.T) {
	w := newWorld(t)
	d := w.draft(w.asha, DraftBody{To: []string{outside("jo")}, Subject: subject("When"), HTML: "<p>x</p>"})
	for _, at := range []time.Time{w.now.Add(-time.Minute), w.now.Add(400 * 24 * time.Hour)} {
		if rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/schedule", map[string]any{"sendAt": at}); rec.Code != http.StatusBadRequest {
			t.Errorf("a send at %s: want 400, got %d %s", at, rec.Code, rec.Body)
		}
	}
	empty := w.draft(w.asha, DraftBody{Subject: subject("Nobody"), HTML: "<p>x</p>"})
	if rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+empty.ID+"/schedule", map[string]any{"sendAt": w.now.Add(time.Hour)}); rec.Code != http.StatusBadRequest {
		t.Errorf("a draft to nobody was scheduled: %d", rec.Code)
	}
}

func TestTheSchedulerSendsNothingWithMailOff(t *testing.T) {
	w := newWorld(t)
	off := NewService(w.pool, w.boxes, nil)
	if n := off.SendDue(w.ctx()); n != 0 {
		t.Errorf("a server without Mail sent %d", n)
	}
}

// A scheduled message stays in Drafts, where it can be opened and edited:
// saving it again (a new draft id) keeps the schedule on the new draft, with
// the new subject and recipients. Deleting the draft, or sending it by hand,
// takes it out of Scheduled, so nothing fails or goes twice at its time.
func TestAScheduledDraftKeepsItsTimeWhenEditedAndLeavesWhenSentOrDeleted(t *testing.T) {
	w := newWorld(t)
	path := w.boxPath(w.asha)
	d := w.draft(w.asha, DraftBody{To: []string{outside("kim")}, Subject: subject("First words"), HTML: "<p>a</p>"})
	at := w.now.Add(time.Hour).Truncate(time.Second)
	s := w.schedule(w.asha, path, d.ID, at)

	newTo, newSubj := outside("lee"), subject("Better words")
	var edited Draft
	w.must(http.StatusOK, w.asha, http.MethodPut, path+"/drafts/"+d.ID,
		DraftBody{To: []string{newTo}, Subject: newSubj, HTML: "<p>b</p>"}, &edited)
	list := w.scheduledList(w.asha, path)
	if len(list) != 1 || list[0].ID != s.ID || list[0].DraftID != edited.ID || !list[0].SendAt.Equal(at) ||
		list[0].Subject != newSubj || len(list[0].To) != 1 || list[0].To[0] != newTo {
		t.Fatalf("after editing, Scheduled holds %+v, want draft %s at %s to %s", list, edited.ID, at, newTo)
	}

	// Deleted from Drafts: no longer scheduled.
	w.must(http.StatusNoContent, w.asha, http.MethodDelete, path+"/drafts/"+edited.ID, nil, nil)
	if got := w.scheduledList(w.asha, path); len(got) != 0 {
		t.Errorf("a deleted draft still waits in Scheduled: %+v", got)
	}

	// Sent by hand from Drafts: no longer scheduled.
	pit := mailtest.Mailpit(t)
	toC, subjC := outside("mo"), subject("By hand")
	c := w.draft(w.asha, DraftBody{To: []string{toC}, Subject: subjC, HTML: "<p>c</p>"})
	w.schedule(w.asha, path, c.ID, at)
	w.must(http.StatusOK, w.asha, http.MethodPost, path+"/drafts/"+c.ID+"/send", nil, nil)
	pit.RawTo(toC, subjC)
	if got := w.scheduledList(w.asha, path); len(got) != 0 {
		t.Errorf("a draft sent by hand still waits in Scheduled: %+v", got)
	}
}

// Two servers sweeping at the same moment send a due message once; one a
// live server has just taken is left alone by the other.
func TestTwoSchedulersSendADueMessageOnce(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	to, subj := outside("ned"), subject("Once only")
	d := w.draft(w.asha, DraftBody{To: []string{to}, Subject: subj, HTML: "<p>once</p>"})
	s := w.schedule(w.asha, w.boxPath(w.asha), d.ID, w.now.Add(time.Hour))
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_scheduled SET send_at = $2 WHERE id = $1`, s.ID, w.now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- w.svc.SendDue(w.ctx()) }()
	}
	if total := <-results + <-results; total != 1 {
		t.Fatalf("two schedulers sent %d, want 1", total)
	}
	pit.RawTo(to, subj)

	// A message another server claimed a minute ago is not taken again.
	e := w.draft(w.asha, DraftBody{To: []string{outside("oz")}, Subject: subject("Taken"), HTML: "<p>x</p>"})
	se := w.schedule(w.asha, w.boxPath(w.asha), e.ID, w.now.Add(time.Hour))
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_scheduled SET send_at = $2, claimed_at = NOW() - interval '1 minute' WHERE id = $1`,
		se.ID, w.now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := w.svc.SendDue(w.ctx()); n != 0 {
		t.Errorf("a message another server is sending was sent again: %d", n)
	}
}
