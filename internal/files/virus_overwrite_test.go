package files

// The overwrite after a scan (.scratch/mail/spec.md, section 11, "Files:
// what is recorded is a checked copy"): a presigned PUT stays valid for
// minutes and signs only the length, so whoever was given one can put other
// bytes under its key after the file was checked. What is recorded is a copy
// under a key no URL was ever given for, and a key a row holds is never
// touched by anybody but its uploader.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"testing"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// uploadURL asks for a URL as the browser does, puts data there, and answers
// the URL too, which stays valid after the file is recorded.
func (w *virusWorld) uploadURL(who uuid.UUID, name string, data []byte) UploadResponse {
	w.t.Helper()
	rec := send(w.t, w.as(who), http.MethodPost, "/api/files/upload-url", map[string]any{
		"category": "chat", "refId": w.channel.String(), "filename": name, "contentType": "image/png", "size": len(data),
	})
	expectCode(w.t, rec, http.StatusOK)
	var up UploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	if code, body := putPart(w.t, up.UploadURL, data); code != http.StatusOK {
		w.t.Fatalf("PUT %s: %d %s", name, code, body)
	}
	w.t.Cleanup(func() {
		_ = w.core.RemoveObject(context.Background(), w.svc.bucketName, up.ObjectKey, minio.RemoveObjectOptions{})
	})
	return up
}

// fetch downloads a recorded file as somebody opening it does, through
// /files/download-url and the link it gives.
func (w *virusWorld) fetch(who uuid.UUID, key string) []byte {
	w.t.Helper()
	rec := w.downloadURL(who, key)
	expectCode(w.t, rec, http.StatusOK)
	var link struct {
		DownloadURL string `json:"downloadUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &link)
	resp, err := http.Get(link.DownloadURL)
	if err != nil {
		w.t.Fatalf("GET the file: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return body
}

// The download gives the bytes that were scanned, the staging key reaches
// nobody, and recording it again checks what is there now.
func TestOverwriteAfterRecordServesScannedBytes(t *testing.T) {
	w := newVirusWorld(t, nil)
	clean := pngWith(string(bytes.Repeat([]byte("c"), len(virusscantest.EICAR()))))
	up := w.uploadURL(w.org.OwnerID, "photo.png", clean)
	rec := w.record(w.org.OwnerID, "chat", up.ObjectKey, "photo.png", len(clean))
	expectCode(t, rec, http.StatusCreated)
	var a Attachment
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.ObjectKey == up.ObjectKey || path.Dir(a.ObjectKey) != path.Dir(up.ObjectKey) {
		t.Fatalf("the recorded key is a copy beside the staging key, not it: %q from %q", a.ObjectKey, up.ObjectKey)
	}
	if w.inStorage(up.ObjectKey) {
		t.Error("the staging bytes go once the file is recorded")
	}

	// The same URL again, with the virus, the same length.
	infected := virusscantest.EICARPNG()
	if len(infected) != len(clean) {
		t.Fatalf("the fixture lengths differ: %d and %d", len(infected), len(clean))
	}
	if code, body := putPart(t, up.UploadURL, infected); code != http.StatusOK {
		t.Fatalf("the old URL still takes a PUT, as S3 allows: %d %s", code, body)
	}
	if got := w.fetch(w.bob, a.ObjectKey); !bytes.Equal(got, clean) {
		t.Errorf("the download gives the bytes that were scanned, not what was put after: %q", got)
	}
	if rec := w.downloadURL(w.bob, up.ObjectKey); rec.Code != http.StatusNotFound {
		t.Errorf("the staging key reaches nobody: %d", rec.Code)
	}
	// Recording the staging key again answers the row it was recorded as:
	// nothing new is recorded, the bytes put there since are thrown away, and
	// the recorded file is untouched.
	forged := w.record(w.org.OwnerID, "chat", up.ObjectKey, "photo.png", len(infected))
	expectCode(t, forged, http.StatusCreated)
	var again Attachment
	_ = json.Unmarshal(forged.Body.Bytes(), &again)
	if again.ID != a.ID || again.ObjectKey != a.ObjectKey {
		t.Errorf("a record of the recorded staging key answers its row: %+v", again)
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE org_id = $1 AND filename = 'photo.png'`, w.org.ID); n != 1 {
		t.Errorf("one row, not %d", n)
	}
	if w.inStorage(up.ObjectKey) {
		t.Error("the bytes put under the staging key after the record are thrown away")
	}
	if got := w.fetch(w.org.OwnerID, a.ObjectKey); !bytes.Equal(got, clean) {
		t.Errorf("and the recorded file is untouched: %q", got)
	}
}

// Somebody else's recorded key is refused with nothing touched, the bytes
// least of all; the uploader's own refreshes its words without checking or
// scanning it again, however often.
func TestRecordingARecordedKey(t *testing.T) {
	w := newVirusWorld(t, nil)
	data := pngWith("mine")
	key := w.upload(w.org.OwnerID, "chat", "mine.png", data)
	rec := w.record(w.org.OwnerID, "chat", key, "mine.png", len(data))
	expectCode(t, rec, http.StatusCreated)
	var a Attachment
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	scans := w.fake.Streams()

	// Bob, with a name that would be refused, on Ann's recorded key.
	stolen := send(t, w.as(w.bob), http.MethodPost, "/api/files/record", map[string]any{
		"category": "chat", "refId": w.channel.String(), "objectKey": a.ObjectKey, "filename": "mine.pdf",
		"contentType": "application/pdf", "size": len(data),
	})
	expectCode(t, stolen, http.StatusForbidden)
	if !w.inStorage(a.ObjectKey) {
		t.Fatal("somebody else recording the key deleted its bytes")
	}
	var name string
	if err := w.pool.QueryRow(context.Background(), `SELECT filename FROM attachments WHERE id = $1`, a.ID).Scan(&name); err != nil || name != "mine.png" {
		t.Errorf("the row is untouched: %q %v", name, err)
	}

	// Ann again, in a loop: the same row, never scanned again.
	for i := 0; i < 3; i++ {
		again := w.record(w.org.OwnerID, "chat", a.ObjectKey, "renamed.png", len(data))
		expectCode(t, again, http.StatusCreated)
		var b Attachment
		_ = json.Unmarshal(again.Body.Bytes(), &b)
		if b.ID != a.ID || b.Filename != "renamed.png" {
			t.Errorf("the uploader refreshes the row's words: %+v", b)
		}
	}
	if w.fake.Streams() != scans {
		t.Errorf("recording a recorded file scans nothing: %d then %d", scans, w.fake.Streams())
	}
	if !w.inStorage(a.ObjectKey) {
		t.Error("the bytes stay")
	}
}
