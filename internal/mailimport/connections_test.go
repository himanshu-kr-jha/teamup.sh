package mailimport

// Slice 10d: the organization's connections, the bulk copy and who may use
// them. From .scratch/mail/stage-10-test-contract.md, IE-20 (the
// connection's part) and the spec's "Security and privacy" (owner
// decisions 14 and 15).

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailimport/googletest"
	"github.com/teamup/teamup/internal/mailimport/graphtest"
	"github.com/teamup/teamup/internal/mailimport/imaptest"
)

// googleWorld is a world whose importer talks to a fake Gmail through a
// fake Google token endpoint.
func googleWorld(t *testing.T) (*world, *imaptest.Gmail, *googletest.Server) {
	t.Helper()
	w, g := gmailWorld(t, false)
	gt := googletest.Start(t, g.AcceptToken)
	w.svc.Endpoints = Endpoints{RootCAs: g.RootCAs, GmailAddr: g.Addr(), GoogleTokenURL: gt.URL, HTTPClient: gt.Client}
	return w, g, gt
}

// graphWorld is a world whose importer talks to a fake Graph.
func graphWorld(t *testing.T) (*world, *graphtest.Server) {
	t.Helper()
	w := newWorld(t)
	gr := graphtest.Start(t)
	w.svc.Endpoints = Endpoints{GraphURL: gr.URL, MicrosoftLoginURL: gr.URL, HTTPClient: gr.Client}
	// The clock is the test's: waiting moves it.
	w.svc.Sleep = func(_ context.Context, d time.Duration) error { w.now = w.now.Add(d); return nil }
	return w, gr
}

func googleConnection(gt *googletest.Server) ConnectionRequest {
	return ConnectionRequest{Provider: SourceGoogleWorkspace, Label: "Old Google Workspace", Key: json.RawMessage(gt.KeyJSON())}
}

func microsoftConnection() ConnectionRequest {
	key, _ := json.Marshal(map[string]string{"tenantId": graphtest.Tenant, "clientId": graphtest.ClientID, "clientSecret": graphtest.Secret})
	return ConnectionRequest{Provider: SourceMicrosoft365, Label: "Old Microsoft 365", Key: key}
}

// addConnection adds a connection as Mia, who holds mail.manage.
func (w *world) addConnection(req ConnectionRequest) Connection {
	w.t.Helper()
	var c Connection
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/import/connections", req, &c)
	return c
}

// startThrough starts an import through a connection into user's mailbox,
// as Mia.
func (w *world) startThrough(conn Connection, user uuid.UUID, old string) Import {
	w.t.Helper()
	var im Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(user),
		Source: conn.Provider, ConnectionID: &conn.ID, SourceAddress: old}, &im)
	return im
}

// IE-20: only mail.manage sees, adds and uses the organization's connections.
func TestConnectionNeedsManage(t *testing.T) {
	w, _, gt := googleWorld(t)
	conn := w.addConnection(googleConnection(gt))
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/mail/import/connections", nil},
		{http.MethodPost, "/api/mail/import/connections", googleConnection(gt)},
		{http.MethodPost, "/api/mail/import/connections/" + conn.ID.String() + "/test", map[string]string{"address": "asha@old-org.test"}},
		{http.MethodDelete, "/api/mail/import/connections/" + conn.ID.String(), nil},
		{http.MethodGet, "/api/mail/import/people", nil},
		{http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID, People: []BulkPerson{{UserID: w.asha, SourceAddress: "asha@old-org.test"}}}},
	} {
		if rec := w.raw(w.asha, false, tc.method, tc.path, tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s without mail.manage answered %d, want 403: %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	// A person cannot choose the old address for a connection import, even
	// into their own mailbox.
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.asha),
		Source: SourceGoogleWorkspace, ConnectionID: &conn.ID, SourceAddress: "ravi@old-org.test"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("a connection import by a person without mail.manage answered %d, want 403: %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE org_id = $1`, w.org.ID); n != 0 {
		t.Errorf("%d imports were queued", n)
	}
}

// IE-20: no route answers a key or a client secret, and the stored bytes are
// not the plain text; adding and removing are audited.
func TestConnectionSecretsNeverAnswered(t *testing.T) {
	w, gr := graphWorld(t)
	_ = gr
	conn := w.addConnection(microsoftConnection())
	for _, path := range []string{"/api/mail/import/connections"} {
		rec := w.raw(w.mia, true, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), graphtest.Secret) {
			t.Errorf("%s answers the client secret: %d %s", path, rec.Code, rec.Body)
		}
	}
	var stored []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT secret FROM mail_import_connections WHERE id = $1`, conn.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || strings.Contains(string(stored), graphtest.Secret) || strings.Contains(string(stored), graphtest.ClientID) {
		t.Errorf("the stored secret is sealed, not the plain text")
	}
	var raw []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT new_value FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_connection_added'
		AND resource_type = 'mail' AND user_id = $2`, w.org.ID, w.mia).Scan(&raw); err != nil {
		t.Fatalf("mail.import_connection_added is recorded: %v", err)
	}
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	if v["provider"] != SourceMicrosoft365 || v["label"] != "Old Microsoft 365" || len(v) != 2 {
		t.Errorf("the row carries provider and label only: %v", v)
	}
	w.must(http.StatusNoContent, w.mia, true, http.MethodDelete, "/api/mail/import/connections/"+conn.ID.String(), nil, nil)
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_connection_removed'`, w.org.ID); n != 1 {
		t.Errorf("mail.import_connection_removed is recorded: %d", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_connections WHERE id = $1`, conn.ID); n != 0 {
		t.Errorf("the secret is still kept after Remove connection")
	}
	// A second world starts the database afresh, so the Google key is
	// looked at last.
	gw, _, gt := googleWorld(t)
	gconn := gw.addConnection(googleConnection(gt))
	rec := gw.raw(gw.mia, true, http.MethodGet, "/api/mail/import/connections", nil)
	if strings.Contains(rec.Body.String(), "PRIVATE KEY") || strings.Contains(rec.Body.String(), "private_key") {
		t.Errorf("the list answers the service account key: %s", rec.Body)
	}
	if err := gw.pool.QueryRow(gw.ctx(), `SELECT secret FROM mail_import_connections WHERE id = $1`, gconn.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "PRIVATE KEY") {
		t.Errorf("the stored key is sealed, not the plain text")
	}
}

// A key that is not a service account's, and a tenant that is not one, are
// refused in words before anything is kept.
func TestConnectionKeyChecked(t *testing.T) {
	w, _, gt := googleWorld(t)
	var key map[string]string
	_ = json.Unmarshal(gt.KeyJSON(), &key)
	key["private_key"] = "-----BEGIN PRIVATE KEY-----\nnot a key\n-----END PRIVATE KEY-----\n"
	bad, _ := json.Marshal(key)
	oauthClient, _ := json.Marshal(map[string]any{"installed": map[string]string{"client_id": "x.apps.googleusercontent.com"}})
	msBad, _ := json.Marshal(map[string]string{"tenantId": "../../evil.test/", "clientId": graphtest.ClientID, "clientSecret": "s"})
	for name, req := range map[string]ConnectionRequest{
		"a broken private key":    {Provider: SourceGoogleWorkspace, Label: "Google", Key: bad},
		"an OAuth client's file":  {Provider: SourceGoogleWorkspace, Label: "Google", Key: oauthClient},
		"a tenant that is a path": {Provider: SourceMicrosoft365, Label: "Microsoft", Key: msBad},
		"no label":                {Provider: SourceGoogleWorkspace, Label: " ", Key: json.RawMessage(gt.KeyJSON())},
		"another provider":        {Provider: SourceIMAP, Label: "IMAP", Key: json.RawMessage(`{}`)},
	} {
		rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/import/connections", req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d, want 400: %s", name, rec.Code, rec.Body)
		}
	}
	if n := w.count(`SELECT count(*) FROM mail_import_connections WHERE org_id = $1`, w.org.ID); n != 0 {
		t.Errorf("%d connections were kept", n)
	}
}

// Test signs in as one old address and lists its folders and size, or says
// what is wrong in words, and records when it was last checked.
func TestConnectionTest(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Tested", 1, []string{`\Inbox`, "Work"})
	gmailAdd(t, g, "Tested too", 2, []string{`\Sent`})
	conn := w.addConnection(googleConnection(gt))
	var check ConnectionCheck
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/import/connections/"+conn.ID.String()+"/test",
		map[string]string{"address": "mia@old-org.test"}, &check)
	if !check.OK || check.Count != 2 || check.Bytes <= 0 || len(check.Folders) == 0 {
		t.Fatalf("the test lists the folders and the size: %+v", check)
	}
	gt.Refuse("ravi@old-org.test")
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/import/connections/"+conn.ID.String()+"/test",
		map[string]string{"address": "ravi@old-org.test"}, &check)
	if want := SentenceGoogleConnectionRefused("ravi@old-org.test"); check.OK || check.Error != want {
		t.Errorf("a refused test says %q: %+v", want, check)
	}
	var list struct{ Connections []Connection }
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/import/connections", nil, &list)
	if len(list.Connections) != 1 || list.Connections[0].CheckedAt == nil || list.Connections[0].CheckError == "" {
		t.Errorf("the connection shows when it was last checked and what was wrong: %+v", list.Connections)
	}
}

// Remove connection deletes the secret; imports through it go to needs_you.
func TestRemoveConnectionNeedsYou(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Waiting", 1, []string{`\Inbox`})
	conn := w.addConnection(googleConnection(gt))
	im := w.startThrough(conn, w.asha, "asha@old-org.test")
	w.must(http.StatusNoContent, w.mia, true, http.MethodDelete, "/api/mail/import/connections/"+conn.ID.String(), nil, nil)
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Sentence != SentenceConnectionRemoved {
		t.Fatalf("the import needs somebody once its connection is gone: %+v", got)
	}
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume", nil, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Sentence != SentenceConnectionRemoved || got.Written != 0 {
		t.Errorf("Resume without the connection still needs somebody: %+v", got)
	}
}

// Owner decision 14: the bulk copy is mail.manage's, one import per person,
// each audited with its old address and told to its person; the
// administrator sees counts only.
func TestBulkImport(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Bulk", 1, []string{`\Inbox`})
	gmailAdd(t, g, "Bulk too", 2, []string{`\Inbox`, "Clients"})
	conn := w.addConnection(googleConnection(gt))
	var out struct{ Imports []Import }
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID,
		People: []BulkPerson{{UserID: w.asha, SourceAddress: "asha@old-org.test"}, {UserID: w.ravi, SourceAddress: "Ravi@Old-Org.test "}}}, &out)
	if len(out.Imports) != 2 {
		t.Fatalf("one import per person: %+v", out.Imports)
	}
	for _, im := range out.Imports {
		var raw []byte
		if err := w.pool.QueryRow(w.ctx(), `SELECT new_value FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_started'
			AND resource_id = $2 AND user_id = $3`, w.org.ID, im.ID, w.mia).Scan(&raw); err != nil {
			t.Fatalf("mail.import_started is recorded for each person: %v", err)
		}
		var v map[string]any
		_ = json.Unmarshal(raw, &v)
		if v["source"] != SourceGoogleWorkspace || v["mailboxId"] != im.MailboxID.String() || v["sourceAddress"] != im.SourceAddress {
			t.Errorf("the row names the old address: %v", v)
		}
	}
	for _, p := range []uuid.UUID{w.asha, w.ravi} {
		if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, p, SentenceNotifyKind); n != 1 {
			t.Errorf("the person is told when an administrator starts copying: %d notifications", n)
		}
	}
	w.drain()
	var list struct{ Imports []Import }
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/imports", nil, &list)
	if len(list.Imports) != 2 {
		t.Fatalf("the administrator sees both imports: %+v", list.Imports)
	}
	for _, im := range list.Imports {
		if im.State != StateDone || im.Written != 2 {
			t.Errorf("each copy is done with its counts: %+v", im)
		}
		if rec := w.raw(w.mia, true, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil); rec.Code != http.StatusNotFound {
			t.Errorf("the administrator gets 404 on the problems: %d", rec.Code)
		}
	}
	if got := list.Imports[0].SourceAddress + list.Imports[1].SourceAddress; !strings.Contains(got, "ravi@old-org.test") {
		t.Errorf("the old address is kept trimmed and in lower case: %q", got)
	}
	for _, p := range []uuid.UUID{w.asha, w.ravi} {
		if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, p, SentenceNotifyKind); n != 2 {
			t.Errorf("the person is told at the start and the end: %d notifications", n)
		}
	}
	// The same old address twice in one copy is refused.
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports/bulk", BulkRequest{ConnectionID: conn.ID,
		People: []BulkPerson{{UserID: w.asha, SourceAddress: "same@old-org.test"}, {UserID: w.ravi, SourceAddress: "same@old-org.test"}}})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("two people matched to one old address answered %d, want 400", rec.Code)
	}
}

// The people table's default match is the person's main address, with their
// old addresses and personal email offered after it.
func TestBulkPeopleMatch(t *testing.T) {
	w, _, _ := googleWorld(t)
	var out struct{ People []ImportPerson }
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/import/people", nil, &out)
	found := 0
	for _, p := range out.People {
		if p.UserID != w.asha {
			continue
		}
		found++
		var email string
		if err := w.pool.QueryRow(w.ctx(), `SELECT email FROM users WHERE id = $1`, w.asha).Scan(&email); err != nil {
			t.Fatal(err)
		}
		if p.Suggested != w.address(w.asha) || p.MailboxID != w.box(w.asha) || p.Name != "Asha Patel" {
			t.Errorf("the default match is the main address: %+v", p)
		}
		if len(p.Others) == 0 || p.Others[len(p.Others)-1] != strings.ToLower(email) {
			t.Errorf("the personal email is offered last: %+v", p)
		}
	}
	if found != 1 {
		t.Errorf("Asha is listed once: %+v", out.People)
	}
}

// Owner decision 15: a connection's secret stays until removed, and the
// screen reminds 30 days after the last import through it ended.
func TestConnectionReminder(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Remind", 1, []string{`\Inbox`})
	conn := w.addConnection(googleConnection(gt))
	w.startThrough(conn, w.asha, "asha@old-org.test")
	w.drain()
	var list struct{ Connections []Connection }
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/import/connections", nil, &list)
	if len(list.Connections) != 1 || list.Connections[0].Remind || list.Connections[0].LastImportEndedAt == nil {
		t.Fatalf("no reminder the day the copy ended: %+v", list.Connections)
	}
	w.now = w.now.Add(31 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.must(http.StatusOK, w.mia, true, http.MethodGet, "/api/mail/import/connections", nil, &list)
	if len(list.Connections) != 1 || !list.Connections[0].Remind {
		t.Errorf("31 days later the screen reminds, and the secret is still kept: %+v", list.Connections)
	}
}
