package webmail

import (
	"strings"

	"github.com/teamup/teamup/internal/mailhost"
)

// Whether the engine vouches for a message's sender (spec, "Safety"). The
// From header is whatever the sender wrote, so nothing is decided on it
// alone: a sender counts as inside the organization for notifications, and a
// trusted sender's pictures show, only when the engine says the address is
// real.
//
// Stalwart v1.3.1 puts an Authentication-Results header on top of every
// message it takes over SMTP from outside, with its SPF, DKIM, DMARC and
// reverse-DNS verdicts; a message one of its own accounts handed in
// (submission, or TeamUp itself) is delivered with no Received and no
// Authentication-Results header at all, and nobody outside can deliver
// without the engine adding both. So a sender is vouched for when:
//   - the message never came over SMTP from outside (neither header), or
//   - the engine's own verdict, the topmost Authentication-Results, says
//     dmarc=pass for the From address's domain.

// senderVerified says whether the engine vouches for the message's sender.
func senderVerified(e *mailhost.Email) bool {
	if len(e.Received) == 0 && len(e.AuthResults) == 0 {
		return true
	}
	if len(e.AuthResults) == 0 || len(e.From) == 0 {
		return false
	}
	from := strings.ToLower(strings.TrimSpace(e.From[0].Email))
	at := strings.LastIndexByte(from, '@')
	if at < 0 {
		return false
	}
	return dmarcPass(e.AuthResults[0], from[at+1:])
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
