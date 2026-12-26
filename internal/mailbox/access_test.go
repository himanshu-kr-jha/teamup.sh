package mailbox_test

// Audited access to somebody else's mailbox against the real engine: ML-1,
// ML-2, ML-4 and ML-5 (.scratch/mail/spec.md section 8,
// .scratch/mail/stage-8-test-contract.md). Written before the build.
//
// An access session is opened through /api/mail/access (mailbox's routes,
// needing mail.access), and the mailbox is then listed and read through the
// mail screens' routes (/api/mail, internal/webmail), as the screens do.
// Lena holds mail.access; Mia manages mail (mail.manage) and nothing more;
// Sam holds nothing; the owner holds everything.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/webmail"
)

// accessWorld is the shared world with Lena, who may read somebody else's
// mail, and routes that carry each person's permissions.
type accessWorld struct {
	*sharedWorld
	lena uuid.UUID
	// held replaces what the session middleware leaves for a person, as a
	// role taken away or given takes effect on their next request.
	held map[uuid.UUID][]string
}

func newAccessWorld(t *testing.T) *accessWorld {
	t.Helper()
	w := &accessWorld{sharedWorld: newSharedWorld(t), held: map[uuid.UUID][]string{}}
	w.lena = w.person("Lena Legal", "member")
	return w
}

// perms is what the session middleware leaves for each person.
func (w *accessWorld) perms(user uuid.UUID) []string {
	if p, ok := w.held[user]; ok {
		return p
	}
	switch user {
	case w.lena:
		return []string{"mail.access"}
	case w.mia:
		return []string{"mail.manage"}
	case w.org.OwnerID:
		return []string{"*"}
	}
	return []string{}
}

func (w *accessWorld) accessRouter(user uuid.UUID) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", w.roles(user))
		c.Set("user_permissions", w.perms(user))
		c.Next()
	})
	mailbox.RegisterRoutes(api, w.boxes)
	webmail.RegisterRoutes(api, w.mail)
	return r
}

// role is what the owner's role is called in the session.
func (w *accessWorld) roles(user uuid.UUID) []string {
	if user == w.org.OwnerID {
		return []string{"owner"}
	}
	return []string{"member"}
}

func (w *accessWorld) call(user uuid.UUID, method, path string, body any) (int, []byte) {
	w.t.Helper()
	var buf *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		buf = strings.NewReader(string(b))
	} else {
		buf = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.accessRouter(user).ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func (w *accessWorld) mustCall(want int, user uuid.UUID, method, path string, body, out any) {
	w.t.Helper()
	code, raw := w.call(user, method, path, body)
	if code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %s", method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			w.t.Fatalf("read the answer of %s %s: %v", method, path, err)
		}
	}
}

// personalBox is a person's own mailbox.
func (w *accessWorld) personalBox(user uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state <> 'closed'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the mailbox of %s: %v", user, err)
	}
	return id
}

func (w *accessWorld) mainAddress(user uuid.UUID) string {
	w.t.Helper()
	var a string
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE mb.user_id = $1 AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL`, user).Scan(&a); err != nil {
		w.t.Fatalf("the address of %s: %v", user, err)
	}
	return a
}

// accessSession is what opening a mailbox answers.
type accessSession struct {
	ID        uuid.UUID `json:"id"`
	MailboxID uuid.UUID `json:"mailboxId"`
	Name      string    `json:"name"`
	Reason    string    `json:"reason"`
	StartedAt time.Time `json:"startedAt"`
	EndsAt    time.Time `json:"endsAt"`
}

const accessReason = "Legal hold for case 2026-114"

// open opens a person's mailbox as user, for hours, with reason.
func (w *accessWorld) open(user, person uuid.UUID, reason string, hours int) (int, []byte) {
	w.t.Helper()
	return w.call(user, http.MethodPost, "/api/mail/access", map[string]any{"userId": person, "reason": reason, "hours": hours})
}

func (w *accessWorld) mustOpen(person uuid.UUID, hours int) accessSession {
	w.t.Helper()
	var s accessSession
	code, raw := w.open(w.lena, person, accessReason, hours)
	if code != http.StatusCreated {
		w.t.Fatalf("Lena opens the mailbox: %d %s", code, raw)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		w.t.Fatal(err)
	}
	return s
}

// boxesOf is what GET /api/mail/boxes lists for user.
func (w *accessWorld) boxesOf(user uuid.UUID) []listedBox {
	w.t.Helper()
	var out struct {
		Boxes []listedBox `json:"boxes"`
	}
	w.mustCall(http.StatusOK, user, http.MethodGet, "/api/mail/boxes", nil, &out)
	return out.Boxes
}

// auditRow is one row of audit_logs.
type auditRow struct {
	Actor *uuid.UUID
	Type  string
	New   map[string]any
}

func (w *accessWorld) audited(action string) []auditRow {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT user_id, COALESCE(resource_type, ''), COALESCE(new_value, 'null'::jsonb)
		FROM audit_logs WHERE org_id = $1 AND action = $2 ORDER BY created_at`, w.org.ID, action)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		var raw []byte
		if err := rows.Scan(&r.Actor, &r.Type, &raw); err != nil {
			w.t.Fatal(err)
		}
		_ = json.Unmarshal(raw, &r.New)
		out = append(out, r)
	}
	return out
}

func (w *accessWorld) sessions() int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_access_sessions`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// thread finds the conversation a message is in.
func (w *accessWorld) threadOf(box uuid.UUID, subject string) mailhost.Email {
	w.t.Helper()
	return w.arrived(box, subject)
}

// ML-1: without mail.access, opening another person's mailbox answers 403,
// and their mailbox is neither listed nor readable.
func TestAccessNeedsMailAccess(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	if code, raw := w.open(w.sam, w.asha, accessReason, 1); code != http.StatusForbidden {
		t.Errorf("Sam opening Asha's mailbox answers 403, not %d: %s", code, raw)
	}
	if code, _ := w.call(w.sam, http.MethodGet, "/api/mail/access", nil); code != http.StatusForbidden {
		t.Errorf("Sam reading the access log answers 403, not %d", code)
	}
	if code, _ := w.call(w.sam, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil); code != http.StatusNotFound {
		t.Errorf("Sam reading Asha's mailbox answers 404, not %d", code)
	}
	for _, b := range w.boxesOf(w.sam) {
		if b.ID == asha {
			t.Errorf("Asha's mailbox is not listed for Sam: %+v", b)
		}
	}
	if n := w.sessions(); n != 0 {
		t.Errorf("no session was made: %d", n)
	}
	if got := w.audited("mail_access.opened"); len(got) != 0 {
		t.Errorf("nothing was recorded as opened: %+v", got)
	}
}

// ML-1: mail.manage is not enough.
func TestMailManageIsNotEnough(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	if code, raw := w.open(w.mia, w.asha, accessReason, 1); code != http.StatusForbidden {
		t.Errorf("Mia, who manages mail, opening Asha's mailbox answers 403, not %d: %s", code, raw)
	}
	if code, _ := w.call(w.mia, http.MethodGet, "/api/mail/access", nil); code != http.StatusForbidden {
		t.Errorf("Mia reading the access log answers 403, not %d", code)
	}
	if code, _ := w.call(w.mia, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil); code != http.StatusNotFound {
		t.Errorf("Mia reading Asha's mailbox answers 404, not %d", code)
	}
	if n := w.sessions(); n != 0 {
		t.Errorf("no session was made: %d", n)
	}
	// The owner holds everything, mail.access with it.
	var s accessSession
	code, raw := w.open(w.org.OwnerID, w.asha, accessReason, 1)
	if code != http.StatusCreated {
		t.Fatalf("the owner opens Asha's mailbox: %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &s)
	if s.MailboxID != asha {
		t.Errorf("the owner's session is on Asha's mailbox: %+v", s)
	}
}

// ML-2: opening needs a reason of at least 10 characters, and 1 hour to 7
// days; a refused opening makes no session and records nothing.
func TestAccessNeedsAReason(t *testing.T) {
	w := newAccessWorld(t)
	for _, c := range []struct {
		reason string
		hours  int
	}{
		{"", 1},
		{"too short", 1},         // 9 characters
		{"   short    ", 1},      // spaces are not a reason
		{accessReason, 0},        // less than an hour
		{accessReason, 7*24 + 1}, // more than 7 days
		{accessReason, -1},
	} {
		if code, raw := w.open(w.lena, w.asha, c.reason, c.hours); code != http.StatusBadRequest {
			t.Errorf("reason %q for %d hours answers 400, not %d: %s", c.reason, c.hours, code, raw)
		}
	}
	// Her own mailbox is not opened this way, nor somebody without one.
	if code, _ := w.open(w.lena, w.lena, accessReason, 1); code != http.StatusBadRequest {
		t.Errorf("opening her own mailbox answers 400, not %d", code)
	}
	if code, _ := w.open(w.lena, uuid.New(), accessReason, 1); code != http.StatusNotFound {
		t.Errorf("opening nobody's mailbox answers 404, not %d", code)
	}
	if n := w.sessions(); n != 0 {
		t.Errorf("no session was made: %d", n)
	}
	if got := w.audited("mail_access.opened"); len(got) != 0 {
		t.Errorf("nothing was recorded: %+v", got)
	}
	// Exactly 10 characters, for 7 days, is enough.
	if code, raw := w.open(w.lena, w.asha, "0123456789", 7*24); code != http.StatusCreated {
		t.Errorf("a 10-character reason for 7 days opens: %d %s", code, raw)
	}
}

// ML-2: opening writes mail_access.opened with the mailbox, the reason and
// the end; the mailbox is then listed for Lena as Asha's, read-only, and the
// audit list shows the opening to Lena and the owner. Asha is told nothing.
func TestOpeningIsAudited(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	before := time.Now()
	s := w.mustOpen(w.asha, 24)
	if s.MailboxID != asha || s.Name != "Asha Patel" || s.Reason != accessReason {
		t.Errorf("the session: %+v", s)
	}
	if d := s.EndsAt.Sub(before); d < 23*time.Hour || d > 25*time.Hour {
		t.Errorf("the session ends in a day: %v", s.EndsAt)
	}
	rows := w.audited("mail_access.opened")
	if len(rows) != 1 {
		t.Fatalf("one opening recorded: %+v", rows)
	}
	r := rows[0]
	if r.Actor == nil || *r.Actor != w.lena || r.Type != "mail_access" {
		t.Errorf("recorded as Lena's, of type mail_access: %+v", r)
	}
	if r.New["mailboxId"] != asha.String() || r.New["reason"] != accessReason || r.New["until"] == nil {
		t.Errorf("with the mailbox, the reason and the end: %+v", r.New)
	}

	var listed *listedBox
	for _, b := range w.boxesOf(w.lena) {
		if b.ID == asha {
			b := b
			listed = &b
		}
	}
	if listed == nil {
		t.Fatalf("Asha's mailbox is listed for Lena")
	}
	if listed.Kind != "access" || listed.Name != "Asha Patel" {
		t.Errorf("as Asha's, opened for audited access: %+v", listed)
	}
	// Asha's own list is as it was.
	for _, b := range w.boxesOf(w.asha) {
		if b.Kind != "personal" {
			t.Errorf("Asha's list shows nothing new: %+v", b)
		}
	}

	type logEntry struct {
		ID      uuid.UUID `json:"id"`
		Reason  string    `json:"reason"`
		Mailbox struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"mailbox"`
		Actor struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"actor"`
	}
	for _, who := range []uuid.UUID{w.lena, w.org.OwnerID} {
		var log struct {
			Sessions []logEntry `json:"sessions"`
		}
		w.mustCall(http.StatusOK, who, http.MethodGet, "/api/mail/access", nil, &log)
		if len(log.Sessions) != 1 || log.Sessions[0].ID != s.ID || log.Sessions[0].Reason != accessReason ||
			log.Sessions[0].Actor.ID != w.lena || log.Sessions[0].Actor.Name != "Lena Legal" ||
			log.Sessions[0].Mailbox.ID != asha || log.Sessions[0].Mailbox.Name != "Asha Patel" {
			t.Errorf("the access log for %s shows the opening: %+v", who, log.Sessions)
		}
	}

	// Nothing tells the person.
	var told int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM notifications WHERE user_id = $1`, w.asha).Scan(&told); err != nil {
		t.Fatal(err)
	}
	if told != 0 {
		t.Errorf("Asha is not told: %d notifications", told)
	}
}

// ML-2: every conversation opened during the session writes
// mail_access.read with its id and subject, and the log shows it.
func TestReadingIsAudited(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Quarterly numbers")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	e := w.threadOf(asha, subj)
	s := w.mustOpen(w.asha, 1)

	var c webmail.Conversation
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID, nil, &c)
	if c.Subject != subj || len(c.Messages) != 1 {
		t.Fatalf("Lena reads the conversation: %+v", c)
	}
	rows := w.audited("mail_access.read")
	if len(rows) != 1 {
		t.Fatalf("one read recorded: %+v", rows)
	}
	r := rows[0]
	if r.Actor == nil || *r.Actor != w.lena || r.Type != "mail_access" {
		t.Errorf("recorded as Lena's, of type mail_access: %+v", r)
	}
	if r.New["mailboxId"] != asha.String() || r.New["threadId"] != e.ThreadID || r.New["subject"] != subj {
		t.Errorf("with the mailbox, the conversation and its subject: %+v", r.New)
	}
	// Listing the folder is not a read. Opening it again within 10 minutes
	// adds nothing; after them it is a second read.
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil, nil)
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID+"?peek=1", nil, nil)
	if got := w.audited("mail_access.read"); len(got) != 1 {
		t.Errorf("a conversation read again within 10 minutes is one row: %d", len(got))
	}
	later := time.Now().Add(11 * time.Minute)
	w.boxes.Now = func() time.Time { return later }
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID, nil, nil)
	if got := w.audited("mail_access.read"); len(got) != 2 {
		t.Errorf("read again after 10 minutes is a second row: %d", len(got))
	}

	var log struct {
		Sessions []struct {
			ID     uuid.UUID `json:"id"`
			Events []struct {
				Action   string    `json:"action"`
				ThreadID string    `json:"threadId"`
				Subject  string    `json:"subject"`
				At       time.Time `json:"at"`
			} `json:"events"`
		} `json:"sessions"`
	}
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/access", nil, &log)
	if len(log.Sessions) != 1 || log.Sessions[0].ID != s.ID {
		t.Fatalf("the log has the session: %+v", log.Sessions)
	}
	reads := 0
	for _, ev := range log.Sessions[0].Events {
		if ev.Action == "mail_access.read" && ev.ThreadID == e.ThreadID && ev.Subject == subj {
			reads++
		}
	}
	if reads != 2 {
		t.Errorf("the log shows both reads under the session: %+v", log.Sessions[0].Events)
	}
}

// ML-2: every attachment downloaded, and the message itself, writes
// mail_access.downloaded with the message and the file's name.
func TestDownloadingIsAudited(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Signed contract")
	mailtest.DeliverEML(t, "../webmail/testdata/html-attachment.eml", mailtest.EML{
		To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham, MessageID: "<" + uuid.NewString() + "@outside.test>",
	})
	e := w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)

	var c webmail.Conversation
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID, nil, &c)
	if len(c.Messages) != 1 || len(c.Messages[0].Attachments) == 0 {
		t.Fatalf("the conversation has the attachment: %+v", c)
	}
	att := c.Messages[0].Attachments[0]
	if code, raw := w.call(w.lena, http.MethodGet, webmail.AttachmentPath(asha, e.ID, att.ID), nil); code != http.StatusOK {
		t.Fatalf("Lena downloads the attachment: %d %s", code, raw)
	}
	if code, raw := w.call(w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/messages/"+e.ID+"/raw", nil); code != http.StatusOK {
		t.Fatalf("Lena downloads the message: %d %s", code, raw)
	}
	rows := w.audited("mail_access.downloaded")
	if len(rows) != 2 {
		t.Fatalf("both downloads recorded: %+v", rows)
	}
	for _, r := range rows {
		if r.Actor == nil || *r.Actor != w.lena || r.Type != "mail_access" || r.New["mailboxId"] != asha.String() || r.New["messageId"] != e.ID {
			t.Errorf("recorded as Lena's, with the mailbox and the message: %+v", r)
		}
	}
	if rows[0].New["attachment"] != att.Name {
		t.Errorf("the attachment's name: %+v", rows[0].New)
	}
	if name, _ := rows[1].New["attachment"].(string); !strings.HasSuffix(name, ".eml") {
		t.Errorf("the message as a .eml file: %+v", rows[1].New)
	}
}

// ML-4: during a session nothing can be changed, sent, moved, copied out
// into the rest of TeamUp or deleted: each answers 403, and the mail is as
// it was.
func TestAccessIsReadOnly(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Board minutes")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	e := w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)

	box := "/api/mail/boxes/" + asha.String()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, box + "/messages/flags", map[string]any{"ids": []string{e.ID}, "read": true}},
		{http.MethodPost, box + "/messages/flags", map[string]any{"ids": []string{e.ID}, "read": false}},
		{http.MethodPost, box + "/messages/move", map[string]any{"ids": []string{e.ID}, "to": "trash"}},
		{http.MethodPost, box + "/messages/move", map[string]any{"ids": []string{e.ID}, "to": "archive"}},
		{http.MethodPost, box + "/messages/restore", map[string]any{"items": []map[string]any{{"id": e.ID, "mailboxIds": []string{"a"}}}}},
		{http.MethodPost, box + "/trash/empty", nil},
		{http.MethodPost, box + "/threads/" + e.ThreadID + "/handled", map[string]any{"handled": true}},
		{http.MethodGet, box + "/compose?reply=" + e.ID + "&mode=reply", nil},
		{http.MethodPost, box + "/drafts", webmail.DraftBody{To: webmail.Recipients{"carol@outside.test"}, Subject: "Hello", HTML: "<p>Hi</p>"}},
		{http.MethodPost, box + "/messages/" + e.ID + "/task", map[string]any{"title": "From the mail"}},
		{http.MethodPost, box + "/messages/" + e.ID + "/share", map[string]any{"channelId": uuid.New()}},
		{http.MethodPost, box + "/messages/" + e.ID + "/attachments/save", map[string]any{"parentId": uuid.New(), "attachments": []string{"1"}}},
	} {
		if code, raw := w.call(w.lena, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("%s %s during audited access answers 403, not %d: %s", c.method, c.path, code, raw)
		}
	}
	got := w.arrived(asha, subj)
	if got.Seen() || len(got.MailboxIDs) != 1 {
		t.Errorf("the message is where it was, unread: %+v", got)
	}
	if sent := w.inRole(asha, "sent"); len(sent) != 0 {
		t.Errorf("nothing was sent from Asha's mailbox: %+v", sent)
	}
	if drafts := w.inRole(asha, "drafts"); len(drafts) != 0 {
		t.Errorf("no draft was written in Asha's mailbox: %+v", drafts)
	}
}

// ML-4: opening a conversation during a session never marks it read, even
// without ?peek.
func TestAccessDoesNotMarkRead(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Unread offer")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	e := w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)
	var c webmail.Conversation
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID, nil, &c)
	if len(c.Messages) != 1 || !c.Messages[0].Unread {
		t.Errorf("the conversation shows as Asha left it, unread: %+v", c.Messages)
	}
	heads, err := w.engine.EmailHeads(w.ctx(), w.engineID(asha), []string{e.ID})
	if err != nil || len(heads) != 1 {
		t.Fatalf("read the message again: %v", err)
	}
	if heads[0].Seen() {
		t.Errorf("the message is still unread for Asha")
	}
}

// ML-4: Spam is not shown during a session: not as a folder, not by its
// role or id, not as a conversation, not in a search.
func TestAccessHidesSpam(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Cheap watches")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Spam})
	e := w.threadOf(asha, subj)
	junk := w.inRole(asha, "junk")
	if len(withSubjectOf(junk, subj)) != 1 {
		t.Fatalf("the message is in Asha's Spam: %+v", junk)
	}
	w.mustOpen(w.asha, 1)
	folders, err := w.engine.Folders(w.ctx(), w.engineID(asha))
	if err != nil {
		t.Fatal(err)
	}
	junkID := ""
	for _, f := range folders {
		if f.Role == "junk" {
			junkID = f.ID
		}
	}
	for _, b := range w.boxesOf(w.lena) {
		if b.ID != asha {
			continue
		}
		for _, f := range b.Folders {
			if f.Role == "junk" {
				t.Errorf("Spam is not listed: %+v", b.Folders)
			}
		}
	}
	box := "/api/mail/boxes/" + asha.String()
	for _, path := range []string{box + "/threads?folder=junk", box + "/threads?folder=spam", box + "/threads?folder=" + junkID, box + "/threads/" + e.ThreadID} {
		if code, raw := w.call(w.lena, http.MethodGet, path, nil); code != http.StatusNotFound {
			t.Errorf("GET %s answers 404, not %d: %s", path, code, raw)
		}
	}
	for _, path := range []string{box + "/messages/" + e.ID + "/raw"} {
		if code, _ := w.call(w.lena, http.MethodGet, path, nil); code != http.StatusNotFound {
			t.Errorf("GET %s answers 404, not %d", path, code)
		}
	}
	var page webmail.ThreadPage
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, box+"/threads?q="+strings.ReplaceAll(subj, " ", "+"), nil, &page)
	for _, r := range page.Threads {
		if r.ID == e.ThreadID {
			t.Errorf("a search does not find it: %+v", r)
		}
	}
	if got := w.audited("mail_access.read"); len(got) != 0 {
		t.Errorf("nothing was read: %+v", got)
	}
}

// ML-5: once the session has ended the mailbox answers 404 to Lena and is
// no longer listed; the session stays in the log.
func TestAccessEnds(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Old news")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	e := w.threadOf(asha, subj)
	s := w.mustOpen(w.asha, 1)
	box := "/api/mail/boxes/" + asha.String()
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, box+"/threads", nil, nil)

	// An hour and a minute later.
	later := time.Now().Add(61 * time.Minute)
	w.boxes.Now = func() time.Time { return later }
	for _, path := range []string{box + "/threads", box + "/threads/" + e.ThreadID, box + "/messages/" + e.ID + "/raw"} {
		if code, raw := w.call(w.lena, http.MethodGet, path, nil); code != http.StatusNotFound {
			t.Errorf("GET %s after the session answers 404, not %d: %s", path, code, raw)
		}
	}
	for _, b := range w.boxesOf(w.lena) {
		if b.ID == asha {
			t.Errorf("Asha's mailbox is no longer listed: %+v", b)
		}
	}
	if got := w.audited("mail_access.read"); len(got) != 0 {
		t.Errorf("nothing was read after the end: %+v", got)
	}
	var log struct {
		Sessions []struct {
			ID     uuid.UUID `json:"id"`
			Active bool      `json:"active"`
		} `json:"sessions"`
	}
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/access", nil, &log)
	if len(log.Sessions) != 1 || log.Sessions[0].ID != s.ID || log.Sessions[0].Active {
		t.Errorf("the ended session stays in the log, not active: %+v", log.Sessions)
	}
}

// Fix 1: every page of a search during a session is recorded, whatever
// cursor the client sends, with the query, the folder and the cursor.
func TestSearchEveryPageIsAudited(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Invoice")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)
	box := "/api/mail/boxes/" + asha.String() + "/threads?q=Invoice"
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, box, nil, nil)
	cursor := "t:" + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + "~"
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, box+"&folder=inbox&before="+cursor, nil, nil)
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, box+"&before=a:nothing", nil, nil)
	rows := w.audited("mail_access.searched")
	if len(rows) < 2 {
		t.Fatalf("every page of a search is recorded: %+v", rows)
	}
	if rows[0].New["query"] != "Invoice" || rows[1].New["cursor"] != cursor || rows[1].New["folder"] != "inbox" {
		t.Errorf("with the query, the folder and the cursor: %+v", rows)
	}
}

// Fix 2: every page of a folder listed during a session is recorded as
// mail_access.listed, with the conversations and their subjects.
func TestListingIsAudited(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Payroll")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham})
	e := w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)
	var page webmail.ThreadPage
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil, &page)
	cursor := "t:" + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + "~"
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads?folder=archive&before="+cursor, nil, nil)
	rows := w.audited("mail_access.listed")
	if len(rows) != 2 {
		t.Fatalf("one row per page listed: %+v", rows)
	}
	r := rows[0]
	if r.Actor == nil || *r.Actor != w.lena || r.Type != "mail_access" || r.New["mailboxId"] != asha.String() || r.New["folder"] != "inbox" {
		t.Errorf("Lena's, of type mail_access, with the mailbox and the folder: %+v", r)
	}
	ids, _ := r.New["threadIds"].([]any)
	subjects, _ := r.New["subjects"].([]any)
	if len(ids) == 0 || ids[0] != e.ThreadID || len(subjects) == 0 || subjects[0] != subj {
		t.Errorf("with each conversation listed and its subject: %+v", r.New)
	}
	if rows[1].New["folder"] != "archive" || rows[1].New["cursor"] != cursor {
		t.Errorf("the second page with its folder and cursor: %+v", rows[1].New)
	}
}

// Fix 3: mail.access is read again on every request; once it is taken away
// the session ends at once and is recorded as ended.
func TestAccessEndsWhenPermissionRemoved(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	s := w.mustOpen(w.asha, 24)
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil, nil)
	w.held[w.lena] = []string{}
	if code, _ := w.call(w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil); code != http.StatusNotFound {
		t.Errorf("without mail.access the mailbox answers 404, not %d", code)
	}
	for _, b := range w.boxesOf(w.lena) {
		if b.ID == asha {
			t.Errorf("nor is it listed: %+v", b)
		}
	}
	var ended bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT ends_at <= NOW() + INTERVAL '1 second' FROM mail_access_sessions WHERE id = $1`, s.ID).Scan(&ended); err != nil || !ended {
		t.Errorf("the session is ended: %v %v", ended, err)
	}
	rows := w.audited("mail_access.ended")
	if len(rows) != 1 || rows[0].New["reason"] != "permission removed" {
		t.Errorf("recorded as ended because the permission was removed: %+v", rows)
	}
	// Given back, the session stays ended.
	delete(w.held, w.lena)
	if code, _ := w.call(w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil); code != http.StatusNotFound {
		t.Errorf("an ended session stays ended: %d", code)
	}
}

// Fix 3: the owner and any holder of mail.access can end anybody's
// session; who ended it is recorded.
func TestAnyHolderCanEndASession(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	s := w.mustOpen(w.asha, 24)
	if code, _ := w.call(w.mia, http.MethodPost, "/api/mail/access/"+s.ID.String()+"/end", nil); code != http.StatusForbidden {
		t.Errorf("Mia, without mail.access, cannot end it: %d", code)
	}
	w.mustCall(http.StatusOK, w.org.OwnerID, http.MethodPost, "/api/mail/access/"+s.ID.String()+"/end", nil, nil)
	if code, _ := w.call(w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads", nil); code != http.StatusNotFound {
		t.Errorf("the session ended by the owner is over for Lena: %d", code)
	}
	rows := w.audited("mail_access.ended")
	if len(rows) != 1 || rows[0].Actor == nil || *rows[0].Actor != w.org.OwnerID || rows[0].New["sessionActorId"] != w.lena.String() {
		t.Errorf("recorded as ended by the owner, of Lena's session: %+v", rows)
	}
	// Another holder ends another session.
	ravi := w.person("Ravi Second", "member")
	w.held[ravi] = []string{"mail.access"}
	s2 := w.mustOpen(w.asha, 1)
	w.mustCall(http.StatusOK, ravi, http.MethodPost, "/api/mail/access/"+s2.ID.String()+"/end", nil, nil)
	if code, _ := w.call(ravi, http.MethodPost, "/api/mail/access/"+s2.ID.String()+"/end", nil); code != http.StatusNotFound {
		t.Errorf("an ended session cannot be ended again: %d", code)
	}
}

// Fix 12 (owner's decision, 26 December 2026): the owner's mailbox is never
// opened through audited access, and is not offered.
func TestOwnerMailboxCannotBeOpened(t *testing.T) {
	w := newAccessWorld(t)
	code, raw := w.open(w.lena, w.org.OwnerID, accessReason, 1)
	if code != http.StatusForbidden || !strings.Contains(string(raw), "owner") {
		t.Errorf("opening the owner's mailbox answers 403 with a sentence: %d %s", code, raw)
	}
	if n := w.sessions(); n != 0 {
		t.Errorf("no session: %d", n)
	}
	var people struct {
		People []mailbox.AccessPerson `json:"people"`
	}
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/access/people", nil, &people)
	for _, p := range people.People {
		if p.UserID == w.org.OwnerID {
			t.Errorf("the owner is not offered: %+v", p)
		}
	}
	if len(people.People) == 0 {
		t.Errorf("everybody else with a mailbox is")
	}
}

// Fix 9: pictures from outside never load during a session, even when
// asked for, as they would tell the sender the mail was opened; pictures
// the message carries (cid:) show and are recorded with the read, not as
// downloads.
func TestAccessShowsNoOutsidePictures(t *testing.T) {
	w := newAccessWorld(t)
	asha := w.personalBox(w.asha)
	subj := sharedSubject("Offer")
	mailtest.DeliverEML(t, "../webmail/testdata/html-dangerous.eml", mailtest.EML{
		To: w.mainAddress(w.asha), Subject: subj, Verdict: mailtest.Ham, MessageID: "<" + uuid.NewString() + "@outside.test>",
	})
	e := w.threadOf(asha, subj)
	w.mustOpen(w.asha, 1)
	var c webmail.Conversation
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, "/api/mail/boxes/"+asha.String()+"/threads/"+e.ThreadID+"?pictures=1", nil, &c)
	if len(c.Messages) != 1 {
		t.Fatalf("one message: %+v", c)
	}
	if strings.Contains(c.Messages[0].HTML, "images.example.com") {
		t.Errorf("the outside picture is not loaded: %s", c.Messages[0].HTML)
	}
	// The message's own picture, by its route, is not a download.
	m := regexp.MustCompile(`/api/mail/boxes/[^"']+/attachments/[^"']+`).FindString(c.Messages[0].HTML)
	if m == "" {
		t.Fatalf("the message's own picture is shown by its route: %s", c.Messages[0].HTML)
	}
	w.mustCall(http.StatusOK, w.lena, http.MethodGet, m, nil, nil)
	if got := w.audited("mail_access.downloaded"); len(got) != 0 {
		t.Errorf("a picture shown in the message is not recorded as a download: %+v", got)
	}
}

// Fix 11: a session cannot be rewritten after it is made, except to end it
// sooner; the log reads what was opened, why and until when from the audit
// rows, which cannot be changed.
func TestAccessSessionsCannotBeRewritten(t *testing.T) {
	w := newAccessWorld(t)
	s := w.mustOpen(w.asha, 24)
	for _, stmt := range []string{
		`UPDATE mail_access_sessions SET reason = 'Nothing to see here' WHERE id = $1`,
		`UPDATE mail_access_sessions SET ends_at = ends_at + INTERVAL '1 day' WHERE id = $1`,
		`UPDATE mail_access_sessions SET mailbox_id = mailbox_id, actor_id = (SELECT id FROM users WHERE id <> actor_id LIMIT 1) WHERE id = $1`,
		`UPDATE mail_access_sessions SET started_at = started_at - INTERVAL '1 day' WHERE id = $1`,
	} {
		if _, err := w.pool.Exec(w.ctx(), stmt, s.ID); err == nil {
			t.Errorf("refused: %s", stmt)
		}
	}
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_access_sessions SET ends_at = ends_at - INTERVAL '1 hour' WHERE id = $1`, s.ID); err != nil {
		t.Errorf("ending sooner is allowed: %v", err)
	}
	// Even with the session row gone, the log shows the opening from the
	// audit rows.
	if _, err := w.pool.Exec(w.ctx(), `DELETE FROM mail_access_sessions WHERE id = $1`, s.ID); err != nil {
		t.Fatal(err)
	}
	var log struct {
		Entries []struct {
			ID          uuid.UUID `json:"id"`
			Reason      string    `json:"reason"`
			MailboxName string    `json:"mailboxName"`
		} `json:"entries"`
	}
	w.mustCall(http.StatusOK, w.org.OwnerID, http.MethodGet, "/api/mail/access/log", nil, &log)
	if len(log.Entries) != 1 || log.Entries[0].ID != s.ID || log.Entries[0].Reason != accessReason || log.Entries[0].MailboxName != "Asha Patel" {
		t.Errorf("the log keeps the opening: %+v", log.Entries)
	}
}

// Fix 11: a mailbox opened for audited access, or left to the caller, is
// not their own: with none of their own they still have no contacts and no
// mail settings.
func TestBorrowedMailboxIsNotOwn(t *testing.T) {
	w := newAccessWorld(t)
	nora := w.person("Nora Newcomer", "member") // joined after mailboxes were turned on: no mailbox
	w.held[nora] = []string{"mail.access"}
	if code, raw := w.open(nora, w.asha, accessReason, 1); code != http.StatusCreated {
		t.Fatalf("Nora opens Asha's mailbox: %d %s", code, raw)
	}
	for _, path := range []string{"/api/mail/contacts?q=a", "/api/mail/prefs"} {
		if code, raw := w.call(nora, http.MethodGet, path, nil); code != http.StatusNotFound {
			t.Errorf("GET %s answers 404 for somebody with no mailbox of their own, not %d: %s", path, code, raw)
		}
	}
}
