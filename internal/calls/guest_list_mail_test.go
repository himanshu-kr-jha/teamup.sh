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

	"github.com/teamup/teamup/internal/calendar"
	tumail "github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/webmail"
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

// noOwnAddress is an organizer's mail that cannot say their address (the
// engine not wired, or their mailbox not openable): the invitation goes the
// old way.
type noOwnAddress struct{}

func (noOwnAddress) MailAddress(context.Context, uuid.UUID, uuid.UUID) (string, error) {
	return "", nil
}
func (noOwnAddress) SendAs(context.Context, uuid.UUID, uuid.UUID, tumail.Message) error {
	return tumail.ErrNotSent
}

// Review item 3: an organizer who has a work address is the invitation's
// ORGANIZER by it, and it is the address replies go to, whichever way the
// invitation goes; their personal (recovery) email is never in it, so one
// meeting's UID never names two addresses for its organizer.
func TestTheOrganizerIsTheirWorkAddressWhicheverWayItGoes(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer"}, true)
	olga := people[0]
	w.svc.SetOrganizerMail(noOwnAddress{})
	call := w.meeting(t, olga, "Pitch")
	guest := guestAddress()
	if _, err := w.svc.InviteGuests(context.Background(), w.org.ID, call.ID, olga, false, []string{guest}, "UTC"); err != nil {
		t.Fatal(err)
	}
	raw := mailtest.Mailpit(t).RawTo(guest, "Invitation: Pitch")
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	work := w.address(t, olga)
	if from, err := mail.ParseAddress(msg.Header.Get("From")); err != nil || from.Address != "wizard@example.test" {
		t.Errorf("sent by the wizard's mail server: %q", msg.Header.Get("From"))
	}
	if rt, err := mail.ParseAddress(msg.Header.Get("Reply-To")); err != nil || !strings.EqualFold(rt.Address, work) {
		t.Errorf("answers go to Olga's work address %s: %q", work, msg.Header.Get("Reply-To"))
	}
	_, ics := mailtest.CalendarPart(t, raw)
	ics = strings.ToLower(mailtest.Unfold(ics))
	if !strings.Contains(ics, "organizer;cn=olga organizer:mailto:"+strings.ToLower(work)+"\r\n") ||
		!strings.Contains(ics, strings.ToLower(wantAttendee("ACCEPTED", false, "Olga Organizer", work))+"\r\n") {
		t.Errorf("ORGANIZER is Olga's work address:\n%s", ics)
	}
	var personal string
	if err := w.pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, olga).Scan(&personal); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(readable(t, raw)), strings.ToLower(personal)) {
		t.Errorf("the invitation carries Olga's personal email %s", personal)
	}
}

// Review item 4: a guest's answer to one occurrence of a recurring meeting
// (a REPLY with RECURRENCE-ID) is not taken as their answer to the whole
// series; an answer to the series is.
func TestAReplyForOneOccurrenceIsNotTheSeriesAnswer(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer", "Gita Guest"}, true)
	olga := people[0]
	ctx := context.Background()
	cal := calendar.NewService(w.pool)
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)
	iso := int(start.Weekday())
	if iso == 0 {
		iso = 7
	}
	m, _, err := cal.ScheduleSeries(ctx, w.org.ID, olga, "Design sync", start, start.Add(30*time.Minute), nil,
		calendar.Repeat{Freq: "weekly", Weekdays: []int{iso}}, "UTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	occ := w.seriesOccurrences(t, *m.SeriesID)
	guest := w.address(t, people[1])
	if _, err := w.svc.InviteGuests(ctx, w.org.ID, occ[0], olga, false, []string{guest}, "UTC"); err != nil {
		t.Fatal(err)
	}
	uid := m.SeriesID.String() + "@teamup.example"
	inv := &webmail.Invitation{UID: uid, Organizer: webmail.Party{Address: w.address(t, olga)}, Start: start.AddDate(0, 0, 7), End: start.AddDate(0, 0, 7).Add(30 * time.Minute)}
	ics, err := webmail.WriteReply(inv, webmail.Party{Name: "Gita Guest", Address: guest}, "DECLINED", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	at := strings.Index(ics, "\r\nUID:")
	end := at + 2 + strings.Index(ics[at+2:], "\r\n")
	ics = ics[:end] + "\r\nRECURRENCE-ID:" + start.AddDate(0, 0, 7).Format("20060102T150405Z") + ics[end:]
	w.replyWith(t, olga, guest, ics)
	if g := w.guestResponse(t, olga, &Call{ID: occ[0]}, guest); g.Response != "" {
		t.Errorf("an answer to one occurrence became the series' answer: %+v", g)
	}
	w.reply(t, olga, guest, uid, "ACCEPTED", 0)
	if g := w.guestResponse(t, olga, &Call{ID: occ[0]}, guest); g.Response != "accepted" {
		t.Errorf("the answer to the series is recorded: %+v", g)
	}
}
