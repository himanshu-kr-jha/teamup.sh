package mailhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strconv"
)

// Declaration is how TeamUp wants the engine set up. Everything else stays
// as the engine's defaults. Apply brings the engine to it and changes only
// what differs, so running it again, or after a restart, is quiet.
type Declaration struct {
	// Hostname is the mail host name (MAIL_HOSTNAME), the name the engine
	// greets with; empty leaves the engine's own. The engine needs a default
	// domain with it (DefaultDomainID, the primary domain's engine id); until
	// there is one, both are left as they are.
	Hostname        string
	DefaultDomainID string
	// MaxMessageBytes is the largest message, from mail apps and from outside.
	MaxMessageBytes int64
	// DailySendLimit is how many messages one signed-in account may hand in
	// over 24 hours; the engine refuses more.
	DailySendLimit int
	// MaxAppPasswords is the most app passwords one account may have.
	MaxAppPasswords int
	// JunkDays is how long mail stays in Junk (and Trash) before the engine
	// deletes it.
	JunkDays int
	// EventsURL is where the engine posts its events, signed with
	// EventsSecret (events.go); empty posts nothing.
	EventsURL    string
	EventsSecret string
	// CertFile and KeyFile are the mail host's certificate and key, as paths
	// the engine reads inside its own container; empty leaves the engine's
	// own certificate.
	CertFile, KeyFile string
	// Blobs is where the engine keeps message bodies: TeamUp's bucket under
	// mail/. Nil leaves the engine's blob store as it is. The engine moves to
	// it only when it starts again, and only from its default store: blobs
	// already written somewhere else are never moved by TeamUp.
	Blobs *BlobStore
	// LocalDomains are the server's mail domains and its mail host name. The
	// spam filter trusts the registrable domain of each (spam.go), so a link
	// to the recipient's own domain never counts against a message.
	LocalDomains []string
	// SpamScores are the spam filter's scores TeamUp sets, by tag
	// (DefaultSpamScores).
	SpamScores map[string]float64
	// SpamListsOff are the spam filter's DNS lists TeamUp switches off, by
	// name (DefaultSpamListsOff).
	SpamListsOff []string
	// DNSResolver is the recursive resolver the engine asks, an IP address
	// with an optional port (TEAMUP_MAIL_ENGINE_DNS), so DNS blocklists,
	// which refuse public resolvers, answer it; empty leaves the engine's own.
	DNSResolver string
	// Milter is clamav-milter's address as the engine reaches it, host:port
	// (TEAMUP_CLAMAV_MILTER, clamav:7357 in production): the engine hands it
	// every message at DATA, from outside, from mail apps and over JMAP
	// (spec, section 11). Empty takes every milter away.
	Milter string
}

// DefaultDeclaration is the spec's: 36 MB messages (25 MB of attachments
// after base64, with room for the text), 500 messages a day, 10 app
// passwords, 30 days in Junk, the spam scores of DefaultSpamScores and the
// lists of DefaultSpamListsOff switched off.
func DefaultDeclaration() Declaration {
	scores := make(map[string]float64, len(DefaultSpamScores))
	for tag, score := range DefaultSpamScores {
		scores[tag] = score
	}
	return Declaration{MaxMessageBytes: 36 << 20, DailySendLimit: 500, MaxAppPasswords: 10, JunkDays: 30, SpamScores: scores,
		SpamListsOff: append([]string(nil), DefaultSpamListsOff...)}
}

// ApplyResult says what Apply changed.
type ApplyResult struct {
	// Changed names each setting that was not as declared, such as
	// "x:Email.maxMessageSize" or "x:WebHook".
	Changed []string
	// RestartNeeded is a new listener or a new blob store: the engine takes
	// either only when it starts again.
	RestartNeeded bool
	// Warnings are what Apply would not change, with the reason.
	Warnings []string
}

// The names TeamUp gives what it makes, so it finds them again.
const (
	submissionListener = "submission"
	throttleName       = "TeamUp: messages each account may send in a day"
	day                = 24 * 60 * 60 * 1000 // milliseconds, as the engine counts durations
)

// ServerSettingsTouched is every engine singleton, and the fields of it,
// that Apply and SetRelay change. A test that changes them puts these back.
var ServerSettingsTouched = map[string][]string{
	"x:Email":               {"maxMessageSize"},
	"x:MtaStageData":        {"maxMessageSize"},
	"x:Authentication":      {"maxAppPasswords"},
	"x:DataRetention":       {"expungeTrashAfter"},
	"x:SpamSettings":        {"enable"},
	"x:MtaOutboundStrategy": {"route"},
}

// Apply brings the engine's settings to d.
func (c *Client) Apply(ctx context.Context, d Declaration) (ApplyResult, error) {
	var res ApplyResult
	changed := func(what string) { res.Changed = append(res.Changed, what) }

	singletons := []struct {
		typ  string
		want map[string]any
	}{
		{"x:Email", map[string]any{"maxMessageSize": d.MaxMessageBytes}},
		{"x:MtaStageData", map[string]any{"maxMessageSize": map[string]any{"match": map[string]any{}, "else": strconv.FormatInt(d.MaxMessageBytes, 10)}}},
		{"x:Authentication", map[string]any{"maxAppPasswords": d.MaxAppPasswords}},
		{"x:DataRetention", map[string]any{"expungeTrashAfter": int64(d.JunkDays) * day}},
		{"x:SpamSettings", map[string]any{"enable": true}},
	}
	// The certificate object can be made at once, but the engine validates
	// the whole x:SystemSettings singleton and takes a host name only together
	// with a default domain. So the host name, the default domain and the
	// default certificate are one patch, which waits until the organization
	// has a domain in the engine.
	certID := ""
	if d.CertFile != "" && d.KeyFile != "" {
		id, err := c.applyCertificate(ctx, d, changed)
		if err != nil {
			return res, err
		}
		certID = id
	}
	if d.Hostname != "" && d.DefaultDomainID != "" {
		want := map[string]any{"defaultHostname": d.Hostname, "defaultDomainId": d.DefaultDomainID}
		if certID != "" {
			want["defaultCertificateId"] = certID
		}
		singletons = append(singletons, struct {
			typ  string
			want map[string]any
		}{"x:SystemSettings", want})
	}
	for _, s := range singletons {
		have, err := c.Singleton(ctx, s.typ)
		if err != nil {
			return res, fmt.Errorf("read %s: %w", s.typ, err)
		}
		patch := map[string]any{}
		for k, v := range s.want {
			if !same(have[k], v) {
				patch[k] = v
				changed(s.typ + "." + k)
			}
		}
		if len(patch) > 0 {
			if err := c.update(ctx, s.typ, "singleton", patch); err != nil {
				return res, fmt.Errorf("set %s: %w", s.typ, err)
			}
		}
	}

	if err := c.applyListener(ctx, &res); err != nil {
		return res, err
	}
	if err := c.applyThrottle(ctx, d, changed); err != nil {
		return res, err
	}
	if d.EventsURL != "" {
		if err := c.applyWebhook(ctx, d, changed); err != nil {
			return res, err
		}
	}
	if d.Blobs != nil {
		if err := c.applyBlobStore(ctx, *d.Blobs, &res); err != nil {
			return res, err
		}
	}
	if err := c.applyTrustedDomains(ctx, d.LocalDomains, changed); err != nil {
		return res, err
	}
	if err := c.applySpamScores(ctx, d.SpamScores, changed); err != nil {
		return res, err
	}
	if err := c.applySpamLists(ctx, d.SpamListsOff, changed); err != nil {
		return res, err
	}
	if d.DNSResolver != "" {
		if err := c.applyDNSResolver(ctx, d.DNSResolver, changed); err != nil {
			return res, err
		}
	}
	if err := c.applyMilter(ctx, d.Milter, changed); err != nil {
		return res, err
	}

	if len(res.Changed) > 0 {
		if err := c.Reload(ctx); err != nil {
			return res, fmt.Errorf("reload the engine's settings: %w", err)
		}
	}
	return res, nil
}

// same compares an engine value with a wanted one as JSON, so 37748736 and
// 3.7748736e+07 are equal.
func same(have, want any) bool {
	norm := func(v any) any {
		raw, err := json.Marshal(v)
		if err != nil {
			return v
		}
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(norm(have), norm(want))
}

// applyListener makes the submission listener on 587, which the engine does
// not have by default. Mail apps send there (stage 2); a new listener opens
// only when the engine starts again.
func (c *Client) applyListener(ctx context.Context, res *ApplyResult) error {
	var list []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.getInto(ctx, "x:NetworkListener", map[string]any{"ids": nil, "properties": []string{"id", "name"}}, &list); err != nil {
		return fmt.Errorf("read the listeners: %w", err)
	}
	for _, l := range list {
		if l.Name == submissionListener {
			return nil
		}
	}
	if _, _, err := c.create(ctx, "x:NetworkListener", map[string]any{
		"name":        submissionListener,
		"bind":        map[string]bool{"[::]:587": true},
		"protocol":    "smtp",
		"useTls":      true,
		"implicitTls": false,
	}, ""); err != nil {
		return fmt.Errorf("make the submission listener: %w", err)
	}
	res.Changed = append(res.Changed, "x:NetworkListener.submission")
	res.RestartNeeded = true
	return nil
}

// applyThrottle is the daily cap on what one signed-in account hands in. An
// inbound throttle keyed on who signed in refuses over the limit (an
// outbound throttle would only delay, spec S-14).
func (c *Client) applyThrottle(ctx context.Context, d Declaration, changed func(string)) error {
	want := map[string]any{
		"enable": true,
		"key":    map[string]bool{"authenticatedAs": true},
		"match":  map[string]any{"match": map[string]any{}, "else": "!is_empty(authenticated_as)"},
		"rate":   map[string]any{"count": d.DailySendLimit, "period": day},
	}
	var list []map[string]any
	if err := c.getInto(ctx, "x:MtaInboundThrottle", map[string]any{"ids": nil}, &list); err != nil {
		return fmt.Errorf("read the throttles: %w", err)
	}
	for _, t := range list {
		if t["description"] != throttleName {
			continue
		}
		patch := map[string]any{}
		for k, v := range want {
			if !same(t[k], v) {
				patch[k] = v
			}
		}
		if len(patch) == 0 {
			return nil
		}
		changed("x:MtaInboundThrottle")
		return c.update(ctx, "x:MtaInboundThrottle", fmt.Sprint(t["id"]), patch)
	}
	want["description"] = throttleName
	changed("x:MtaInboundThrottle")
	_, _, err := c.create(ctx, "x:MtaInboundThrottle", want, "")
	return err
}

// The events TeamUp listens for (spec S-11). Stage 1 only logs delivery
// failures from noreply@; later stages count unread mail from them.
var webhookEvents = []string{
	"message-ingest.ham",
	"message-ingest.spam",
	"delivery.delivered",
	"delivery.dsn-perm-fail",
	"smtp.rate-limit-exceeded",
}

// MilterEvents are the events the webhook also listens for while the virus
// scanner's milter is in front of the engine (spec, section 11, "Data
// model"): the milter's refusal names neither the message nor anybody
// (V-28), so its span's sender and recipients, posted for every session, are
// what tell TeamUp whose organization's mail it was.
var MilterEvents = []string{
	"smtp.mail-from",
	"smtp.rcpt-to",
	"milter.action-reply-code",
}

// keyHeader names, in each event's request, a fingerprint of the key it is
// signed with. The engine never shows a stored secret again, so this is how
// Apply knows the key is still the declared one.
const keyHeader = "X-Teamup-Key-Id"

func keyID(secret string) string {
	sum := sha256.Sum256([]byte("teamup mail events " + secret))
	return hex.EncodeToString(sum[:8])
}

func (c *Client) applyWebhook(ctx context.Context, d Declaration, changed func(string)) error {
	events := webhookEvents
	if d.Milter != "" {
		events = append(append([]string{}, webhookEvents...), MilterEvents...)
	}
	want := map[string]any{
		"enable":            true,
		"events":            setOf(events),
		"eventsPolicy":      "include",
		"httpHeaders":       map[string]string{keyHeader: keyID(d.EventsSecret)},
		"lossy":             false,
		"discardAfter":      5 * 60 * 1000,
		"throttle":          1000,
		"httpAuth":          map[string]any{"@type": "Unauthenticated"},
		"allowInvalidCerts": false,
	}
	var list []map[string]any
	if err := c.getInto(ctx, "x:WebHook", map[string]any{"ids": nil}, &list); err != nil {
		return fmt.Errorf("read the webhooks: %w", err)
	}
	secret := map[string]any{"@type": "Value", "secret": d.EventsSecret}
	for _, h := range list {
		if h["url"] != d.EventsURL {
			continue
		}
		patch := map[string]any{}
		for k, v := range want {
			if !same(h[k], v) {
				patch[k] = v
			}
		}
		if _, ok := patch["httpHeaders"]; ok {
			patch["signatureKey"] = secret
		}
		if len(patch) == 0 {
			return nil
		}
		changed("x:WebHook")
		return c.update(ctx, "x:WebHook", fmt.Sprint(h["id"]), patch)
	}
	want["url"] = d.EventsURL
	want["signatureKey"] = secret
	changed("x:WebHook")
	_, _, err := c.create(ctx, "x:WebHook", want, "")
	return err
}

// applyCertificate points the engine at the mail host's certificate, read
// from files the certificate's renewal copies to the engine (docs,
// "Installing TeamUp Mail"). It makes or updates the certificate object and
// answers its id; Apply sets it as the default together with the host name.
func (c *Client) applyCertificate(ctx context.Context, d Declaration, changed func(string)) (string, error) {
	cert := map[string]any{"@type": "File", "filePath": d.CertFile}
	key := map[string]any{"@type": "File", "filePath": d.KeyFile}
	var list []map[string]any
	if err := c.getInto(ctx, "x:Certificate", map[string]any{"ids": nil}, &list); err != nil {
		return "", fmt.Errorf("read the certificates: %w", err)
	}
	id := ""
	for _, have := range list {
		if same(have["certificate"], cert) {
			id = fmt.Sprint(have["id"])
			if !same(have["privateKey"], key) {
				changed("x:Certificate")
				if err := c.update(ctx, "x:Certificate", id, map[string]any{"privateKey": key}); err != nil {
					return "", err
				}
			}
		}
	}
	if id == "" {
		changed("x:Certificate")
		made, _, err := c.create(ctx, "x:Certificate", map[string]any{"certificate": cert, "privateKey": key}, "")
		if err != nil {
			return "", fmt.Errorf("add the mail host's certificate: %w", err)
		}
		id = made
	}
	return id, nil
}

// applyBlobStore moves the engine's blobs to the declared bucket: from its
// default store (inside its database) to S3, which it takes on its next
// start, before any mailbox holds mail. An S3 store on another bucket or
// prefix is never changed, since the mail already there would be lost to the
// engine; that is reported as a warning.
func (c *Client) applyBlobStore(ctx context.Context, b BlobStore, res *ApplyResult) error {
	have, err := c.Singleton(ctx, "x:BlobStore")
	if err != nil {
		return fmt.Errorf("read the blob store: %w", err)
	}
	want := b.object()
	switch have["@type"] {
	case "Default":
	case "S3":
		if !same(have["bucket"], want["bucket"]) || !same(have["keyPrefix"], want["keyPrefix"]) {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"the mail engine keeps its mail in the bucket %v under %v, not %v under %v as declared; TeamUp does not move mail between buckets",
				have["bucket"], have["keyPrefix"], want["bucket"], want["keyPrefix"]))
			return nil
		}
		patch := map[string]any{}
		for k, v := range want {
			if !same(have[k], v) {
				patch[k] = v
			}
		}
		if len(patch) == 0 {
			return nil
		}
		res.Changed = append(res.Changed, "x:BlobStore")
		res.RestartNeeded = true
		return c.update(ctx, "x:BlobStore", "singleton", patch)
	default:
		res.Warnings = append(res.Warnings, fmt.Sprintf("the mail engine keeps its mail in a %v store, not in the declared bucket; TeamUp leaves it", have["@type"]))
		return nil
	}
	res.Changed = append(res.Changed, "x:BlobStore")
	res.RestartNeeded = true
	return c.update(ctx, "x:BlobStore", "singleton", want)
}

// applyMilter puts clamav-milter in front of the engine at DATA, for every
// listener and for JMAP (enable true), or takes every milter away when addr
// is empty. A milter that cannot be reached, or errs, answers 451 4.3.5
// (tempFailOnError), so mail waits at the sender rather than going
// unscanned. The timeouts are long enough for clamd to finish loading new
// signatures (spec, "Timeouts").
func (c *Client) applyMilter(ctx context.Context, addr string, changed func(string)) error {
	var list []map[string]any
	if err := c.getInto(ctx, "x:MtaMilter", map[string]any{"ids": nil}, &list); err != nil {
		return fmt.Errorf("read the milters: %w", err)
	}
	var drop []string
	keep := ""
	var want map[string]any
	if addr != "" {
		host, p, err := net.SplitHostPort(addr)
		if err != nil {
			return fmt.Errorf("the milter's address %q is not host:port: %w", addr, err)
		}
		port, err := strconv.Atoi(p)
		if err != nil || port <= 0 || port > 65535 {
			return fmt.Errorf("the milter's address %q has no port", addr)
		}
		want = milterObject(host, port, "true")
	}
	for _, m := range list {
		id := fmt.Sprint(m["id"])
		if want != nil && keep == "" && same(m["host"], want["host"]) && same(m["port"], want["port"]) {
			keep = id
			patch := map[string]any{}
			for k, v := range want {
				if !same(m[k], v) {
					patch[k] = v
				}
			}
			if len(patch) > 0 {
				changed("x:MtaMilter")
				if err := c.update(ctx, "x:MtaMilter", id, patch); err != nil {
					return fmt.Errorf("set the milter: %w", err)
				}
			}
			continue
		}
		drop = append(drop, id)
	}
	// Ours first, then the others away: if anything fails between, the
	// engine is left with a milter too many rather than none.
	if want != nil && keep == "" {
		changed("x:MtaMilter")
		if _, _, err := c.create(ctx, "x:MtaMilter", want, ""); err != nil {
			return fmt.Errorf("put the virus scanner in front of the engine: %w", err)
		}
	}
	if len(drop) > 0 {
		changed("x:MtaMilter")
		if err := c.destroy(ctx, "x:MtaMilter", drop, ""); err != nil {
			return fmt.Errorf("take a milter away: %w", err)
		}
	}
	return nil
}

// milterObject is the x:MtaMilter TeamUp makes, for the mail enable (an
// engine expression) says.
func milterObject(host string, port int, enable string) map[string]any {
	return map[string]any{
		"host":            host,
		"port":            port,
		"enable":          map[string]any{"match": map[string]any{}, "else": enable},
		"stages":          map[string]bool{"data": true},
		"tempFailOnError": true,
		"connectTimeout":  10000,
		"commandTimeout":  30000,
		"dataTimeout":     180000,
	}
}

// AddMilter puts a milter at addr (host:port) in front of the engine for the
// mail enable says, an engine expression such as
// "sender_domain == 'example.org'", and answers its id. Apply manages the
// production milter itself; this is for tests that scope one to their own
// mail, inside mailtest.WithServerSettings, which takes it away again.
func (c *Client) AddMilter(ctx context.Context, addr, enable string) (string, error) {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("the milter's address %q is not host:port: %w", addr, err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return "", fmt.Errorf("the milter's address %q has no port", addr)
	}
	id, _, err := c.create(ctx, "x:MtaMilter", milterObject(host, port, enable), "")
	if err != nil {
		return "", err
	}
	return id, c.Reload(ctx)
}

// AddWebhook makes a webhook posting the given events to url, signed with
// secret, and answers its id. Apply manages TeamUp's own webhook; this is for
// tests that listen for events of their own, inside
// mailtest.WithServerSettings, which takes it away again.
func (c *Client) AddWebhook(ctx context.Context, url, secret string, events []string) (string, error) {
	id, _, err := c.create(ctx, "x:WebHook", map[string]any{
		"url": url, "enable": true, "events": setOf(events), "eventsPolicy": "include",
		"lossy": false, "discardAfter": 5 * 60 * 1000, "throttle": 1000,
		"httpAuth": map[string]any{"@type": "Unauthenticated"}, "allowInvalidCerts": false,
		"signatureKey": map[string]any{"@type": "Value", "secret": secret},
	}, "")
	return id, err
}

func isNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
