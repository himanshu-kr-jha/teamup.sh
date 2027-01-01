package mailsetup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// CheckState is how one DNS record stands.
type CheckState string

const (
	StateOK      CheckState = "ok"
	StateMissing CheckState = "missing"
	StateWrong   CheckState = "wrong"
	// StateError is a question DNS did not answer: never red, never notified.
	StateError CheckState = "error"
	// StateNotYet is the MX row of stage 1, shown grey and never checked.
	StateNotYet CheckState = "not-yet"
)

// Check is one row of a domain's checks.
type Check struct {
	Record    string     `json:"record"` // verify | host | ptr | spf | dkim | dmarc | mx | bimi
	State     CheckState `json:"state"`
	Expected  string     `json:"expected"`
	Found     string     `json:"found"`
	Fix       string     `json:"fix"`
	Note      string     `json:"note,omitempty"` // the DMARC p=none advice
	CheckedAt time.Time  `json:"checkedAt"`
}

// The records, in the order the screen lists them.
var recordOrder = []string{"verify", "host", "ptr", "spf", "dkim", "dmarc", "mx"}

// RecordName is a record's name in sentences ("The DKIM record for ...").
func RecordName(record string) string {
	switch record {
	case "verify":
		return "Ownership"
	case "host":
		return "Mail host"
	case "ptr":
		return "Reverse DNS"
	default:
		return strings.ToUpper(record)
	}
}

// Sentences the screen and the tests share.
const (
	SentenceDNSError  = "Could not ask DNS just now"
	SentenceOneSPF    = "There must be only one SPF record."
	SentenceMXNotYet  = "Not yet. Change MX only when mailboxes are ready."
	SentenceDMARCNone = "Move p=none to p=quarantine after a clean month of reports."
	// SentenceSpreading is the note on a record some DNS servers already
	// answer and others do not yet.
	SentenceSpreading = "Seen by some DNS servers, still spreading; check again in a few minutes."
)

// DKIMKey is a key the engine signs a domain's mail with.
type DKIMKey struct {
	Selector  string `json:"selector"`
	Algorithm string `json:"algorithm"`
	PublicKey string `json:"publicKey"`
}

// target is what a domain's checks compare against.
type target struct {
	Domain       string
	Token        string
	MailHostname string
	PublicIP     string
	Primary      bool
	DKIM         []DKIMKey
	RelayKind    string // none | ses | postmark | other
	// MailboxesOn makes the MX row live: from then mail is to come here.
	MailboxesOn bool
	// BIMI is the domain's logo, when it has one: its record is checked too.
	BIMI *bimiTarget
}

// relayIncludes is the SPF include each relay's mail is sent under.
var relayIncludes = map[string]string{
	"ses":      "include:amazonses.com",
	"postmark": "include:spf.mtasrv.net",
}

// VerifyName is where the ownership record goes.
func VerifyName(domain string) string { return "_teamup-verify." + domain }

// VerifyValue is the ownership record's value.
func VerifyValue(token string) string { return "teamup-verify=" + token }

// checkVerify is the ownership record.
func checkVerify(ctx context.Context, r *Resolver, t target) Check {
	want := VerifyValue(t.Token)
	c := Check{Record: "verify", Expected: fmt.Sprintf("TXT %s = %s", VerifyName(t.Domain), want),
		Fix: fmt.Sprintf("Add a TXT record named %s with the value %s at your DNS provider.", VerifyName(t.Domain), want)}
	values, err := r.TXT(ctx, VerifyName(t.Domain))
	if err != nil {
		return dnsError(c)
	}
	c.Found = strings.Join(values, "\n")
	switch {
	case len(values) == 0:
		c.State = StateMissing
	case contains(values, want):
		c.State = StateOK
	default:
		c.State = StateWrong
		c.Fix = fmt.Sprintf("The TXT record %s has another value. Change it to %s.", VerifyName(t.Domain), want)
	}
	return c
}

func dnsError(c Check) Check {
	c.State = StateError
	c.Found = SentenceDNSError
	c.Fix = "Check again in a minute."
	return c
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if strings.TrimSpace(v) == want {
			return true
		}
	}
	return false
}

// checkHost is the mail host name's A record.
func checkHost(ctx context.Context, r *Resolver, t target) Check {
	c := Check{Record: "host", Expected: fmt.Sprintf("A %s = %s", t.MailHostname, t.PublicIP),
		Fix: fmt.Sprintf("Add an A record named %s pointing to %s. It must be an A record, not a CNAME.", t.MailHostname, t.PublicIP)}
	if t.MailHostname == "" || t.PublicIP == "" {
		c.State = StateError
		c.Found = "This server has no mail host name or public address set (MAIL_HOSTNAME, TEAMUP_PUBLIC_IP)."
		c.Fix = "Ask whoever runs this server to set them."
		return c
	}
	ips, err := r.A(ctx, t.MailHostname)
	if err != nil {
		return dnsError(c)
	}
	c.Found = strings.Join(ips, ", ")
	switch {
	case len(ips) == 0:
		c.State = StateMissing
	case contains(ips, t.PublicIP):
		c.State = StateOK
	default:
		c.State = StateWrong
	}
	return c
}

// checkPTR is the server address's reverse DNS, which belongs to the server
// and so shows on the primary domain only.
func checkPTR(ctx context.Context, r *Resolver, t target) Check {
	c := Check{Record: "ptr", Expected: fmt.Sprintf("PTR %s = %s", t.PublicIP, t.MailHostname),
		Fix: fmt.Sprintf("Ask whoever hosts this server to set the reverse DNS of %s to %s (on AWS: Update reverse DNS on the Elastic IP).", t.PublicIP, t.MailHostname)}
	if t.MailHostname == "" || t.PublicIP == "" {
		c.State = StateError
		c.Found = "This server has no mail host name or public address set (MAIL_HOSTNAME, TEAMUP_PUBLIC_IP)."
		c.Fix = "Ask whoever runs this server to set them."
		return c
	}
	names, err := r.PTR(ctx, t.PublicIP)
	if err != nil {
		return dnsError(c)
	}
	c.Found = strings.Join(names, ", ")
	switch {
	case len(names) == 0:
		c.State = StateMissing
	case containsFold(names, t.MailHostname):
		c.State = StateOK
	default:
		c.State = StateWrong
	}
	return c
}

func containsFold(list []string, want string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSuffix(v, "."), strings.TrimSuffix(want, ".")) {
			return true
		}
	}
	return false
}

// maxSPFLookups is RFC 7208's limit on DNS lookups while evaluating SPF.
const maxSPFLookups = 10

// checkSPF is the domain's one SPF record, and whether it lets this server
// (or the relay) send.
func checkSPF(ctx context.Context, r *Resolver, t target) Check {
	include, relayed := relayIncludes[t.RelayKind]
	c := Check{Record: "spf"}
	switch {
	case relayed:
		c.Expected = fmt.Sprintf("TXT %s = v=spf1 %s ~all", t.Domain, include)
		c.Fix = fmt.Sprintf("Have one TXT record on %s starting v=spf1 that has %s.", t.Domain, include)
	case t.RelayKind == "other":
		c.Expected = fmt.Sprintf("TXT %s = v=spf1 ... (allowing your relay) ~all", t.Domain)
		c.Fix = fmt.Sprintf("Have one TXT record on %s starting v=spf1 that allows your relay, as its instructions say.", t.Domain)
	default:
		c.Expected = fmt.Sprintf("TXT %s = v=spf1 ip4:%s ~all", t.Domain, t.PublicIP)
		c.Fix = fmt.Sprintf("Have one TXT record on %s starting v=spf1 that has ip4:%s (or mx, when MX points here).", t.Domain, t.PublicIP)
	}
	values, err := r.TXT(ctx, t.Domain)
	if err != nil {
		return dnsError(c)
	}
	spf := spfRecords(values)
	c.Found = strings.Join(spf, "\n")
	switch {
	case len(spf) == 0:
		c.State = StateMissing
		return c
	case len(spf) > 1:
		c.State = StateWrong
		c.Fix = SentenceOneSPF + " Merge them into one."
		return c
	}
	switch {
	case relayed:
		ok, err := spfHasInclude(spf[0], include)
		if err != nil {
			return spfProblem(c, err)
		}
		c.State = state(ok)
	case t.RelayKind == "other":
		c.State = StateOK
	default:
		lookups := 0
		ok, err := spfAllows(ctx, r, t.Domain, spf[0], t.PublicIP, &lookups, map[string]bool{t.Domain: true})
		if err != nil {
			return spfProblem(c, err)
		}
		c.State = state(ok)
	}
	return c
}

func spfProblem(c Check, err error) Check {
	if errors.Is(err, ErrDNSTimeout) {
		return dnsError(c)
	}
	c.State = StateWrong
	c.Fix = SentenceSPFTooDeep
	return c
}

func state(ok bool) CheckState {
	if ok {
		return StateOK
	}
	return StateWrong
}

func spfRecords(values []string) []string {
	var out []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if strings.EqualFold(v, "v=spf1") || strings.HasPrefix(strings.ToLower(v), "v=spf1 ") {
			out = append(out, v)
		}
	}
	return out
}

func spfHasInclude(record, include string) (bool, error) {
	for _, term := range strings.Fields(record)[1:] {
		if strings.EqualFold(strings.TrimLeft(term, "+"), include) {
			return true, nil
		}
	}
	return false, nil
}

var errSPFTooDeep = errors.New("spf: more than 10 lookups, or a loop")

// SentenceSPFTooDeep is the fix for an SPF record receivers give up on.
const SentenceSPFTooDeep = "The SPF record needs more than 10 DNS lookups (or includes itself), so receivers treat it as broken. Make it shorter."

// spfAllows says whether an SPF record lets ip send, following include and
// redirect, counting DNS lookups as RFC 7208 does.
func spfAllows(ctx context.Context, r *Resolver, domain, record, ip string, lookups *int, seen map[string]bool) (bool, error) {
	target := net.ParseIP(ip)
	if target == nil {
		return false, nil
	}
	redirect := ""
	for _, term := range strings.Fields(record)[1:] {
		term = strings.ToLower(term)
		qualifier := "+"
		if strings.ContainsAny(term[:1], "+-~?") {
			qualifier, term = term[:1], term[1:]
		}
		pass := qualifier == "+"
		name, arg, _ := strings.Cut(term, ":")
		if strings.HasPrefix(term, "redirect=") {
			redirect = strings.TrimPrefix(term, "redirect=")
			continue
		}
		switch name {
		case "all":
			return pass, nil
		case "ip4", "ip6":
			if arg != "" && inNetwork(target, arg) {
				return pass, nil
			}
		case "a", "mx":
			host, _, _ := strings.Cut(arg, "/")
			if host == "" {
				host = domain
			}
			if *lookups++; *lookups > maxSPFLookups {
				return false, errSPFTooDeep
			}
			hosts := []string{host}
			if name == "mx" {
				mx, err := r.MX(ctx, host)
				if err != nil {
					return false, err
				}
				hosts = mx
			}
			for _, h := range hosts {
				ips, err := r.A(ctx, h)
				if err != nil {
					return false, err
				}
				if contains(ips, ip) {
					return pass, nil
				}
			}
		case "include":
			if *lookups++; *lookups > maxSPFLookups || seen[arg] {
				return false, errSPFTooDeep
			}
			seen[arg] = true
			values, err := r.TXT(ctx, arg)
			if err != nil {
				return false, err
			}
			inner := spfRecords(values)
			if len(inner) != 1 {
				continue
			}
			ok, err := spfAllows(ctx, r, arg, inner[0], ip, lookups, seen)
			if err != nil {
				return false, err
			}
			if ok && pass {
				return true, nil
			}
		}
	}
	if redirect != "" {
		if *lookups++; *lookups > maxSPFLookups || seen[redirect] {
			return false, errSPFTooDeep
		}
		seen[redirect] = true
		values, err := r.TXT(ctx, redirect)
		if err != nil {
			return false, err
		}
		if inner := spfRecords(values); len(inner) == 1 {
			return spfAllows(ctx, r, redirect, inner[0], ip, lookups, seen)
		}
	}
	return false, nil
}

func inNetwork(ip net.IP, spec string) bool {
	if !strings.Contains(spec, "/") {
		other := net.ParseIP(spec)
		return other != nil && other.Equal(ip)
	}
	_, n, err := net.ParseCIDR(spec)
	return err == nil && n.Contains(ip)
}

// DKIMName is where a key's record goes.
func DKIMName(selector, domain string) string { return selector + "._domainkey." + domain }

// checkDKIM is one record per key the engine made, each with exactly the
// engine's public key in p=.
func checkDKIM(ctx context.Context, r *Resolver, t target) Check {
	c := Check{Record: "dkim"}
	if len(t.DKIM) == 0 {
		c.State = StateError
		c.Expected = "The DKIM keys, once the mail server has made them."
		c.Found = "Waiting for the mail server"
		c.Fix = "Check again in a minute."
		return c
	}
	var expected, found []string
	state := StateOK
	for _, k := range t.DKIM {
		name := DKIMName(k.Selector, t.Domain)
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		expected = append(expected, fmt.Sprintf("TXT %s = v=DKIM1; k=%s; p=%s", name, kind, k.PublicKey))
		values, err := r.TXT(ctx, name)
		if err != nil {
			return dnsError(c)
		}
		match := false
		for _, v := range values {
			found = append(found, fmt.Sprintf("%s = %s", name, v))
			if dkimKey(v) == k.PublicKey {
				match = true
			}
		}
		switch {
		case len(values) == 0:
			if state == StateOK {
				state = StateMissing
			}
		case !match:
			state = StateWrong
		}
	}
	c.State = state
	c.Expected = strings.Join(expected, "\n")
	c.Found = strings.Join(found, "\n")
	c.Fix = "Add each TXT record exactly as shown. A long key may be split into several strings by your DNS provider; that is fine, as long as nothing is left out."
	return c
}

// dkimKey is the p= tag of a DKIM record, with any spaces removed.
func dkimKey(record string) string {
	for _, tag := range strings.Split(record, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(tag), "=")
		if ok && strings.TrimSpace(k) == "p" {
			return strings.Join(strings.Fields(v), "")
		}
	}
	return ""
}

// DMARCName is where the DMARC record goes.
func DMARCName(domain string) string { return "_dmarc." + domain }

// checkDMARC is one record starting v=DMARC1 with a policy; p=none passes,
// with advice.
func checkDMARC(ctx context.Context, r *Resolver, t target) Check {
	c := Check{Record: "dmarc", Expected: fmt.Sprintf("TXT %s = v=DMARC1; p=quarantine; rua=mailto:postmaster@%s", DMARCName(t.Domain), t.Domain),
		Fix: fmt.Sprintf("Add one TXT record named %s starting v=DMARC1 with a policy, such as p=quarantine.", DMARCName(t.Domain))}
	values, err := r.TXT(ctx, DMARCName(t.Domain))
	if err != nil {
		return dnsError(c)
	}
	var dmarc []string
	for _, v := range values {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(v)), "V=DMARC1") {
			dmarc = append(dmarc, strings.TrimSpace(v))
		}
	}
	c.Found = strings.Join(values, "\n")
	switch {
	case len(dmarc) == 0:
		c.State = StateMissing
	case len(dmarc) > 1:
		c.State = StateWrong
		c.Fix = "There must be only one DMARC record."
	default:
		policy := ""
		for _, tag := range strings.Split(dmarc[0], ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(tag), "="); ok && strings.TrimSpace(k) == "p" {
				policy = strings.ToLower(strings.TrimSpace(v))
			}
		}
		switch policy {
		case "none":
			c.State = StateOK
			c.Note = SentenceDMARCNone
		case "quarantine", "reject":
			c.State = StateOK
		default:
			c.State = StateWrong
			c.Fix = "The DMARC record needs a policy: p=none, p=quarantine or p=reject."
		}
	}
	return c
}

// checkMX is the grey MX row before mailboxes are on: mail keeps going
// where it goes now.
func checkMX(t target) Check {
	return Check{Record: "mx", State: StateNotYet, Expected: fmt.Sprintf("MX %s = 10 %s", t.Domain, t.MailHostname), Fix: SentenceMXNotYet}
}

// SentenceMXPoint is the MX row's advice once mailboxes are on.
func SentenceMXPoint(domain, mailHostname string) string {
	return fmt.Sprintf("Point MX for %s to %s. Until you do, mail keeps going where it goes today.", domain, mailHostname)
}

// checkMXLive is the MX row once mailboxes are on (stage 2): OK when the
// mail host is among the domain's MX hosts. TeamUp never changes MX itself.
func checkMXLive(ctx context.Context, r *Resolver, t target) Check {
	if !t.MailboxesOn {
		return checkMX(t)
	}
	c := Check{Record: "mx", Expected: fmt.Sprintf("MX %s = 10 %s", t.Domain, t.MailHostname), Fix: SentenceMXPoint(t.Domain, t.MailHostname)}
	hosts, err := r.MX(ctx, t.Domain)
	if err != nil {
		return dnsError(c)
	}
	c.Found = strings.Join(hosts, "\n")
	c.State = StateWrong
	if len(hosts) == 0 {
		c.State = StateMissing
	}
	for _, h := range hosts {
		if strings.EqualFold(h, t.MailHostname) {
			c.State = StateOK
		}
	}
	return c
}

// checkFn is one record's check.
type checkFn func(context.Context, *Resolver, target) Check

// withSpreading asks every server alone about a record the first one to
// answer says is missing or wrong. Right after a record is added, a cache
// can keep the answer from before for the zone's negative TTL (found on the
// first real install, 27 December 2026); when any server has the record as
// expected, it is there and still spreading: OK, with a note, so the row
// does not turn red and no failing run starts.
func withSpreading(check checkFn) checkFn {
	return func(ctx context.Context, r *Resolver, t target) Check {
		c := check(ctx, r, t)
		if (c.State != StateMissing && c.State != StateWrong) || len(r.Servers) < 2 {
			return c
		}
		for _, server := range r.Servers {
			one := &Resolver{Servers: []string{server}, Timeout: r.Timeout}
			if seen := check(ctx, one, t); seen.State == StateOK {
				seen.Note = strings.TrimSpace(SentenceSpreading + " " + seen.Note)
				return seen
			}
		}
		return c
	}
}

// runChecks is every check of a verified domain, in the screen's order.
func runChecks(ctx context.Context, r *Resolver, t target, now time.Time) []Check {
	out := []Check{withSpreading(checkVerify)(ctx, r, t), withSpreading(checkHost)(ctx, r, t)}
	if t.Primary {
		out = append(out, withSpreading(checkPTR)(ctx, r, t))
	}
	out = append(out, withSpreading(checkSPF)(ctx, r, t), withSpreading(checkDKIM)(ctx, r, t), withSpreading(checkDMARC)(ctx, r, t),
		withSpreading(checkMXLive)(ctx, r, t))
	if t.BIMI != nil {
		out = append(out, withSpreading(checkBIMI)(ctx, r, t))
	}
	for i := range out {
		out[i].CheckedAt = now
	}
	return out
}
