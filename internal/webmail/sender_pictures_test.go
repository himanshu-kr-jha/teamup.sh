package webmail

// Sender pictures (.scratch/mail/spec.md, "Sender pictures and BIMI", SP-1 to
// SP-6): a message from a colleague shows their TeamUp picture, one from the
// organization itself (noreply@, a shared inbox, a team address, an alias to
// several people) shows the organization's logo, and everybody else keeps
// their initials. Only the server decides, from TeamUp's own tables, and only
// for a sender the engine vouches for; nothing is ever fetched from outside.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// picture gives a person a profile picture as the Settings screen stores it,
// and answers its address.
func (w *world) picture(user uuid.UUID) string {
	w.t.Helper()
	url := fmt.Sprintf("/api/users/%s/avatar?v=%s", user, strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET avatar_url = $2 WHERE id = $1`, user, url); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO user_avatars (user_id, content_type, data) VALUES ($1, 'image/png', '\x89504e47'::bytea)
		ON CONFLICT (user_id) DO NOTHING`, user); err != nil {
		w.t.Fatal(err)
	}
	return url
}

// addressRow adds an address of the organization's domain straight into the
// database: kind as mail_addresses has it, on mailbox (or none).
func (w *world) addressRow(local, kind string, mailbox *uuid.UUID) string {
	w.t.Helper()
	address := local + "@" + w.domainName
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id)
		VALUES ($1, $2, $3, $4, $5, $6)`, w.org.ID, w.domainID, local, address, kind, mailbox); err != nil {
		w.t.Fatal(err)
	}
	return address
}

// sharedRow is a shared inbox of the organization, straight in the database.
func (w *world) sharedRow(local, name string) string {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO mailboxes (org_id, kind, name) VALUES ($1, 'shared', $2) RETURNING id`, w.org.ID, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return w.addressRow(local, "main", &id)
}

// vouched is a sender the engine vouches for, as message and rows mark them.
func vouched(address string) *Person {
	return &Person{Name: address, Address: address, vouched: true}
}

// SP-1, SP-2, SP-3, SP-4: who gets a picture, who the logo, and who nothing.
func TestSenderPicturesOfColleaguesAndTheOrganization(t *testing.T) {
	w := newWorld(t)
	ashaPicture := w.picture(w.asha)
	asha := w.address(w.asha)
	ashaOld := w.addressRow("asha.old-"+uuid.NewString()[:6], "old", ptr(w.box(w.asha)))
	ravi := w.address(w.ravi) // no picture
	mia := w.address(w.mia)
	// A picture address that is not this server's own is never passed on.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET avatar_url = 'https://pictures.outside.test/mia.png' WHERE id = $1`, w.mia); err != nil {
		t.Fatal(err)
	}
	orders := w.sharedRow("orders-"+uuid.NewString()[:6], "Orders")
	sales := w.addressRow("sales-"+uuid.NewString()[:6], "team", nil)
	founders := w.addressRow("founders-"+uuid.NewString()[:6], "alias", nil)

	// Somebody of another organization on the same server, with a picture
	// and an address of their own organization's domain.
	other := testsupport.SeedOrg(t, w.pool)
	olga := testsupport.SeedUser(t, w.pool, other, "olga-"+uuid.NewString()[:6]+"@example.test", "member")
	olgaPicture := fmt.Sprintf("/api/users/%s/avatar?v=abc", olga)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET avatar_url = $2 WHERE id = $1`, olga, olgaPicture); err != nil {
		t.Fatal(err)
	}
	otherDomain := mailtest.Name()
	var otherDomainID, olgaBox uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO mail_domains (org_id, name, is_primary, verify_token, verified_at) VALUES ($1, $2, TRUE, 'tok-other', NOW()) RETURNING id`,
		other.ID, otherDomain).Scan(&otherDomainID); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO mailboxes (org_id, kind, user_id, name) VALUES ($1, 'personal', $2, 'Olga') RETURNING id`, other.ID, olga).Scan(&olgaBox); err != nil {
		t.Fatal(err)
	}
	olgaAddress := "olga@" + otherDomain
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id) VALUES ($1, $2, 'olga', $3, 'main', $4)`,
		other.ID, otherDomainID, olgaAddress, olgaBox); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, address string
		picture       string
		organization  bool
	}{
		{"a colleague's main address", asha, ashaPicture, false},
		{"a colleague's main address in capitals", strings.ToUpper(asha), ashaPicture, false},
		{"a colleague's old address", ashaOld, ashaPicture, false},
		{"a colleague with no picture", ravi, "", false},
		{"a colleague whose picture lives elsewhere", mia, "", false},
		{"noreply@ the organization's domain", "noreply@" + w.domainName, "", true},
		{"noreply@ in capitals", "NoReply@" + strings.ToUpper(w.domainName), "", true},
		{"a shared inbox", orders, "", true},
		{"a team address", sales, "", true},
		{"an alias to several people", founders, "", true},
		{"somebody of another organization on this server", olgaAddress, "", false},
		{"noreply@ another organization's domain", "noreply@" + otherDomain, "", false},
		{"somebody outside", "priya@outside.test", "", false},
		{"an unknown address on the organization's domain", "nobody-" + uuid.NewString()[:6] + "@" + w.domainName, "", false},
	}
	people := make([]*Person, len(cases))
	for i, c := range cases {
		people[i] = vouched(c.address)
	}
	w.svc.withSenders(w.ctx(), w.org.ID, people, false)
	for i, c := range cases {
		p := people[i]
		if p.Picture != c.picture || p.Organization != c.organization {
			t.Errorf("%s (%s): picture %q organization %v, want %q %v", c.name, c.address, p.Picture, p.Organization, c.picture, c.organization)
		}
	}
	// What the other organization's people see of Asha: nothing either.
	asOther := []*Person{vouched(asha), vouched(olgaAddress)}
	w.svc.withSenders(w.ctx(), other.ID, asOther, false)
	if asOther[0].Picture != "" || asOther[0].Organization {
		t.Errorf("another organization never learns a colleague's picture: %+v", asOther[0])
	}
	if asOther[1].Picture != olgaPicture {
		t.Errorf("their own colleague's picture shows for them: %+v", asOther[1])
	}
}

// SP-5: a From line alone could be anybody's, so only a sender the engine
// vouches for gets a picture or the logo: by its own Authentication-Results,
// the topmost and stamped with the mail host's name, or because an account
// of this server handed the message in. A message that claims a colleague's
// or the organization's address without that says so (SP-9).
func TestSenderPicturesOnlyForSendersTheEngineVouchesFor(t *testing.T) {
	w := newWorld(t)
	ashaPicture := w.picture(w.asha)
	asha := w.address(w.asha)
	ravi := w.address(w.ravi)
	box := w.box(w.ravi)
	from := func(name, address string) []mailhost.MailAddress {
		return []mailhost.MailAddress{{Name: name, Email: address}}
	}
	received := []string{"from mx.outside.test by " + mailHostname}
	pass := mailHostname + "; spf=pass smtp.mailfrom=" + w.domainName + "; dmarc=pass header.from=" + w.domainName
	cases := []struct {
		name         string
		email        mailhost.Email
		picture      string
		organization bool
		unconfirmed  bool
	}{
		{"outside, claiming Asha, DMARC failed", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{mailHostname + "; spf=fail smtp.mailfrom=outside.test; dmarc=fail header.from=" + w.domainName}}, "", false, true},
		{"outside, claiming noreply@, no DMARC verdict", mailhost.Email{From: from("TeamUp", "noreply@"+w.domainName), Received: received,
			AuthResults: []string{mailHostname + "; dmarc=none header.from=" + w.domainName}}, "", false, true},
		{"Asha's own, handed in by her account", mailhost.Email{From: from("Asha Patel", asha)}, ashaPicture, false, false},
		{"outside, DMARC passed for Asha's domain", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{pass}}, ashaPicture, false, false},
		{"outside, DKIM aligned with Asha's domain", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{mailHostname + "; dkim=pass header.d=" + w.domainName + " header.s=x; dmarc=none header.from=" + w.domainName}}, ashaPicture, false, false},
		{"outside, noreply@ with DMARC passed", mailhost.Email{From: from("TeamUp", "noreply@"+w.domainName), Received: received,
			AuthResults: []string{pass}}, "", true, false},
		{"the engine's pass on top of an older fail", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{pass, mailHostname + "; dmarc=fail header.from=" + w.domainName}}, ashaPicture, false, false},
		{"a forged pass below the engine's own fail", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{mailHostname + "; dmarc=fail header.from=" + w.domainName, pass}}, "", false, true},
		{"a pass stamped by another server", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{"mx.forger.example; dmarc=pass header.from=" + w.domainName}}, "", false, true},
		{"a pass stamped by a name that only starts like the mail host's", mailhost.Email{From: from("Asha Patel", asha), Received: received,
			AuthResults: []string{mailHostname + ".forger.example; dmarc=pass header.from=" + w.domainName}}, "", false, true},
		{"Received but no Authentication-Results", mailhost.Email{From: from("Asha Patel", asha), Received: received}, "", false, true},
		{"Authentication-Results but no Received", mailhost.Email{From: from("Asha Patel", asha),
			AuthResults: []string{"mx.forger.example; dmarc=pass header.from=" + w.domainName}}, "", false, true},
		{"brought in from elsewhere, with no headers", mailhost.Email{From: from("Asha Patel", asha),
			Keywords: map[string]bool{mailhost.KeywordImported: true}}, "", false, true},
		{"two From addresses, handed in by an account", mailhost.Email{From: append(from("Asha Patel", asha), from("Ravi Kumar", ravi)...)}, "", false, true},
		{"somebody outside, unknown to TeamUp", mailhost.Email{From: from("Priya Outside", "priya@outside.test"), Received: received,
			AuthResults: []string{mailHostname + "; dmarc=fail header.from=outside.test"}}, "", false, false},
	}
	messages := make([]Message, len(cases))
	for i := range cases {
		e := cases[i].email
		e.ID = fmt.Sprintf("m%d", i)
		messages[i] = w.svc.message(box, &e, false, nil)
	}
	w.svc.withSenders(w.ctx(), w.org.ID, messageSenders(messages), true)
	for i, c := range cases {
		m := messages[i].From
		if m.Picture != c.picture || m.Organization != c.organization || m.Unconfirmed != c.unconfirmed {
			t.Errorf("SP-5 %s: picture %q organization %v unconfirmed %v, want %q %v %v", c.name, m.Picture, m.Organization, m.Unconfirmed, c.picture, c.organization, c.unconfirmed)
		}
	}
	// In a list nothing is said either way: the row keeps its initials.
	row := []*Person{{Name: "Asha Patel", Address: asha}}
	w.svc.withSenders(w.ctx(), w.org.ID, row, false)
	if row[0].Picture != "" || row[0].Unconfirmed {
		t.Errorf("SP-9: a row's unvouched sender is only initials: %+v", row[0])
	}
}

// SP-10: a message with two From addresses vouches for neither, in the list
// as in the conversation, though an account of this server handed it in.
func TestSenderPicturesNotForTwoFromAddresses(t *testing.T) {
	w := newWorld(t)
	w.picture(w.asha)
	w.picture(w.ravi)
	asha, ravi, mia := w.address(w.asha), w.address(w.ravi), w.address(w.mia)
	subj := subject("Two senders")
	raw := fmt.Sprintf("From: Asha Patel <%s>, Ravi Kumar <%s>\r\nSender: Asha Patel <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMessage-ID: <%s@%s>\r\n"+
		"Date: Tue, 22 Dec 2026 09:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nFrom both of us.\r\n",
		asha, ravi, asha, mia, subj, uuid.NewString(), w.domainName)
	mailtest.SubmitAs(t, w.engine, w.accountID(w.asha), asha, []byte(raw))
	e := w.arrived(w.mia, subj)
	r, ok := row(w.threads(w.mia, "folder=inbox"), subj)
	if !ok {
		t.Fatalf("the message is listed")
	}
	if len(r.From) != 2 {
		t.Fatalf("both senders are named: %+v", r.From)
	}
	for _, p := range r.From {
		if p.Picture != "" || p.Organization {
			t.Errorf("SP-10: neither sender of a two-sender message gets a picture in the list: %+v", p)
		}
	}
	var conv Conversation
	w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/boxes/"+w.box(w.mia).String()+"/threads/"+e.ThreadID+"?peek=1", nil, &conv)
	if len(conv.Messages) != 1 || conv.Messages[0].From.Picture != "" {
		t.Errorf("SP-10: nor in the conversation: %+v", conv.Messages)
	}
}

// failingSenders is a lookup of who senders are that always fails.
type failingSenders struct{}

func (failingSenders) Senders(context.Context, uuid.UUID, []string) (map[string]mailbox.Sender, error) {
	return nil, errors.New("the database is away")
}

// SP-11: when TeamUp cannot tell who the senders are, the list and the
// conversation still open, with initials.
func TestSenderPicturesFallBackToInitials(t *testing.T) {
	w := newWorld(t)
	w.picture(w.asha)
	asha, ravi := w.address(w.asha), w.address(w.ravi)
	subj := subject("Lookup down")
	raw := fmt.Sprintf("From: Asha Patel <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMessage-ID: <%s@%s>\r\n"+
		"Date: Tue, 22 Dec 2026 09:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello.\r\n",
		asha, ravi, subj, uuid.NewString(), w.domainName)
	mailtest.SubmitAs(t, w.engine, w.accountID(w.asha), asha, []byte(raw))
	e := w.arrived(w.ravi, subj)
	w.svc.senders = failingSenders{}
	r, ok := row(w.threads(w.ravi, "folder=inbox"), subj)
	if !ok || len(r.From) != 1 || r.From[0].Picture != "" {
		t.Errorf("SP-11: the list opens with initials: %v %+v", ok, r.From)
	}
	var conv Conversation
	w.must(http.StatusOK, w.ravi, http.MethodGet, "/api/mail/boxes/"+w.box(w.ravi).String()+"/threads/"+e.ThreadID+"?peek=1", nil, &conv)
	if len(conv.Messages) != 1 || conv.Messages[0].From.Picture != "" || conv.Messages[0].From.Unconfirmed {
		t.Errorf("SP-11: the conversation opens with initials and no warning: %+v", conv.Messages)
	}
}

// SP-6: the list and the conversation both carry the picture, as the routes
// answer them, and mail from outside keeps its initials.
func TestSenderPicturesInTheListAndTheConversation(t *testing.T) {
	w := newWorld(t)
	ashaPicture := w.picture(w.asha)
	asha, ravi := w.address(w.asha), w.address(w.ravi)

	subj := subject("Pictures")
	raw := fmt.Sprintf("From: Asha Patel <%s>\r\nTo: Ravi Kumar <%s>\r\nSubject: %s\r\nMessage-ID: <%s@%s>\r\n"+
		"Date: Tue, 22 Dec 2026 09:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello Ravi.\r\n",
		asha, ravi, subj, uuid.NewString(), w.domainName)
	mailtest.SubmitAs(t, w.engine, w.accountID(w.asha), asha, []byte(raw))
	e := w.arrived(w.ravi, subj)

	outside := w.deliver(w.ravi, "body-word.eml", mailtest.EML{From: "Priya Outside <priya@outside.test>"})

	page := w.threads(w.ravi, "folder=inbox")
	r, ok := row(page, subj)
	if !ok {
		t.Fatalf("Asha's message is listed: %+v", page.Threads)
	}
	if len(r.From) != 1 || r.From[0].Picture != ashaPicture || r.From[0].Organization {
		t.Errorf("the row shows Asha's picture: %+v", r.From)
	}
	o, ok := row(page, outside.Subject)
	if !ok {
		t.Fatalf("the outside message is listed: %+v", page.Threads)
	}
	if len(o.From) != 1 || o.From[0].Picture != "" || o.From[0].Organization {
		t.Errorf("mail from outside keeps its initials: %+v", o.From)
	}

	var conv Conversation
	w.must(http.StatusOK, w.ravi, http.MethodGet, "/api/mail/boxes/"+w.box(w.ravi).String()+"/threads/"+e.ThreadID+"?peek=1", nil, &conv)
	if len(conv.Messages) != 1 || conv.Messages[0].From.Picture != ashaPicture {
		t.Errorf("the conversation shows Asha's picture: %+v", conv.Messages)
	}
	// To and Cc are names only: the picture is the sender's.
	for _, p := range conv.Messages[0].To {
		if p.Picture != "" || p.Organization {
			t.Errorf("a recipient carries no picture: %+v", p)
		}
	}
	body := w.raw(w.ravi, http.MethodGet, "/api/mail/boxes/"+w.box(w.ravi).String()+"/threads/"+e.ThreadID+"?peek=1", nil).Body.String()
	if strings.Contains(body, "outside.test/") {
		t.Errorf("nothing from outside is named as a picture: %s", body)
	}
}
