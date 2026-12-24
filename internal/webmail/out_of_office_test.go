package webmail

// MI-5 to MI-7: approved leave turns on the automatic reply the engine sends,
// the person can word it themselves, and cancelling the leave takes the
// leave-made one away. From .scratch/mail/spec.md section 6 and
// .scratch/mail/stage-6-test-contract.md. The engine's own clock decides
// whether a reply is sent, so the dates here are relative to the real today.

import (
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/leave"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

const dayLayout = "2006-01-02"

// leaveWorld is the world with the real leave service, wired to mail.
type leaveWorld struct {
	*world
	leave *leave.Service
}

func newLeaveWorld(t *testing.T) *leaveWorld {
	t.Helper()
	w := newWorld(t)
	ls := leave.NewService(w.pool, tasks.NewService(w.pool))
	ls.SetMail(w.boxes)
	return &leaveWorld{world: w, leave: ls}
}

// day is a date as the leave screens write it, offset days from today.
func day(offset int) string { return time.Now().UTC().AddDate(0, 0, offset).Format(dayLayout) }

// leaveFor asks for leave as the person and has Mia approve it.
func (w *leaveWorld) leaveFor(user uuid.UUID, from, to string) *leave.Leave {
	w.t.Helper()
	l, err := w.leave.Add(w.ctx(), w.org.ID, leave.Actor{ID: user}, leave.Input{UserID: user, StartsOn: from, EndsOn: &to})
	if err != nil {
		w.t.Fatalf("ask for leave: %v", err)
	}
	if l.Status != leave.StatusApproved {
		if l, err = w.leave.Decide(w.ctx(), w.org.ID, leave.Actor{ID: w.mia, Admin: true}, l.ID, true, ""); err != nil {
			w.t.Fatalf("approve leave: %v", err)
		}
	}
	w.jobs()
	return l
}

// cancel removes the leave as Mia, who may cancel anybody's.
func (w *leaveWorld) cancel(l *leave.Leave) {
	w.t.Helper()
	if err := w.leave.Remove(w.ctx(), w.org.ID, leave.Actor{ID: w.mia, Admin: true}, l.ID, day(0)); err != nil {
		w.t.Fatalf("cancel leave: %v", err)
	}
	w.jobs()
}

func (w *leaveWorld) reply(user uuid.UUID) OutOfOffice {
	w.t.Helper()
	var o OutOfOffice
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/me/out-of-office", nil, &o)
	return o
}

// writeAway is the person's own automatic reply.
func (w *leaveWorld) writeAway(user uuid.UUID, o OutOfOffice) OutOfOffice {
	w.t.Helper()
	var out OutOfOffice
	w.must(http.StatusOK, user, http.MethodPut, "/api/mail/me/out-of-office", o, &out)
	w.jobs()
	return out
}

// writeTo sends a message from an outside address to the person and waits
// until it is in their mailbox.
func (w *leaveWorld) writeTo(user uuid.UUID, sender string) {
	w.t.Helper()
	subj := subject("question")
	mailtest.DeliverMsg(w.t, mailtest.Msg{From: sender, To: w.address(user), Subject: subj, Verdict: mailtest.Ham})
	w.arrived(user, subj)
}

func outsider() string {
	return "asker-" + strings.ToLower(uuid.NewString()[:8]) + "@outside.test"
}

// bodyText is a single-part message's body as text, its transfer encoding
// (the engine writes base64) undone.
func bodyText(t *testing.T, raw []byte) string {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("read the reply: %v", err)
	}
	r := m.Body
	switch strings.ToLower(strings.TrimSpace(m.Header.Get("Content-Transfer-Encoding"))) {
	case "base64":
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

// lastDayWords is a date as the reply writes it: "Friday 26 December".
func lastDayWords(date string) string {
	d, _ := time.Parse(dayLayout, date)
	return d.Format("Monday 2 January")
}

func TestApprovedLeaveTurnsOnAutomaticReply(t *testing.T) {
	w := newLeaveWorld(t)
	from, to := day(-1), day(2)
	w.leaveFor(w.asha, from, to)

	away := w.reply(w.asha)
	words := lastDayWords(to)
	want := OutOfOffice{On: true, Source: "leave", StartsOn: from, EndsOn: to,
		Subject: "Away until " + words, Body: "I am on leave until " + words + ". I will reply when I am back."}
	if away != want {
		t.Fatalf("the automatic reply is\n%+v\nwant\n%+v", away, want)
	}
	if other := w.reply(w.ravi); other.On {
		t.Errorf("Ravi has no leave, but his reply is on: %+v", other)
	}

	mp := mailtest.Mailpit(t)
	sender := outsider()
	w.writeTo(w.asha, sender)
	got := mp.To(sender, want.Subject)
	if body := bodyText(t, mp.Raw(got.ID)); !strings.Contains(body, want.Body) {
		t.Errorf("the reply says %q, want it to say %q", body, want.Body)
	}
}

func TestOneReplyPerSender(t *testing.T) {
	w := newLeaveWorld(t)
	w.leaveFor(w.asha, day(-1), day(2))
	mp := mailtest.Mailpit(t)
	subj := w.reply(w.asha).Subject

	sender := outsider()
	w.writeTo(w.asha, sender)
	mp.To(sender, subj)
	w.writeTo(w.asha, sender)
	time.Sleep(5 * time.Second)
	if n := mp.Count(sender, subj); n != 1 {
		t.Errorf("the sender got %d replies, want one", n)
	}
	// Somebody else is answered in their turn.
	other := outsider()
	w.writeTo(w.asha, other)
	mp.To(other, subj)
}

func TestNoReplyAfterLeaveEnded(t *testing.T) {
	w := newLeaveWorld(t)
	w.leaveFor(w.asha, day(-4), day(-1))
	// Leave that is over makes no reply at all (coordinator's decision, 24 December 2026).
	if away := w.reply(w.asha); away.On || away.Source != "" {
		t.Fatalf("leave that ended yesterday made a reply: %+v", away)
	}
	mp := mailtest.Mailpit(t)
	sender := outsider()
	w.writeTo(w.asha, sender)
	time.Sleep(6 * time.Second)
	if n := mp.Count(sender, "Away until"); n != 0 {
		t.Errorf("a leave that ended yesterday still answered %d times", n)
	}
}

func TestCancelledLeaveRemovesReply(t *testing.T) {
	w := newLeaveWorld(t)
	l := w.leaveFor(w.asha, day(-1), day(2))
	if !w.reply(w.asha).On {
		t.Fatal("approved leave did not turn the reply on")
	}
	w.cancel(l)
	if away := w.reply(w.asha); away.On || away.Source == "leave" {
		t.Errorf("cancelled leave left its reply: %+v", away)
	}
	mp := mailtest.Mailpit(t)
	sender := outsider()
	w.writeTo(w.asha, sender)
	time.Sleep(6 * time.Second)
	if n := mp.Count(sender, "Away until"); n != 0 {
		t.Errorf("cancelled leave still answered %d times", n)
	}
}

func TestManualReplyWins(t *testing.T) {
	w := newLeaveWorld(t)
	from, to := day(-1), day(3)
	mine := OutOfOffice{On: true, StartsOn: from, EndsOn: to, Subject: subject("Back soon"), Body: "I am travelling, back next week."}
	w.writeAway(w.asha, mine)

	l := w.leaveFor(w.asha, day(0), day(2))
	away := w.reply(w.asha)
	if away.Source != "manual" || away.Subject != mine.Subject || away.Body != mine.Body || !away.On {
		t.Fatalf("approved leave replaced a manual reply that covers its dates: %+v", away)
	}
	mp := mailtest.Mailpit(t)
	sender := outsider()
	w.writeTo(w.asha, sender)
	mp.To(sender, mine.Subject)

	// Cancelling the leave leaves the person's own words alone.
	w.cancel(l)
	if after := w.reply(w.asha); !after.On || after.Subject != mine.Subject {
		t.Errorf("cancelling leave took a manual reply away: %+v", after)
	}
}

func TestEditedWordingIsSent(t *testing.T) {
	w := newLeaveWorld(t)
	from, to := day(-1), day(2)
	l := w.leaveFor(w.asha, from, to)
	edited := OutOfOffice{On: true, StartsOn: from, EndsOn: to, Subject: subject("Out for a few days"), Body: "I am away. For anything urgent, write to Ravi."}
	saved := w.writeAway(w.asha, edited)
	if saved.Source != "leave" || saved.Subject != edited.Subject || saved.Body != edited.Body {
		t.Fatalf("the edit was not kept on the leave-made reply: %+v", saved)
	}
	mp := mailtest.Mailpit(t)
	sender := outsider()
	w.writeTo(w.asha, sender)
	got := mp.To(sender, edited.Subject)
	if body := bodyText(t, mp.Raw(got.ID)); !strings.Contains(body, edited.Body) {
		t.Errorf("the reply says %q, want %q", body, edited.Body)
	}
	if n := mp.Count(sender, "Away until"); n != 0 {
		t.Errorf("the original wording was sent as well: %d", n)
	}
	// It is still the leave's: cancelling the leave takes it away.
	w.cancel(l)
	if w.reply(w.asha).On {
		t.Error("the edited leave-made reply stayed after the leave was cancelled")
	}
}

// An automatic reply leaves the engine's managed Sieve script behind, which
// counts in what the account stores even once the reply is off; it is not
// mail, so it never keeps mailboxes from being turned off.
func TestAutomaticReplyDoesNotHoldMailboxesOn(t *testing.T) {
	w := newLeaveWorld(t)
	away := OutOfOffice{On: true, StartsOn: day(-1), EndsOn: day(1), Subject: subject("Away"), Body: "Back soon."}
	w.writeAway(w.asha, away)
	away.On = false
	w.writeAway(w.asha, away)
	// Everybody's mail goes, as people emptying their mailboxes would.
	for _, who := range []uuid.UUID{w.mia, w.asha, w.ravi} {
		acc := w.accountID(who)
		ids, err := w.engine.EmailIDs(w.ctx(), acc, nil, 200)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) > 0 {
			if err := w.engine.DestroyEmails(w.ctx(), acc, ids); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.boxes.TurnOff(w.ctx(), w.org.ID, w.mia); err != nil {
		t.Errorf("mailboxes with no mail turn off, automatic reply or not: %v", err)
	}
}

// One automatic reply at a time, and it follows the current or the next
// approved leave (coordinator's decision, 24 December 2026): leave approved
// later for later days does not take it over.
func TestLaterLeaveKeepsTheEarlierReply(t *testing.T) {
	w := newLeaveWorld(t)
	w.leaveFor(w.asha, day(0), day(2))
	w.leaveFor(w.asha, day(6), day(7))
	if away := w.reply(w.asha); away.Source != "leave" || !away.On || away.StartsOn != day(0) || away.EndsOn != day(2) {
		t.Errorf("the reply follows the leave that comes first: %+v", away)
	}
}

// Leave recorded for days already past leaves the current reply alone.
func TestBackdatedLeaveLeavesTheCurrentReply(t *testing.T) {
	w := newLeaveWorld(t)
	w.leaveFor(w.asha, day(0), day(2))
	w.leaveFor(w.asha, day(-8), day(-6))
	if away := w.reply(w.asha); away.Source != "leave" || !away.On || away.EndsOn != day(2) {
		t.Errorf("past leave displaced the current reply: %+v", away)
	}
}

// A reply the person wrote is theirs, on or off, whatever its days: leave
// never overwrites it, and cancelling leave never removes it.
func TestManualReplyOffSurvivesLeave(t *testing.T) {
	w := newLeaveWorld(t)
	mine := OutOfOffice{On: true, StartsOn: day(20), EndsOn: day(22), Subject: subject("Conference"), Body: "At a conference."}
	w.writeAway(w.asha, mine)
	mine.On = false
	w.writeAway(w.asha, mine)

	l := w.leaveFor(w.asha, day(0), day(2))
	if away := w.reply(w.asha); away.Source != "manual" || away.On || away.Subject != mine.Subject || away.StartsOn != day(20) {
		t.Errorf("approved leave overwrote a reply the person wrote and switched off: %+v", away)
	}
	w.cancel(l)
	if away := w.reply(w.asha); away.Source != "manual" || away.Subject != mine.Subject {
		t.Errorf("cancelling leave removed a reply the person wrote: %+v", away)
	}
}

// When the leave the reply follows is cancelled, the reply moves to the next
// approved leave, and goes when there is none.
func TestCancellingTheFollowedLeaveMovesToTheNext(t *testing.T) {
	w := newLeaveWorld(t)
	first := w.leaveFor(w.asha, day(0), day(2))
	second := w.leaveFor(w.asha, day(6), day(7))
	w.cancel(first)
	away := w.reply(w.asha)
	words := lastDayWords(day(7))
	if away.Source != "leave" || !away.On || away.StartsOn != day(6) || away.EndsOn != day(7) || away.Subject != "Away until "+words {
		t.Errorf("the reply moved to the next leave: %+v", away)
	}
	w.cancel(second)
	if away := w.reply(w.asha); away.On || away.Source != "" {
		t.Errorf("with no leave left there is no reply: %+v", away)
	}
}

// When the leave the reply follows ends, the hourly pass moves it to the
// next approved leave.
func TestEndedLeaveMovesTheReplyOn(t *testing.T) {
	w := newLeaveWorld(t)
	first := w.leaveFor(w.asha, day(0), day(2))
	w.leaveFor(w.asha, day(6), day(7))
	// Time passes: the first leave is over.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE leave_periods SET starts_on = $2::date, ends_on = $3::date WHERE id = $1`,
		first.ID, day(-4), day(-2)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_out_of_office SET starts_on = $2::date, ends_on = $3::date WHERE user_id = $1`,
		w.asha, day(-4), day(-2)); err != nil {
		t.Fatal(err)
	}
	if err := w.boxes.MoveOnLeaveReplies(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	if away := w.reply(w.asha); away.Source != "leave" || !away.On || away.StartsOn != day(6) || away.EndsOn != day(7) {
		t.Errorf("the reply moved on to the next leave once the first ended: %+v", away)
	}
}
