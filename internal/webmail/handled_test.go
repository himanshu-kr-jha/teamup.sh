package webmail

// MS-3: "Mark handled" records the person and the time, visible to
// everybody with access (.scratch/mail/spec.md section 5,
// .scratch/mail/stage-5-test-contract.md).

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// shared makes a shared inbox through the mailbox service, as the
// administrator's route does, grants it, and lets the outbox make its
// account.
func (w *world) shared(name, local string, grants ...mailbox.Grant) mailbox.SharedInbox {
	w.t.Helper()
	s, err := w.boxes.MakeShared(w.ctx(), w.org.ID, w.mia, mailbox.SharedInput{Name: name, LocalPart: local, DomainID: w.domainID})
	if err != nil {
		w.t.Fatalf("make the shared inbox %s: %v", name, err)
	}
	if len(grants) > 0 {
		if s, err = w.boxes.SetGrants(w.ctx(), w.org.ID, w.mia, s.ID, grants); err != nil {
			w.t.Fatalf("grant %s: %v", name, err)
		}
	}
	w.jobs()
	return *s
}

func userGrant(user uuid.UUID, role string) mailbox.Grant {
	return mailbox.Grant{UserID: &user, Role: role}
}

// sharedArrived delivers a message from outside to a shared inbox and waits
// for it there.
func (w *world) sharedArrived(s mailbox.SharedInbox, what string) mailhost.Email {
	w.t.Helper()
	subj := subject(what)
	mailtest.DeliverMsg(w.t, mailtest.Msg{From: outside("customer"), To: s.Address, Subject: subj, Verdict: mailtest.Ham})
	var acc string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE id = $1`, s.ID).Scan(&acc); err != nil {
		w.t.Fatal(err)
	}
	var found mailhost.Email
	mailtest.Eventually(w.t, 30*time.Second, "a message with "+subj+" reaches "+s.Address, func() bool {
		ids, err := w.engine.EmailIDs(w.ctx(), acc, nil, 50)
		if err != nil || len(ids) == 0 {
			return false
		}
		heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
		if err != nil {
			w.t.Fatal(err)
		}
		for _, e := range heads {
			if e.Subject == subj {
				found = e
				return true
			}
		}
		return false
	})
	return found
}

// MS-3: Ravi marks a conversation of Orders handled; the person and the
// time are recorded, and Asha, who also has Orders, sees "Handled by Ravi
// Kumar"; somebody without Orders cannot mark it.
func TestMarkHandledRecordsWhoAndWhen(t *testing.T) {
	w := newWorld(t)
	orders := w.shared("Orders", "orders", userGrant(w.asha, "read"), userGrant(w.ravi, "reply"))
	e := w.sharedArrived(orders, "Order 1001")
	path := "/api/mail/boxes/" + orders.ID.String() + "/threads/" + e.ThreadID

	var conv Conversation
	w.must(http.StatusOK, w.asha, http.MethodGet, path+"?peek=1", nil, &conv)
	if conv.Handled != nil {
		t.Fatalf("nobody has handled it yet: %+v", conv.Handled)
	}

	var marked Handled
	w.must(http.StatusOK, w.ravi, http.MethodPost, path+"/handled", nil, &marked)
	if marked.State != "handled" || marked.ByName != "Ravi Kumar" || marked.Line != "Handled by Ravi Kumar" {
		t.Errorf("the mark as answered: %+v", marked)
	}
	var by uuid.UUID
	var at time.Time
	var state string
	if err := w.pool.QueryRow(w.ctx(), `SELECT state, by_user, at FROM mail_handled WHERE mailbox_id = $1 AND thread_id = $2`,
		orders.ID, e.ThreadID).Scan(&state, &by, &at); err != nil {
		t.Fatalf("the mark is recorded: %v", err)
	}
	if state != "handled" || by != w.ravi || !at.Equal(w.now) {
		t.Errorf("recorded as handled by Ravi at %s: %s %s %s", w.now, state, by, at)
	}

	w.must(http.StatusOK, w.asha, http.MethodGet, path+"?peek=1", nil, &conv)
	if conv.Handled == nil || conv.Handled.State != "handled" || conv.Handled.Line != "Handled by Ravi Kumar" ||
		conv.Handled.ByID == nil || *conv.Handled.ByID != w.ravi || !conv.Handled.At.Equal(w.now) {
		t.Errorf("Asha sees who handled it and when: %+v", conv.Handled)
	}

	// The newest mark is the one shown: Asha marks it later.
	w.now = w.now.Add(time.Hour)
	w.must(http.StatusOK, w.asha, http.MethodPost, path+"/handled", nil, nil)
	w.must(http.StatusOK, w.ravi, http.MethodGet, path+"?peek=1", nil, &conv)
	if conv.Handled == nil || conv.Handled.Line != "Handled by Asha Patel" {
		t.Errorf("the newest mark shows: %+v", conv.Handled)
	}

	// Mia has no grant: 404, and nothing is recorded.
	if rec := w.raw(w.mia, http.MethodPost, path+"/handled", nil); rec.Code != http.StatusNotFound {
		t.Errorf("Mia cannot mark it: %d", rec.Code)
	}
	// A conversation that is not there is 404.
	if rec := w.raw(w.ravi, http.MethodPost, "/api/mail/boxes/"+orders.ID.String()+"/threads/nothere/handled", nil); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown conversation: %d", rec.Code)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_handled WHERE mailbox_id = $1`, orders.ID).Scan(&n); err != nil || n != 2 {
		t.Errorf("two marks recorded: %d %v", n, err)
	}
}
