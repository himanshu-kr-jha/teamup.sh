package webmail

import (
	"strings"

	"golang.org/x/net/publicsuffix"

	"github.com/teamup/teamup/internal/mailhost"
)

// Whether the engine vouches for a message's sender (spec, "Safety"). The
// From header is whatever the sender wrote, so nothing is decided on it
// alone: a sender counts as inside the organization for notifications, a
// trusted sender's pictures show, and an invitation's change, cancellation
// or answer counts (stage 7), only when the engine says the address is real.
//
// Stalwart v1.3.1 puts an Authentication-Results header on top of every
// message it takes over SMTP from outside, with its SPF, DKIM, DMARC and
// reverse-DNS verdicts, stamped with its host name (the authserv-id, which
// is MAIL_HOSTNAME); a message one of its own accounts handed in
// (submission, or TeamUp itself) is delivered with no Received and no
// Authentication-Results header at all, and nobody outside can deliver
// without the engine adding both. So a sender is vouched for only when the
// message has one From address and:
//   - it never came over SMTP from outside (neither header) and was not
//     brought in from elsewhere (mailhost.KeywordImported, stage 10), or
//   - the engine's own verdict, the topmost Authentication-Results and
//     stamped with the mail host's name, says dmarc=pass for the From
//     address's domain, or
//   - it says dkim=pass for a signing domain aligned with the From
//     address's (the same domain, or one it is a subdomain of).
//
// A header below the topmost, or stamped by any other name, is whatever the
// sender wrote. A person can still put a message with no headers into their
// own mailbox with a mail app (IMAP APPEND); it fools nobody but them.

// senderVerified says whether the engine vouches for the message's sender;
// host is the mail host's name, which the engine stamps its verdicts with.
func senderVerified(e *mailhost.Email, host string) bool {
	if len(e.From) != 1 || e.Keywords[mailhost.KeywordImported] {
		return false
	}
	received := len(e.Received) > 0 || e.LastReceived != nil
	if !received && len(e.AuthResults) == 0 {
		return true
	}
	if len(e.AuthResults) == 0 || !received || !stampedBy(e.AuthResults[0], host) {
		return false
	}
	from := strings.ToLower(strings.TrimSpace(e.From[0].Email))
	at := strings.LastIndexByte(from, '@')
	if at < 0 {
		return false
	}
	return dmarcPass(e.AuthResults[0], from[at+1:]) || dkimAligned(e.AuthResults[0], from[at+1:])
}

// stampedBy says whether an Authentication-Results header was written by
// host: its authserv-id, before the first ";" and any version number
// (RFC 8601 section 2.2), is host, compared without case.
func stampedBy(header, host string) bool {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" {
		return false
	}
	id, _, _ := strings.Cut(header, ";")
	fields := strings.Fields(id)
	return len(fields) > 0 && strings.EqualFold(strings.TrimSuffix(fields[0], "."), host)
}

// dmarcPass says whether an Authentication-Results header gives DMARC pass
// for domain (RFC 8601: "authserv-id; method=result ptype.property=value ...").
func dmarcPass(header, domain string) bool {
	parts := strings.Split(strings.ToLower(header), ";")
	for _, clause := range parts[1:] {
		fields := strings.Fields(clause)
		if len(fields) == 0 || fields[0] != "dmarc=pass" {
			continue
		}
		for _, f := range fields[1:] {
			if f == "header.from="+domain {
				return true
			}
		}
	}
	return false
}

// dkimAligned says whether an Authentication-Results header gives DKIM pass
// for a signing domain (header.d=) of the same organizational domain as
// domain, as DMARC's relaxed alignment reads it.
func dkimAligned(header, domain string) bool {
	parts := strings.Split(strings.ToLower(header), ";")
	for _, clause := range parts[1:] {
		fields := strings.Fields(clause)
		if len(fields) == 0 || fields[0] != "dkim=pass" {
			continue
		}
		for _, f := range fields[1:] {
			d, ok := strings.CutPrefix(f, "header.d=")
			if !ok || d == "" {
				continue
			}
			if d == domain {
				return true
			}
			// Relaxed alignment: the same organizational domain, by the
			// public suffix list, so d=co.uk never aligns with anything.
			od, err1 := publicsuffix.EffectiveTLDPlusOne(d)
			of, err2 := publicsuffix.EffectiveTLDPlusOne(domain)
			if err1 == nil && err2 == nil && od == of {
				return true
			}
		}
	}
	return false
}
