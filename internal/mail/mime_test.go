package mail

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

// part is one leaf of a parsed message, decoded.
type part struct {
	contentType string
	params      map[string]string
	disposition string
	body        string
}

// parse reads a composed message back the way a mail program would, and
// returns its leaves in order, with the path of content types to each.
func parse(t *testing.T, raw string) (*netmail.Message, []part, []string) {
	t.Helper()
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v\n%s", err, raw)
	}
	var leaves []part
	var tree []string
	var walk func(ct string, h map[string][]string, body io.Reader, depth int)
	walk = func(ct string, h map[string][]string, body io.Reader, depth int) {
		media, params, err := mime.ParseMediaType(ct)
		if err != nil {
			t.Fatalf("content type %q: %v", ct, err)
		}
		tree = append(tree, strings.Repeat("  ", depth)+media)
		if strings.HasPrefix(media, "multipart/") {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("multipart: %v", err)
				}
				walk(p.Header.Get("Content-Type"), p.Header, p, depth+1)
			}
			return
		}
		var decoded []byte
		switch strings.ToLower(first(h["Content-Transfer-Encoding"])) {
		case "quoted-printable":
			decoded, err = io.ReadAll(quotedprintable.NewReader(body))
		case "base64":
			var all []byte
			all, err = io.ReadAll(body)
			if err == nil {
				for _, l := range strings.Split(string(all), "\r\n") {
					if len(l) > 76 {
						t.Errorf("a base64 line is %d characters", len(l))
					}
				}
				decoded, err = base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(all)))
			}
		default:
			decoded, err = io.ReadAll(body)
		}
		if err != nil {
			t.Fatalf("decode %s: %v", media, err)
		}
		leaves = append(leaves, part{contentType: media, params: params, disposition: first(h["Content-Disposition"]), body: string(decoded)})
	}
	walk(msg.Header.Get("Content-Type"), msg.Header, msg.Body, 0)
	return msg, leaves, tree
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func invitation() Message {
	ev := Event{
		UID: "c0ffee@teamup.example.test", Sequence: 0,
		Stamp: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Start: time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC),
		Summary: "Café review; Q1, plans", Description: "Join here:\nhttps://teamup.example.test/join/abc",
		URL:       "https://teamup.example.test/join/abc",
		Organizer: Person{Name: "Olivia Owner", Email: "olivia@acme.example.test"},
		Attendee:  Person{Email: "pat@outside.example.test"},
	}
	return Message{
		To:       "pat@outside.example.test",
		Subject:  "Invitation: Café review @ Wed 2 Dec 2026",
		Body:     "Olivia Owner invites you.\n\nJoin: https://teamup.example.test/join/abc\n",
		HTML:     "<p>Olivia Owner invites you to <b>Café review</b>.</p>",
		FromName: "Olivia Owner via Acme",
		ReplyTo:  "olivia@acme.example.test",
		Calendar: &Calendar{Method: ev.Method(), ICS: ev.ICS()},
	}
}

// An invitation is the shape Gmail and Outlook show as an event: text, HTML and
// the calendar as alternatives, and the calendar again as invite.ics.
func TestAnInvitationIsTextHTMLAndACalendarWithTheEventAttached(t *testing.T) {
	raw := compose("Acme <teamup@acme.example.test>", invitation())
	msg, leaves, tree := parse(t, raw)

	want := []string{"multipart/mixed", "  multipart/alternative", "    text/plain", "    text/html", "    text/calendar", "  application/ics"}
	if strings.Join(tree, "\n") != strings.Join(want, "\n") {
		t.Fatalf("structure:\n%s\nwant:\n%s", strings.Join(tree, "\n"), strings.Join(want, "\n"))
	}
	if leaves[0].params["charset"] != "utf-8" || !strings.Contains(leaves[0].body, "Olivia Owner invites you.") {
		t.Errorf("text part %+v", leaves[0])
	}
	if !strings.Contains(leaves[1].body, "<b>Café review</b>") {
		t.Errorf("html part lost its accent: %q", leaves[1].body)
	}
	if leaves[2].params["method"] != "REQUEST" || leaves[2].params["charset"] != "utf-8" {
		t.Errorf("calendar part params %v", leaves[2].params)
	}
	if leaves[2].body != leaves[3].body {
		t.Error("the attached invite.ics is not the same event")
	}
	if !strings.Contains(leaves[3].disposition, `filename="invite.ics"`) {
		t.Errorf("attachment disposition %q", leaves[3].disposition)
	}

	// Headers: an encoded subject, the organizer's name on the organization's address.
	dec := new(mime.WordDecoder)
	subject, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Invitation: Café review @ Wed 2 Dec 2026" {
		t.Errorf("subject %q (%v)", subject, err)
	}
	from, err := netmail.ParseAddress(msg.Header.Get("From"))
	if err != nil || from.Name != "Olivia Owner via Acme" || from.Address != "teamup@acme.example.test" {
		t.Errorf("from %v (%v)", from, err)
	}
	if rt := msg.Header.Get("Reply-To"); !strings.Contains(rt, "olivia@acme.example.test") {
		t.Errorf("reply-to %q", rt)
	}
	if id := msg.Header.Get("Message-Id"); !strings.HasSuffix(id, "@acme.example.test>") {
		t.Errorf("message-id %q", id)
	}
	if _, err := msg.Header.Date(); err != nil {
		t.Errorf("date: %v", err)
	}

	// Every line of the raw message fits SMTP's limit with room to spare.
	for _, l := range strings.Split(raw, "\r\n") {
		if len(l) > 78 {
			t.Errorf("a line is %d characters: %q", len(l), l)
		}
		if strings.ContainsAny(l, "\r\n") {
			t.Errorf("a bare line break in %q", l)
		}
	}
}

func TestACancellationIsSentWithMethodCancel(t *testing.T) {
	m := invitation()
	ev := Event{UID: "c0ffee@x", Sequence: 2, Cancelled: true, Start: time.Now(), End: time.Now().Add(time.Hour), Summary: "x"}
	m.Calendar = &Calendar{Method: ev.Method(), ICS: ev.ICS()}
	_, leaves, _ := parse(t, compose("teamup@acme.example.test", m))
	if leaves[2].params["method"] != "CANCEL" {
		t.Errorf("method %q", leaves[2].params["method"])
	}
	if !strings.Contains(leaves[2].body, "STATUS:CANCELLED") || !strings.Contains(leaves[2].body, "METHOD:CANCEL") {
		t.Errorf("calendar:\n%s", leaves[2].body)
	}
}

// HTML with no invitation is text and HTML, nothing attached.
func TestHTMLWithoutAnEventIsTwoAlternatives(t *testing.T) {
	m := invitation()
	m.Calendar = nil
	_, _, tree := parse(t, compose("teamup@acme.example.test", m))
	if got := strings.Join(tree, ","); got != "multipart/alternative,  text/plain,  text/html" {
		t.Errorf("structure %s", got)
	}
}

// Plain text stays one part, now quoted-printable so a long line or a bullet
// arrives as it was written.
func TestPlainTextIsOnePart(t *testing.T) {
	body := "Hello Ada,\n\n  • Talk in channels\n" + strings.Repeat("a very long line ", 12) + "\nend\n"
	_, leaves, tree := parse(t, compose("teamup@acme.example.test", Message{To: "a@b.test", Subject: "Hi", Body: body}))
	if len(tree) != 1 || tree[0] != "text/plain" {
		t.Fatalf("structure %v", tree)
	}
	if strings.ReplaceAll(leaves[0].body, "\r\n", "\n") != body {
		t.Errorf("body came back as %q", leaves[0].body)
	}
}

// A line holding only a full stop would end the message early. The SMTP
// client escapes it on the wire, once: escaping it before as well arrived as
// two full stops.
func TestALoneFullStopArrivesAsOne(t *testing.T) {
	f, settings := startFake(t, false, true, "secret")
	if err := send(settings, Message{To: "ada@example.test", Subject: "Test", Body: "first\n.\nlast"}); err != nil {
		t.Fatal(err)
	}
	_, _, data := f.delivered()
	if !strings.Contains(data, "\r\n..\r\n") || strings.Contains(data, "\r\n...\r\n") {
		t.Errorf("on the wire, the full stop should be doubled exactly once:\n%s", data)
	}
	if !strings.Contains(data, "last") {
		t.Error("the rest of the message was lost")
	}
}
