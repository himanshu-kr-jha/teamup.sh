package files

// AV-7, AV-10, AV-11, AV-12 and AV-18: virus scanning of chat and task files
// (.scratch/mail/spec.md, section 11, "Files: after the bytes land, before
// anybody else can reach them"; .scratch/mail/stage-11-test-contract.md).
// Against the real MinIO; objects and counts are read from MinIO and the
// database directly. TestChatFileWithVirusRefused uses the real clamd, the
// rest virusscantest.Fake.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	"github.com/teamup/teamup/internal/virusscan"
)

const (
	infectedSentence   = "eicar.png carries a virus (" + virusscantest.Signature + ") and was not added."
	unavailableWording = "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."
)

type virusWorld struct {
	t       *testing.T
	svc     *Service
	core    *minio.Core
	pool    *pgxpool.Pool
	fake    *virusscantest.Fake
	org     *testsupport.Org
	bob     uuid.UUID
	channel uuid.UUID
	task    uuid.UUID
}

// newVirusWorld is an organization with its owner and Bob in a channel, a
// task, and the files service scanning with scanner (the Fake when nil).
func newVirusWorld(t *testing.T, scanner virusscan.Scanner) *virusWorld {
	t.Helper()
	svc, core := liveService(t)
	w := &virusWorld{t: t, svc: svc, core: core, pool: svc.db, fake: &virusscantest.Fake{}}
	if scanner == nil {
		scanner = w.fake
	}
	svc.SetScanner(scanner, 0)
	w.org = testsupport.SeedOrg(t, w.pool)
	w.bob = testsupport.SeedUser(t, w.pool, w.org, "bob-"+uuid.NewString()[:6]+"@example.test", "member")
	w.channel = testsupport.SeedChannel(t, w.pool, w.org, "general", w.org.OwnerID, w.bob)
	w.task = uuid.New()
	if _, err := w.pool.Exec(context.Background(), `INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, created_at)
		VALUES ($1, $2, $3, 'Task', 'todo', 'medium', NOW())`, w.task, w.org.ID, w.org.OwnerID); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *virusWorld) as(user uuid.UUID) *gin.Engine {
	return signedIn(w.svc, w.org.ID, user, "member")
}

func (w *virusWorld) ref(category string) string {
	if category == "tasks" {
		return w.task.String()
	}
	return w.channel.String()
}

// upload asks for a URL as the browser does and puts data there; it answers
// the key, never recorded.
func (w *virusWorld) upload(who uuid.UUID, category, name string, data []byte) string {
	w.t.Helper()
	rec := send(w.t, w.as(who), http.MethodPost, "/api/files/upload-url", map[string]any{
		"category": category, "refId": w.ref(category), "filename": name, "contentType": "application/octet-stream", "size": len(data),
	})
	expectCode(w.t, rec, http.StatusOK)
	var resp UploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if code, body := putPart(w.t, resp.UploadURL, data); code != http.StatusOK {
		w.t.Fatalf("PUT %s: %d %s", name, code, body)
	}
	w.t.Cleanup(func() {
		_ = w.core.RemoveObject(context.Background(), w.svc.bucketName, resp.ObjectKey, minio.RemoveObjectOptions{})
	})
	return resp.ObjectKey
}

func (w *virusWorld) record(who uuid.UUID, category, key, name string, size int) *httptest.ResponseRecorder {
	return send(w.t, w.as(who), http.MethodPost, "/api/files/record", map[string]any{
		"category": category, "refId": w.ref(category), "objectKey": key, "filename": name, "contentType": "image/png", "size": size,
	})
}

func (w *virusWorld) inStorage(key string) bool {
	_, err := w.core.StatObject(context.Background(), w.svc.bucketName, key, minio.StatObjectOptions{})
	return err == nil
}

func (w *virusWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// recordedKey is the key the file put at key was recorded under: the
// checked copy beside it (its folder, 20 random characters, a dash, its
// name), or key itself for a row written as it is.
func (w *virusWorld) recordedKey(key string) string {
	w.t.Helper()
	dir, base := path.Split(key)
	var got string
	if err := w.pool.QueryRow(context.Background(), `
		SELECT object_key FROM attachments WHERE object_key = $1 OR object_key LIKE $2 ORDER BY created_at DESC LIMIT 1`,
		key, dir+strings.Repeat("_", 20)+"-"+base).Scan(&got); err != nil {
		w.t.Fatalf("the recorded key of %s: %v", key, err)
	}
	return got
}

// scanOf is the scan mark of the file put at key, as recorded.
func (w *virusWorld) scanOf(key string) *string {
	w.t.Helper()
	var scan *string
	if err := w.pool.QueryRow(context.Background(), `SELECT scan FROM attachments WHERE object_key = $1`, w.recordedKey(key)).Scan(&scan); err != nil {
		w.t.Fatalf("read the scan of %s: %v", key, err)
	}
	return scan
}

type virusRefusal struct {
	Error, Code, Filename string
}

func virusRefusalOf(t *testing.T, rec *httptest.ResponseRecorder, status int) virusRefusal {
	t.Helper()
	expectCode(t, rec, status)
	var r virusRefusal
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

// blocks is the organization's virus_blocks rows, as source/signature.
func (w *virusWorld) blocks() []string {
	w.t.Helper()
	rows, err := w.pool.Query(context.Background(), `SELECT source, COALESCE(signature, '') FROM virus_blocks WHERE org_id = $1 ORDER BY id`, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var src, sig string
		if err := rows.Scan(&src, &sig); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, src+"/"+sig)
	}
	return out
}

func wantMark(t *testing.T, what string, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: scan %v, want %q", what, got, want)
	}
}

// AV-7, through the single upload, with the real clamd: refused with the
// sentence, the object gone from MinIO, no row, one count; a task's the same.
func TestChatFileWithVirusRefused(t *testing.T) {
	w := newVirusWorld(t, virusscantest.Clamd(t))
	png := virusscantest.EICARPNG()

	key := w.upload(w.org.OwnerID, "chat", "eicar.png", png)
	r := virusRefusalOf(t, w.record(w.org.OwnerID, "chat", key, "eicar.png", len(png)), http.StatusUnprocessableEntity)
	if r.Error != infectedSentence || r.Code != "INFECTED" || r.Filename != "eicar.png" {
		t.Errorf("the refusal: %+v", r)
	}
	if w.inStorage(key) {
		t.Error("the object is gone from MinIO")
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, key); n != 0 {
		t.Errorf("no attachments row: %d", n)
	}

	taskKey := w.upload(w.org.OwnerID, "tasks", "eicar.png", png)
	r = virusRefusalOf(t, w.record(w.org.OwnerID, "tasks", taskKey, "eicar.png", len(png)), http.StatusUnprocessableEntity)
	if r.Error != infectedSentence || r.Code != "INFECTED" {
		t.Errorf("a task's refusal: %+v", r)
	}
	if w.inStorage(taskKey) || w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, taskKey) != 0 {
		t.Error("a task's file is gone too, with no row")
	}
	got := w.blocks()
	want := []string{"chat/" + virusscantest.Signature, "tasks/" + virusscantest.Signature}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("one count each, by source and signature: %v, want %v", got, want)
	}
}

// startMultipart starts a resumable upload of data and puts every part.
func (w *virusWorld) startMultipart(who uuid.UUID, name string, data []byte) MultipartUpload {
	w.t.Helper()
	r := w.as(who)
	rec := send(w.t, r, http.MethodPost, "/api/files/multipart", map[string]any{
		"category": "chat", "refId": w.channel.String(), "filename": name, "contentType": "image/png", "size": len(data),
	})
	expectCode(w.t, rec, http.StatusCreated)
	var up MultipartUpload
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	rec = send(w.t, r, http.MethodPost, "/api/files/multipart/"+up.ID.String()+"/parts", map[string]any{"partNumbers": []int{}})
	expectCode(w.t, rec, http.StatusOK)
	var parts struct{ Parts []PartURL }
	_ = json.Unmarshal(rec.Body.Bytes(), &parts)
	for _, p := range parts.Parts {
		start := int64(p.PartNumber-1) * up.PartSize
		if code, body := putPart(w.t, p.URL, data[start:start+p.ContentLength]); code != http.StatusOK {
			w.t.Fatalf("PUT part %d: %d %s", p.PartNumber, code, body)
		}
	}
	w.t.Cleanup(func() {
		_ = w.core.RemoveObject(context.Background(), w.svc.bucketName, up.ObjectKey, minio.RemoveObjectOptions{})
	})
	return up
}

func (w *virusWorld) complete(who uuid.UUID, id uuid.UUID) *httptest.ResponseRecorder {
	return send(w.t, w.as(who), http.MethodPost, "/api/files/multipart/"+id.String()+"/complete", nil)
}

// AV-7 through multipart: the same refusal, the upload record gone too.
func TestMultipartFileWithVirusRefused(t *testing.T) {
	w := newVirusWorld(t, nil)
	data := append(virusscantest.EICARPNG(), bytes.Repeat([]byte{0}, 64<<10)...)
	up := w.startMultipart(w.org.OwnerID, "eicar.png", data)

	r := virusRefusalOf(t, w.complete(w.org.OwnerID, up.ID), http.StatusUnprocessableEntity)
	if r.Error != infectedSentence || r.Code != "INFECTED" {
		t.Errorf("the refusal: %+v", r)
	}
	if w.inStorage(up.ObjectKey) {
		t.Error("the assembled object is gone from MinIO")
	}
	if n := w.count(`SELECT COUNT(*) FROM multipart_uploads WHERE id = $1`, up.ID); n != 0 {
		t.Errorf("the multipart_uploads row is gone: %d", n)
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, up.ObjectKey); n != 0 {
		t.Errorf("no attachments row: %d", n)
	}
	if got := w.blocks(); fmt.Sprint(got) != fmt.Sprint([]string{"chat/" + virusscantest.Signature}) {
		t.Errorf("one count: %v", got)
	}
}

// AV-7: a clean file is recorded with scan clean, in the row and the answer.
func TestCleanFileMarkedClean(t *testing.T) {
	w := newVirusWorld(t, nil)
	data := pngWith(" not a virus, just bytes")
	key := w.upload(w.org.OwnerID, "chat", "fine.png", data)
	rec := w.record(w.org.OwnerID, "chat", key, "fine.png", len(data))
	expectCode(t, rec, http.StatusCreated)
	var a Attachment
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	wantMark(t, "the answer", a.Scan, "clean")
	wantMark(t, "the row", w.scanOf(key), "clean")
	if w.fake.Streams() != 1 || w.fake.Bytes() != int64(len(data)) {
		t.Errorf("the whole file was scanned once: %d streams, %d bytes", w.fake.Streams(), w.fake.Bytes())
	}
	if len(w.blocks()) != 0 {
		t.Error("nothing is counted for a clean file")
	}
}

// AV-7: a count holds where it came from and the signature, never a name, a
// key or a person.
func TestBlockCountsNothingPersonal(t *testing.T) {
	pool := testsupport.DB(t)
	rows, err := pool.Query(context.Background(), `
		SELECT column_name FROM information_schema.columns
		WHERE table_name = 'virus_blocks' ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		cols = append(cols, c)
	}
	if fmt.Sprint(cols) != fmt.Sprint([]string{"id", "org_id", "source", "signature", "created_at"}) {
		t.Errorf("virus_blocks holds only these columns: %v", cols)
	}
}

func (w *virusWorld) downloadURL(who uuid.UUID, key string) *httptest.ResponseRecorder {
	return send(w.t, w.as(who), http.MethodGet, "/api/files/download-url?objectKey="+key+"&filename=f.png", nil)
}

// AV-10: bytes put under a key and never recorded reach nobody, the uploader
// included.
func TestUnrecordedKeyNotDownloadable(t *testing.T) {
	w := newVirusWorld(t, nil)
	key := w.upload(w.org.OwnerID, "chat", "secret.png", pngWith("not recorded"))
	for _, who := range []uuid.UUID{w.org.OwnerID, w.bob} {
		if rec := w.downloadURL(who, key); rec.Code != http.StatusNotFound {
			t.Errorf("an unrecorded key answers 404 to %s: %d %s", who, rec.Code, rec.Body.String())
		}
	}
	taskKey := w.upload(w.org.OwnerID, "tasks", "secret.png", pngWith("not recorded"))
	if rec := w.downloadURL(w.bob, taskKey); rec.Code != http.StatusNotFound {
		t.Errorf("a task's unrecorded key answers 404: %d", rec.Code)
	}
}

// AV-10: recorded and task files download as before; a removed
// file is still "File removed by the sender".
func TestRecordedFilesStillDownload(t *testing.T) {
	w := newVirusWorld(t, nil)
	ctx := context.Background()
	data := pngWith("recorded")
	key := w.upload(w.org.OwnerID, "chat", "photo.png", data)
	expectCode(t, w.record(w.org.OwnerID, "chat", key, "photo.png", len(data)), http.StatusCreated)
	for _, who := range []uuid.UUID{w.org.OwnerID, w.bob} {
		expectCode(t, w.downloadURL(who, w.recordedKey(key)), http.StatusOK)
	}

	// A forwarded file, through chat's own forward, is in internal/drive's
	// TestForwardedFileStillDownloads, where chat is wired in.

	taskKey := w.upload(w.org.OwnerID, "tasks", "plan.png", data)
	expectCode(t, w.record(w.org.OwnerID, "tasks", taskKey, "plan.png", len(data)), http.StatusCreated)
	expectCode(t, w.downloadURL(w.bob, w.recordedKey(taskKey)), http.StatusOK)

	recorded := w.recordedKey(key)
	if _, err := w.pool.Exec(ctx, `UPDATE attachments SET removed_at = NOW() WHERE object_key = $1`, recorded); err != nil {
		t.Fatal(err)
	}
	rec := w.downloadURL(w.bob, recorded)
	expectCode(t, rec, http.StatusNotFound)
	var body struct{ Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error != ErrFileRemoved.Message {
		t.Errorf("a removed file says so: %q", body.Error)
	}
}

// AV-11: with the scanner down, the single record and the multipart
// completion answer 503 with the sentence and keep the bytes and the record.
func TestScannerDownRefusesUploads(t *testing.T) {
	w := newVirusWorld(t, nil)
	w.fake.Down(true)
	data := pngWith("waiting")

	key := w.upload(w.org.OwnerID, "chat", "wait.png", data)
	r := virusRefusalOf(t, w.record(w.org.OwnerID, "chat", key, "wait.png", len(data)), http.StatusServiceUnavailable)
	if r.Error != unavailableWording || r.Code != "SCANNER_UNAVAILABLE" {
		t.Errorf("the single record's refusal: %+v", r)
	}
	if !w.inStorage(key) || w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, key) != 0 {
		t.Error("the object stays, with no row")
	}
	if rec := w.downloadURL(w.org.OwnerID, key); rec.Code != http.StatusNotFound {
		t.Errorf("and nobody can download it meanwhile: %d", rec.Code)
	}

	up := w.startMultipart(w.org.OwnerID, "wait.png", append(data, bytes.Repeat([]byte{1}, 4096)...))
	r = virusRefusalOf(t, w.complete(w.org.OwnerID, up.ID), http.StatusServiceUnavailable)
	if r.Error != unavailableWording || r.Code != "SCANNER_UNAVAILABLE" {
		t.Errorf("the multipart refusal: %+v", r)
	}
	if !w.inStorage(up.ObjectKey) {
		t.Error("the assembled object stays")
	}
	if n := w.count(`SELECT COUNT(*) FROM multipart_uploads WHERE id = $1 AND completed_at IS NULL`, up.ID); n != 1 {
		t.Errorf("the upload record stays: %d", n)
	}
	if len(w.blocks()) != 0 {
		t.Error("nothing is counted")
	}
}

// AV-11: once the scanner answers, the same completions finish, marked clean.
func TestRetryAfterScannerReturns(t *testing.T) {
	w := newVirusWorld(t, nil)
	w.fake.Down(true)
	data := pngWith("retry")
	key := w.upload(w.org.OwnerID, "chat", "retry.png", data)
	expectCode(t, w.record(w.org.OwnerID, "chat", key, "retry.png", len(data)), http.StatusServiceUnavailable)
	up := w.startMultipart(w.org.OwnerID, "retry.png", append(data, bytes.Repeat([]byte{2}, 4096)...))
	expectCode(t, w.complete(w.org.OwnerID, up.ID), http.StatusServiceUnavailable)

	w.fake.Down(false)
	expectCode(t, w.record(w.org.OwnerID, "chat", key, "retry.png", len(data)), http.StatusCreated)
	wantMark(t, "the single upload", w.scanOf(key), "clean")
	rec := w.complete(w.org.OwnerID, up.ID)
	expectCode(t, rec, http.StatusCreated)
	var done Attachment
	_ = json.Unmarshal(rec.Body.Bytes(), &done)
	wantMark(t, "the multipart upload", done.Scan, "clean")
	wantMark(t, "its row", w.scanOf(up.ObjectKey), "clean")
	if n := w.count(`SELECT COUNT(*) FROM multipart_uploads WHERE id = $1 AND completed_at IS NOT NULL`, up.ID); n != 1 {
		t.Errorf("the upload is complete: %d", n)
	}
	expectCode(t, w.downloadURL(w.bob, done.ObjectKey), http.StatusOK)
}

// AV-12: a file over the scan limit is stored too_large without being sent
// to the scanner.
func TestTooLargeFileMarked(t *testing.T) {
	w := newVirusWorld(t, nil)
	w.svc.SetScanner(w.fake, 1<<20)
	data := append(pngWith(""), bytes.Repeat([]byte{3}, 2<<20)...)
	key := w.upload(w.org.OwnerID, "chat", "big.png", data)
	rec := w.record(w.org.OwnerID, "chat", key, "big.png", len(data))
	expectCode(t, rec, http.StatusCreated)
	wantMark(t, "a 2 MiB file over a 1 MiB limit", w.scanOf(key), "too_large")
	if w.fake.Streams() != 0 || w.fake.Bytes() != 0 {
		t.Errorf("the scanner was given nothing: %d streams, %d bytes", w.fake.Streams(), w.fake.Bytes())
	}
}

// AV-12: with no scanner on the server, files are stored off.
func TestScannerOffFileMarked(t *testing.T) {
	w := newVirusWorld(t, virusscan.Off)
	data := pngWith("unscanned")
	key := w.upload(w.org.OwnerID, "chat", "off.png", data)
	rec := w.record(w.org.OwnerID, "chat", key, "off.png", len(data))
	expectCode(t, rec, http.StatusCreated)
	wantMark(t, "a file stored with the scanner off", w.scanOf(key), "off")
	var a Attachment
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	wantMark(t, "the answer", a.Scan, "off")
}

// AV-18: a file recorded before stage 11 (scan NULL) is downloaded and
// copied elsewhere without being scanned, and keeps NULL.
func TestOldFilesNotScanned(t *testing.T) {
	w := newVirusWorld(t, nil)
	ctx := context.Background()
	data := virusscantest.EICARPNG()
	key := w.upload(w.org.OwnerID, "chat", "old.png", data)
	if _, err := w.pool.Exec(ctx, `INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'chat', $3, $4, 'old.png', 'image/png', $5)`, w.org.ID, w.org.OwnerID, w.channel.String(), key, len(data)); err != nil {
		t.Fatal(err)
	}
	expectCode(t, w.downloadURL(w.bob, key), http.StatusOK)

	// Copied onto a task, as Drive and chat copy a file: it keeps its mark.
	copyKey := w.svc.AttachmentObjectKey(w.org.ID, "tasks", w.task.String(), "old.png")
	if err := w.svc.CopyObject(ctx, key, copyKey); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.core.RemoveObject(ctx, w.svc.bucketName, copyKey, minio.RemoveObjectOptions{}) })
	a, err := w.svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: w.org.ID, UploadedBy: w.org.OwnerID, Category: "tasks", RefID: w.task.String(),
		ObjectKey: copyKey, Filename: "old.png", ContentType: "image/png", SizeBytes: int64(len(data)),
		Copy: true,
	})
	if err != nil {
		t.Fatalf("record a copy of an old file: %v", err)
	}
	if a.Scan != nil || w.scanOf(copyKey) != nil || w.scanOf(key) != nil {
		t.Errorf("both keep scan NULL: %v %v %v", a.Scan, w.scanOf(copyKey), w.scanOf(key))
	}
	if w.fake.Streams() != 0 {
		t.Errorf("nothing was scanned: %d", w.fake.Streams())
	}
}

// A client cannot claim its file is a copy: the fields are not read from
// the request.
func TestRecordCannotSkipTheScan(t *testing.T) {
	w := newVirusWorld(t, nil)
	png := virusscantest.EICARPNG()
	key := w.upload(w.org.OwnerID, "chat", "eicar.png", png)
	rec := send(t, w.as(w.org.OwnerID), http.MethodPost, "/api/files/record", map[string]any{
		"category": "chat", "refId": w.channel.String(), "objectKey": key, "filename": "eicar.png",
		"contentType": "image/png", "size": len(png), "copy": true, "Copy": true, "mark": "clean", "Mark": "clean",
	})
	if r := virusRefusalOf(t, rec, http.StatusUnprocessableEntity); r.Code != "INFECTED" {
		t.Errorf("still scanned and refused: %+v", r)
	}
}

// pngWith is a clean file that really starts as a PNG (the header of
// EICARPNG without the string), then rest.
func pngWith(rest string) []byte {
	png := virusscantest.EICARPNG()
	head := png[:len(png)-len(virusscantest.EICAR())]
	return append(append([]byte{}, head...), rest...)
}

// failingScanner answers every scan with err, as clamd does for a stream too
// large for it, a stream that could not be read whole, or something odd.
type failingScanner struct{ err error }

func (f failingScanner) Scan(_ context.Context, r io.Reader, _ int64) (virusscan.Verdict, error) {
	_, _ = io.Copy(io.Discard, r)
	return virusscan.Verdict{}, f.err
}
func (f failingScanner) Ping(context.Context) error { return f.err }
func (f failingScanner) Version(context.Context) (virusscan.Version, error) {
	return virusscan.Version{}, f.err
}

// No scan that gives no verdict is taken as clean: clamd's size limit marks
// the file too_large, as TeamUp's own limit does; a stored copy that could
// not be read whole is storage trouble, retried; anything else is the
// scanner down.
func TestScanFailuresAreNeverClean(t *testing.T) {
	w := newVirusWorld(t, nil)
	data := pngWith("limits")

	w.svc.SetScanner(failingScanner{fmt.Errorf("%w: INSTREAM size limit exceeded", virusscan.ErrTooLarge)}, 0)
	key := w.upload(w.org.OwnerID, "chat", "big.png", data)
	expectCode(t, w.record(w.org.OwnerID, "chat", key, "big.png", len(data)), http.StatusCreated)
	wantMark(t, "a file clamd would not take", w.scanOf(key), "too_large")

	// The copy, measured at its size, not read whole is storage trouble: the
	// same completion is asked for again, the staging bytes kept.
	w.svc.SetScanner(failingScanner{fmt.Errorf("%w: read 3 of 9 bytes", virusscan.ErrUnreadable)}, 0)
	key = w.upload(w.org.OwnerID, "chat", "torn.png", data)
	if r := virusRefusalOf(t, w.record(w.org.OwnerID, "chat", key, "torn.png", len(data)), http.StatusServiceUnavailable); r.Code != "SCANNER_UNAVAILABLE" ||
		r.Error != "torn.png could not be checked just now. Try again in a moment." {
		t.Errorf("a storage read that failed is retried, in words of its own: %+v", r)
	}
	if !w.inStorage(key) || w.count(`SELECT COUNT(*) FROM attachments WHERE object_key LIKE $1`, "%torn.png") != 0 {
		t.Error("its staging bytes stay, and nothing is recorded")
	}

	w.svc.SetScanner(failingScanner{errors.New("something odd")}, 0)
	key = w.upload(w.org.OwnerID, "chat", "odd.png", data)
	if r := virusRefusalOf(t, w.record(w.org.OwnerID, "chat", key, "odd.png", len(data)), http.StatusServiceUnavailable); r.Code != "SCANNER_UNAVAILABLE" {
		t.Errorf("an error it does not know is the scanner down: %+v", r)
	}
	if len(w.blocks()) != 0 {
		t.Error("nothing is counted")
	}
}
