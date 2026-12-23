package webmail

// What the writing tests add to the reading tests' world
// (.scratch/mail/stage-4-test-contract.md): drafts, uploads and sends through
// the routes, as the composer makes them, and Drive over the real object
// store for Drive links and Attach from Drive.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/teamup/teamup/internal/drive"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// outside is an address on a domain that is not the organization's: the
// engine relays mail to it, to Mailpit.
func outside(who string) string {
	return who + "-" + uuid.NewString()[:8] + "@outside.test"
}

func (w *world) boxPath(user uuid.UUID) string {
	return "/api/mail/boxes/" + w.box(user).String()
}

// draft saves a new draft as the composer does and answers it.
func (w *world) draft(user uuid.UUID, b DraftBody) Draft {
	w.t.Helper()
	var d Draft
	w.must(http.StatusCreated, user, http.MethodPost, w.boxPath(user)+"/drafts", b, &d)
	return d
}

// send sends a draft and answers the message as it is in Sent.
func (w *world) send(user uuid.UUID, id string) Sent {
	w.t.Helper()
	var s Sent
	w.must(http.StatusOK, user, http.MethodPost, w.boxPath(user)+"/drafts/"+id+"/send", nil, &s)
	return s
}

// write saves a draft and sends it.
func (w *world) write(user uuid.UUID, b DraftBody) Sent {
	w.t.Helper()
	return w.send(user, w.draft(user, b).ID)
}

// upload sends one file to the uploads route as a browser's form does.
func (w *world) upload(user uuid.UUID, a mailtest.Attachment) *httptest.ResponseRecorder {
	w.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", a.Name)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := part.Write(a.Data); err != nil {
		w.t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		w.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, w.boxPath(user)+"/uploads", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	w.router(user, w.svc).ServeHTTP(rec, req)
	return rec
}

// attach uploads a file that has to be taken, and answers it.
func (w *world) attach(user uuid.UUID, a mailtest.Attachment) Attached {
	w.t.Helper()
	rec := w.upload(user, a)
	if rec.Code != http.StatusCreated {
		w.t.Fatalf("upload %s answered %d: %s", a.Name, rec.Code, rec.Body)
	}
	var out Attached
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// inFolder is the subjects of the messages in a folder of a person's
// mailbox, by role, as the engine has them.
func (w *world) inFolder(user uuid.UUID, role string) []mailhost.Email {
	w.t.Helper()
	acc := w.accountID(user)
	folders, err := w.engine.Folders(w.ctx(), acc)
	if err != nil {
		w.t.Fatal(err)
	}
	id := ""
	for _, f := range folders {
		if f.Role == role {
			id = f.ID
		}
	}
	if id == "" {
		w.t.Fatalf("the mailbox has no %s", role)
	}
	ids, err := w.engine.EmailIDs(w.ctx(), acc, map[string]any{"inMailbox": id}, 200)
	if err != nil {
		w.t.Fatal(err)
	}
	heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
	if err != nil {
		w.t.Fatal(err)
	}
	return heads
}

// withSubject is the messages of list whose subject is subject.
func withSubject(list []mailhost.Email, subject string) []mailhost.Email {
	var out []mailhost.Email
	for _, e := range list {
		if e.Subject == subject {
			out = append(out, e)
		}
	}
	return out
}

// setLimits sets the organization's daily cap and attachment limit.
func (w *world) setLimits(dailyCap int, maxAttach int64) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO org_mail_settings (org_id, daily_send_limit, max_attachment_bytes) VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE SET daily_send_limit = $2, max_attachment_bytes = $3`, w.org.ID, dailyCap, maxAttach); err != nil {
		w.t.Fatal(err)
	}
}

// ── Drive ──────────────────────────────────────────────────────────────────

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// siteURL is TeamUp's own address in the tests, which Drive links start with.
const siteURL = "https://teamup.example.test"

// withDrive wires Drive, over the real object store, into the service.
func (w *world) withDrive() *drive.Service {
	w.t.Helper()
	endpoint := os.Getenv("TEAMUP_TEST_MINIO_ENDPOINT")
	if endpoint == "" {
		w.t.Skip("set TEAMUP_TEST_MINIO_ENDPOINT to run the Drive tests against object storage")
	}
	access := envOr("TEAMUP_TEST_MINIO_ACCESS_KEY", "minioadmin")
	secret := envOr("TEAMUP_TEST_MINIO_SECRET_KEY", "minioadmin123")
	bucket := envOr("TEAMUP_TEST_MINIO_BUCKET", "teamup-files-test")
	fs := files.NewService(files.Config{
		Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: bucket,
		Region: files.DefaultRegion, MaxUploadBytes: 64 << 20, MultipartThresholdBytes: 32 << 20,
	})
	fs.SetDB(w.pool)
	core, err := minio.NewCore(endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(access, secret, ""), Region: files.DefaultRegion, BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx := context.Background()
	if ok, err := core.BucketExists(ctx, bucket); err != nil {
		w.t.Fatalf("reach object storage at %s: %v", endpoint, err)
	} else if !ok {
		if err := core.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: files.DefaultRegion}); err != nil {
			w.t.Fatal(err)
		}
	}
	q := quota.NewService(w.pool)
	fs.SetQuota(q)
	d := drive.NewService(w.pool, fs, q)
	fs.SetDriveAccess(d)
	w.svc.SetDrive(d, siteURL)
	return d
}

// driveFile puts a file into a person's My files the way the browser does
// (ask, PUT the bytes, complete), and answers its id.
func (w *world) driveFile(d *drive.Service, user uuid.UUID, name string, data []byte) uuid.UUID {
	w.t.Helper()
	ctx := w.ctx()
	spaces, err := d.Spaces(ctx, w.org.ID, user)
	if err != nil {
		w.t.Fatal(err)
	}
	up, err := d.AskUpload(ctx, w.org.ID, user, spaces.MyFiles, name, int64(len(data)), "application/octet-stream")
	if err != nil {
		w.t.Fatalf("ask to upload %s: %v", name, err)
	}
	req, err := http.NewRequest(http.MethodPut, up.UploadURL, bytes.NewReader(data))
	if err != nil {
		w.t.Fatal(err)
	}
	for k, v := range up.Headers {
		req.Header.Set(k, v)
	}
	req.ContentLength = int64(len(data))
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		w.t.Fatalf("PUT %s: %v", name, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		w.t.Fatalf("PUT %s: storage answered %d", name, resp.StatusCode)
	}
	item, err := d.CompleteUpload(ctx, w.org.ID, user, up.UploadID)
	if err != nil {
		w.t.Fatalf("complete %s: %v", name, err)
	}
	return item.ID
}

// bodyOf is the whole text of a message as the engine has it, headers and
// all.
func (w *world) bodyOf(user uuid.UUID, e mailhost.Email) string {
	w.t.Helper()
	blob, err := w.engine.Download(w.ctx(), w.accountID(user), e.BlobID, "message.eml", "message/rfc822")
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = blob.Body.Close() }()
	raw, err := io.ReadAll(blob.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(raw)
}
