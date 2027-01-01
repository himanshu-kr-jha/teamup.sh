package mailsetup

import (
	"net"
	"strings"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// CleanDomain is the domain an administrator typed, lower-cased and without
// a trailing dot, or a sentence saying why it is not a plain domain name.
// ownHost is the TeamUp server's own host name, which cannot be a mail
// domain.
func CleanDomain(raw, ownHost string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimSuffix(d, ".")
	switch {
	case d == "":
		return "", refuse("Type the domain, such as example.com.")
	case strings.Contains(d, "://") || strings.HasPrefix(d, "http:") || strings.HasPrefix(d, "https:"):
		return "", refuse("Type only the domain, such as example.com, without http:// or https://.")
	case strings.Contains(d, "@"):
		return "", refuse("Type the domain, such as example.com, not an email address.")
	case strings.ContainsAny(d, " \t\r\n"):
		return "", refuse("A domain has no spaces.")
	case d == "localhost" || strings.HasSuffix(d, ".localhost"):
		return "", refuse("localhost cannot receive mail from the internet. Type your organization's domain.")
	case !strings.Contains(d, "."):
		return "", refuse("A domain has at least one dot, such as example.com.")
	case net.ParseIP(d) != nil:
		return "", refuse("Type a domain name, not an address.")
	}
	if own := strings.TrimSuffix(strings.ToLower(hostOnly(ownHost)), "."); own != "" && d == own {
		return "", refuse("That is this TeamUp server's own name. Type the domain your organization's addresses are on.")
	}
	if len(d) > 253 {
		return "", refuse("That domain is too long.")
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", refuse("That is not a domain name. Type one such as example.com.")
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", refuse("A domain has only letters, digits, hyphens and dots.")
			}
		}
	}
	return d, nil
}

// hostOnly is the host of a URL or host:port, or the value itself.
func hostOnly(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, "://"); i >= 0 {
		v = v[i+3:]
	}
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	if h, _, err := net.SplitHostPort(v); err == nil {
		return h
	}
	return v
}

// refuse is a request a person can fix, with the sentence that says how.
func refuse(sentence string) error { return apperrors.New(apperrors.CodeBadRequest, sentence) }
