package files

// Drive stage 1: chat and task uploads are refused over the quota, with the
// declared size when the URL is asked for and the stored size when the upload
// is recorded. Written before the build, from .scratch/drive/spec.md "The quota
// rule" and Q-7 to Q-18; names the spec does not fix are in
// .scratch/drive/stage-1-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ── fixture ───────────────────────────────────────────────────────────────

type quotaWorld struct {
	t        *testing.T
	svc      *Service
	fake     *fakeStorage
	pool     *pgxpool.Pool
	quota    *quota.Service
	org      *testsupport.Org
	ann, bob uuid.UUID
	channel  uuid.UUID
	task     uuid.UUID
}

func newQuotaWorld(t *testing.T) *quotaWorld {
	t.Helper()
	svc, fake, pool := multipartService(t)
	w := &quotaWorld{t: t, svc: svc, fake: fake, pool: pool, quota: quota.NewService(pool)}
	svc.SetQuota(w.quota)
	w.org = testsupport.SeedOrg(t, pool)
	w.ann = testsupport.SeedUser(t, pool, w.org, "ann-"+uuid.NewString()[:6]+"@example.test", "member")
	w.bob = testsupport.SeedUser(t, pool, w.org, "bob-"+uuid.NewString()[:6]+"@example.test", "member")
	w.channel = testsupport.SeedChannel(t, pool, w.org, "general", w.org.OwnerID, w.ann, w.bob)
	w.task = uuid.New()
	w.exec(`INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, created_at)
		VALUES ($1, $2, $3, 'Task', 'todo', 'medium', NOW())`, w.task, w.org.ID, w.org.OwnerID)
	return w
}

func (w *quotaWorld) ctx() context.Context { return context.Background() }

func (w *quotaWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *quotaWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (w *quotaWorld) setQuota(who uuid.UUID, n int64) {
	w.t.Helper()
	if err := w.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, who, quota.ModeCustom, &n); err != nil {
		w.t.Fatalf("set quota: %v", err)
	}
}

// uses gives who an already sent chat file of n bytes, so their usage starts there.
func (w *quotaWorld) uses(who uuid.UUID, n int64) uuid.UUID {
	w.t.Helper()
	msg := uuid.New()
	w.exec(`INSERT INTO messages (id, org_id, channel_id, user_id, content, created_at) VALUES ($1, $2, $3, $4, 'earlier', NOW())`, msg, w.org.ID, w.channel, who)
	var id uuid.UUID
	key := fmt.Sprintf("org-%s/chat/%s/20261201T000000Z-%s-earlier.bin", w.org.ID, w.channel, uuid.NewString()[:8])
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, message_id)
		VALUES ($1, $2, 'chat', $3, $4, 'earlier.bin', 'application/octet-stream', $5, $6) RETURNING id
	`, w.org.ID, who, w.channel.String(), key, n, msg).Scan(&id); err != nil {
		w.t.Fatalf("seed usage: %v", err)
	}
	w.fake.mu.Lock()
	w.fake.objects[key] = n
	w.fake.mu.Unlock()
	return id
}

func (w *quotaWorld) used(who uuid.UUID) int64 {
	w.t.Helper()
	n, err := w.quota.Used(w.ctx(), w.org.ID, who)
	if err != nil {
		w.t.Fatalf("used: %v", err)
	}
	return n
}

// as is the signed-in router for one person of this organization.
func (w *quotaWorld) as(user uuid.UUID, role string, perms ...string) *gin.Engine {
	return signedIn(w.svc, w.org.ID, user, role, perms...)
}

func signedIn(svc *Service, org, user uuid.UUID, role string, perms ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", org.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{role})
		if perms != nil {
			c.Set("user_permissions", perms)
		}
		c.Next()
	})
	RegisterRoutes(api, svc)
	return r
}

func send(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func expectCode(t *testing.T, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("want %d, got %d: %s", code, rec.Code, rec.Body.String())
	}
}

type refusalBody struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes *int64 `json:"quotaBytes"`
	Scope      string `json:"scope"`
}

func refusalOf(t *testing.T, rec *httptest.ResponseRecorder) refusalBody {
	t.Helper()
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d: %s", rec.Code, rec.Body.String())
	}
	var b refusalBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if b.Code != "QUOTA_EXCEEDED" {
		t.Errorf("code QUOTA_EXCEEDED: %+v", b)
	}
	return b
}

// askURL asks for a single-PUT upload URL as the browser does.
func (w *quotaWorld) askURL(who uuid.UUID, category, ref, name string, size int64) *httptest.ResponseRecorder {
	return send(w.t, w.as(who, "member"), http.MethodPost, "/api/files/upload-url", map[string]any{
		"category": category, "refId": ref, "filename": name, "contentType": "application/octet-stream", "size": size,
	})
}

// land is the browser's PUT arriving with size bytes.
func (w *quotaWorld) land(key string, size int64) {
	w.fake.mu.Lock()
	defer w.fake.mu.Unlock()
	w.fake.objects[key] = size
}

func (w *quotaWorld) record(who uuid.UUID, category, ref, key, name string, size int64) *httptest.ResponseRecorder {
	return send(w.t, w.as(who, "member"), http.MethodPost, "/api/files/record", map[string]any{
		"category": category, "refId": ref, "objectKey": key, "filename": name, "contentType": "application/octet-stream", "size": size,
	})
}

func (w *quotaWorld) wasRemoved(key string) bool {
	w.fake.mu.Lock()
	defer w.fake.mu.Unlock()
	for _, k := range w.fake.removed {
		if k == key {
			_, still := w.fake.objects[key]
			return !still
		}
	}
	return false
}

const moreSpace = " Delete files in Drive or empty its trash, or ask an administrator for more space."

// ── Q-7 ───────────────────────────────────────────────────────────────────

func TestQ7AnUploadThatReachesExactlyTheQuotaIsAllowed(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)
	w.uses(w.ann, 900)

	rec := w.askURL(w.ann, "chat", w.channel.String(), "last.txt", 100)
	expectCode(t, rec, http.StatusOK)
	var up UploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	w.land(up.ObjectKey, 100)
	expectCode(t, w.record(w.ann, "chat", w.channel.String(), up.ObjectKey, "last.txt", 100), http.StatusCreated)

	if got := w.used(w.ann); got != 1000 {
		t.Errorf("Q-7: U ends at 1,000: %d", got)
	}
	me, err := w.quota.Me(w.ctx(), w.org.ID, w.ann)
	if err != nil {
		t.Fatal(err)
	}
	if me.State != quota.Full {
		t.Errorf("Q-7: and the state is full: %q", me.State)
	}
}

// ── Q-8 ───────────────────────────────────────────────────────────────────

func TestQ8AFullPersonIsRefusedAnUploadURLAndNothingIsCreated(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)
	w.uses(w.ann, 1000)
	rowsBefore := w.count(`SELECT COUNT(*) FROM attachments`)
	w.fake.mu.Lock()
	objectsBefore := len(w.fake.objects)
	w.fake.mu.Unlock()

	b := refusalOf(t, w.askURL(w.ann, "chat", w.channel.String(), "one.txt", 1))
	if want := "You have used all 1000 bytes of your storage, so new files cannot be uploaded." + moreSpace; b.Error != want {
		t.Errorf("Q-8: the used all words:\n got %q\nwant %q", b.Error, want)
	}
	if b.UsedBytes != 1000 || b.QuotaBytes == nil || *b.QuotaBytes != 1000 || b.Scope != "person" {
		t.Errorf("Q-8: usedBytes and quotaBytes 1,000: %+v", b)
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments`); n != rowsBefore {
		t.Errorf("Q-8: no row: %d -> %d", rowsBefore, n)
	}
	w.fake.mu.Lock()
	objectsAfter := len(w.fake.objects)
	w.fake.mu.Unlock()
	if objectsAfter != objectsBefore {
		t.Errorf("Q-8: no object: %d -> %d", objectsBefore, objectsAfter)
	}

	// The resumable path is refused the same way, before storage is asked for an upload.
	rec := send(t, w.as(w.ann, "member"), http.MethodPost, "/api/files/multipart", map[string]any{
		"category": "chat", "refId": w.channel.String(), "filename": "big.mp4", "contentType": "video/mp4", "size": 20 << 20,
	})
	refusalOf(t, rec)
	if n := w.count(`SELECT COUNT(*) FROM multipart_uploads`); n != 0 {
		t.Errorf("Q-8: no upload was started: %d", n)
	}
	if w.fake.nextID != 0 {
		t.Errorf("Q-8: storage was never asked to start one: %d", w.fake.nextID)
	}
}

// ── Q-9 ───────────────────────────────────────────────────────────────────

func TestQ9ATaskCommentFileThatDoesNotFitSaysWhatIsLeft(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)
	w.uses(w.ann, 950)

	b := refusalOf(t, w.askURL(w.ann, "tasks", w.task.String(), "estimate.pdf", 100))
	if want := "estimate.pdf is 100 bytes, and you have 50 bytes of your 1000 bytes left." + moreSpace; b.Error != want {
		t.Errorf("Q-9:\n got %q\nwant %q", b.Error, want)
	}
	if b.UsedBytes != 950 || b.QuotaBytes == nil || *b.QuotaBytes != 1000 {
		t.Errorf("Q-9: the numbers: %+v", b)
	}
	// 50 bytes still fits.
	expectCode(t, w.askURL(w.ann, "tasks", w.task.String(), "small.txt", 50), http.StatusOK)
}

// ── Q-13 ──────────────────────────────────────────────────────────────────

func TestQ13OfTwoUploadsThatEachFitOnlyTheFirstRecordedStays(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)

	keys := make([]string, 2)
	for i := range keys {
		rec := w.askURL(w.ann, "chat", w.channel.String(), fmt.Sprintf("half-%d.bin", i), 600)
		expectCode(t, rec, http.StatusOK)
		var up UploadResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &up)
		keys[i] = up.ObjectKey
		w.land(up.ObjectKey, 600)
	}

	first := w.record(w.ann, "chat", w.channel.String(), keys[0], "half-0.bin", 600)
	expectCode(t, first, http.StatusCreated)
	var kept Attachment
	_ = json.Unmarshal(first.Body.Bytes(), &kept)
	b := refusalOf(t, w.record(w.ann, "chat", w.channel.String(), keys[1], "half-1.bin", 600))
	if !strings.HasPrefix(b.Error, "half-1.bin is 600 bytes, and you have 400 bytes of your 1000 bytes left.") {
		t.Errorf("Q-13: the same words as at the start: %q", b.Error)
	}
	if !w.wasRemoved(keys[1]) {
		t.Errorf("Q-13: the refused object is removed from the bucket")
	}
	if w.wasRemoved(kept.ObjectKey) {
		t.Errorf("Q-13: the first stays")
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, keys[1]); n != 0 {
		t.Errorf("Q-13: no row for the refused one: %d", n)
	}
	if got := w.used(w.ann); got != 600 {
		t.Errorf("Q-13: U ends at 600: %d", got)
	}
}

// The stored size is what counts, not the claim: a body that says 10 while
// storage holds 700 is checked as 700.
func TestQ13TheRecordedCheckUsesTheStoredSize(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)
	w.uses(w.ann, 400)
	rec := w.askURL(w.ann, "chat", w.channel.String(), "claims.bin", 10)
	expectCode(t, rec, http.StatusOK)
	var up UploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	w.fake.mu.Lock()
	w.fake.objects[up.ObjectKey] = 700
	w.fake.statSizes[up.ObjectKey] = 700
	w.fake.mu.Unlock()
	refusalOf(t, w.record(w.ann, "chat", w.channel.String(), up.ObjectKey, "claims.bin", 10))
	if !w.wasRemoved(up.ObjectKey) || w.used(w.ann) != 400 {
		t.Errorf("Q-13: refused by its stored size, removed, and usage unchanged: %d", w.used(w.ann))
	}
}

// ── Q-14 ──────────────────────────────────────────────────────────────────

func TestQ14AMultipartUploadThatNoLongerFitsAtCompletionIsRefused(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 20<<20)

	up, err := w.svc.InitiateMultipart(w.ctx(), UploadRequest{
		OrgID: w.org.ID.String(), UserID: w.ann.String(), Category: "chat", RefID: w.channel.String(),
		Filename: "standup.mp4", ContentType: "video/mp4", Size: 18 << 20,
	})
	if err != nil {
		t.Fatalf("Q-14: 18 MB fits an empty 20 MB quota when it starts: %v", err)
	}
	storageID := storageUploadID(t, w.pool, up.ID)
	for n := 1; n <= up.PartCount; n++ {
		w.fake.land(storageID, n, partLength(up.TotalBytes, up.PartSize, up.PartCount, n))
	}
	// Meanwhile another of Ann's files was recorded.
	w.uses(w.ann, 5<<20)

	_, err = w.svc.CompleteMultipart(w.ctx(), w.org.ID, w.ann, up.ID)
	if err == nil {
		t.Fatalf("Q-14: 18 MB on top of 5 MB does not fit 20 MB")
	}
	if !apperrors.IsCode(err, apperrors.CodeQuotaExceeded) {
		t.Errorf("Q-14: refused as over the quota: %v", err)
	}
	if !w.wasRemoved(up.ObjectKey) {
		t.Errorf("Q-14: the assembled object is removed")
	}
	if n := w.count(`SELECT COUNT(*) FROM multipart_uploads WHERE id = $1`, up.ID); n != 0 {
		t.Errorf("Q-14: the multipart_uploads row is gone: %d", n)
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, up.ObjectKey); n != 0 {
		t.Errorf("Q-14: no attachment row: %d", n)
	}
	if got := w.used(w.ann); got != 5<<20 {
		t.Errorf("Q-14: usage unchanged: %d", got)
	}
}

func TestQ14AMultipartUploadOverTheQuotaIsRefusedAtTheStart(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 20<<20)
	w.uses(w.ann, 5<<20)
	rec := send(t, w.as(w.ann, "member"), http.MethodPost, "/api/files/multipart", map[string]any{
		"category": "chat", "refId": w.channel.String(), "filename": "standup.mp4", "contentType": "video/mp4", "size": 18 << 20,
	})
	b := refusalOf(t, rec)
	if !strings.HasPrefix(b.Error, "standup.mp4 is 18 MB, and you have 15 MB of your 20 MB left.") {
		t.Errorf("Q-9/Q-14: declared size refused in words: %q", b.Error)
	}
}

// ── Q-15, Q-16, Q-18 ──────────────────────────────────────────────────────

func TestQ15NoLimitIsNeverRefusedByTheirOwnQuota(t *testing.T) {
	w := newQuotaWorld(t)
	if err := w.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, w.ann, quota.ModeUnlimited, nil); err != nil {
		t.Fatal(err)
	}
	w.uses(w.ann, 50<<30)
	expectCode(t, w.askURL(w.ann, "chat", w.channel.String(), "more.bin", 10<<20), http.StatusOK)
}

func TestQ16TheOrganizationsTotalRefusesAMemberWithRoom(t *testing.T) {
	w := newQuotaWorld(t)
	total := int64(10000)
	if err := w.quota.SetSettings(w.ctx(), w.org.ID, w.org.OwnerID, quota.DefaultQuotaBytes, &total); err != nil {
		t.Fatal(err)
	}
	w.uses(w.bob, 10000)
	b := refusalOf(t, w.askURL(w.ann, "chat", w.channel.String(), "a.txt", 1))
	if b.Error != "Your organization has used all of its 9.8 KB of storage, so new files cannot be uploaded. Ask an administrator." || b.Scope != "organization" {
		t.Errorf("Q-16: the organization's words: %+v", b)
	}
}

func TestQ18AQuotaOfZeroRefusesEveryChatAndTaskUpload(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 0)
	for _, c := range []struct{ category, ref string }{{"chat", w.channel.String()}, {"tasks", w.task.String()}} {
		b := refusalOf(t, w.askURL(w.ann, c.category, c.ref, "x.txt", 1))
		if !strings.HasPrefix(b.Error, "You have used all 0 bytes of your storage") {
			t.Errorf("Q-18: %s: %q", c.category, b.Error)
		}
	}
}

// Profile pictures and exports count against nobody, so a full person still
// changes their picture.
func TestQ4AFullPersonStillUploadsAProfilePicture(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 0)
	expectCode(t, w.askURL(w.ann, "avatars", w.ann.String(), "me.png", 2048), http.StatusOK)
}
