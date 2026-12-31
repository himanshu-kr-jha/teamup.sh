package calls

// AV-8 and AV-11 for meeting files (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md), through the real files service
// and object storage: a file carrying a virus is refused at send with the
// sentence, its bytes gone, one count kept, and no message posted; while the
// scanner does not answer the send is refused with words, the file kept, and
// the same send works once it answers; and what is sent is a checked copy
// that the upload's URL can no longer write to.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// realFiles is the meeting's files kept in the real object store by the real
// files service, scanning with a Fake.
type realFiles struct {
	*filesEnv
	files *files.Service
	core  *minio.Core
	fake  *virusscantest.Fake
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func newRealFiles(t *testing.T) *realFiles {
	t.Helper()
	endpoint := os.Getenv("TEAMUP_TEST_MINIO_ENDPOINT")
	if endpoint == "" {
		t.Skip("set TEAMUP_TEST_MINIO_ENDPOINT to run the meeting file tests against object storage")
	}
	access := envOrDefault("TEAMUP_TEST_MINIO_ACCESS_KEY", "minioadmin")
	secret := envOrDefault("TEAMUP_TEST_MINIO_SECRET_KEY", "minioadmin123")
	bucket := envOrDefault("TEAMUP_TEST_MINIO_BUCKET", "teamup-files-test")
	f := newFilesEnv(t)
	fs := files.NewService(files.Config{Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: bucket, Region: files.DefaultRegion})
	fs.SetDB(f.pool)
	fake := &virusscantest.Fake{}
	fs.SetScanner(fake, 0)
	f.svc.SetMeetingFileStore(fs)
	core, err := minio.NewCore(endpoint, &minio.Options{Creds: credentials.NewStaticV4(access, secret, ""), Region: files.DefaultRegion, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ok, err := core.BucketExists(ctx, bucket); err != nil {
		t.Fatal(err)
	} else if !ok {
		if err := core.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: files.DefaultRegion}); err != nil {
			t.Fatal(err)
		}
	}
	return &realFiles{filesEnv: f, files: fs, core: core, fake: fake}
}

// put sends a prepared file's bytes as the page does.
func (r *realFiles) put(t *testing.T, p preparedFile, body []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, p.UploadURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	req.ContentLength = int64(len(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: storage answered %d", resp.StatusCode)
	}
}

func (r *realFiles) keyOf(t *testing.T, id string) string {
	t.Helper()
	var key string
	if err := r.pool.QueryRow(context.Background(), `SELECT object_key FROM call_message_files WHERE id = $1`, id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return key
}

func (r *realFiles) stored(key string) bool {
	_, err := r.core.StatObject(context.Background(), envOrDefault("TEAMUP_TEST_MINIO_BUCKET", "teamup-files-test"), key, minio.StatObjectOptions{})
	return err == nil
}

func meetingMessages(t *testing.T, f *filesEnv) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_messages WHERE call_id = $1`, f.call.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// cleanPNG is a clean file the same length as the EICAR picture.
func cleanPNG() []byte {
	png := virusscantest.EICARPNG()
	out := append([]byte{}, png...)
	copy(out[len(out)-len(virusscantest.EICAR()):], bytes.Repeat([]byte("c"), len(virusscantest.EICAR())))
	return out
}

func TestMeetingFileWithVirusRefused(t *testing.T) {
	r := newRealFiles(t)
	olga := r.as(t, r.org, "member")
	data := virusscantest.EICARPNG()

	bad := prepare(t, doJSON(t, olga, http.MethodPost, r.filesPath, fileBody("eicar.png", "image/png", int64(len(data)))))
	staging := r.keyOf(t, bad.ID)
	r.put(t, bad, data)

	w := doJSON(t, olga, http.MethodPost, r.chatPath, sendBody("look", bad.ID))
	wantCode(t, w, http.StatusUnprocessableEntity)
	var refusal struct{ Error, Code, Filename string }
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	want := "eicar.png carries a virus (" + virusscantest.Signature + ") and was not added."
	if refusal.Error != want || refusal.Code != "INFECTED" || refusal.Filename != "eicar.png" {
		t.Errorf("the refusal: %s", w.Body.String())
	}
	if r.stored(staging) {
		t.Error("the file's bytes are gone from storage")
	}
	if n := meetingMessages(t, r.filesEnv); n != 0 {
		t.Errorf("no message is posted: %d", n)
	}
	var rows, blocks int
	if err := r.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_message_files WHERE id = $1`, bad.ID).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("no row is kept: %d (%v)", rows, err)
	}
	if err := r.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM virus_blocks WHERE org_id = $1 AND source = 'meeting' AND signature = $2`,
		r.lkEnv.org.ID, virusscantest.Signature).Scan(&blocks); err != nil || blocks != 1 {
		t.Errorf("one count under meeting: %d (%v)", blocks, err)
	}
}

func TestMeetingFileWhileScannerDown(t *testing.T) {
	r := newRealFiles(t)
	olga := r.as(t, r.org, "member")
	data := cleanPNG()

	p := prepare(t, doJSON(t, olga, http.MethodPost, r.filesPath, fileBody("plan.png", "image/png", int64(len(data)))))
	staging := r.keyOf(t, p.ID)
	r.put(t, p, data)
	r.fake.Down(true)

	w := doJSON(t, olga, http.MethodPost, r.chatPath, sendBody("plan", p.ID))
	wantCode(t, w, http.StatusServiceUnavailable)
	var refusal struct{ Error, Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	if refusal.Error != "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes." || refusal.Code != "SCANNER_UNAVAILABLE" {
		t.Errorf("the refusal: %s", w.Body.String())
	}
	if !r.stored(staging) {
		t.Error("the bytes stay for a retry")
	}
	if n := meetingMessages(t, r.filesEnv); n != 0 {
		t.Errorf("no message is posted: %d", n)
	}

	r.fake.Down(false)
	w = doJSON(t, olga, http.MethodPost, r.chatPath, sendBody("plan", p.ID))
	wantCode(t, w, http.StatusCreated)
	var scan *string
	if err := r.pool.QueryRow(context.Background(), `SELECT scan FROM call_message_files WHERE id = $1`, p.ID).Scan(&scan); err != nil || scan == nil || *scan != "clean" {
		t.Errorf("sent once the scanner answers, marked clean: %v (%v)", scan, err)
	}
	var sent ChatMessage
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if len(sent.Files) != 1 || sent.Files[0].Scan == nil || *sent.Files[0].Scan != "clean" {
		t.Errorf("the page is told the mark: %+v", sent.Files)
	}
}

// What a meeting's message carries is a checked copy: the upload's URL put
// again after the send writes to nothing anybody opens.
func TestMeetingFileOverwriteAfterSend(t *testing.T) {
	r := newRealFiles(t)
	olga := r.as(t, r.org, "member")
	clean := cleanPNG()

	p := prepare(t, doJSON(t, olga, http.MethodPost, r.filesPath, fileBody("photo.png", "image/png", int64(len(clean)))))
	staging := r.keyOf(t, p.ID)
	r.put(t, p, clean)
	wantCode(t, doJSON(t, olga, http.MethodPost, r.chatPath, sendBody("look", p.ID)), http.StatusCreated)
	if key := r.keyOf(t, p.ID); key == staging {
		t.Fatalf("the sent file holds a checked copy, not the staging key %q", staging)
	}
	if r.stored(staging) {
		t.Error("the staging bytes go once the file is checked")
	}

	r.put(t, p, virusscantest.EICARPNG())
	link, code := fileLink(t, olga, r.filesPath+"/"+p.ID)
	if code != http.StatusOK {
		t.Fatalf("a link to the sent file: %d", code)
	}
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(got, clean) {
		t.Errorf("the sent file gives the bytes that were scanned: %q", got)
	}
}
