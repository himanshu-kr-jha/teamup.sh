package saved

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// Save for later and Pinned are private to each person (owner decisions of
// 2 January 2027): nobody else, in the organization or out of it, reads,
// changes or removes what somebody saved or pinned, and an item they can no
// longer open drops out of their list.

type note struct {
	org, user   uuid.UUID
	kind, title string
	body        string
	data        map[string]any
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []note
}

func (f *fakeNotifier) Notify(_ context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, note{orgID, userID, kind, title, body, data})
	return nil
}

func (f *fakeNotifier) all() []note {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]note(nil), f.notes...)
}

type fakeHub struct {
	mu   sync.Mutex
	sent map[string][]string
}

func (h *fakeHub) BroadcastToUser(userID string, msg *protocol.Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sent == nil {
		h.sent = map[string][]string{}
	}
	h.sent[userID] = append(h.sent[userID], msg.Type)
}

func (h *fakeHub) to(userID uuid.UUID) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.sent[userID.String()]...)
}

type rig struct {
	svc   *Service
	pool  *pgxpool.Pool
	notes *fakeNotifier
	hub   *fakeHub
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool := testsupport.DB(t)
	svc := NewService(pool)
	r := &rig{svc: svc, pool: pool, notes: &fakeNotifier{}, hub: &fakeHub{}}
	svc.SetNotifier(r.notes)
	svc.SetBroadcaster(r.hub)
	return r
}

func (r *rig) as(orgID, userID uuid.UUID) *gin.Engine {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	api := e.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", orgID.String())
		c.Set("user_id", userID.String())
		c.Set("user_roles", []string{"member"})
		c.Next()
	})
	RegisterRoutes(api, r.svc)
	return e
}

func send(t *testing.T, e *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func listSaved(t *testing.T, e *gin.Engine) []Item {
	t.Helper()
	w := send(t, e, http.MethodGet, "/api/saved", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list saved: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Items []Item `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.Items
}

func decodeItem(t *testing.T, w *httptest.ResponseRecorder) Item {
	t.Helper()
	var it Item
	if err := json.Unmarshal(w.Body.Bytes(), &it); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return it
}

func seedMessage(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, channelID, author uuid.UUID, text string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO messages (id, org_id, channel_id, user_id, content, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())`, id, org.ID, channelID, author, text); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	return id
}

func seedTask(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, title string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO tasks (id, org_id, reporter_id, title, task_key, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'PHO-' || floor(random() * 100000)::int, NOW(), NOW())`, id, org.ID, org.OwnerID, title); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	return id
}

func TestSavingAMessageListsItWithWhereItIsAndSavingAgainKeepsOne(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "platform", org.OwnerID, ann)
	msg := seedMessage(t, r.pool, org, ch, org.OwnerID, "Ran them. One flaky reconnect on a weak network.")
	e := r.as(org.ID, ann)

	body := `{"kind":"message","itemId":"` + msg.String() + `"}`
	w := send(t, e, http.MethodPost, "/api/saved", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	first := decodeItem(t, w)
	if w := send(t, e, http.MethodPost, "/api/saved", body); w.Code != http.StatusOK || decodeItem(t, w).ID != first.ID {
		t.Fatalf("saving again: %d %s, want the same entry", w.Code, w.Body.String())
	}

	got := listSaved(t, e)
	if len(got) != 1 {
		t.Fatalf("listed %d, want 1: %+v", len(got), got)
	}
	it := got[0]
	if it.Kind != "message" || it.ItemID != msg.String() || it.Where != "# platform" ||
		!strings.Contains(it.Label, "flaky reconnect") || it.Place != ch.String() {
		t.Errorf("listed %+v", it)
	}
	if sent := r.hub.to(ann); len(sent) == 0 || sent[0] != protocol.TypeSavedChanged {
		t.Errorf("the person's devices were told %v, want %s", sent, protocol.TypeSavedChanged)
	}
}

func TestNobodyCanSaveWhatTheyCannotOpen(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	other := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann2@example.test", "member")
	private := testsupport.SeedChannel(t, r.pool, org, "secret", org.OwnerID)
	msg := seedMessage(t, r.pool, org, private, org.OwnerID, "not for Ann")
	task := seedTask(t, r.pool, org, "Reconnect loops on 2G networks")

	if w := send(t, r.as(org.ID, ann), http.MethodPost, "/api/saved", `{"kind":"message","itemId":"`+msg.String()+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("saving a message in a conversation Ann is not in: %d, want 404", w.Code)
	}
	// Somebody in another organization reaches nothing of this one.
	outsider := r.as(other.ID, other.OwnerID)
	if w := send(t, outsider, http.MethodPost, "/api/saved", `{"kind":"task","itemId":"`+task.String()+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("saving another organization's task: %d, want 404", w.Code)
	}
	if w := send(t, outsider, http.MethodPost, "/api/saved", `{"kind":"nonsense","itemId":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("saving a kind there is none of: %d, want 400", w.Code)
	}
	// A task is open to everybody in the organization.
	if w := send(t, r.as(org.ID, ann), http.MethodPost, "/api/saved", `{"kind":"task","itemId":"`+task.String()+`"}`); w.Code != http.StatusCreated {
		t.Errorf("saving a task in Ann's organization: %d %s", w.Code, w.Body.String())
	}
}

func TestAnItemYouCanNoLongerOpenDropsOutOfTheList(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann3@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "release", org.OwnerID, ann)
	msg := seedMessage(t, r.pool, org, ch, org.OwnerID, "Tag 2.14 today")
	task := seedTask(t, r.pool, org, "Ship it")
	e := r.as(org.ID, ann)
	for _, b := range []string{`{"kind":"message","itemId":"` + msg.String() + `"}`, `{"kind":"task","itemId":"` + task.String() + `"}`} {
		if w := send(t, e, http.MethodPost, "/api/saved", b); w.Code != http.StatusCreated {
			t.Fatalf("save %s: %d %s", b, w.Code, w.Body.String())
		}
	}
	if got := listSaved(t, e); len(got) != 2 {
		t.Fatalf("listed %d, want 2", len(got))
	}

	ctx := context.Background()
	if _, err := r.pool.Exec(ctx, `DELETE FROM channel_members WHERE channel_id = $1 AND user_id = $2`, ch, ann); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, task); err != nil {
		t.Fatal(err)
	}
	if got := listSaved(t, e); len(got) != 0 {
		t.Errorf("after leaving the channel and the task being deleted, listed %+v", got)
	}
}

func TestSomebodyElsesSavedItemIsNotTheirsToTouch(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	other := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann4@example.test", "member")
	bob := testsupport.SeedUser(t, r.pool, org, "bob4@example.test", "member")
	task := seedTask(t, r.pool, org, "Certificates")
	w := send(t, r.as(org.ID, ann), http.MethodPost, "/api/saved", `{"kind":"task","itemId":"`+task.String()+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	id := decodeItem(t, w).ID.String()

	for name, e := range map[string]*gin.Engine{"a colleague": r.as(org.ID, bob), "another organization": r.as(other.ID, other.OwnerID)} {
		if got := listSaved(t, e); len(got) != 0 {
			t.Errorf("%s lists Ann's saved items: %+v", name, got)
		}
		if w := send(t, e, http.MethodPatch, "/api/saved/"+id, `{"remindAt":"2030-01-01T09:00:00Z"}`); w.Code != http.StatusNotFound {
			t.Errorf("%s set Ann's reminder: %d, want 404", name, w.Code)
		}
		if w := send(t, e, http.MethodDelete, "/api/saved/"+id, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s removed Ann's saved item: %d, want 404", name, w.Code)
		}
	}
	if got := listSaved(t, r.as(org.ID, ann)); len(got) != 1 {
		t.Errorf("Ann's list after the others tried: %+v", got)
	}

	// Ann herself can remove it.
	if w := send(t, r.as(org.ID, ann), http.MethodDelete, "/api/saved/"+id, ""); w.Code != http.StatusNoContent {
		t.Errorf("Ann removing her own: %d %s", w.Code, w.Body.String())
	}
	if got := listSaved(t, r.as(org.ID, ann)); len(got) != 0 {
		t.Errorf("after removing: %+v", got)
	}
}

func TestADueReminderBecomesOneActivityItem(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann5@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "platform", org.OwnerID, ann)
	msg := seedMessage(t, r.pool, org, ch, org.OwnerID, "Look at the certificates")
	e := r.as(org.ID, ann)
	w := send(t, e, http.MethodPost, "/api/saved", `{"kind":"message","itemId":"`+msg.String()+`"}`)
	id := decodeItem(t, w).ID.String()

	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	w = send(t, e, http.MethodPatch, "/api/saved/"+id, `{"remindAt":"`+later+`"}`)
	if w.Code != http.StatusOK || decodeItem(t, w).RemindAt == nil {
		t.Fatalf("set reminder: %d %s", w.Code, w.Body.String())
	}
	ctx := context.Background()
	if n, err := r.svc.RemindDue(ctx, time.Now()); err != nil || n != 0 {
		t.Fatalf("a reminder an hour away went off: %d %v", n, err)
	}
	if n, err := r.svc.RemindDue(ctx, time.Now().Add(2*time.Hour)); err != nil || n != 1 {
		t.Fatalf("a due reminder: %d %v, want 1", n, err)
	}
	if n, _ := r.svc.RemindDue(ctx, time.Now().Add(3*time.Hour)); n != 0 {
		t.Errorf("the same reminder went off again: %d", n)
	}
	notes := r.notes.all()
	if len(notes) != 1 {
		t.Fatalf("notifications %+v, want 1", notes)
	}
	n := notes[0]
	if n.user != ann || n.org != org.ID || n.kind != KindReminder || !strings.Contains(n.body, "certificates") ||
		n.data["channelId"] != ch.String() || n.data["messageId"] != msg.String() || n.data["savedId"] != id {
		t.Errorf("reminder %+v", n)
	}

	// Cleared, it never goes off; set again, it does once more.
	if w := send(t, e, http.MethodPatch, "/api/saved/"+id, `{"remindAt":null}`); w.Code != http.StatusOK || decodeItem(t, w).RemindAt != nil {
		t.Fatalf("clear reminder: %d %s", w.Code, w.Body.String())
	}
	soon := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	send(t, e, http.MethodPatch, "/api/saved/"+id, `{"remindAt":"`+soon+`"}`)
	if n, _ := r.svc.RemindDue(ctx, time.Now().Add(5*time.Minute)); n != 1 {
		t.Errorf("a reminder set again: %d, want 1", n)
	}
}

func TestNoReminderForWhatYouCanNoLongerOpen(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann6@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "platform", org.OwnerID, ann)
	msg := seedMessage(t, r.pool, org, ch, org.OwnerID, "gone soon")
	e := r.as(org.ID, ann)
	soon := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	w := send(t, e, http.MethodPost, "/api/saved", `{"kind":"message","itemId":"`+msg.String()+`","remindAt":"`+soon+`"}`)
	if w.Code != http.StatusCreated || decodeItem(t, w).RemindAt == nil {
		t.Fatalf("save with a reminder: %d %s", w.Code, w.Body.String())
	}
	if _, err := r.pool.Exec(context.Background(), `UPDATE messages SET deleted_at = NOW() WHERE id = $1`, msg); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.svc.RemindDue(context.Background(), time.Now().Add(time.Hour)); n != 0 {
		t.Errorf("reminded of a deleted message: %d", n)
	}
	if got := r.notes.all(); len(got) != 0 {
		t.Errorf("notifications %+v", got)
	}
}

// Files and emails are checked by Drive and Mail, which the server wires in.
func TestFilesAndEmailsAreCheckedByWhatOwnsThem(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	allowed := map[string]bool{"file-1": true, "box-1/email-1": true}
	r.svc.SetChecker("file", CheckerFunc(func(_ context.Context, _, _ uuid.UUID, id, _ string) (*Live, error) {
		if !allowed["file-"+id[len(id)-1:]] {
			return nil, nil
		}
		return &Live{Label: "Report.pdf", Where: "Drive"}, nil
	}))
	r.svc.SetChecker("email", CheckerFunc(func(_ context.Context, _, _ uuid.UUID, id, place string) (*Live, error) {
		if !allowed[place+"/"+id] {
			return nil, nil
		}
		return &Live{Where: "Mail"}, nil
	}))
	e := r.as(org.ID, org.OwnerID)
	if w := send(t, e, http.MethodPost, "/api/saved", `{"kind":"file","itemId":"f1"}`); w.Code != http.StatusCreated || decodeItem(t, w).Label != "Report.pdf" {
		t.Fatalf("save a file: %d %s", w.Code, w.Body.String())
	}
	if w := send(t, e, http.MethodPost, "/api/saved", `{"kind":"file","itemId":"f2"}`); w.Code != http.StatusNotFound {
		t.Errorf("save a file Drive refuses: %d", w.Code)
	}
	w := send(t, e, http.MethodPost, "/api/saved", `{"kind":"email","itemId":"email-1","place":"box-1","label":"Invoice for December"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("save an email: %d %s", w.Code, w.Body.String())
	}
	if it := decodeItem(t, w); it.Label != "Invoice for December" || it.Where != "Mail" {
		t.Errorf("saved email %+v", it)
	}
	delete(allowed, "box-1/email-1")
	if got := listSaved(t, e); len(got) != 1 || got[0].Kind != "file" {
		t.Errorf("after losing the mailbox, listed %+v", got)
	}
}

func TestWithoutAMailOrDriveCheckNothingOfThatKindIsSaved(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	if w := send(t, r.as(org.ID, org.OwnerID), http.MethodPost, "/api/saved", `{"kind":"email","itemId":"e1","place":"b1"}`); w.Code != http.StatusNotFound {
		t.Errorf("saving an email with Mail off: %d, want 404", w.Code)
	}
}
