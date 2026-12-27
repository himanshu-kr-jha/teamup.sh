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
// The engine reads its lookup lists, trusted-domains among them, only when
// they are reloaded on their own: ReloadSettings rebuilds everything else
// and leaves them, so the first version's entry did nothing until the engine
// started again (found on the second test, the same day). Apply now reloads
// the lists after adding to them, and once whenever a client begins, so an
// entry an earlier version added counts too. No restart is needed.
//
// With blocklists answering, Google's own sending address scored
// RBL_SENDERSCORE_REPUT_0 or _1, 3.5 to 4 points: SenderScore answers a
// reputation from 0 to 100 (127.0.4.<score>), the engine maps each band of
// ten to points, and the shared addresses of the large providers answer low.
// That one list then decides for every Gmail message, so Apply switches it
// off (DefaultSpamListsOff); the engine already ships SenderScore's other
// list off, and Spamhaus, Barracuda, SpamCop, Mailspike, DNSWL, SURBL,
// URIBL and SEM stay on.
//
// The same message showed every DNS blocklist answering "blocked": the
// engine asked them through a public resolver, which they refuse. With
// DNSResolver declared, the engine asks the server's own recursive resolver
// (docs/DEPLOYMENT.md, "Installing TeamUp Mail").

import (
	"context"
	"encoding/json"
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

// DefaultSpamListsOff are the spam filter's DNS lists TeamUp switches off,
// by the engine's name for each.
var DefaultSpamListsOff = []string{"STWT_RBL_SENDERSCORE_REPUT_IP"}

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
	added := false
	for _, key := range keys {
		_, err := c.AddLookupKey(ctx, trustedNamespace, key)
		var me *MethodError
		switch {
		case err == nil:
			changed("x:MemoryLookupKey." + key)
			added = true
		case errors.As(err, &me) && me.Type == "primaryKeyViolation":
			// Already trusted.
		default:
			return fmt.Errorf("trust %s in the spam filter: %w", key, err)
		}
	}
	if len(keys) > 0 && (added || !c.listsLoaded.Load()) {
		if err := c.ReloadLookups(ctx); err != nil {
			return fmt.Errorf("reload the spam filter's lists: %w", err)
		}
		c.listsLoaded.Store(true)
	}
	return nil
}

// AddLookupKey adds a key to one of the engine's lookup lists, such as
// trusted-domains, and answers its id; the engine reads it only after
// ReloadLookups. One already there is a MethodError of type
// primaryKeyViolation.
func (c *Client) AddLookupKey(ctx context.Context, namespace, key string) (string, error) {
	id, _, err := c.create(ctx, "x:MemoryLookupKey", map[string]any{"namespace": namespace, "key": key, "isGlobPattern": false}, "")
	return id, err
}

// ReloadLookups has the engine read its lookup lists again, which
// ReloadSettings does not.
func (c *Client) ReloadLookups(ctx context.Context) error {
	_, _, err := c.create(ctx, "x:Action", map[string]any{"@type": "ReloadLookupStores"}, "")
	return err
}

// spamList is the id of one of the spam filter's DNS lists, and whether it
// is on; "" when the engine has none of that name.
func (c *Client) spamList(ctx context.Context, name string) (string, bool, error) {
	ids, err := c.query(ctx, "x:SpamDnsblServer", map[string]any{"name": name}, "")
	if err != nil || len(ids) == 0 {
		return "", false, err
	}
	var list []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Enable bool   `json:"enable"`
	}
	if err := c.getInto(ctx, "x:SpamDnsblServer", map[string]any{"ids": ids, "properties": []string{"id", "name", "enable"}}, &list); err != nil {
		return "", false, err
	}
	for _, l := range list {
		if l.Name == name {
			return l.ID, l.Enable, nil
		}
	}
	return "", false, nil
}

// SpamList says whether one of the spam filter's DNS lists is on, and
// whether the engine has it at all.
func (c *Client) SpamList(ctx context.Context, name string) (on, found bool, err error) {
	id, on, err := c.spamList(ctx, name)
	return on, id != "", err
}

// SetSpamList switches one of the spam filter's DNS lists on or off and
// reloads the engine's settings; it answers whether anything changed, and
// changes nothing when the engine has no list of that name.
func (c *Client) SetSpamList(ctx context.Context, name string, on bool) (bool, error) {
	did, err := c.setSpamList(ctx, name, on)
	if err != nil || !did {
		return did, err
	}
	return true, c.Reload(ctx)
}

func (c *Client) setSpamList(ctx context.Context, name string, on bool) (bool, error) {
	id, have, err := c.spamList(ctx, name)
	if err != nil || id == "" || have == on {
		return false, err
	}
	return true, c.update(ctx, "x:SpamDnsblServer", id, map[string]any{"enable": on})
}

// applySpamLists switches the declared lists off; a list the engine does
// not have is nothing to do.
func (c *Client) applySpamLists(ctx context.Context, off []string, changed func(string)) error {
	for _, name := range off {
		did, err := c.setSpamList(ctx, name, false)
		if err != nil {
			return fmt.Errorf("switch the spam list %s off: %w", name, err)
		}
		if did {
			changed("x:SpamDnsblServer." + name)
		}
	}
	return nil
}

// SpamCheck is a message as the engine's spam filter is asked about it.
type SpamCheck struct {
	Message  []byte
	RemoteIP string // the sending server's address
	EHLO     string
	MailFrom string
	To       []string
}

// ClassifySpam runs the engine's spam filter on a message without
// delivering it, and answers its score and each tag's points. It asks DNS
// as a delivery would.
func (c *Client) ClassifySpam(ctx context.Context, in SpamCheck) (float64, map[string]float64, error) {
	rcpt := map[string]bool{}
	for _, to := range in.To {
		rcpt[to] = true
	}
	_, raw, err := c.create(ctx, "x:Action", map[string]any{
		"@type": "ClassifySpam", "message": string(in.Message), "remoteIp": in.RemoteIP, "ehloDomain": in.EHLO,
		"isTls": true, "mailFrom": in.MailFrom, "rcptTo": rcpt,
	}, "")
	if err != nil {
		return 0, nil, err
	}
	var out struct {
		Score float64 `json:"score"`
		Tags  map[string]struct {
			Score float64 `json:"score"`
		} `json:"tags"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, nil, fmt.Errorf("mailhost: reading the spam filter's verdict: %w", err)
	}
	tags := make(map[string]float64, len(out.Tags))
	for tag, t := range out.Tags {
		tags[tag] = t.Score
	}
	return out.Score, tags, nil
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
