package calls

// Invitations list everyone, through the real mail engine: a member with a
// mailbox is named by their work address, never by their personal email,
// which since stage 9 is only where their password reset links go.

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// readable is every part of a raw message as text, decoded, the headers
// too: what anybody who receives it can read.
func readable(t *testing.T, raw []byte) string {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for k, v := range msg.Header {
		b.WriteString(k + ": " + strings.Join(v, ", ") + "\n")
	}
	var walk func(contentType, encoding string, body io.Reader)
	walk = func(contentType, encoding string, body io.Reader) {
		typ, params, err := mime.ParseMediaType(contentType)
		if err == nil && strings.HasPrefix(typ, "multipart/") {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if err != nil {
					return
				}
				walk(p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p)
			}
		}
		switch strings.ToLower(encoding) {
		case "base64":
			body = base64.NewDecoder(base64.StdEncoding, &stripNewlines{r: body})
		case "quoted-printable":
			body = quotedprintable.NewReader(body)
		}
		data, _ := io.ReadAll(body)
		b.Write(data)
		b.WriteString("\n")
	}
	walk(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), msg.Body)
	return b.String()
}

// stripNewlines drops line breaks, which base64 bodies are wrapped with.
type stripNewlines struct{ r io.Reader }

func (s *stripNewlines) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	out := p[:0]
	for _, c := range p[:n] {
		if c != '\r' && c != '\n' {
			out = append(out, c)
		}
	}
	return len(out), err
}

// With mailboxes on, the organizer and a member invited appear with their
// work addresses, under their names; neither one's personal email is
// anywhere in the message.
func TestAMemberWithAMailboxIsListedByTheirWorkAddress(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer", "Mia Member"}, true)
	olga, mia := people[0], people[1]
	ctx := context.Background()
	call := w.call(t, olga, mia)
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute)
	w.exec(t, `UPDATE calls SET title = 'Pitch', status = 'scheduled', scheduled_start = $2, scheduled_end = $3 WHERE id = $1`,
		call.ID, start, start.Add(30*time.Minute))
	pat, lee := guestAddress(), "lee-"+uuid.NewString()[:8]+"@agency.test"
	if _, err := w.svc.InviteGuests(ctx, w.org.ID, call.ID, olga, false, []string{pat, lee}, "UTC"); err != nil {
		t.Fatal(err)
	}
	raw := mailtest.Mailpit(t).RawTo(pat, "Invitation: Pitch")
	_, ics := mailtest.CalendarPart(t, raw)
	ics = mailtest.Unfold(ics)
	olgaWork, miaWork := w.address(t, olga), w.address(t, mia)
	for _, want := range []string{
		wantAttendee("ACCEPTED", false, "Olga Organizer", olgaWork),
		wantAttendee("NEEDS-ACTION", false, "Mia Member", miaWork),
		wantAttendee("NEEDS-ACTION", true, pat, pat),
		wantAttendee("NEEDS-ACTION", true, lee, lee),
	} {
		if !strings.Contains(strings.ToLower(ics), strings.ToLower(want)+"\r\n") {
			t.Errorf("the invitation lacks %q:\n%s", want, ics)
		}
	}
	text := strings.ToLower(readable(t, raw))
	for _, who := range []uuid.UUID{olga, mia} {
		var personal string
		if err := w.pool.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, who).Scan(&personal); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, strings.ToLower(personal)) {
			t.Errorf("the invitation carries the personal email %s", personal)
		}
	}
	if !strings.Contains(text, "mia member") {
		t.Error("the words name Mia")
	}
}
