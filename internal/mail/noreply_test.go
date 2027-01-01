package mail_test

// MD-14 and MD-15: TeamUp's own messages from noreply@ the organization's
// primary domain, through the real mail engine, signed with the domain's DKIM
// key; and the setup wizard's mail server whenever noreply@ is off or the
// engine cannot take the message. Written before the build, from
// .scratch/mail/spec.md section 1.

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

const noreplyAuthSecret = "noreply-tests-secret-0123456789abcdef"

// wizardConfig is the setup wizard's "smtp" setting, pointing at Mailpit.
type wizardConfig struct{ s mail.Settings }

func (w wizardConfig) GetConfigInto(_ context.Context, _ uuid.UUID, key string, dst interface{}) error {
	if key != "smtp" {
		return mail.ErrNotConfigured
	}
	*(dst.(*mail.Settings)) = w.s
	return nil
}

func wizardToMailpit(t *testing.T) mail.Settings {
	t.Helper()
	host, port, err := net.SplitHostPort(mailtest.Mailpit(t).SMTPAddr())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return mail.Settings{Host: host, Port: p, From: "Wizard Sender <wizard@example.test>"}
}

func uniqueTo() string { return "pat-" + uuid.NewString()[:8] + "@example.org" }

// noreplyOrg is an organization that has proved a domain, published every
// record, and switched noreply@ on, through internal/mailsetup as an
// administrator would.
func noreplyOrg(t *testing.T) (*mailsetup.Service, uuid.UUID, string, *dnstest.Server) {
	t.Helper()
	engine := mailtest.Engine(t)
	env := mailtest.Environment(t)
	pool := testsupport.DB(t)
	dns := dnstest.Start(t)
	greet, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = greet.Close() })
	go func() {
		for {
			c, err := greet.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 mx.example.org ESMTP\r\n"))
			_ = c.Close()
		}
	}()
	svc, err := mailsetup.NewService(pool, engine, mailsetup.Config{
		OwnHost: "teamup.example.test", MailHostname: "mail.example.test", PublicIP: "192.0.2.10",
		DNSServers: []string{dns.Addr()}, Port25Probe: greet.Addr().String(),
		DefaultRoute: env.Route, Submission: env.Submission,
	}, noreplyAuthSecret)
	if err != nil {
		t.Fatal(err)
	}
	org := testsupport.SeedOrg(t, pool)
	admin := testsupport.SeedUser(t, pool, org, "admin-"+uuid.NewString()[:8]+"@example.test", "admin")
	ctx := context.Background()

	name := mailtest.Name()
	mailtest.CleanupDomain(t, engine, name)
	d, err := svc.AddDomain(ctx, org.ID, admin, name)
	if err != nil {
		t.Fatal(err)
	}
	dns.SetTXT(d.VerifyName, d.VerifyValue)
	if d, err = svc.Verify(ctx, org.ID, admin, d.ID); err != nil || !d.Verified {
		t.Fatalf("prove the domain: %v %+v", err, d)
	}
	inEngine, err := engine.DomainByName(ctx, name)
	if err != nil {
		t.Fatalf("the domain is in the engine: %v", err)
	}
	keys, err := engine.DKIMKeys(ctx, inEngine.ID)
	if err != nil {
		t.Fatal(err)
	}
	dns.SetA("mail.example.test", "192.0.2.10")
	dns.SetTXT(name, "v=spf1 ip4:192.0.2.10 ~all")
	dns.SetTXT("_dmarc."+name, "v=DMARC1; p=quarantine")
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		dns.SetTXT(k.Selector+"._domainkey."+name, "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
	if _, err := svc.Port25Test(ctx, org.ID, admin); err != nil {
		t.Fatal(err)
	}
	if s, err := svc.SetNoreply(ctx, org.ID, admin, true); err != nil || !s.NoreplyOn {
		t.Fatalf("switch noreply@ on: %v %+v", err, s)
	}
	return svc, org.ID, name, dns
}

func source(svc *mailsetup.Service) mail.NoreplySource {
	return func(ctx context.Context, orgID uuid.UUID) (mail.EngineSender, bool) {
		n, ok := svc.Noreply(ctx, orgID)
		return mail.EngineSender{Addr: n.Addr, Username: n.Username, Password: n.Password, From: n.From}, ok
	}
}

// MD-14.
func TestNoreplySendsSignedFromTheDomain(t *testing.T) {
	svc, orgID, domain, dns := noreplyOrg(t)
	box := mailtest.Mailpit(t)
	m := mail.NewService(wizardConfig{wizardToMailpit(t)}, "https://teamup.example.test", zerolog.Nop())
	m.SetNoreply(source(svc))

	to := uniqueTo()
	if err := m.Send(context.Background(), orgID, m.PasswordResetMessage("Acme", "Pat", to, "tok", 30*time.Minute)); err != nil {
		t.Fatalf("send the reset message: %v", err)
	}
	got := box.To(to, "Reset your Acme password")
	if got.From.Address != "noreply@"+domain {
		t.Errorf("MD-14: it comes from noreply@%s, got %+v", domain, got.From)
	}
	raw := box.Raw(got.ID)
	resolver := mailsetup.NewResolver([]string{dns.Addr()})
	verifications, err := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT: func(name string) ([]string, error) { return resolver.TXT(context.Background(), name) },
	})
	if err != nil {
		t.Fatalf("read the message's signatures: %v", err)
	}
	signed := false
	for _, v := range verifications {
		if v.Domain == domain && v.Err == nil {
			signed = true
		}
		if v.Err != nil {
			t.Logf("a signature did not verify: %s %v", v.Domain, v.Err)
		}
	}
	if !signed {
		t.Errorf("MD-14: a DKIM signature of %s verifies against the published key; got %d signatures:\n%s", domain, len(verifications), headerOf(raw))
	}
}

func headerOf(raw []byte) string {
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i > 0 {
		return string(raw[:i])
	}
	return string(raw)
}

// MD-14: with noreply@ off, nothing changes.
func TestNoreplyOffUsesWizardSettings(t *testing.T) {
	box := mailtest.Mailpit(t)
	m := mail.NewService(wizardConfig{wizardToMailpit(t)}, "https://teamup.example.test", zerolog.Nop())
	m.SetNoreply(func(context.Context, uuid.UUID) (mail.EngineSender, bool) { return mail.EngineSender{}, false })
	to := uniqueTo()
	if err := m.Send(context.Background(), uuid.New(), m.PasswordResetMessage("Acme", "Pat", to, "tok", 30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := box.To(to, "Reset your Acme password"); got.From.Address != "wizard@example.test" {
		t.Errorf("MD-14: with noreply@ off it goes through the wizard's settings as before: %+v", got.From)
	}
}

// MD-15.
func TestNoreplyFallsBackWhenEngineIsDown(t *testing.T) {
	svc, orgID, _, _ := noreplyOrg(t)
	box := mailtest.Mailpit(t)
	var logs bytes.Buffer
	m := mail.NewService(wizardConfig{wizardToMailpit(t)}, "https://teamup.example.test", zerolog.New(&logs))
	// The organization has noreply@ on, and the engine has stopped: nothing
	// listens where its submission port was.
	stopped, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := stopped.Addr().String()
	_ = stopped.Close()
	m.SetNoreply(func(ctx context.Context, org uuid.UUID) (mail.EngineSender, bool) {
		e, ok := source(svc)(ctx, org)
		e.Addr = dead
		return e, ok
	})

	to := uniqueTo()
	start := time.Now()
	if err := m.Send(context.Background(), orgID, m.PasswordResetMessage("Acme", "Pat", to, "tok", 30*time.Minute)); err != nil {
		t.Fatalf("MD-15: the message still goes: %v", err)
	}
	if got := box.To(to, "Reset your Acme password"); got.From.Address != "wizard@example.test" {
		t.Errorf("MD-15: through the wizard's settings: %+v", got.From)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("falling back is quick, took %s", took)
	}
	if !strings.Contains(logs.String(), "sending through the setup wizard's mail server instead") {
		t.Errorf("MD-15: the fallback is logged: %s", logs.String())
	}
}
