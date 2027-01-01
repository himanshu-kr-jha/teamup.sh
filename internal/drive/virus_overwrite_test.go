package drive

// The overwrite after a scan, for Drive (.scratch/mail/spec.md, section 11,
// "Files: what is recorded is a checked copy"), and a forwarded file through
// chat's own forward, which keeps its mark and downloads as before (AV-10,
// AV-18).

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// A Drive file put again under its upload's URL after it was completed: the
// item keeps the bytes that were scanned, and the staging key is gone.
func TestDriveOverwriteAfterCompleteKeepsScannedBytes(t *testing.T) {
	w := newWorld(t)
	w.files.SetScanner(&virusscantest.Fake{}, 0)
	root := w.root(w.ann)
	infected := virusscantest.EICARPNG()
	clean := bigPNG(len(infected), false)
	copy(clean[len(clean)-len(virusscantest.EICAR()):], bytes.Repeat([]byte("c"), len(virusscantest.EICAR())))

	up, staging := w.askAndPut(w.ann, root, "photo.png", clean)
	rec := w.complete(w.ann, up.UploadID)
	expectCode(t, rec, http.StatusCreated, "complete photo.png")
	item := decode[itemJSON](t, rec)
	if key := w.keyOf(item.ID); key == staging {
		t.Fatalf("the item holds a checked copy, not the staging key %q", staging)
	}
	if w.stored(staging) {
		t.Error("the staging bytes go once the item is recorded")
	}
	if code := w.put(up.UploadURL, up.Headers, infected); code != http.StatusOK {
		t.Fatalf("the old URL still takes a PUT, as S3 allows: %d", code)
	}
	if got := w.downloadItem(w.ann, item.ID); !bytes.Equal(got, clean) {
		t.Errorf("the item gives the bytes that were scanned: %q", got)
	}
}

// Forwarding a file through chat's own forward copies it with its mark,
// scans nothing, and the copy downloads for the other channel's members.
func TestForwardedFileStillDownloads(t *testing.T) {
	w := newConvWorld(t)
	fake := &virusscantest.Fake{}
	w.files.SetScanner(fake, 0)
	from := w.channel("marketing", w.ann, w.bob)
	to := w.channel("sales", w.ann, w.cy)
	sent := w.sendChatFile(w.ann, from, "plan.pdf", 2048)
	w.exec(`UPDATE attachments SET scan = 'too_large' WHERE id = $1`, sent.id)
	scans := fake.Streams()

	msgs, err := w.chat.ForwardMessage(w.ctx(), w.org.ID, sent.message, w.ann, []uuid.UUID{to}, false)
	if err != nil || len(msgs) != 1 || len(msgs[0].Attachments) != 1 {
		t.Fatalf("forward: %+v %v", msgs, err)
	}
	c := msgs[0].Attachments[0]
	if c.Scan == nil || *c.Scan != "too_large" {
		t.Errorf("the copy keeps its mark: %v", c.Scan)
	}
	if fake.Streams() != scans {
		t.Errorf("forwarding scans nothing: %d then %d", scans, fake.Streams())
	}
	code, body := w.downloadAsMember(w.cy, c.ObjectKey, "plan.pdf")
	if code != http.StatusOK || !bytes.Equal(body, sent.body) {
		t.Errorf("the forwarded copy downloads in the other channel: %d", code)
	}
}
