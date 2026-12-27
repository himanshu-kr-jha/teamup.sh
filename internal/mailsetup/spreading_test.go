package mailsetup

// Found on the first real install (27 December 2026): right after the
// records were added, some of Cloudflare's caches still had the answer from
// before (a negative answer kept for the zone's SOA minimum), so rows
// flipped between Working and Not found on each Check. A record one server
// lacks but another has is still spreading: OK with a note, never red, and
// never counted toward the administrators' alert.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailsetup/dnstest"
)

// staleAndFresh is two DNS servers: the first answers as a cache that has
// not seen the new records, the second has them all.
func staleAndFresh(t *testing.T) (stale, fresh *dnstest.Server, r *Resolver) {
	t.Helper()
	stale, fresh = dnstest.Start(t), dnstest.Start(t)
	r = NewResolver([]string{stale.Addr(), fresh.Addr()})
	r.Timeout = 2 * time.Second
	return stale, fresh, r
}

func TestRecordSeenBySomeServersIsSpreading(t *testing.T) {
	stale, fresh, r := staleAndFresh(t)
	tg := testTarget()
	fresh.SetTXT("_teamup-verify.example.test", "teamup-verify=tok123")
	fresh.SetA(mailHostname, publicIP)
	fresh.SetPTR(publicIP, mailHostname)
	fresh.SetTXT("example.test", "v=spf1 ip4:"+publicIP+" ~all")
	goodDKIM(fresh)
	fresh.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	// The stale cache has the domain's old SPF record and nothing else.
	stale.SetTXT("example.test", "v=spf1 include:_spf.google.com ~all")

	for _, c := range runChecks(context.Background(), r, tg, time.Now()) {
		if c.Record == "mx" {
			continue
		}
		if c.State != StateOK || c.Note != SentenceSpreading {
			t.Errorf("%s, seen by one server of two, is OK and still spreading: %+v", c.Record, c)
		}
	}
	if c := withSpreading(checkVerify)(context.Background(), r, tg); c.State != StateOK || c.Note != SentenceSpreading {
		t.Errorf("proving the domain counts a record some servers see: %+v", c)
	}

	// Once every server has them, nothing is said.
	stale.Reset()
	fresh.Reset()
	for _, d := range []*dnstest.Server{stale, fresh} {
		d.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	}
	if c := withSpreading(checkDMARC)(context.Background(), r, tg); c.State != StateOK || c.Note != "" {
		t.Errorf("a record every server has is just OK: %+v", c)
	}
	// And a record no server has is missing, and a wrong one is wrong.
	if c := withSpreading(checkVerify)(context.Background(), r, tg); c.State != StateMissing || c.Note != "" {
		t.Errorf("a record no server has is missing: %+v", c)
	}
	for _, d := range []*dnstest.Server{stale, fresh} {
		d.SetTXT("_teamup-verify.example.test", "teamup-verify=nope")
	}
	if c := withSpreading(checkVerify)(context.Background(), r, tg); c.State != StateWrong || c.Note != "" {
		t.Errorf("a record every server has wrong is wrong: %+v", c)
	}
}

// The p=none advice stays beside the spreading note.
func TestSpreadingKeepsTheDMARCAdvice(t *testing.T) {
	_, fresh, r := staleAndFresh(t)
	fresh.SetTXT("_dmarc.example.test", "v=DMARC1; p=none")
	c := withSpreading(checkDMARC)(context.Background(), r, testTarget())
	if c.State != StateOK || c.Note != SentenceSpreading+" "+SentenceDMARCNone {
		t.Errorf("both notes: %+v", c)
	}
}

// A record still spreading is never a failing run: two daily checks an hour
// apart against a stale cache tell nobody, and nothing is failing.
func TestSpreadingIsNotAFailure(t *testing.T) {
	w, id := recheckWorld(t)
	stale := dnstest.Start(t)
	w.svc.resolver = NewResolver([]string{stale.Addr(), w.dns.Addr()})
	w.svc.resolver.Timeout = 2 * time.Second
	for i := 0; i < 2; i++ {
		w.now = w.now.Add(25 * time.Hour)
		w.recheck()
		w.now = w.now.Add(time.Hour)
		w.recheck()
	}
	if n := w.notes.count(); n != 0 {
		t.Errorf("a record still spreading notifies nobody, got %d", n)
	}
	var failing int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_dns_checks WHERE domain_id = $1 AND (state <> 'ok' OR failing_since IS NOT NULL)`, id).
		Scan(&failing); err != nil {
		t.Fatal(err)
	}
	if failing != 0 {
		t.Errorf("no record is failing, %d are", failing)
	}
}

// The engine's settings name every domain the engine has, and the
// resolver the engine is to ask (TEAMUP_MAIL_ENGINE_DNS).
func TestDeclarationNamesTheDomainsAndTheEnginesResolver(t *testing.T) {
	w := newWorld(t, false)
	w.svc.cfg.EngineDNS = "10.53.53.53"
	live := w.domainRow("live-"+w.org.ID.String()[:8]+".example.test", true, nil)
	gone := w.domainRow("gone-"+w.org.ID.String()[:8]+".example.test", false, nil)
	waiting := w.domainRow("waiting-"+w.org.ID.String()[:8]+".example.test", false, nil)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_domains SET engine_id = 'e-' || left(id::text, 8) WHERE id = ANY($1)`, []uuid.UUID{live, gone}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_domains SET removed_at = NOW() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	d, err := w.svc.Declaration(w.ctx())
	if err != nil {
		t.Fatal(err)
	}
	name := func(id any) string {
		var n string
		if err := w.pool.QueryRow(w.ctx(), `SELECT name FROM mail_domains WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if !slices.Contains(d.LocalDomains, name(live)) {
		t.Errorf("a domain in the engine is one of the server's: %v", d.LocalDomains)
	}
	if slices.Contains(d.LocalDomains, name(gone)) || slices.Contains(d.LocalDomains, name(waiting)) {
		t.Errorf("a removed domain, and one not yet in the engine, are not: %v", d.LocalDomains)
	}
	if !slices.Contains(d.LocalDomains, mailHostname) {
		t.Errorf("nor is the mail host name forgotten: %v", d.LocalDomains)
	}
	if d.DNSResolver != "10.53.53.53" {
		t.Errorf("the engine asks the server's own resolver: %q", d.DNSResolver)
	}
}
