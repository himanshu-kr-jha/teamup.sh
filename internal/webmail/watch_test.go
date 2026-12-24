package webmail

// MS-4: a shared inbox notifies nobody until a person watches it, then that
// person by their level; everybody with access still hears of new mail on
// their screens (.scratch/mail/spec.md section 5,
// .scratch/mail/stage-5-test-contract.md).

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
)

// watching is whether a shared inbox says the person watches it, as
// GET /boxes lists it.
func (w *world) watching(user, box uuid.UUID) bool {
	w.t.Helper()
	var out struct {
		Boxes []Box `json:"boxes"`
	}
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/boxes", nil, &out)
	for _, b := range out.Boxes {
		if b.ID == box {
			if b.Watching == nil {
				w.t.Fatalf("a shared inbox says whether it is watched: %+v", b)
			}
			return *b.Watching
		}
	}
	w.t.Fatalf("mailbox %s is not listed for %s", box, user)
	return false
}

func (w *world) watch(user, box uuid.UUID, on bool) {
	w.t.Helper()
	var out struct {
		Watching bool `json:"watching"`
	}
	w.must(http.StatusOK, user, http.MethodPut, "/api/mail/boxes/"+box.String()+"/watch", map[string]bool{"on": on}, &out)
	if out.Watching != on {
		w.t.Fatalf("watching is %v, want %v", out.Watching, on)
	}
}

// changedTo is the people mail.changed went to for a mailbox, in order.
func (w *world) changedTo(box uuid.UUID) []string {
	var out []string
	for _, f := range w.hub.frames() {
		if f.msg.Type != EventChanged {
			continue
		}
		var p ChangedPayload
		if err := json.Unmarshal(f.msg.Payload, &p); err == nil && p.BoxID == box {
			out = append(out, f.user)
		}
	}
	return out
}

func TestSharedInboxNotifiesOnlyWatchers(t *testing.T) {
	w := newWorld(t)
	sam := w.person("Sam Staff", "member")
	orders := w.shared("Orders", "orders", userGrant(w.asha, "read"), userGrant(w.ravi, "reply"))
	w.level(w.asha, LevelAll)
	w.level(w.ravi, LevelAll)

	// Nobody watches yet: both hear of it on their screens, nobody is notified.
	if w.watching(w.asha, orders.ID) || w.watching(w.ravi, orders.ID) {
		t.Fatal("nobody watches a new shared inbox")
	}
	first := w.sharedArrived(orders, "Order 2001")
	w.event(first, orders.Address, false)
	if got := w.changedTo(orders.ID); !slices.Contains(got, w.asha.String()) || !slices.Contains(got, w.ravi.String()) || slices.Contains(got, sam.String()) {
		t.Errorf("mail.changed goes to everybody with access: %v", got)
	}
	if got := w.notes.pushes(); len(got) != 0 {
		t.Fatalf("nobody is notified until they watch: %+v", got)
	}

	// Asha switches on "Notify me about new mail here".
	w.watch(w.asha, orders.ID, true)
	if !w.watching(w.asha, orders.ID) || w.watching(w.ravi, orders.ID) {
		t.Fatal("Asha watches, Ravi does not")
	}
	second := w.sharedArrived(orders, "Order 2002")
	w.event(second, orders.Address, false)
	got := w.pushesTo(w.asha)
	if len(got) != 1 {
		t.Fatalf("Asha is notified: %+v", got)
	}
	if got[0].push.Data["boxId"] != orders.ID.String() || got[0].push.Data["threadId"] != second.ThreadID {
		t.Errorf("the notification opens the conversation in Orders: %+v", got[0].push.Data)
	}
	if len(w.pushesTo(w.ravi)) != 0 {
		t.Error("Ravi, who does not watch, is not")
	}

	// Her level still applies: with none, watching notifies nothing.
	w.level(w.asha, LevelNone)
	third := w.sharedArrived(orders, "Order 2003")
	w.event(third, orders.Address, false)
	if n := len(w.pushesTo(w.asha)); n != 1 {
		t.Errorf("level none: no new notification, %d in all", n)
	}
	w.level(w.asha, LevelAll)

	// Without access, watching stops counting, and nobody without access
	// can watch.
	if rec := w.raw(sam, http.MethodPut, "/api/mail/boxes/"+orders.ID.String()+"/watch", map[string]bool{"on": true}); rec.Code != http.StatusNotFound {
		t.Errorf("Sam cannot watch Orders: %d", rec.Code)
	}
	if _, err := w.boxes.SetGrants(w.ctx(), w.org.ID, w.mia, orders.ID, []mailbox.Grant{userGrant(w.ravi, "reply")}); err != nil {
		t.Fatal(err)
	}
	told := len(w.changedTo(orders.ID))
	fourth := w.sharedArrived(orders, "Order 2004")
	w.event(fourth, orders.Address, false)
	if n := len(w.pushesTo(w.asha)); n != 1 {
		t.Errorf("Asha, no longer granted, is not notified: %d in all", n)
	}
	if got := w.changedTo(orders.ID)[told:]; !slices.Equal(got, []string{w.ravi.String()}) {
		t.Errorf("only Ravi is told on his screens now: %v", got)
	}

	// Switching it off stops it.
	w.watch(w.ravi, orders.ID, true)
	w.watch(w.ravi, orders.ID, false)
	fifth := w.sharedArrived(orders, "Order 2005")
	w.event(fifth, orders.Address, false)
	if n := len(w.pushesTo(w.ravi)); n != 0 {
		t.Errorf("Ravi switched it off: %d", n)
	}
}
