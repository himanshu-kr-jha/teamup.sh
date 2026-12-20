package quota

// TeamUp Mail stage 2: a person's mailbox counts against their one quota,
// shared with Drive, as the mail engine last measured it (mail_usage); a
// shared inbox and a leaver's mailbox count only in the organization's total
// (.scratch/mail/spec.md, "Mail and the quota").

import (
	"testing"

	"github.com/google/uuid"
)

// mailbox gives the organization a mailbox holding bytes: a person's when
// user is not nil, else a shared inbox.
func (e *env) mailbox(user *uuid.UUID, kind, state string, bytes int64) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO mailboxes (org_id, kind, user_id, name, state) VALUES ($1, $2, $3, 'A mailbox', $4) RETURNING id`,
		e.org.ID, kind, user, state).Scan(&id); err != nil {
		e.t.Fatalf("seed mailbox: %v", err)
	}
	if _, err := e.pool.Exec(e.ctx(), `INSERT INTO mail_usage (mailbox_id, org_id, bytes) VALUES ($1, $2, $3)`, id, e.org.ID, bytes); err != nil {
		e.t.Fatalf("seed mail usage: %v", err)
	}
	return id
}

func TestMailIsASourceInTheBreakdown(t *testing.T) {
	e := newEnv(t)
	e.mailbox(&e.ann, "personal", "active", 7000)
	e.driveFile(e.ann, e.driveRoot(e.ann), e.ann, 3000)

	me, err := e.svc.Me(e.ctx(), e.org.ID, e.ann)
	if err != nil {
		t.Fatal(err)
	}
	if me.Breakdown.Mail != 7000 || me.Breakdown.MyFiles != 3000 || me.UsedBytes != 10000 {
		t.Errorf("mail is in the breakdown and the total: %+v", me)
	}
	if used, err := e.svc.Used(e.ctx(), e.org.ID, e.ann); err != nil || used != 10000 {
		t.Errorf("and in what the upload check counts: %d %v", used, err)
	}
	room, err := e.svc.MailRoom(e.ctx(), e.org.ID, e.ann)
	if err != nil || room == nil || *room != DefaultQuotaBytes-3000 {
		t.Errorf("the mailbox may hold the quota less everything else: %v %v", room, err)
	}
	bob, err := e.svc.Me(e.ctx(), e.org.ID, e.bob)
	if err != nil || bob.Breakdown.Mail != 0 {
		t.Errorf("nobody else's mail counts for Bob: %+v %v", bob, err)
	}
	// A person with no limit has no room limit either.
	if err := e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeUnlimited, nil); err != nil {
		t.Fatal(err)
	}
	if room, err := e.svc.MailRoom(e.ctx(), e.org.ID, e.ann); err != nil || room != nil {
		t.Errorf("no limit: %v %v", room, err)
	}
	// And never below nothing.
	small := int64(1000)
	if err := e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeCustom, &small); err != nil {
		t.Fatal(err)
	}
	if room, err := e.svc.MailRoom(e.ctx(), e.org.ID, e.ann); err != nil || room == nil || *room != 0 {
		t.Errorf("files over the quota leave no room, not less: %v %v", room, err)
	}
}

func TestSharedAndLeaverMailboxesCountOnlyForTheOrganization(t *testing.T) {
	e := newEnv(t)
	before, err := e.svc.OrgUsed(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.mailbox(nil, "shared", "active", 500)
	e.mailbox(&e.bob, "personal", "leaver", 4000)
	e.mailbox(&e.ann, "personal", "active", 20)

	after, err := e.svc.OrgUsed(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after-before != 4520 {
		t.Errorf("every mailbox counts in the organization's total: %d", after-before)
	}
	bob, err := e.svc.Me(e.ctx(), e.org.ID, e.bob)
	if err != nil || bob.Breakdown.Mail != 0 {
		t.Errorf("a leaver's mailbox counts against nobody: %+v %v", bob, err)
	}
	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, p := range people.People {
		total += p.UsedBytes
		if p.UserID == e.ann && p.UsedBytes != 20 {
			t.Errorf("Ann's own mailbox counts for her: %+v", p)
		}
	}
	if total != 20 {
		t.Errorf("only Ann's active mailbox counts against a person: %d", total)
	}
}
