package mail

// Writing a message down as MIME (RFC 2045 to 2049, 5322).
//
// A message with only text is one text/plain part, as it always was. One with
// HTML, or an invitation, is the shape Google Calendar and Outlook send, which
// is what makes Gmail, Outlook and Apple Mail show the event with buttons to
// answer it:
//
//	multipart/mixed
//	  multipart/alternative
//	    text/plain                      the message for any mail program
//	    text/html                       the same, designed
//	    text/calendar; method=REQUEST   the event itself
//	  application/ics  invite.ics      the event again, to open or save
//
// Text is quoted-printable, which keeps every line under 76 characters and
// leaves plain English readable in the raw message; the calendar is base64,
// because a stray byte change in it is a broken invitation. Header values are
// stripped of line breaks, so nothing in a name or a title adds a header, and
// encoded where they are not plain ASCII.

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"time"
)

// now is when a message is dated. A variable so a test can fix it.
var now = time.Now

// Compose is the whole message from an address as it goes over SMTP, for a
// sender other than this package's own (TeamUp Mail hands it to the engine
// as a member's message).
func Compose(from string, msg Message) string { return compose(from, msg) }

// compose builds the whole message, headers and body, with CRLF line endings.
// It does not escape a line that is a lone full stop: the SMTP client's data
// writer does that on the way out (net/textproto's DotWriter).
func compose(from string, msg Message) string {
	var b strings.Builder
	header := func(name, value string) { b.WriteString(name + ": " + value + "\r\n") }

	header("From", fromHeader(from, msg.FromName))
	header("To", sanitizeHeader(msg.To))
	if msg.ReplyTo != "" {
		if addr, err := netmail.ParseAddress(sanitizeHeader(msg.ReplyTo)); err == nil {
			header("Reply-To", addr.String())
		}
	}
	header("Subject", mime.QEncoding.Encode("utf-8", sanitizeHeader(msg.Subject)))
	header("Date", now().Format(time.RFC1123Z))
	header("Message-ID", messageID(from))
	header("MIME-Version", "1.0")

	if msg.HTML == "" && msg.Calendar == nil {
		header("Content-Type", "text/plain; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		b.WriteString(quoted(msg.Body))
		return b.String()
	}

	var body bytes.Buffer
	if msg.Calendar == nil {
		w := newWriter(&body)
		header("Content-Type", `multipart/alternative; boundary="`+w.Boundary()+`"`)
		writeAlternatives(w, msg)
		_ = w.Close()
	} else {
		mixed := newWriter(&body)
		header("Content-Type", `multipart/mixed; boundary="`+mixed.Boundary()+`"`)

		var alt bytes.Buffer
		aw := newWriter(&alt)
		writeAlternatives(aw, msg)
		_ = aw.Close()
		part, _ := mixed.CreatePart(textproto.MIMEHeader{
			"Content-Type": {`multipart/alternative; boundary="` + aw.Boundary() + `"`},
		})
		_, _ = part.Write(alt.Bytes())

		// The same event as a file, for a mail program that does not read the
		// part above, and for anybody who wants to open it themselves.
		part, _ = mixed.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {`application/ics; name="invite.ics"`},
			"Content-Disposition":       {`attachment; filename="invite.ics"`},
			"Content-Transfer-Encoding": {"base64"},
		})
		_, _ = part.Write([]byte(base64Lines([]byte(msg.Calendar.ICS))))
		_ = mixed.Close()
	}
	b.WriteString("\r\n")
	b.Write(body.Bytes())
	return b.String()
}

// newWriter is a multipart writer with a short boundary, so its Content-Type
// header fits on one line. A boundary starting "=_" cannot turn up inside a
// quoted-printable or base64 part.
func newWriter(w io.Writer) *multipart.Writer {
	mw := multipart.NewWriter(w)
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	_ = mw.SetBoundary("=_" + hex.EncodeToString(raw[:]))
	return mw
}

// writeAlternatives writes the text, the HTML and the event, plainest first,
// as the reader's mail program picks the last one it can show.
func writeAlternatives(w *multipart.Writer, msg Message) {
	part, _ := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	_, _ = part.Write([]byte(quoted(msg.Body)))
	if msg.HTML != "" {
		part, _ = w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/html; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		_, _ = part.Write([]byte(quoted(msg.HTML)))
	}
	if msg.Calendar != nil {
		method := strings.ToUpper(strings.TrimSpace(msg.Calendar.Method))
		if method == "" {
			method = "REQUEST"
		}
		part, _ = w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/calendar; charset=utf-8; method=" + method},
			"Content-Transfer-Encoding": {"base64"},
		})
		_, _ = part.Write([]byte(base64Lines([]byte(msg.Calendar.ICS))))
	}
}

// quoted is text as quoted-printable, its line breaks as CRLF.
func quoted(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var out bytes.Buffer
	w := quotedprintable.NewWriter(&out)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	s := out.String()
	if !strings.HasSuffix(s, "\r\n") {
		s += "\r\n"
	}
	return s
}

// base64Lines is data as base64, in lines of 76 characters.
func base64Lines(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.String()
}

// fromHeader is the organization's sending address, under another name when
// one is given. A name with letters outside ASCII is encoded.
func fromHeader(from, name string) string {
	from = sanitizeHeader(from)
	name = strings.TrimSpace(sanitizeHeader(name))
	addr, err := netmail.ParseAddress(from)
	if err != nil || name == "" {
		return from
	}
	addr.Name = name
	return addr.String()
}

// messageID is a new, unique Message-ID on the sending address's domain.
func messageID(from string) string {
	domain := "teamup.local"
	if addr, err := netmail.ParseAddress(sanitizeHeader(from)); err == nil {
		if at := strings.LastIndex(addr.Address, "@"); at >= 0 && at < len(addr.Address)-1 {
			domain = addr.Address[at+1:]
		}
	}
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return fmt.Sprintf("<%s.%d@%s>", hex.EncodeToString(raw[:]), now().Unix(), domain)
}
