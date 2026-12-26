package mailtest

// Calendar invitations by mail (stage 7): writing an iMIP message as Google
// Calendar and Outlook send one, handing it to the engine as a server
// outside would, and finding the text/calendar part of what the engine
// sent out.

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
)

// Invite is an iMIP message to write.
type Invite struct {
	From string // "Name <address>" or an address: the organizer, or the guest replying
	// Envelope is the SMTP sender, when it is not From's address (a test
	// that forges From keeps the envelope outside).
	Envelope string
	To       string // the address it goes to
	Subject  string
	// Method is the calendar part's method: REQUEST, CANCEL or REPLY.
	Method string
	// ICS is the whole VCALENDAR, CRLF line endings.
	ICS string
	// Verdict is Ham (the default) or Spam, for the test engine's filter.
	Verdict string
}

// InviteMessage is the message as Google Calendar shapes one: text and the
// calendar part in multipart/alternative, and the event again as an
// invite.ics attachment, in multipart/mixed.
func InviteMessage(in Invite) []byte {
	if in.Verdict == "" {
		in.Verdict = Ham
	}
	from, err := mail.ParseAddress(in.From)
	domain := "outside.test"
	if err == nil {
		if at := strings.LastIndexByte(from.Address, '@'); at >= 0 {
			domain = from.Address[at+1:]
		}
	}
	b1 := fmt.Sprintf("=_mixed_%08x", rand.Uint32())
	b2 := fmt.Sprintf("=_alt_%08x", rand.Uint32())
	enc := func(s string) string {
		raw := base64.StdEncoding.EncodeToString([]byte(s))
		var out strings.Builder
		for len(raw) > 76 {
			out.WriteString(raw[:76] + "\r\n")
			raw = raw[76:]
		}
		out.WriteString(raw + "\r\n")
		return out.String()
	}
	var b strings.Builder
	b.WriteString("From: " + in.From + "\r\n")
	b.WriteString("To: " + in.To + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", in.Subject) + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	fmt.Fprintf(&b, "Message-ID: <%08x%08x@%s>\r\n", rand.Uint32(), rand.Uint32(), domain)
	b.WriteString("X-Teamup-Test: " + in.Verdict + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString(`Content-Type: multipart/mixed; boundary="` + b1 + `"` + "\r\n\r\n")
	b.WriteString("--" + b1 + "\r\n")
	b.WriteString(`Content-Type: multipart/alternative; boundary="` + b2 + `"` + "\r\n\r\n")
	b.WriteString("--" + b2 + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
	b.WriteString("You have been invited to an event.\r\n\r\n")
	b.WriteString("--" + b2 + "\r\n")
	b.WriteString("Content-Type: text/calendar; charset=utf-8; method=" + in.Method + "\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	b.WriteString(enc(in.ICS))
	b.WriteString("--" + b2 + "--\r\n\r\n")
	b.WriteString("--" + b1 + "\r\n")
	b.WriteString(`Content-Type: application/ics; name="invite.ics"` + "\r\n")
	b.WriteString(`Content-Disposition: attachment; filename="invite.ics"` + "\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	b.WriteString(enc(in.ICS))
	b.WriteString("--" + b1 + "--\r\n")
	return []byte(b.String())
}

// DeliverInvite hands the invitation to the engine's port 25 as a server
// outside would, and answers its Message-ID.
func DeliverInvite(t testing.TB, in Invite) string {
	t.Helper()
	raw := InviteMessage(in)
	from, err := mail.ParseAddress(in.From)
	if err != nil {
		t.Fatalf("the From %q: %v", in.From, err)
	}
	envelope := from.Address
	if in.Envelope != "" {
		envelope = in.Envelope
	}
	sendSMTP(t, envelope, []string{in.To}, raw)
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Header.Get("Message-ID")
}

// CalendarPart is the text/calendar part of a raw message, with the method
// its Content-Type names, decoded; it fails the test when there is none.
func CalendarPart(t testing.TB, raw []byte) (method string, ics string) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the message is not readable: %v", err)
	}
	method, ics, ok := findCalendar(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), msg.Body)
	if !ok {
		t.Fatalf("the message has no text/calendar part:\n%s", raw)
	}
	return method, ics
}

func findCalendar(contentType, encoding string, body io.Reader) (string, string, bool) {
	typ, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", "", false
	}
	if strings.HasPrefix(typ, "multipart/") {
		r := multipart.NewReader(body, params["boundary"])
		for {
			p, err := r.NextRawPart()
			if err != nil {
				return "", "", false
			}
			if m, ics, ok := findCalendar(p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p); ok {
				return m, ics, true
			}
		}
	}
	if typ != "text/calendar" {
		return "", "", false
	}
	r := body
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, body) // it skips line breaks itself
	case "quoted-printable":
		r = quotedprintable.NewReader(body)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", "", false
	}
	return strings.ToUpper(params["method"]), string(data), true
}

// Unfold joins an iCalendar object's folded lines back up.
func Unfold(ics string) string { return strings.ReplaceAll(ics, "\r\n ", "") }

// SubmitAs hands a whole message to the engine as an account of its own
// sends it (JMAP Email/import into Sent, then EmailSubmission with the
// address's identity), as a person of the same server, or TeamUp for them,
// sends mail. The engine delivers it with no Received or
// Authentication-Results header, which is how a sender is vouched for in
// tests: no message from outside can be.
func SubmitAs(t testing.TB, c *mailhost.Client, accountID, from string, raw []byte) {
	t.Helper()
	ctx := context.Background()
	up, err := c.Upload(ctx, accountID, bytes.NewReader(raw), "message/rfc822")
	if err != nil {
		t.Fatalf("upload the message: %v", err)
	}
	folders, err := c.Folders(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	var sent string
	for _, f := range folders {
		if f.Role == "sent" {
			sent = f.ID
		}
	}
	made, err := c.ImportEmail(ctx, accountID, up.BlobID, []string{sent}, []string{"$seen"})
	if err != nil {
		t.Fatalf("import the message: %v", err)
	}
	id, err := c.IdentityFor(ctx, accountID, from)
	if err != nil {
		t.Fatalf("the identity of %s: %v", from, err)
	}
	if _, err := c.Submit(ctx, accountID, id.ID, made.ID, nil); err != nil {
		t.Fatalf("submit the message: %v", err)
	}
}
