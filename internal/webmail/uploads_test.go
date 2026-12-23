package webmail

// Uploading an attachment against the real engine: MW-9
// (.scratch/mail/spec.md section 4, .scratch/mail/stage-4-test-contract.md).

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MW-9: an attachment named .pdf whose bytes are not a PDF is refused on
// upload with the mismatch sentence; a real one is taken, bytes intact.
func TestMismatchedAttachmentRefused(t *testing.T) {
	w := newWorld(t)
	fake := mailtest.FakeAttachment("report.pdf", 2000)
	rec := w.upload(w.asha, fake)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a .pdf that is text answered %d, want 422: %s", rec.Code, rec.Body)
	}
	if want := "report.pdf is not really a PDF document, so it was not added."; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the refusal is %s, want %q", rec.Body, want)
	}

	genuine := mailtest.RealAttachment("report.pdf", "pdf", 5000)
	testsupport.MakeGenuine(genuine.Name, genuine.Data)
	att := w.attach(w.asha, genuine)
	if att.Name != "report.pdf" || att.Type != "application/pdf" || att.Size != int64(len(genuine.Data)) {
		t.Errorf("the upload: %+v", att)
	}
	blob, err := w.engine.Download(w.ctx(), w.accountID(w.asha), att.BlobID, att.Name, att.Type)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(blob.Body)
	_ = blob.Body.Close()
	if !bytes.Equal(got, genuine.Data) {
		t.Errorf("the engine holds the bytes sent: %d bytes, want %d", len(got), len(genuine.Data))
	}

	// A kind never shown in place is taken whatever it holds.
	w.attach(w.asha, mailtest.FakeAttachment("notes.docx", 300))
}
