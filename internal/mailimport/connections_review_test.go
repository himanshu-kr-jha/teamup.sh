package mailimport

// Slice 10d, after its review: who may copy which old mailbox, one live copy
// of an old mailbox at a time, a message written once however many runs
// race for it, Graph's lost cursors and broken messages, a removed
// connection replaced, the Test audited, old addresses checked, the room
// left told to the administrator, and another organization's connection.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailimport/graphtest"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
)

// email is the person's sign-in address.
func (w *world) email(user uuid.UUID) string {
	w.t.Helper()
	var e string
	if err := w.pool.QueryRow(w.ctx(), `SELECT email FROM users WHERE id = $1`, user).Scan(&e); err != nil {
		w.t.Fatal(err)
	}
	return e
}

// Owner decision 8: reading somebody else's mail needs mail.access, so
// mail.manage alone does not copy another person's old mailbox into the
// administrator's own; their own old address still comes in.
func TestConnectionOwnMailboxOwnAddressOnly(t *testing.T) {
	w, gr := graphWorld(t)
	ceo := "ceo@old-org.test"
	gr.AddUser(ceo)
	gr.Add("inbox", msMessage("Board minutes", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	for _, dry := range []bool{true, false} {
		rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.mia),
			Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: ceo, DryRun: dry})
		if rec.Code != http.StatusForbidden {
			t.Errorf("copying another old mailbox into one's own (dry run %v) answered %d, want 403: %s", dry, rec.Code, rec.Body)
		}
	}
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID,
		People: []BulkPerson{{UserID: w.mia, SourceAddress: ceo}}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("a bulk copy of another old mailbox into one's own answered %d, want 403: %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE org_id = $1`, w.org.ID); n != 0 {
		t.Fatalf("%d imports were queued", n)
	}
	own := w.email(w.mia)
	gr.AddUser(own)
	var im Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.mia),
		Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: strings.ToUpper(own)}, &im)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("the administrator's own old mailbox comes in: %+v", got)
	}
}

// One old mailbox is copied into one mailbox by one live import at a time:
// a second start, or a bulk copy naming it again, is refused, and a bulk
// copy refused for one person queues nobody.
func TestOneLiveCopyPerOldMailbox(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Once only", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	first := w.startThrough(conn, w.ravi, graphtest.User)
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.ravi),
		Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: graphtest.User})
	if rec.Code != http.StatusConflict {
		t.Errorf("a second live copy of the same old mailbox answered %d, want 409: %s", rec.Code, rec.Body)
	}
	rec = w.raw(w.mia, true, http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID,
		People: []BulkPerson{{UserID: w.asha, SourceAddress: "asha@old-org.test"}, {UserID: w.ravi, SourceAddress: graphtest.User}}})
	if rec.Code != http.StatusConflict {
		t.Errorf("a bulk copy naming a live copy again answered %d, want 409: %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE mailbox_id = $1`, w.box(w.asha)); n != 0 {
		t.Errorf("a refused bulk copy queued %d imports for the others", n)
	}
	bulk := BulkRequest{ConnectionID: conn.ID, People: []BulkPerson{{UserID: w.asha, SourceAddress: "asha@old-org.test"}}}
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports/bulk", bulk, nil)
	if rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports/bulk", bulk); rec.Code != http.StatusConflict {
		t.Errorf("the same bulk copy twice answered %d, want 409: %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE org_id = $1`, w.org.ID); n != 2 {
		t.Errorf("%d imports, want 2", n)
	}
	w.drain()
	if got := w.row(first.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("the first copy is done: %+v", got)
	}
	// Once it is done, the same old mailbox may be copied again.
	again := w.startThrough(conn, w.ravi, graphtest.User)
	w.drain()
	if got := w.row(again.ID); got.State != StateDone || got.Duplicates != 1 || got.Written != 0 {
		t.Errorf("a later copy finds the message already there: %+v", got)
	}
}

// Two runs writing the same message into one mailbox at once write it once.
func TestRacingRunsWriteOnce(t *testing.T) {
	w := newWorld(t)
	box, acct := w.box(w.asha), w.accountID(w.asha)
	inbox := w.folders(w.asha)["inbox"]
	mk := func(address string) *run {
		var id uuid.UUID
		if err := w.pool.QueryRow(w.ctx(), `INSERT INTO mail_imports (org_id, mailbox_id, started_by, source, source_address,
				imap_host, imap_port, state, created_at) VALUES ($1, $2, $3, 'imap', $4, 'old.test', 993, 'running', $5) RETURNING id`,
			w.org.ID, box, w.asha, address, w.now).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.pool.Exec(w.ctx(), `INSERT INTO mail_import_folders (import_id, source_name, target_ids) VALUES ($1, 'INBOX', '{}')`, id); err != nil {
			t.Fatal(err)
		}
		return &run{id: id, orgID: w.org.ID, mailboxID: box, accountID: acct, ownerID: w.asha, source: SourceIMAP}
	}
	a, b := mk("one@old.test"), mk("two@old.test")
	raw := oldMessage("Raced", 1)
	m := message{raw: raw, size: int64(len(raw)), receivedAt: oldDay, folder: "INBOX", targets: []string{inbox}, uid: 1}
	doneB := make(chan error, 1)
	started := false
	w.svc.beforeEngine = func(id uuid.UUID) {
		if id != a.id || started {
			return
		}
		started = true
		go func() { doneB <- w.svc.write(context.Background(), b, m) }()
		// Wait until the other run has written, or waits for this one.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if len(doneB) > 0 || w.count(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
				AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) > 0 {
				return
			}
		}
	}
	errA := w.svc.write(w.ctx(), a, m)
	errB := <-doneB
	w.svc.beforeEngine = nil
	for _, err := range []error{errA, errB} {
		if err != nil && err != errStopped {
			t.Fatalf("a run failed: %v", err)
		}
	}
	if n := len(w.bySubject(w.asha, "Raced")); n != 1 {
		t.Errorf("the engine has the message %d times, want once", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_keys WHERE mailbox_id = $1 AND email_id IS NOT NULL`, box); n != 1 {
		t.Errorf("%d keys recorded, want 1", n)
	}
}

// A delta link Graph no longer knows (410, or 404) reads the folder again
// from the start; the keys keep anything from coming twice.
func TestMicrosoftLostDeltaReadsAgain(t *testing.T) {
	for _, code := range []int{http.StatusGone, http.StatusNotFound} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			w, gr := graphWorld(t)
			gr.Add("inbox", msMessage("Before the gap", 1, true, false))
			conn := w.addConnection(microsoftConnection())
			im := w.startThrough(conn, w.asha, graphtest.User)
			w.drain()
			gr.Add("inbox", msMessage("After the gap", 2, false, false))
			gr.RefuseTokens(code)
			w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
			w.drain()
			got := w.row(im.ID)
			if got.State != StateDone || got.Written != 2 || got.Duplicates != 1 {
				t.Errorf("Catch up reads the Inbox again and writes only what is new: %+v", got)
			}
			if n := len(w.engineEmails(w.asha)); n != 2 {
				t.Errorf("the engine has %d messages, want 2", n)
			}
		})
	}
}

// A message whose $value Graph never serves is listed as unreadable with its
// subject, and the import goes on.
func TestMicrosoftUnreadableMessageListed(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Fine first", 1, true, false))
	broken := gr.Add("inbox", msMessage("Broken on the server", 2, true, false))
	refused := gr.Add("inbox", msMessage("Refused by the server", 3, true, false))
	gr.Add("inbox", msMessage("Fine last", 4, true, false))
	gr.FailValue(broken, http.StatusInternalServerError)
	gr.FailValue(refused, http.StatusForbidden)
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 2 || got.Unreadable != 2 {
		t.Fatalf("done with 2 written and 2 unreadable: %+v", got)
	}
	var out struct{ Problems []Problem }
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	subjects := map[string]string{}
	for _, p := range out.Problems {
		subjects[p.Subject] = p.Reason
	}
	for _, s := range []string{"Broken on the server", "Refused by the server"} {
		if subjects[s] != ProblemUnreadable {
			t.Errorf("%q is listed as unreadable: %+v", s, out.Problems)
		}
	}
}

// A removed connection is replaced: Resume through the new one carries on.
func TestResumeThroughNewConnection(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Waiting for the new key", 1, []string{`\Inbox`})
	conn := w.addConnection(googleConnection(gt))
	im := w.startThrough(conn, w.asha, "asha@old-org.test")
	w.must(http.StatusNoContent, w.mia, true, http.MethodDelete, "/api/mail/import/connections/"+conn.ID.String(), nil, nil)
	if !strings.Contains(SentenceConnectionRemoved, "Resume") {
		t.Errorf("the sentence says what to do: %q", SentenceConnectionRemoved)
	}
	other := w.addConnection(microsoftConnection())
	path := "/api/mail/imports/" + im.ID.String() + "/resume"
	if rec := w.raw(w.mia, true, http.MethodPost, path, map[string]any{"connectionId": other.ID}); rec.Code != http.StatusBadRequest {
		t.Errorf("Resume through a Microsoft connection for a Google copy answered %d, want 400: %s", rec.Code, rec.Body)
	}
	again := w.addConnection(googleConnection(gt))
	if rec := w.raw(w.asha, false, http.MethodPost, path, map[string]any{"connectionId": again.ID}); rec.Code != http.StatusForbidden {
		t.Errorf("choosing the connection without mail.manage answered %d, want 403: %s", rec.Code, rec.Body)
	}
	w.must(http.StatusOK, w.mia, true, http.MethodPost, path, map[string]any{"connectionId": again.ID}, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 || got.ConnectionID == nil || *got.ConnectionID != again.ID {
		t.Errorf("Resume through the new connection carries on: %+v", got)
	}
}

// A folder's cursor belongs to that folder, whatever it is called: renaming
// one of two folders of the same name does not send its mail into the other.
func TestMicrosoftCursorFollowsTheFolder(t *testing.T) {
	w, gr := graphWorld(t)
	a := gr.AddFolder("", "Clients")
	b := gr.AddFolder("", "Clients")
	gr.Add(a, msMessage("Clients a1", 1, true, false))
	gr.Add(b, msMessage("Clients b1", 2, true, false))
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("done with 2 written: %+v", got)
	}
	gr.RenameFolder(a, "Old clients")
	gr.Add(a, msMessage("Clients a2", 3, true, false))
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	a2 := w.bySubject(w.asha, "Clients a2")
	f := w.folders(w.asha)
	renamed, same := f[microsoftTopFolder+"/Old clients"], f[microsoftTopFolder+"/Clients"]
	if len(a2) != 1 || renamed == "" || len(a2[0].MailboxIDs) != 1 || !a2[0].MailboxIDs[renamed] {
		t.Errorf("the renamed folder's new message is in its folder alone: %+v (Old clients %q, Clients %q)", a2, renamed, same)
	}
}

// The Test signs in to an old mailbox and lists it, so it is audited with
// the old address.
func TestConnectionTestAudited(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Looked at", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/import/connections/"+conn.ID.String()+"/test",
		map[string]string{"address": graphtest.User}, nil)
	var raw []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT new_value FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_connection_tested'
		AND user_id = $2 AND resource_id = $3`, w.org.ID, w.mia, conn.ID).Scan(&raw); err != nil {
		t.Fatalf("mail.import_connection_tested is recorded: %v", err)
	}
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	if v["sourceAddress"] != graphtest.User {
		t.Errorf("the row names the old address: %v", v)
	}
}

// An old address is printable: a control character (XOAUTH2's separator
// among them) is refused.
func TestOldAddressPrintableOnly(t *testing.T) {
	for _, a := range []string{"asha\x01@old.test", "asha@old.test\x00", "as\x7fha@old.test", "asha@old\u2028.test", "a\u200b@old.test"} {
		if _, err := oldAddress(a); err == nil {
			t.Errorf("%q is taken as an old address", a)
		}
	}
	if got, err := oldAddress(" Asha.Patel+x@Old-Org.test "); err != nil || got != "asha.patel+x@old-org.test" {
		t.Errorf("a plain address is kept trimmed and in lower case: %q %v", got, err)
	}
}

// Owner decision 7 for a bulk copy: when a run counts more than the
// mailbox has room for, the administrator who started it is told.
func TestBulkTellsWhenOverTheRoom(t *testing.T) {
	w, g, gt := googleWorld(t)
	q := quota.NewService(w.pool)
	w.svc.SetRoom(q)
	gmailAdd(t, g, "Too big for the room", 1, []string{`\Inbox`})
	used, err := q.Used(w.ctx(), w.org.ID, w.asha)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO storage_quotas (org_id, user_id, quota_bytes) VALUES ($1, $2, $3)`,
		w.org.ID, w.asha, used+10); err != nil {
		t.Fatal(err)
	}
	conn := w.addConnection(googleConnection(gt))
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID,
		People: []BulkPerson{{UserID: w.asha, SourceAddress: "asha@old-org.test"}, {UserID: w.ravi, SourceAddress: "ravi@old-org.test"}}}, nil)
	w.drain()
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2 AND title = $3`,
		w.mia, SentenceNotifyKind, SentenceOverRoomTitle); n != 1 {
		t.Errorf("the administrator is told once, for Asha only: %d notifications", n)
	}
}

// Another organization's administrator reaches none of this one's
// connections.
func TestConnectionOtherOrganization(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Not yours", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	other := testsupport.SeedOrg(t, w.pool)
	admin := testsupport.SeedUser(t, w.pool, other, "other-admin-"+uuid.NewString()[:6]+"@example.test", "admin")
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", other.ID.String())
		c.Set("user_id", admin.String())
		c.Set("user_roles", []string{"admin"})
		c.Set("user_permissions", []string{"mail.manage"})
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	id := conn.ID.String()
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/mail/import/connections/" + id + "/test", map[string]string{"address": graphtest.User}},
		{http.MethodDelete, "/api/mail/import/connections/" + id, nil},
		{http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID, People: []BulkPerson{{UserID: admin, SourceAddress: graphtest.User}}}},
		{http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.asha), Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: graphtest.User}},
	} {
		var body []byte
		if tc.body != nil {
			body, _ = json.Marshal(tc.body)
		}
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s from another organization answered %d, want 404: %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	var list struct{ Connections []Connection }
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/import/connections", nil, &list)
	if len(list.Connections) != 1 {
		t.Errorf("the connection is still there: %+v", list.Connections)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE org_id IN ($1, $2)`, w.org.ID, other.ID); n != 0 {
		t.Errorf("%d imports were queued", n)
	}
}
