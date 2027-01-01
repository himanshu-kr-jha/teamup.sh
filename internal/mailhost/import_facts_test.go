package mailhost_test

// IE-1 to IE-4: what stage 10 relies on JMAP Email/import doing, and not
// doing, proved against the pinned engine before the importer is built
// (.scratch/mail/spec.md, section 10, "Facts this section relies on").
// If any of these fails, the spec changes before anything else is built.

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// oldDate is the receivedAt every fact test imports with: a date no message
// delivered during the test can have.
var oldDate = time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC)

// oldMessage is a message from outside, as an old mailbox would hold it.
func oldMessage(from, to, subject string, extra ...string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\n", from, to, subject)
	fmt.Fprintf(&b, "Date: %s\r\nMessage-ID: <%016x@old.example.org>\r\n", oldDate.Format(time.RFC1123Z), rand.Uint64())
	for _, h := range extra {
		b.WriteString(h + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nAn old message.\r\n")
	return []byte(b.String())
}

// factAccount makes an account in d with one address, and answers it with
// its folders by role.
func factAccount(t *testing.T, c *mailhost.Client, d *mailhost.Domain, local string) (*mailhost.Account, map[string]string) {
	t.Helper()
	a, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: local, DomainID: d.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	return a, folderRoles(t, c, a.ID)
}

func folderRoles(t *testing.T, c *mailhost.Client, accountID string) map[string]string {
	t.Helper()
	folders, err := c.Folders(ctx(t), accountID)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, f := range folders {
		if f.Role != "" {
			roles[f.Role] = f.ID
		}
	}
	if roles["inbox"] == "" {
		t.Fatalf("the account has an Inbox: %+v", folders)
	}
	return roles
}

// importOld uploads raw and imports it into boxes with keywords and the old
// date, failing the test on any refusal.
func importOld(t *testing.T, c *mailhost.Client, accountID string, raw []byte, boxes, keywords []string) *mailhost.Created {
	t.Helper()
	up, err := c.Upload(ctx(t), accountID, bytes.NewReader(raw), "message/rfc822")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	made, err := c.ImportEmailAt(ctx(t), accountID, up.BlobID, boxes, keywords, oldDate)
	if err != nil {
		t.Fatalf("Email/import: %v", err)
	}
	return made
}

func subjectsOf(t *testing.T, c *mailhost.Client, accountID string) []string {
	t.Helper()
	ids, err := c.EmailIDs(ctx(t), accountID, map[string]any{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	heads, err := c.EmailHeads(ctx(t), accountID, ids)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range heads {
		out = append(out, h.Subject)
	}
	return out
}

func outsider(who string) string {
	return fmt.Sprintf("%s-%08x@outside.test", who, rand.Uint32())
}

// IE-1: an imported message runs no Sieve script: the leaver's forward does
// not redirect it and nobody's automatic reply answers it.
func TestFactImportRunsNoSieve(t *testing.T) {
	c := mailtest.Engine(t)
	pit := mailtest.Mailpit(t)
	d := mailtest.Domain(t, c)
	receiver, _ := factAccount(t, c, d, "receiver")
	leaver, leaverBoxes := factAccount(t, c, d, "leaver")
	away, awayBoxes := factAccount(t, c, d, "away")
	if err := c.SetLeaverForward(ctx(t), leaver.ID, &mailhost.LeaverForward{
		To: "receiver@" + d.Name, Subject: "Left", Text: "Leaver no longer works here.", Days: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetVacationWindow(ctx(t), away.ID, mailhost.Vacation{Enabled: true, Subject: "Away", Text: "I am away."}); err != nil {
		t.Fatal(err)
	}

	toLeaver, toAway := outsider("old-leaver"), outsider("old-away")
	imported := "imported " + mailtest.Name()
	importOld(t, c, leaver.ID, oldMessage(toLeaver, "leaver@"+d.Name, imported), []string{leaverBoxes["inbox"]}, nil)
	importOld(t, c, away.ID, oldMessage(toAway, "away@"+d.Name, imported), []string{awayBoxes["inbox"]}, nil)

	// Control: delivered mail is redirected and answered, so the rules were
	// live when the imports were made; once the answers to these have
	// arrived, any answer to the imports would have arrived too.
	ctlLeaver, ctlAway := outsider("ctl-leaver"), outsider("ctl-away")
	delivered := "delivered " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{From: ctlLeaver, To: "leaver@" + d.Name, Subject: delivered, Verdict: mailtest.Ham})
	mailtest.DeliverMsg(t, mailtest.Msg{From: ctlAway, To: "away@" + d.Name, Subject: delivered, Verdict: mailtest.Ham})
	pit.To(ctlLeaver, "")
	pit.To(ctlAway, "")
	mailtest.Eventually(t, 30*time.Second, "the delivered message is forwarded to the receiver", func() bool {
		return slices.Contains(subjectsOf(t, c, receiver.ID), delivered)
	})
	time.Sleep(3 * time.Second)

	if n := pit.Count(toLeaver, ""); n != 0 {
		t.Errorf("the leaver's automatic reply answered an imported message (%d messages to its sender)", n)
	}
	if n := pit.Count(toAway, ""); n != 0 {
		t.Errorf("the out-of-office reply answered an imported message (%d messages to its sender)", n)
	}
	if slices.Contains(subjectsOf(t, c, receiver.ID), imported) {
		t.Errorf("the leaver's forward redirected an imported message")
	}
}

// IE-1: an imported message is not judged by the spam filter: one the test
// engine's filter would call spam stays where it was imported.
func TestFactImportSkipsSpamFilter(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "spamfact")
	if boxes["junk"] == "" {
		t.Fatalf("the account has a Junk folder: %+v", boxes)
	}
	subject := "imported spam " + mailtest.Name()
	made := importOld(t, c, a.ID, oldMessage(outsider("spammer"), "spamfact@"+d.Name, subject, "X-Teamup-Test: "+mailtest.Spam), []string{boxes["inbox"]}, nil)

	// Control: the same verdict delivered lands in Junk, so the rule is live.
	delivered := "delivered spam " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "spamfact@" + d.Name, Subject: delivered, Verdict: mailtest.Spam})
	mailtest.Eventually(t, 30*time.Second, "delivered spam lands in Junk", func() bool {
		ids, err := c.EmailIDs(ctx(t), a.ID, map[string]any{"inMailbox": boxes["junk"]}, 50)
		if err != nil {
			t.Fatal(err)
		}
		heads, err := c.EmailHeads(ctx(t), a.ID, ids)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(heads, func(e mailhost.Email) bool { return e.Subject == delivered })
	})

	heads, err := c.EmailHeads(ctx(t), a.ID, []string{made.ID})
	if err != nil || len(heads) != 1 {
		t.Fatalf("the imported message reads back: %v %+v", err, heads)
	}
	if got := heads[0].MailboxIDs; len(got) != 1 || !got[boxes["inbox"]] {
		t.Errorf("the imported message stays only in Inbox, the spam filter moved it: %v (junk %s)", got, boxes["junk"])
	}
	if heads[0].Keywords["$junk"] {
		t.Errorf("the imported message is marked $junk: %v", heads[0].Keywords)
	}
}

// IE-1: an imported message raises no message-ingest event, so TeamUp's
// webhook never hears of it and sends no notification.
func TestFactImportSendsNoEvent(t *testing.T) {
	c := mailtest.Engine(t)
	const secret = "facts-import-secret"
	mailtest.WithServerSettings(t, c, func() {
		h := mailtest.ListenForEvents(t, secret, nil)
		decl := mailhost.DefaultDeclaration()
		decl.EventsURL, decl.EventsSecret = h.URL, secret
		if _, err := c.Apply(ctx(t), decl); err != nil {
			t.Fatal(err)
		}
		d := mailtest.Domain(t, c)
		a, boxes := factAccount(t, c, d, "evfact")
		to := "evfact@" + d.Name
		ingest := func(e mailhost.Event) bool {
			return strings.HasPrefix(e.Type, "message-ingest.") && slices.Contains(e.Fields().Recipients(), to)
		}
		// Control first: the webhook is live once a delivered message's
		// event has reached it.
		mailtest.Deliver(t, to, "ingest "+d.Name)
		h.Await(t, time.Minute, ingest, func() { mailtest.Deliver(t, to, "ingest "+d.Name) })

		raw := oldMessage(outsider("old"), to, "imported "+mailtest.Name())
		importOld(t, c, a.ID, raw, []string{boxes["inbox"]}, nil)
		time.Sleep(5 * time.Second)
		for _, e := range h.Events() {
			if !strings.HasPrefix(e.Type, "message-ingest.") {
				continue
			}
			if id := e.Fields().MessageID; id != "" && strings.Contains(string(raw), "<"+id+">") {
				t.Errorf("the import raised %s: %s", e.Type, e.Data)
			}
		}
	})
}

// IE-1: receivedAt reads back as given, with the keywords given, and the
// mark of an imported message.
func TestFactImportKeepsDateAndKeywords(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "datefact")
	made := importOld(t, c, a.ID, oldMessage(outsider("old"), "datefact@"+d.Name, "dated "+mailtest.Name()),
		[]string{boxes["inbox"]}, []string{"$seen", "$flagged", mailhost.KeywordImported})
	heads, err := c.EmailHeads(ctx(t), a.ID, []string{made.ID})
	if err != nil || len(heads) != 1 {
		t.Fatalf("the imported message reads back: %v %+v", err, heads)
	}
	if !heads[0].ReceivedAt.Equal(oldDate) {
		t.Errorf("receivedAt is %s, imported as %s", heads[0].ReceivedAt, oldDate)
	}
	for _, k := range []string{"$seen", "$flagged", mailhost.KeywordImported} {
		if !heads[0].Keywords[k] {
			t.Errorf("keyword %s kept: %v", k, heads[0].Keywords)
		}
	}
}

// IE-1: one import with two mailboxIds is one message listed in both.
func TestFactImportManyFolders(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "boxfact")
	top, err := c.MakeFolderUnder(ctx(t), a.ID, "Imported from old.example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	clients, err := c.MakeFolderUnder(ctx(t), a.ID, "Clients", top)
	if err != nil {
		t.Fatal(err)
	}
	made := importOld(t, c, a.ID, oldMessage(outsider("old"), "boxfact@"+d.Name, "two folders "+mailtest.Name()),
		[]string{boxes["inbox"], clients}, nil)
	for name, box := range map[string]string{"Inbox": boxes["inbox"], "Clients": clients} {
		ids, err := c.EmailIDs(ctx(t), a.ID, map[string]any{"inMailbox": box}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(ids, made.ID) {
			t.Errorf("the message is listed in %s: %v", name, ids)
		}
	}
	all, err := c.EmailIDs(ctx(t), a.ID, map[string]any{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("one message in the account, found %d", len(all))
	}
}

// IE-2: Email/import into a full account answers overQuota.
func TestFactImportOverQuota(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "quotafact")
	raw := oldMessage(outsider("old"), "quotafact@"+d.Name, "too big "+mailtest.Name(), "X-Padding: "+strings.Repeat("x", 900))
	raw = append(raw, bytes.Repeat([]byte(strings.Repeat("y", 76)+"\r\n"), 400)...)
	up, err := c.Upload(ctx(t), a.ID, bytes.NewReader(raw), "message/rfc822")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	small := int64(4096)
	if err := c.SetDiskQuota(ctx(t), a.ID, &small); err != nil {
		t.Fatal(err)
	}
	_, err = c.ImportEmailAt(ctx(t), a.ID, up.BlobID, []string{boxes["inbox"]}, nil, oldDate)
	var me *mailhost.MethodError
	if !errors.As(err, &me) || me.Type != "overQuota" {
		t.Fatalf("Email/import into a full account answers overQuota, got %v", err)
	}
	if !errors.Is(err, mailhost.ErrOverQuota) {
		t.Errorf("and mailhost names it ErrOverQuota: %v", err)
	}
}

// IE-3: the engine advertises a largest upload of 50,000,000 bytes
// (maxUploadSize), but its recovery administrator holds the unlimitedUploads
// permission, which Stalwart exempts from it (and Email/import from
// maxMessageSize): an upload of 50,000,001 bytes as TeamUp is taken and can
// be imported. So the engine does not bound what TeamUp writes, and TeamUp
// bounds every message it writes at mailhost.MaxUploadBytes itself.
func TestFactUploadOverLimit(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "sizefact")
	raw := oldMessage(outsider("big"), "sizefact@"+d.Name, "over the advertised limit")
	body := append(raw, bytes.Repeat([]byte("x"), mailhost.MaxUploadBytes+1-len(raw))...)
	up, err := c.Upload(ctx(t), a.ID, bytes.NewReader(body), "message/rfc822")
	if err != nil {
		t.Fatalf("an upload of %d bytes as the recovery administrator is taken: %v", len(body), err)
	}
	if up.Size != int64(len(body)) {
		t.Errorf("the engine kept %d bytes of %d", up.Size, len(body))
	}
	if _, err := c.ImportEmailAt(ctx(t), a.ID, up.BlobID, []string{boxes["inbox"]}, nil, oldDate); err != nil {
		t.Errorf("and Email/import takes it: %v", err)
	}
}

// IE-4: Email/query with after and before one second apart finds an
// imported message by its receivedAt among 200 of other dates.
func TestFactQueryByReceivedAt(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, boxes := factAccount(t, c, d, "queryfact")
	to := "queryfact@" + d.Name
	for i := range 200 {
		raw := oldMessage(outsider("other"), to, fmt.Sprintf("other %d", i))
		up, err := c.Upload(ctx(t), a.ID, bytes.NewReader(raw), "message/rfc822")
		if err != nil {
			t.Fatal(err)
		}
		at := oldDate.Add(time.Duration(i+1) * 37 * time.Minute)
		if i%2 == 1 {
			at = oldDate.Add(-time.Duration(i+1) * 37 * time.Minute)
		}
		if _, err := c.ImportEmailAt(ctx(t), a.ID, up.BlobID, []string{boxes["inbox"]}, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	made := importOld(t, c, a.ID, oldMessage(outsider("old"), to, "the one"), []string{boxes["inbox"]}, nil)
	ids, err := c.EmailIDs(ctx(t), a.ID, map[string]any{
		"after":  oldDate.Format(time.RFC3339),
		"before": oldDate.Add(time.Second).Format(time.RFC3339),
	}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != made.ID {
		t.Errorf("the query finds only the message at %s: %v, want [%s]", oldDate, ids, made.ID)
	}
}
