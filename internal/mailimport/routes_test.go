package mailimport

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailimport/imaptest"
)

// IE-20, for the person's own imports and mail.manage's (slice 10a; the
// organization's connections come with slice 10d).

func TestPersonImportsOnlyOwn(t *testing.T) {
	w := newWorld(t)
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(w.ravi), Options{}))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a person's import into another person's mailbox answers 404: %d %s", rec.Code, rec.Body)
	}
	im := w.startIMAP(w.asha, Options{})
	// Ravi cannot see it, cancel it or read its problems.
	for _, path := range []string{"", "/problems"} {
		if rec := w.raw(w.ravi, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s by another person answers 404: %d", path, rec.Code)
		}
	}
	if rec := w.raw(w.ravi, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/cancel", nil); rec.Code != http.StatusNotFound {
		t.Errorf("another person's Cancel answers 404: %d", rec.Code)
	}
	var list struct {
		Imports []Import `json:"imports"`
	}
	w.must(http.StatusOK, w.ravi, false, http.MethodGet, "/api/mail/imports", nil, &list)
	if len(list.Imports) != 0 {
		t.Errorf("Ravi lists no import of Asha's: %+v", list.Imports)
	}
}

func TestManageImportsForOthers(t *testing.T) {
	w := newWorld(t)
	var im Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(w.asha), Options{}), &im)
	if im.SourceAddress != imaptest.User || im.MailboxID != w.box(w.asha) {
		t.Errorf("the old address in the row is the one the administrator gave: %+v", im)
	}
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, w.asha, SentenceNotifyKind); n != 1 {
		t.Errorf("Asha is told at the start: %d notifications", n)
	}
	w.fill("INBOX", "For Asha", 2)
	w.drain()
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, w.asha, SentenceNotifyKind); n != 2 {
		t.Errorf("and at the end: %d notifications", n)
	}
	var list struct {
		Imports []Import `json:"imports"`
	}
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/imports", nil, &list)
	if len(list.Imports) != 1 || list.Imports[0].Mine {
		t.Errorf("mail.manage lists the organization's imports, not as its own: %+v", list.Imports)
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports", nil, &list)
	if len(list.Imports) != 1 || !list.Imports[0].Mine || list.Imports[0].Written != 2 {
		t.Errorf("Asha lists the import into her mailbox: %+v", list.Imports)
	}
}

func TestSharedInboxRefused(t *testing.T) {
	w := newWorld(t)
	shared, err := w.boxes.MakeShared(w.ctx(), w.org.ID, w.mia, mailbox.SharedInput{Name: "Sales", LocalPart: "sales", DomainID: w.domainID})
	if err != nil {
		t.Fatal(err)
	}
	w.jobs()
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", w.imapRequest(shared.ID, Options{}))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), mailbox.SentenceImportOwnOnly) {
		t.Errorf("a shared inbox as target answers 403: %d %s", rec.Code, rec.Body)
	}
}

func TestProblemsOnlyForTheOwner(t *testing.T) {
	w := newWorld(t)
	var im Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(w.asha), Options{}), &im)
	w.drain()
	if rec := w.raw(w.mia, true, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil); rec.Code != http.StatusNotFound {
		t.Errorf("the administrator who started it gets 404 on the problems: %d", rec.Code)
	}
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/imports/"+im.ID.String(), nil, nil)
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, nil)
}

func TestSecretsNeverAnswered(t *testing.T) {
	w := newWorld(t)
	im := w.startIMAP(w.asha, Options{})
	for _, path := range []string{"/api/mail/imports", "/api/mail/imports/" + im.ID.String()} {
		rec := w.raw(w.asha, false, http.MethodGet, path, nil)
		if strings.Contains(rec.Body.String(), imaptest.Password) || strings.Contains(strings.ToLower(rec.Body.String()), "secret") {
			t.Errorf("%s answers the password: %s", path, rec.Body)
		}
	}
	var stored []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT secret FROM mail_imports WHERE id = $1`, im.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || strings.Contains(string(stored), imaptest.Password) {
		t.Errorf("the stored password is sealed, not the plain text")
	}
}

func TestImportAudited(t *testing.T) {
	w := newWorld(t)
	var im Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(w.asha), Options{}), &im)
	var raw []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT new_value FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_started'
		AND resource_type = 'mail' AND resource_id = $2 AND user_id = $3`, w.org.ID, im.ID, w.mia).Scan(&raw); err != nil {
		t.Fatalf("mail.import_started is recorded: %v", err)
	}
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	if v["source"] != SourceIMAP || v["sourceAddress"] != imaptest.User || v["mailboxId"] != w.box(w.asha).String() || v["importId"] != im.ID.String() {
		t.Errorf("the row carries source, sourceAddress and mailboxId: %v", v)
	}
	w.drain()
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_finished' AND resource_id = $2`, w.org.ID, im.ID); n != 1 {
		t.Errorf("mail.import_finished is recorded: %d", n)
	}
}
