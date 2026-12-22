package webmail

// MR-5: HTML mail is cleaned before it leaves the server: no script, no
// event attribute, no form, no javascript: link, outside pictures held back
// unless asked for or the sender is trusted, and pictures attached to the
// message pointing at the attachment route. Pure functions over the fixture
// messages in testdata, read as the engine hands them over.

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
)

// fixtureEmail reads a fixture as the engine's Email/get answers it: its
// HTML and text parts with their values, and every other part an
// attachment, with its Content-ID.
func fixtureEmail(t *testing.T, name string) *mailhost.Email {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, _ := mail.ParseAddress(msg.Header.Get("From"))
	e := &mailhost.Email{
		ID: "m1", ThreadID: "t1", Subject: msg.Header.Get("Subject"), Keywords: map[string]bool{},
		From: []mailhost.MailAddress{{Name: from.Name, Email: from.Address}},
	}
	e.BodyValues = map[string]struct {
		Value       string `json:"value"`
		IsTruncated bool   `json:"isTruncated"`
	}{}
	n := 0
	var walk func(h map[string][]string, body io.Reader)
	walk = func(h map[string][]string, body io.Reader) {
		get := func(k string) string {
			if v := h[k]; len(v) > 0 {
				return v[0]
			}
			return ""
		}
		mt, params, _ := mime.ParseMediaType(get("Content-Type"))
		if strings.HasPrefix(mt, "multipart/") {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if err != nil {
					return
				}
				walk(p.Header, p)
			}
		}
		n++
		id := fmt.Sprint(n)
		b, _ := io.ReadAll(body)
		disp, dp, _ := mime.ParseMediaType(get("Content-Disposition"))
		part := mailhost.BodyPart{PartID: id, BlobID: "b" + id, Type: mt, Size: int64(len(b)),
			Cid: strings.Trim(get("Content-Id"), "<>"), Disposition: disp, Name: dp["filename"]}
		if part.Name == "" {
			part.Name = params["name"]
		}
		switch {
		case mt == "text/html" && disp != "attachment":
			e.HTMLBody = append(e.HTMLBody, part)
			e.BodyValues[id] = struct {
				Value       string `json:"value"`
				IsTruncated bool   `json:"isTruncated"`
			}{Value: string(b)}
		case mt == "text/plain" && disp != "attachment":
			e.TextBody = append(e.TextBody, part)
			e.BodyValues[id] = struct {
				Value       string `json:"value"`
				IsTruncated bool   `json:"isTruncated"`
			}{Value: string(b)}
		default:
			e.Attachments = append(e.Attachments, part)
		}
	}
	walk(msg.Header, msg.Body)
	return e
}

// shown is the dangerous fixture as the screens get it.
func shown(t *testing.T, pictures bool, trusted map[string]bool) Message {
	t.Helper()
	return (&Service{}).message(uuid.MustParse("11111111-2222-3333-4444-555555555555"), fixtureEmail(t, "html-dangerous.eml"), pictures, trusted)
}

func TestCleanRemovesScripts(t *testing.T) {
	m := shown(t, false, nil)
	if strings.Contains(strings.ToLower(m.HTML), "<script") || strings.Contains(m.HTML, "document.cookie") {
		t.Errorf("a script is left: %s", m.HTML)
	}
	if !strings.Contains(m.HTML, "your renewal is ready") {
		t.Errorf("the text is kept: %s", m.HTML)
	}
	if strings.Contains(m.HTML, "<title") || strings.Contains(m.HTML, ">Renewal<") {
		t.Errorf("only the body is the message: %s", m.HTML)
	}
}

func TestCleanRemovesEventAttributes(t *testing.T) {
	m := shown(t, true, nil)
	for _, attr := range []string{"onerror", "onload", "alert("} {
		if strings.Contains(strings.ToLower(m.HTML), attr) {
			t.Errorf("%s is left: %s", attr, m.HTML)
		}
	}
}

func TestCleanRemovesForms(t *testing.T) {
	m := shown(t, false, nil)
	for _, tag := range []string{"<form", "<input", "<button", "phish.example.net"} {
		if strings.Contains(strings.ToLower(m.HTML), tag) {
			t.Errorf("%s is left: %s", tag, m.HTML)
		}
	}
}

func TestCleanRemovesJavascriptLinks(t *testing.T) {
	m := shown(t, false, nil)
	if strings.Contains(strings.ToLower(m.HTML), "javascript:") {
		t.Errorf("a javascript: link is left: %s", m.HTML)
	}
	if !strings.Contains(m.HTML, `href="https://example.org/renew"`) {
		t.Errorf("an ordinary link is kept: %s", m.HTML)
	}
	if !strings.Contains(m.HTML, `target="_blank"`) || !strings.Contains(m.HTML, "noopener") || !strings.Contains(m.HTML, "noreferrer") {
		t.Errorf("a link opens in a new tab with noopener noreferrer: %s", m.HTML)
	}
}

func TestOutsidePicturesHeldBack(t *testing.T) {
	m := shown(t, false, nil)
	if strings.Contains(m.HTML, "images.example.com") {
		t.Errorf("the outside picture's address is in the HTML: %s", m.HTML)
	}
	if !m.HasOutsidePictures {
		t.Error("the message says a picture was held back")
	}
	if !strings.Contains(m.HTML, OutsidePictureAttr) {
		t.Errorf("a placeholder marks where it was: %s", m.HTML)
	}
}

func TestPicturesShownWhenAsked(t *testing.T) {
	m := shown(t, true, nil)
	if !strings.Contains(m.HTML, `src="https://images.example.com/x.png"`) {
		t.Errorf("with pictures=1 the picture's address is kept: %s", m.HTML)
	}
	if m.HasOutsidePictures {
		t.Error("nothing is held back")
	}
}

func TestTrustedSenderPicturesShown(t *testing.T) {
	m := shown(t, false, map[string]bool{"renewals@outside.test": true})
	if !strings.Contains(m.HTML, `src="https://images.example.com/x.png"`) || m.HasOutsidePictures {
		t.Errorf("a trusted sender's pictures show at once: %s", m.HTML)
	}
	m = shown(t, false, map[string]bool{"someone@else.test": true})
	if strings.Contains(m.HTML, "images.example.com") {
		t.Errorf("another sender's trust does not count: %s", m.HTML)
	}
}

func TestCidPicturesPointAtAttachments(t *testing.T) {
	box := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	e := fixtureEmail(t, "html-dangerous.eml")
	var logo mailhost.BodyPart
	for _, p := range e.Attachments {
		if p.Cid == "logo@teamup.test" {
			logo = p
		}
	}
	if logo.PartID == "" {
		t.Fatalf("the fixture has an attached logo: %+v", e.Attachments)
	}
	m := (&Service{}).message(box, e, false, nil)
	want := `src="` + AttachmentPath(box, e.ID, logo.PartID) + `"`
	if !strings.Contains(m.HTML, want) {
		t.Errorf("the cid: picture points at %s: %s", want, m.HTML)
	}
	if strings.Contains(m.HTML, "cid:") {
		t.Errorf("no cid: address is left: %s", m.HTML)
	}
	for _, a := range m.Attachments {
		if a.ID == logo.PartID {
			t.Errorf("a picture shown in the body is not listed again as an attachment: %+v", m.Attachments)
		}
	}
}
