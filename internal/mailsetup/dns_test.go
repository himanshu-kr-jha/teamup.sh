package mailsetup

// MD-8 and MD-9: every check against a fake DNS server.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailsetup/dnstest"
)

const (
	edKey  = "mfe/uyJlO3FaM0iPRsMY6PiRgtQFudol8JiDxkPBZAI="
	rsaKey = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA6bdxoujwHEUOW7H90O+Olk3hpDIEdAoL5kLK/+jGy+W4oyiQPat7CstIagvx27Nh1pvRUtONU+JSE9awa50ED0cvsqbhBYhLIxB6XUOkxHjc/+B+8Hf1K8iCuR2UyXVAnSNeBWj7szkBLDL5mot6tgSxCH2e6LqivjzsQ26IR14/C5PkAoRUuv8oR2s9+6ufc+ZTzWtdf2SMkEY8qQtpP/IZRmvghDEMFLdnWeGyTBK+OgVf9e3Fxk0P3AOkwEIc6JrmihxxP2QoOj/EgPyqxUAHSv1xUS7ryhlNxfUE58PIcqbGLAgACbWJzdBPLrrHMAomSdkSbcuvtiHigRQj8wIDAQAB"
)

func testTarget() target {
	return target{
		Domain: "example.test", Token: "tok123", MailHostname: mailHostname, PublicIP: publicIP, Primary: true,
		DKIM: []DKIMKey{
			{Selector: "v1-ed25519-20261220", Algorithm: "Dkim1Ed25519Sha256", PublicKey: edKey},
			{Selector: "v1-rsa-20261220", Algorithm: "Dkim1RsaSha256", PublicKey: rsaKey},
		},
		RelayKind: "none",
	}
}

func goodDKIM(d *dnstest.Server) {
	d.SetTXT("v1-ed25519-20261220._domainkey.example.test", "v=DKIM1; k=ed25519; h=sha256; p="+edKey)
	d.SetTXT("v1-rsa-20261220._domainkey.example.test", "v=DKIM1; k=rsa; h=sha256; p="+rsaKey)
}

// MD-8.
func TestChecks(t *testing.T) {
	type checkFn func(context.Context, *Resolver, target) Check
	cases := []struct {
		name    string
		check   checkFn
		records func(d *dnstest.Server)
		tweak   func(t *target)
		want    CheckState
		say     string // in found, fix or note
	}{
		{"ownership ok", checkVerify, func(d *dnstest.Server) {
			d.SetTXT("_teamup-verify.example.test", "something-else", "teamup-verify=tok123")
		}, nil, StateOK, ""},
		{"ownership missing", checkVerify, func(*dnstest.Server) {}, nil, StateMissing, ""},
		{"ownership wrong", checkVerify, func(d *dnstest.Server) { d.SetTXT("_teamup-verify.example.test", "teamup-verify=nope") }, nil, StateWrong, "teamup-verify=nope"},

		{"mail host ok", checkHost, func(d *dnstest.Server) { d.SetA(mailHostname, publicIP) }, nil, StateOK, ""},
		{"mail host missing", checkHost, func(*dnstest.Server) {}, nil, StateMissing, ""},
		{"mail host wrong", checkHost, func(d *dnstest.Server) { d.SetA(mailHostname, "198.51.100.7") }, nil, StateWrong, "198.51.100.7"},

		{"reverse DNS ok", checkPTR, func(d *dnstest.Server) { d.SetPTR(publicIP, mailHostname) }, nil, StateOK, ""},
		{"reverse DNS missing", checkPTR, func(*dnstest.Server) {}, nil, StateMissing, ""},
		{"reverse DNS wrong", checkPTR, func(d *dnstest.Server) {
			d.SetPTR(publicIP, "ec2-192-0-2-10.ap-south-1.compute.amazonaws.com")
		}, nil, StateWrong, "ec2-192-0-2-10"},

		{"SPF ok by address", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "google-site-verification=abc", "v=spf1 ip4:"+publicIP+" -all")
		}, nil, StateOK, ""},
		{"SPF ok by a network", checkSPF, func(d *dnstest.Server) { d.SetTXT("example.test", "v=spf1 ip4:192.0.2.0/24 ~all") }, nil, StateOK, ""},
		{"SPF ok by a:", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 a:"+mailHostname+" ~all")
			d.SetA(mailHostname, publicIP)
		}, nil, StateOK, ""},
		{"SPF ok by mx", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 mx ~all")
			d.SetMX("example.test", mailHostname, 10)
			d.SetA(mailHostname, publicIP)
		}, nil, StateOK, ""},
		{"SPF missing", checkSPF, func(d *dnstest.Server) { d.SetTXT("example.test", "not spf") }, nil, StateMissing, ""},
		{"SPF wrong: does not allow the server", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 include:_spf.google.com ~all")
			d.SetTXT("_spf.google.com", "v=spf1 ip4:35.190.247.0/24 ~all")
		}, nil, StateWrong, ""},
		{"SPF wrong: two records", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 ip4:"+publicIP+" ~all", "v=spf1 include:_spf.google.com ~all")
		}, nil, StateWrong, SentenceOneSPF},
		{"SPF ok through two nested includes", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 include:one.example.net -all")
			d.SetTXT("one.example.net", "v=spf1 include:two.example.net -all")
			d.SetTXT("two.example.net", "v=spf1 ip4:"+publicIP+" -all")
		}, nil, StateOK, ""},
		{"SPF include loop", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 include:loop.example.net -all")
			d.SetTXT("loop.example.net", "v=spf1 include:example.test -all")
		}, nil, StateWrong, SentenceSPFTooDeep},
		{"SPF through Amazon SES", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 include:amazonses.com ~all")
		}, func(t *target) { t.RelayKind = "ses" }, StateOK, ""},
		{"SPF without the relay's include", checkSPF, func(d *dnstest.Server) {
			d.SetTXT("example.test", "v=spf1 ip4:"+publicIP+" ~all")
		}, func(t *target) { t.RelayKind = "postmark" }, StateWrong, "include:spf.mtasrv.net"},

		{"DKIM ok", checkDKIM, goodDKIM, nil, StateOK, ""},
		{"DKIM split into several strings", checkDKIM, func(d *dnstest.Server) {
			d.SetTXT("v1-ed25519-20261220._domainkey.example.test", "v=DKIM1; k=ed25519; p="+edKey)
			d.SetTXTSplit("v1-rsa-20261220._domainkey.example.test", "v=DKIM1; k=rsa; h=sha256; p="+rsaKey[:200], rsaKey[200:300], rsaKey[300:])
		}, nil, StateOK, ""},
		{"DKIM missing", checkDKIM, func(d *dnstest.Server) {
			d.SetTXT("v1-ed25519-20261220._domainkey.example.test", "v=DKIM1; k=ed25519; p="+edKey)
		}, nil, StateMissing, ""},
		{"DKIM wrong: a key cut short", checkDKIM, func(d *dnstest.Server) {
			d.SetTXT("v1-ed25519-20261220._domainkey.example.test", "v=DKIM1; k=ed25519; p="+edKey)
			d.SetTXT("v1-rsa-20261220._domainkey.example.test", "v=DKIM1; k=rsa; p="+rsaKey[:255])
		}, nil, StateWrong, ""},

		{"DMARC ok", checkDMARC, func(d *dnstest.Server) {
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=quarantine; rua=mailto:x@example.test")
		}, nil, StateOK, ""},
		{"DMARC through a CNAME", checkDMARC, func(d *dnstest.Server) {
			d.SetCNAME("_dmarc.example.test", "example-test.dmarc.provider.example")
			d.SetTXT("example-test.dmarc.provider.example", "v=DMARC1; p=reject")
		}, nil, StateOK, ""},
		{"DMARC p=none", checkDMARC, func(d *dnstest.Server) { d.SetTXT("_dmarc.example.test", "v=DMARC1; p=none") }, nil, StateOK, SentenceDMARCNone},
		{"DMARC missing", checkDMARC, func(*dnstest.Server) {}, nil, StateMissing, ""},
		{"DMARC wrong: no policy", checkDMARC, func(d *dnstest.Server) { d.SetTXT("_dmarc.example.test", "v=DMARC1; rua=mailto:x@example.test") }, nil, StateWrong, ""},
		{"DMARC wrong: two records", checkDMARC, func(d *dnstest.Server) {
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=none", "v=DMARC1; p=reject")
		}, nil, StateWrong, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := dnstest.Start(t)
			tc.records(d)
			r := NewResolver([]string{d.Addr()})
			r.Timeout = 2 * time.Second
			tg := testTarget()
			if tc.tweak != nil {
				tc.tweak(&tg)
			}
			start := time.Now()
			c := tc.check(context.Background(), r, tg)
			if time.Since(start) > 5*time.Second {
				t.Errorf("MD-8: the check took %s", time.Since(start))
			}
			if c.State != tc.want {
				t.Errorf("MD-8: state %s, want %s (found %q, fix %q)", c.State, tc.want, c.Found, c.Fix)
			}
			if c.Expected == "" || (c.State != StateOK && c.Fix == "") {
				t.Errorf("a check says what it expected and how to fix it: %+v", c)
			}
			if tc.say != "" && !strings.Contains(c.Found+" "+c.Fix+" "+c.Note, tc.say) {
				t.Errorf("says %q: %+v", tc.say, c)
			}
		})
	}

	mx := checkMX(testTarget())
	if mx.State != StateNotYet || mx.Fix != SentenceMXNotYet {
		t.Errorf("MD-23: the MX row is not checked in stage 1: %+v", mx)
	}
}

// MD-9: a DNS question nobody answers is "error", never "wrong" or "missing".
func TestDNSTimeoutIsErrorNotWrong(t *testing.T) {
	d := dnstest.Start(t)
	tg := testTarget()
	for _, name := range []string{"_teamup-verify.example.test", mailHostname, "10.2.0.192.in-addr.arpa", "example.test",
		"v1-ed25519-20261220._domainkey.example.test", "v1-rsa-20261220._domainkey.example.test", "_dmarc.example.test"} {
		d.Drop(name)
	}
	r := NewResolver([]string{d.Addr()})
	r.Timeout = 500 * time.Millisecond
	for _, c := range runChecks(context.Background(), r, tg, time.Now()) {
		if c.Record == "mx" {
			continue
		}
		if c.State != StateError || c.Found != SentenceDNSError {
			t.Errorf("MD-9: %s on a timeout is error with %q: %+v", c.Record, SentenceDNSError, c)
		}
	}

	// And a stored green record stays green, and nobody is told, however
	// many times DNS does not answer.
	w := newWorld(t, false)
	w.svc.resolver = r
	id := w.domainRow("example.test", true, tg.DKIM)
	good := dnstest.Start(t)
	good.SetTXT("_teamup-verify.example.test", "teamup-verify="+w.token(id.String()))
	good.SetA(mailHostname, publicIP)
	good.SetPTR(publicIP, mailHostname)
	good.SetTXT("example.test", "v=spf1 ip4:"+publicIP+" ~all")
	goodDKIM(good)
	good.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	w.svc.resolver = NewResolver([]string{good.Addr()})
	w.now = time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	if err := w.svc.Recheck(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.svc.resolver = r
	for i := 1; i <= 3; i++ {
		w.now = w.now.Add(24 * time.Hour)
		if err := w.svc.Recheck(w.ctx()); err != nil {
			t.Fatal(err)
		}
		w.now = w.now.Add(time.Hour)
		if err := w.svc.Recheck(w.ctx()); err != nil {
			t.Fatal(err)
		}
	}
	if n := w.notes.count(); n != 0 {
		t.Errorf("MD-9: a timeout never notifies, got %d", n)
	}
	var bad int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_dns_checks WHERE domain_id = $1 AND state <> 'ok'`, id).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad != 0 {
		t.Errorf("MD-9: the stored records stay green through timeouts, %d are not", bad)
	}
}
