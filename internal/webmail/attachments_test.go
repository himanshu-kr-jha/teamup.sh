package webmail

// MR-6: an attachment is shown in place only when it is a kind TeamUp shows
// in place and its bytes are what its name says; anything else downloads.

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// fetchAttachment opens the conversation, finds the attachment named name,
// and fetches it through the attachment route.
func fetchAttachment(w *world, fixture, name string) (Attachment, int, http.Header, []byte) {
	w.t.Helper()
	e := w.deliver(w.asha, fixture, mailtest.EML{})
	box := "/api/mail/boxes/" + w.box(w.asha).String()
	var c Conversation
	w.must(http.StatusOK, w.asha, http.MethodGet, box+"/threads/"+e.ThreadID, nil, &c)
	if len(c.Messages) != 1 {
		w.t.Fatalf("one message: %+v", c.Messages)
	}
	for _, a := range c.Messages[0].Attachments {
		if a.Name == name {
			rec := w.raw(w.asha, http.MethodGet, AttachmentPath(w.box(w.asha), e.ID, a.ID), nil)
			return a, rec.Code, rec.Header(), rec.Body.Bytes()
		}
	}
	w.t.Fatalf("no attachment %s: %+v", name, c.Messages[0].Attachments)
	return Attachment{}, 0, nil, nil
}

func TestMatchingPictureServedInPlace(t *testing.T) {
	w := newWorld(t)
	a, code, h, body := fetchAttachment(w, "png-real.eml", "photo.png")
	if code != http.StatusOK {
		t.Fatalf("answered %d", code)
	}
	if a.Type != "image/png" || a.Size == 0 || !a.Inline {
		t.Errorf("listed with its type and size, as shown in place: %+v", a)
	}
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, "inline") || !strings.Contains(got, "photo.png") {
		t.Errorf("shown in place: %q", got)
	}
	if h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("as a PNG, never sniffed: %v", h)
	}
	if !bytes.HasPrefix(body, []byte("\x89PNG")) {
		t.Errorf("the picture's bytes: %q", body[:min(len(body), 8)])
	}
}

func TestMismatchedPictureDownloads(t *testing.T) {
	w := newWorld(t)
	a, code, h, body := fetchAttachment(w, "png-fake.eml", "photo.png")
	if code != http.StatusOK {
		t.Fatalf("answered %d", code)
	}
	if a.Inline {
		t.Errorf("the conversation says it downloads, so no thumbnail is tried: %+v", a)
	}
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") || !strings.Contains(got, `filename="photo.png"`) {
		t.Errorf("a photo.png that is not a PNG downloads under its own name: %q", got)
	}
	if h.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("as plain bytes: %q", h.Get("Content-Type"))
	}
	if len(body) == 0 {
		t.Error("with its bytes")
	}
}

func TestHTMLAttachmentDownloads(t *testing.T) {
	w := newWorld(t)
	a, code, h, _ := fetchAttachment(w, "html-attachment.eml", "page.html")
	if code != http.StatusOK {
		t.Fatalf("answered %d", code)
	}
	if a.Inline {
		t.Errorf("listed as a download: %+v", a)
	}
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") || !strings.Contains(got, "page.html") {
		t.Errorf("a page always downloads: %q", got)
	}
	if strings.Contains(h.Get("Content-Type"), "html") {
		t.Errorf("never served as HTML: %q", h.Get("Content-Type"))
	}
	if !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("and sandboxed if a browser opens it anyway: %q", h.Get("Content-Security-Policy"))
	}
}
