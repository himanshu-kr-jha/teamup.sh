package drive

// The world every Drive stage 2 test runs in: the test Postgres, a REAL object
// store (the MinIO `make check` and CI start), the real files service signing
// for it, the real quota service, and Drive's own routes next to the generic
// file routes, exactly as cmd/teamup mounts them. Bytes go up and down the way
// a browser sends them, so what is asserted is what a person would get.
//
// Written before the build, from .scratch/drive/spec.md section 2; the names
// the spec does not fix are in .scratch/drive/stage-2-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
)

// The same variables internal/files' object storage tests read; CI sets them
// and its skip guard turns a skip into a failed build.
const envMinIOEndpoint = "TEAMUP_TEST_MINIO_ENDPOINT"

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// multipartThreshold is set low in these tests so a file of a few megabytes
// goes up in parts, as a large one does in production.
const multipartThreshold = 1 << 20

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	files  *files.Service
	core   *minio.Core
	bucket string
	quota  *quota.Service
	svc    *Service
	org    *testsupport.Org
	// Ann and Bob are ordinary members, Cy is a third member who is nobody's
	// anything, and Hal is an administrator holding storage.manage.
	ann, bob, cy, hal uuid.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	endpoint := os.Getenv(envMinIOEndpoint)
	if endpoint == "" {
		t.Skipf("set %s to run the Drive tests against object storage", envMinIOEndpoint)
	}
	access := envOr("TEAMUP_TEST_MINIO_ACCESS_KEY", "minioadmin")
	secret := envOr("TEAMUP_TEST_MINIO_SECRET_KEY", "minioadmin123")
	bucket := envOr("TEAMUP_TEST_MINIO_BUCKET", "teamup-files-test")

	pool := testsupport.DB(t)
	fs := files.NewService(files.Config{
		Endpoint:                endpoint,
		AccessKey:               access,
		SecretKey:               secret,
		Bucket:                  bucket,
		Secure:                  false,
		Region:                  files.DefaultRegion,
		MaxUploadBytes:          64 << 20,
		MultipartThresholdBytes: multipartThreshold,
	})
	fs.SetDB(pool)

	core, err := minio.NewCore(endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(access, secret, ""),
		Secure:       false,
		Region:       files.DefaultRegion,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatalf("connect to %s: %v", endpoint, err)
	}
	ctx := context.Background()
	exists, err := core.BucketExists(ctx, bucket)
	if err != nil {
		t.Fatalf("reach object storage at %s: %v", endpoint, err)
	}
	if !exists {
		if err := core.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: files.DefaultRegion}); err != nil {
			t.Fatalf("create bucket %s: %v", bucket, err)
		}
	}

	q := quota.NewService(pool)
	fs.SetQuota(q)
	svc := NewService(pool, fs, q)
	// The generic multipart routes ask Drive whether the caller may still
	// upload into a Drive upload's folder (spec: "its access check asks
	// internal/drive whether the caller is still an editor of that folder").
	fs.SetDriveAccess(svc)

	w := &world{t: t, pool: pool, files: fs, core: core, bucket: bucket, quota: q, svc: svc}
	w.org = testsupport.SeedOrg(t, pool)
	w.exec(`UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, w.org.OwnerID)
	w.ann = w.person("Ann Archer", "member")
	w.bob = w.person("Bob Baker", "member")
	w.cy = w.person("Cy Cooper", "member")
	w.hal = w.person("Hal Admin", "admin")
	return w
}

func (w *world) ctx() context.Context { return context.Background() }

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (w *world) person(name, role string) uuid.UUID {
	w.t.Helper()
	email := strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "-" + uuid.NewString()[:6] + "@example.test"
	id := testsupport.SeedUser(w.t, w.pool, w.org, email, role)
	w.exec(`UPDATE users SET name = $1 WHERE id = $2`, name, id)
	return id
}

// ── HTTP ─────────────────────────────────────────────────────────────────

// session is what the auth middleware leaves on a request: the organization,
// the person, their roles and, when given, their permissions.
type session struct {
	org   uuid.UUID
	user  uuid.UUID
	role  string
	perms []string
}

func (w *world) as(user uuid.UUID) session {
	s := session{org: w.org.ID, user: user, role: "member"}
	if user == w.hal {
		s.role = "admin"
		s.perms = []string{"storage.manage", "members.manage"}
	}
	if user == w.org.OwnerID {
		s.role = "owner"
		s.perms = []string{"*"}
	}
	return s
}

// gin's mode is a package global: set once, before any test builds a router,
// since MF-1 builds routers from several goroutines at once.
func init() { gin.SetMode(gin.TestMode) }

// router mounts the generic file routes and Drive's, under /api, behind a
// stand-in for the session middleware. A nil session mounts them with no
// session at all, as a request without a cookie reaches them.
func router(fs *files.Service, svc *Service, s *session) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	if s != nil {
		sess := *s
		api.Use(func(c *gin.Context) {
			c.Set("org_id", sess.org.String())
			c.Set("user_id", sess.user.String())
			c.Set("user_roles", []string{sess.role})
			if sess.perms != nil {
				c.Set("user_permissions", sess.perms)
			}
			c.Next()
		})
	}
	files.RegisterRoutes(api, fs)
	RegisterRoutes(api, svc)
	return r
}

func send(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode %v: %v", body, err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// do sends one request as who.
func (w *world) do(who uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	s := w.as(who)
	return send(w.t, router(w.files, w.svc, &s), method, path, body)
}

func expectCode(t *testing.T, rec *httptest.ResponseRecorder, want int, what string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: want %d, got %d: %s", what, want, rec.Code, rec.Body.String())
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return v
}

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var b struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &b)
	return b.Error
}

// ── JSON shapes (see the contract) ───────────────────────────────────────

type itemJSON struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	ParentID      *uuid.UUID `json:"parentId"`
	SizeBytes     int64      `json:"sizeBytes"`
	ContentType   string     `json:"contentType"`
	OwnerName     string     `json:"ownerName"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	UpdatedByName string     `json:"updatedByName"`
	Role          string     `json:"role"`
	Shared        bool       `json:"shared"`
	LinkAccess    string     `json:"linkAccess"`
	TrashedAt     *time.Time `json:"trashedAt"`
	TrashedByName string     `json:"trashedByName"`
	DeletesOn     *time.Time `json:"deletesOn"`
}

type crumb struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type folderJSON struct {
	Folder itemJSON   `json:"folder"`
	Path   []crumb    `json:"path"`
	Role   string     `json:"role"`
	Items  []itemJSON `json:"items"`
}

type spacesJSON struct {
	MyFiles      uuid.UUID `json:"myFiles"`
	Teams        []any     `json:"teams"`
	Organization uuid.UUID `json:"organization"`
}

type multipartJSON struct {
	ID         uuid.UUID `json:"id"`
	TotalBytes int64     `json:"totalBytes"`
	PartSize   int64     `json:"partSize"`
	PartCount  int       `json:"partCount"`
}

type uploadJSON struct {
	UploadID  uuid.UUID         `json:"uploadId"`
	UploadURL string            `json:"uploadUrl"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expiresAt"`
	Multipart *multipartJSON    `json:"multipart"`
}

type linkJSON struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// ── Drive, as the browser uses it ────────────────────────────────────────

func (w *world) root(who uuid.UUID) uuid.UUID {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/spaces", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/spaces")
	return decode[spacesJSON](w.t, rec).MyFiles
}

func (w *world) mkdir(who, parent uuid.UUID, name string) itemJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": parent, "name": name})
	expectCode(w.t, rec, http.StatusCreated, "POST /drive/folders "+name)
	return decode[itemJSON](w.t, rec)
}

func (w *world) list(who, folder uuid.UUID) folderJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/folders/"+folder.String(), nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/folders/"+folder.String())
	return decode[folderJSON](w.t, rec)
}

// names lists what is in a folder, by name.
func (w *world) names(who, folder uuid.UUID) []string {
	w.t.Helper()
	var out []string
	for _, it := range w.list(who, folder).Items {
		out = append(out, it.Name)
	}
	return out
}

func (w *world) ask(who, parent uuid.UUID, name string, size int64) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/uploads", map[string]any{
		"parentId": parent, "filename": name, "size": size, "contentType": contentTypeOf(name),
	})
}

func contentTypeOf(name string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(name), ".pdf"):
		return "application/pdf"
	case strings.HasSuffix(strings.ToLower(name), ".png"):
		return "image/png"
	case strings.HasSuffix(strings.ToLower(name), ".txt"):
		return "text/plain"
	}
	return "application/octet-stream"
}

// put sends bytes to a presigned URL exactly as a browser's PUT does, and
// says what storage answered.
func (w *world) put(rawURL string, headers map[string]string, body []byte) int {
	w.t.Helper()
	req, err := http.NewRequest(http.MethodPut, rawURL, bytes.NewReader(body))
	if err != nil {
		w.t.Fatalf("build PUT: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.ContentLength = int64(len(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatalf("PUT: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (w *world) complete(who, upload uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/uploads/"+upload.String()+"/complete", nil)
}

// upload puts a file into a folder the way the browser does: ask, PUT,
// complete. It answers the recorded item. A file of a kind shown in place
// has to really be that kind, so body's start is made genuine for name, in
// place: the caller's slice holds exactly what was stored.
func (w *world) upload(who, parent uuid.UUID, name string, body []byte) itemJSON {
	w.t.Helper()
	testsupport.MakeGenuine(name, body)
	rec := w.ask(who, parent, name, int64(len(body)))
	expectCode(w.t, rec, http.StatusCreated, "POST /drive/uploads "+name)
	up := decode[uploadJSON](w.t, rec)
	if up.Multipart != nil {
		w.t.Fatalf("a %d-byte file should go up in one PUT", len(body))
	}
	if code := w.put(up.UploadURL, up.Headers, body); code != http.StatusOK {
		w.t.Fatalf("PUT %s: storage answered %d", name, code)
	}
	done := w.complete(who, up.UploadID)
	expectCode(w.t, done, http.StatusCreated, "complete "+name)
	item := decode[itemJSON](w.t, done)
	if item.ID != up.UploadID {
		w.t.Errorf("the item's id is the upload's, fixed when it was asked for: upload %s, item %s", up.UploadID, item.ID)
	}
	return item
}

func bytesOf(n int) []byte { return bytes.Repeat([]byte("d"), n) }

// ── What is stored ───────────────────────────────────────────────────────

func (w *world) keyOf(item uuid.UUID) string {
	w.t.Helper()
	var key *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT object_key FROM drive_items WHERE id = $1`, item).Scan(&key); err != nil {
		w.t.Fatalf("object key of %s: %v", item, err)
	}
	if key == nil {
		return ""
	}
	return *key
}

func (w *world) exists(item uuid.UUID) bool {
	return w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1`, item) == 1
}

// stored says whether object storage still holds key.
func (w *world) stored(key string) bool {
	w.t.Helper()
	_, err := w.core.StatObject(w.ctx(), w.bucket, key, minio.StatObjectOptions{})
	if err == nil {
		return true
	}
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return false
	}
	w.t.Fatalf("stat %s: %v", key, err)
	return false
}

// storeAt puts bytes straight into the bucket, for rows a later stage makes
// (a file somebody else owns inside your folder).
func (w *world) storeAt(key string, body []byte) {
	w.t.Helper()
	if _, err := w.core.PutObject(w.ctx(), w.bucket, key, bytes.NewReader(body), int64(len(body)), "", "", minio.PutObjectOptions{}); err != nil {
		w.t.Fatalf("put %s: %v", key, err)
	}
}

// foreignFile seeds a file owned by owner inside folder, which belongs to
// somebody else's space: what stage 4 makes when an editor of a shared folder
// uploads into it. Returns its id.
func (w *world) foreignFile(folder, owner uuid.UUID, name string, size int) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	key := fmt.Sprintf("org-%s/drive/%s/20261218T000000Z-%s-%s", w.org.ID, id, uuid.NewString()[:12], name)
	w.storeAt(key, testsupport.Genuine(name, size))
	w.exec(`
		INSERT INTO drive_items (id, org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key,
		                         content_type, size_bytes, created_by, updated_by)
		SELECT $1, org_id, space_kind, space_user_id, $2, 'file', $3, $4, $5, 'text/plain', $6, $4, $4
		FROM drive_items WHERE id = $2`, id, folder, name, owner, key, size)
	return id
}

func (w *world) used(who uuid.UUID) int64 {
	w.t.Helper()
	n, err := w.quota.Used(w.ctx(), w.org.ID, who)
	if err != nil {
		w.t.Fatalf("used: %v", err)
	}
	return n
}

func (w *world) me(who uuid.UUID) *quota.Me {
	w.t.Helper()
	m, err := w.quota.Me(w.ctx(), w.org.ID, who)
	if err != nil {
		w.t.Fatalf("me: %v", err)
	}
	return m
}

func (w *world) setQuota(who uuid.UUID, n int64) {
	w.t.Helper()
	if err := w.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, who, quota.ModeCustom, &n); err != nil {
		w.t.Fatalf("set quota: %v", err)
	}
}

// ── Trash ────────────────────────────────────────────────────────────────

func (w *world) trash(who uuid.UUID, ids ...uuid.UUID) *httptest.ResponseRecorder {
	return w.do(who, http.MethodPost, "/api/drive/items/trash", map[string]any{"ids": ids})
}

func (w *world) restore(who uuid.UUID, ids ...uuid.UUID) *httptest.ResponseRecorder {
	return w.do(who, http.MethodPost, "/api/drive/items/restore", map[string]any{"ids": ids})
}

func (w *world) deleteForever(who uuid.UUID, ids ...uuid.UUID) *httptest.ResponseRecorder {
	return w.do(who, http.MethodPost, "/api/drive/items/delete-forever", map[string]any{"ids": ids})
}

func (w *world) trashList(who uuid.UUID) []itemJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/trash", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/trash")
	return decode[struct {
		Items []itemJSON `json:"items"`
	}](w.t, rec).Items
}

func (w *world) move(who uuid.UUID, parent uuid.UUID, ids ...uuid.UUID) *httptest.ResponseRecorder {
	return w.do(who, http.MethodPost, "/api/drive/items/move", map[string]any{"ids": ids, "parentId": parent})
}

func (w *world) rename(who, id uuid.UUID, name string) *httptest.ResponseRecorder {
	return w.do(who, http.MethodPatch, "/api/drive/items/"+id.String(), map[string]any{"name": name})
}

// objectsUnder lists the keys object storage holds under a prefix.
func (w *world) objectsUnder(prefix string) []string {
	w.t.Helper()
	var keys []string
	for o := range w.core.Client.ListObjects(w.ctx(), w.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if o.Err != nil {
			w.t.Fatalf("list %s: %v", prefix, o.Err)
		}
		keys = append(keys, o.Key)
	}
	return keys
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
