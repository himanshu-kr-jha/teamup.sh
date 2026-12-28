package calls

// MC-3 to MC-5: invitations to outside guests when the organization has
// TeamUp Mail's mailboxes on: sent from the organizer's own address through
// the real mail engine, and the guest's REPLY, delivered over SMTP to the
// organizer's mailbox, recorded on the guest's row; and, without
// mailboxes, the invitations of today through the setup wizard's mail
// server (.scratch/mail/stage-7-test-contract.md). The mailbox service
// (internal/webmail) is wired as cmd/teamup wires it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	tumail "github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/safedial"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/webmail"
)

// mailWorld is an organization with a proved domain, every check green,
// and mailboxes on for its members, beside the calls service.
type mailWorld struct {
	*lkEnv
	engine *mailhost.Client
	setup  *mailsetup.Service
	boxes  *mailbox.Service
	web    *webmail.Service
	domain string
}

// wizardSMTP is the setup wizard's "smtp" setting, pointing at Mailpit.
type wizardSMTP struct{ s tumail.Settings }

func (w wizardSMTP) GetConfigInto(_ context.Context, _ uuid.UUID, key string, dst interface{}) error {
	if key != "smtp" {
		return tumail.ErrNotConfigured
	}
	*(dst.(*tumail.Settings)) = w.s
	return nil
}

func wizardMailer(t *testing.T) *tumail.Service {
	t.Helper()
	// Mailpit is on this machine: let the wizard's mail server be reached
	// there, as a self-hoster with a local relay allows it.
	t.Setenv(safedial.EnvAllow, "127.0.0.1,::1")
	host, port, err := net.SplitHostPort(mailtest.Mailpit(t).SMTPAddr())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return tumail.NewService(wizardSMTP{tumail.Settings{Host: host, Port: p, From: "Wizard Sender <wizard@example.test>"}},
		"https://teamup.example", zerolog.Nop())
}

// newMailWorld builds the world; with mailboxes false the organization
// never turns them on.
func newMailWorld(t *testing.T, people []string, mailboxes bool) (*mailWorld, []uuid.UUID) {
	t.Helper()
	e := newLK(t)
	w := &mailWorld{lkEnv: e, engine: mailtest.Engine(t)}
	ids := make([]uuid.UUID, 0, len(people))
	for _, name := range people {
		id := e.person(t, name, "member")
		// Each test's people have addresses of their own.
		if _, err := e.pool.Exec(context.Background(), `UPDATE users SET email = $2 WHERE id = $1`, id,
			strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	dns := dnstest.Start(t)
	env := mailtest.Environment(t)
	const mailHost, ip = "mail.example.test", "192.0.2.10"
	setup, err := mailsetup.NewService(e.pool, w.engine, mailsetup.Config{
		OwnHost: "teamup.example", MailHostname: mailHost, PublicIP: ip,
		DNSServers: []string{dns.Addr()}, DefaultRoute: env.Route, Submission: env.Submission,
	}, "calls-mail-tests-secret-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	w.setup = setup
	w.boxes = mailbox.NewService(e.pool, setup, quota.NewService(e.pool))
	w.web = webmail.NewService(e.pool, w.boxes, w.engine)
	w.web.SetGuestReplies(e.svc)
	e.svc.SetOrganizerMail(w.web)
	e.svc.SetGuestMailer(wizardMailer(t), "https://teamup.example")
	if !mailboxes {
		return w, ids
	}
	ctx := context.Background()
	name := mailtest.Name()
	mailtest.CleanupDomain(t, w.engine, name)
	d, err := setup.AddDomain(ctx, e.org.ID, e.org.OwnerID, name)
	if err != nil {
		t.Fatal(err)
	}
	dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if d, err = setup.Verify(ctx, e.org.ID, e.org.OwnerID, d.ID); err != nil || !d.Verified {
		t.Fatalf("prove the domain: %v", err)
	}
	dns.SetA(mailHost, ip)
	dns.SetPTR(ip, mailHost)
	dns.SetTXT(name, "v=spf1 ip4:"+ip+" ~all")
	dns.SetTXT(mailsetup.DMARCName(name), "v=DMARC1; p=quarantine")
	var raw []byte
	if err := e.pool.QueryRow(ctx, `SELECT dkim_keys FROM mail_domains WHERE id = $1`, d.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var keys []mailsetup.DKIMKey
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) == 0 {
		t.Fatalf("DKIM keys: %s", raw)
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		dns.SetTXT(mailsetup.DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
	if _, err := w.boxes.TurnOn(ctx, e.org.ID, e.org.OwnerID, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	for range 20 {
		n, err := setup.RunJobs(ctx)
		if err != nil {
			t.Fatalf("apply the outbox: %v", err)
		}
		if n == 0 {
			break
		}
	}
	w.domain = name
	return w, ids
}

// address is a member's main mail address.
func (w *mailWorld) address(t *testing.T, user uuid.UUID) string {
	t.Helper()
	var a string
	if err := w.pool.QueryRow(context.Background(), `
		SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE mb.user_id = $1 AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL`, user).Scan(&a); err != nil {
		t.Fatalf("the main address of %s: %v", user, err)
	}
	return a
}

// meeting is a meeting two days from now, organized by organizer.
func (w *mailWorld) meeting(t *testing.T, organizer uuid.UUID, title string) *Call {
	t.Helper()
	call := w.call(t, organizer)
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute)
	if _, err := w.pool.Exec(context.Background(), `UPDATE calls SET title = $2, status = 'scheduled', scheduled_start = $3, scheduled_end = $4 WHERE id = $1`,
		call.ID, title, start, start.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	return call
}

// reply delivers a guest's iMIP REPLY over SMTP to the organizer's address,
// as the guest's calendar sends it, hands the engine's event for it to the
// mailbox service and waits until it is handled.
func (w *mailWorld) reply(t *testing.T, organizer uuid.UUID, from, uid, partstat string, sequence int) {
	t.Helper()
	to := w.address(t, organizer)
	inv := &webmail.Invitation{UID: uid, Sequence: sequence, Organizer: webmail.Party{Address: to},
		Start: time.Now().UTC().Add(48 * time.Hour), End: time.Now().UTC().Add(48*time.Hour + 30*time.Minute)}
	ics, err := webmail.WriteReply(inv, webmail.Party{Name: "Pat Partner", Address: from}, partstat, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	w.replyWith(t, organizer, from, ics)
}

// replyWith delivers a REPLY whose calendar is ics, as reply does.
func (w *mailWorld) replyWith(t *testing.T, organizer uuid.UUID, from, ics string) {
	t.Helper()
	to := w.address(t, organizer)
	subject := "Declined: meeting " + mailtest.Name()
	var id string
	if guest := w.mailboxOf(t, from); guest != "" {
		// A guest whose address is a mailbox of this server: the engine
		// vouches for it, as it would for a guest whose domain passes DMARC.
		raw := mailtest.InviteMessage(mailtest.Invite{From: "Pat Partner <" + from + ">", To: to, Subject: subject, Method: "REPLY", ICS: ics})
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		id = msg.Header.Get("Message-ID")
		mailtest.SubmitAs(t, w.engine, guest, from, raw)
	} else {
		id = mailtest.DeliverInvite(t, mailtest.Invite{From: "Pat Partner <" + from + ">", To: to, Subject: subject, Method: "REPLY", ICS: ics})
	}
	var acc string
	if err := w.pool.QueryRow(context.Background(), `SELECT engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal'`, organizer).Scan(&acc); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	mailtest.Eventually(t, 30*time.Second, "the reply reaches the organizer's mailbox", func() bool {
		found, err := w.engine.FindByMessageID(ctx, acc, id, 50)
		return err == nil && found != ""
	})
	data, _ := json.Marshal(map[string]any{"accountId": 1, "to": []string{to}, "messageId": strings.Trim(id, "<>")})
	w.web.HandleEvents(ctx, []mailhost.Event{{ID: uuid.NewString(), CreatedAt: time.Now().UTC(), Type: "message-ingest.ham", Data: data}})
	w.web.Settle()
}

// mailboxOf is the engine account of the mailbox an address delivers to,
// "" when it is not one of this server's.
func (w *mailWorld) mailboxOf(t *testing.T, address string) string {
	t.Helper()
	var acc string
	err := w.pool.QueryRow(context.Background(), `
		SELECT mb.engine_id FROM mailboxes mb JOIN mail_addresses a ON a.mailbox_id = mb.id
		WHERE lower(a.address) = lower($1) AND a.released_at IS NULL AND mb.engine_id IS NOT NULL`, address).Scan(&acc)
	if err != nil {
		return ""
	}
	return acc
}

// guestResponse is what the meeting's guest list says of a guest.
func (w *mailWorld) guestResponse(t *testing.T, organizer uuid.UUID, call *Call, email string) GuestInvite {
	t.Helper()
	link, err := w.svc.GuestLinkFor(context.Background(), w.org.ID, call.ID, organizer, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range link.Invites {
		if g.Email == email {
			return g
		}
	}
	t.Fatalf("%s is not on the guest list: %+v", email, link.Invites)
	return GuestInvite{}
}

func guestAddress() string { return "pat-" + uuid.NewString()[:8] + "@client.test" }

// MC-3: with mailboxes on, the invitation goes from the organizer's own
// address, DKIM-signed for the organization's domain, with ORGANIZER that
// address and the meeting's UID.
func TestGuestInviteFromOrganizerAddress(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer"}, true)
	olga := people[0]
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
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	addr := w.address(t, olga)
	if err != nil || !strings.EqualFold(from.Address, addr) || from.Name != "Olga Organizer" {
		t.Errorf("the invitation is from Olga's own address %s: %q", addr, msg.Header.Get("From"))
	}
	if !mailtest.HasDKIMSignature(t, raw, w.domain) {
		t.Error("the invitation is DKIM-signed for the organization's domain")
	}
	method, ics := mailtest.CalendarPart(t, raw)
	ics = mailtest.Unfold(ics)
	if method != "REQUEST" || !strings.Contains(ics, "METHOD:REQUEST") {
		t.Errorf("method %q", method)
	}
	if !strings.Contains(strings.ToLower(ics), "organizer;cn=olga organizer:mailto:"+strings.ToLower(addr)) {
		t.Errorf("ORGANIZER is Olga's mail address:\n%s", ics)
	}
	if !strings.Contains(ics, "UID:"+call.ID.String()+"@teamup.example") {
		t.Errorf("the meeting's UID:\n%s", ics)
	}
	if n := mailtest.Mailpit(t).Count(guest, "Invitation: Pitch"); n != 1 {
		t.Errorf("one invitation, not one more from noreply@ or the wizard: %d", n)
	}
	var sends int
	if err := w.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM mail_sends s JOIN mailboxes mb ON mb.id = s.mailbox_id WHERE mb.user_id = $1`, olga).Scan(&sends); err != nil || sends != 1 {
		t.Errorf("the invitation counts under Olga's daily cap: %d %v", sends, err)
	}
}

// MC-4: the guest's REPLY with PARTSTAT=DECLINED, delivered to the
// organizer's mailbox, marks the guest declined on the meeting, and the
// reply stays in the organizer's mailbox.
func TestGuestDeclineRecorded(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer", "Gita Guest"}, true)
	olga := people[0]
	call := w.meeting(t, olga, "Pitch")
	guest := w.address(t, people[1])
	if _, err := w.svc.InviteGuests(context.Background(), w.org.ID, call.ID, olga, false, []string{guest}, "UTC"); err != nil {
		t.Fatal(err)
	}
	if g := w.guestResponse(t, olga, call, guest); g.Response != "" || g.RespondedAt != nil {
		t.Fatalf("no answer yet: %+v", g)
	}
	w.reply(t, olga, guest, call.ID.String()+"@teamup.example", "DECLINED", 0)
	g := w.guestResponse(t, olga, call, guest)
	if g.Response != "declined" || g.RespondedAt == nil {
		t.Errorf("the guest declined: %+v", g)
	}
}

// MC-4: a REPLY naming a UID TeamUp never sent, or answering for somebody
// who was not invited, changes nothing.
func TestReplyWithUnknownUIDIgnored(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer", "Otto Other", "Gita Guest", "Hari Other"}, true)
	olga, otto := people[0], people[1]
	call := w.meeting(t, olga, "Pitch")
	guest := w.address(t, people[2])
	if _, err := w.svc.InviteGuests(context.Background(), w.org.ID, call.ID, olga, false, []string{guest}, "UTC"); err != nil {
		t.Fatal(err)
	}
	w.reply(t, olga, guest, uuid.NewString()+"@teamup.example", "DECLINED", 0)
	w.reply(t, olga, guest, "not-a-meeting@teamup.example", "DECLINED", 0)
	// Somebody of this server who was not invited.
	w.reply(t, olga, w.address(t, people[3]), call.ID.String()+"@teamup.example", "DECLINED", 0)
	// Sent to somebody who is not the meeting's organizer.
	w.reply(t, otto, guest, call.ID.String()+"@teamup.example", "DECLINED", 0)
	if g := w.guestResponse(t, olga, call, guest); g.Response != "" || g.RespondedAt != nil {
		t.Errorf("nothing changed: %+v", g)
	}
}

// A guest's answer the engine cannot vouch for (from outside, the guest's
// domain without DMARC) changes nothing, even with the right UID: anybody
// can write a From header.
func TestForgedGuestReplyIgnored(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer"}, true)
	olga := people[0]
	call := w.meeting(t, olga, "Pitch")
	guest := guestAddress()
	if _, err := w.svc.InviteGuests(context.Background(), w.org.ID, call.ID, olga, false, []string{guest}, "UTC"); err != nil {
		t.Fatal(err)
	}
	w.reply(t, olga, guest, call.ID.String()+"@teamup.example", "DECLINED", 0)
	if g := w.guestResponse(t, olga, call, guest); g.Response != "" {
		t.Errorf("an answer nobody vouched for: %+v", g)
	}
}

// stubOrganizerMail answers every send with err.
type stubOrganizerMail struct {
	err   error
	sends int
}

func (s *stubOrganizerMail) MailAddress(context.Context, uuid.UUID, uuid.UUID) (string, error) {
	return "olga@acme.test", nil
}

func (s *stubOrganizerMail) SendAs(context.Context, uuid.UUID, uuid.UUID, tumail.Message) error {
	s.sends++
	return s.err
}

// An invitation goes the old way only when the organizer's address
// definitely did not send it; when the engine's answer was lost, it is not
// sent again, so the guest never gets it twice.
func TestGuestInvitationFallsBackOnlyWhenDefinitelyNotSent(t *testing.T) {
	e := newLK(t)
	olga := e.person(t, "Olga Organizer", "member")
	for _, c := range []struct {
		err      error
		fallback bool
	}{
		{fmt.Errorf("the cap: %w", tumail.ErrNotSent), true},
		{errors.New("the engine did not answer"), false},
		{nil, false},
	} {
		wizard := &sentMail{configured: true}
		stub := &stubOrganizerMail{err: c.err}
		e.svc.SetGuestMailer(wizard, "https://teamup.example")
		e.svc.SetOrganizerMail(stub)
		call := e.call(t, olga)
		start := time.Now().UTC().Add(48 * time.Hour)
		if _, err := e.pool.Exec(context.Background(), `UPDATE calls SET title = 'Pitch', status = 'scheduled', scheduled_start = $2, scheduled_end = $3 WHERE id = $1`,
			call.ID, start, start.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.InviteGuests(context.Background(), e.org.ID, call.ID, olga, false, []string{"pat@client.test"}, "UTC"); err != nil {
			t.Fatal(err)
		}
		if got := len(wizard.to("pat@client.test")); (got == 1) != c.fallback || stub.sends != 1 {
			t.Errorf("%v: the wizard sent %d, the organizer's address tried %d", c.err, got, stub.sends)
		}
	}
}

// MC-5: an organization without mailboxes invites guests as today: the
// setup wizard's mail server sends it, from its own address, answering to
// the organizer.
func TestWithoutMailboxesInvitesAsToday(t *testing.T) {
	w, people := newMailWorld(t, []string{"Olga Organizer"}, false)
	olga := people[0]
	call := w.meeting(t, olga, "Pitch")
	guest := guestAddress()
	link, err := w.svc.InviteGuests(context.Background(), w.org.ID, call.ID, olga, false, []string{guest}, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if !link.MailConfigured {
		t.Error("the wizard's mail server sends invitations")
	}
	raw := mailtest.Mailpit(t).RawTo(guest, "Invitation: Pitch")
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	if err != nil || from.Address != "wizard@example.test" || !strings.HasPrefix(from.Name, "Olga Organizer via ") {
		t.Errorf("sent by the wizard's mail server: %q", msg.Header.Get("From"))
	}
	var email string
	if err := w.pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, olga).Scan(&email); err != nil {
		t.Fatal(err)
	}
	if rt, err := mail.ParseAddress(msg.Header.Get("Reply-To")); err != nil || !strings.EqualFold(rt.Address, email) {
		t.Errorf("answers to Olga's sign-in address: %q", msg.Header.Get("Reply-To"))
	}
	_, ics := mailtest.CalendarPart(t, raw)
	if !strings.Contains(strings.ToLower(mailtest.Unfold(ics)), "mailto:"+strings.ToLower(email)) {
		t.Errorf("ORGANIZER is Olga's sign-in address:\n%s", ics)
	}
}
