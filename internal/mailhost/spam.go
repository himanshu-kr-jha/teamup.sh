package mailhost

// The engine's spam filter and DNS, as the first real install showed they
// must be (27 December 2026, .scratch/mail/spec.md, "Settled after the first
// real install").
//
// A Google Calendar invitation from a Gmail address, DMARC passing, went to
// Junk with 6.7 points: 3 for SEM_URIBL_FRESH15, because its links named the
// recipient's own domain, newly registered, and 3 for RCPT_IN_SUBJECT,
// because Google puts the guest's address in the subject. The engine skips
// the link checks for a domain in its "trusted-domains" list or one of its
// own domains, but it looks links up by their registrable domain
// (aadyagreentech.com for test.aadyagreentech.com), which is not one of its
// own. So Apply lists the registrable domain of every domain of the server,
// and scores the address in the subject as a hint, not a verdict.
//
// The same message showed every DNS blocklist answering "blocked": the
// engine asked them through a public resolver, which they refuse. With
// DNSResolver declared, the engine asks the server's own recursive resolver
// (docs/DEPLOYMENT.md, "Installing TeamUp Mail").

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// DefaultSpamScores are the spam filter's scores TeamUp sets, by tag. The
// recipient's address in the subject is what calendar invitations and many
// services' notices carry, so alone it is never a reason for Junk (the
// engine's own score is 3, and Junk starts at 5).
var DefaultSpamScores = map[string]float64{
	"RCPT_IN_SUBJECT": 1,
}

// trustedNamespace is the engine's list of domains its link and address
// checks skip.
const trustedNamespace = "trusted-domains"

// TrustedDomain is the domain the spam filter is told to trust for a domain
// of the server: its registrable domain, as the engine looks links up by
// it; "" for a name that is a public suffix or not a domain.
func TrustedDomain(domain string) string {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" || !strings.Contains(domain, ".") {
		return ""
	}
	out, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		return ""
	}
	return out
}

// TrustedDomains is the spam filter's trusted domains, each with the id of
// its entry: the engine's own and those Apply added.
func (c *Client) TrustedDomains(ctx context.Context) (map[string]string, error) {
	ids, err := c.query(ctx, "x:MemoryLookupKey", map[string]any{"namespace": trustedNamespace}, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ids))
	// The engine answers at most 500 objects to one get.
	for len(ids) > 0 {
		n := min(len(ids), 400)
		var list []struct {
			ID        string `json:"id"`
			Namespace string `json:"namespace"`
			Key       string `json:"key"`
		}
		if err := c.getInto(ctx, "x:MemoryLookupKey", map[string]any{"ids": ids[:n], "properties": []string{"id", "namespace", "key"}}, &list); err != nil {
			return nil, err
		}
		for _, k := range list {
			if k.Namespace == trustedNamespace {
				out[strings.ToLower(k.Key)] = k.ID
			}
		}
		ids = ids[n:]
	}
	return out, nil
}

// applyTrustedDomains adds the registrable domain of each of the server's
// domains to the trusted list. Entries are never removed: the list is the
// engine's too, and a domain the server once had stays harmless there.
func (c *Client) applyTrustedDomains(ctx context.Context, domains []string, changed func(string)) error {
	want := map[string]bool{}
	for _, d := range domains {
		if t := TrustedDomain(d); t != "" {
			want[t] = true
		}
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		_, _, err := c.create(ctx, "x:MemoryLookupKey", map[string]any{"namespace": trustedNamespace, "key": key, "isGlobPattern": false}, "")
		var me *MethodError
		switch {
		case err == nil:
			changed("x:MemoryLookupKey." + key)
		case errors.As(err, &me) && me.Type == "primaryKeyViolation":
			// Already trusted.
		default:
			return fmt.Errorf("trust %s in the spam filter: %w", key, err)
		}
	}
	return nil
}

// spamTag is one of the spam filter's tags with its score.
type spamTag struct {
	ID    string  `json:"id"`
	Type  string  `json:"@type"`
	Tag   string  `json:"tag"`
	Score float64 `json:"score"`
}

func (c *Client) spamTag(ctx context.Context, tag string) (*spamTag, error) {
	ids, err := c.query(ctx, "x:SpamTag", map[string]any{"tag": tag}, "")
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var list []spamTag
	if err := c.getInto(ctx, "x:SpamTag", map[string]any{"ids": ids}, &list); err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Tag == tag {
			return &list[i], nil
		}
	}
	return nil, nil
}

// SpamScore is the score the spam filter gives a tag; false when it has none.
func (c *Client) SpamScore(ctx context.Context, tag string) (float64, bool, error) {
	t, err := c.spamTag(ctx, tag)
	if err != nil || t == nil || t.Type != "Score" {
		return 0, false, err
	}
	return t.Score, true, nil
}

// SetSpamScore sets the score of a tag, making it when the filter has none,
// and reloads the engine's settings.
func (c *Client) SetSpamScore(ctx context.Context, tag string, score float64) error {
	if _, err := c.setSpamScore(ctx, tag, score); err != nil {
		return err
	}
	return c.Reload(ctx)
}

// setSpamScore answers whether anything changed. A tag the filter acts on
// (discards or rejects) rather than scores is left to whoever made it so.
func (c *Client) setSpamScore(ctx context.Context, tag string, score float64) (bool, error) {
	t, err := c.spamTag(ctx, tag)
	if err != nil {
		return false, err
	}
	switch {
	case t == nil:
		_, _, err := c.create(ctx, "x:SpamTag", map[string]any{"@type": "Score", "tag": tag, "score": score}, "")
		return err == nil, err
	case t.Type != "Score" || t.Score == score:
		return false, nil
	}
	return true, c.update(ctx, "x:SpamTag", t.ID, map[string]any{"score": score})
}

func (c *Client) applySpamScores(ctx context.Context, scores map[string]float64, changed func(string)) error {
	tags := make([]string, 0, len(scores))
	for tag := range scores {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		did, err := c.setSpamScore(ctx, tag, scores[tag])
		if err != nil {
			return fmt.Errorf("score %s in the spam filter: %w", tag, err)
		}
		if did {
			changed("x:SpamTag." + tag)
		}
	}
	return nil
}

// resolverObject is the engine's resolver asking one server, address or
// address:port (53 when none), over UDP and over TCP: the engine validates
// DNSSEC, and so keeps DANE on, only with a resolver it can reach over TCP.
func resolverObject(server string) (map[string]any, error) {
	host, port := server, 53
	if h, p, err := net.SplitHostPort(server); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("mailhost: the DNS resolver %q has no valid port", server)
		}
		host, port = h, n
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return nil, fmt.Errorf("mailhost: the DNS resolver %q is not an IP address", server)
	}
	return map[string]any{
		"@type": "Custom",
		"servers": map[string]any{
			"0": map[string]any{"protocol": "udp", "address": ip.String(), "port": port},
			"1": map[string]any{"protocol": "tcp", "address": ip.String(), "port": port},
		},
		"attempts":              2,
		"maxConcurrentRequests": 8,
		"enableEdns":            true,
		"preserveIntermediates": true,
		"timeout":               5000,
		"tcpOnError":            true,
	}, nil
}

func (c *Client) applyDNSResolver(ctx context.Context, server string, changed func(string)) error {
	want, err := resolverObject(server)
	if err != nil {
		return err
	}
	have, err := c.Singleton(ctx, "x:DnsResolver")
	if err != nil {
		return fmt.Errorf("read the engine's resolver: %w", err)
	}
	for k, v := range want {
		if !same(have[k], v) {
			changed("x:DnsResolver")
			return c.update(ctx, "x:DnsResolver", "singleton", want)
		}
	}
	return nil
}
