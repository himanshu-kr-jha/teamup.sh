package main

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/teamup/teamup/internal/files"
)

// minAuthSecretLength is what separates a key from a password somebody typed.
// setup.sh generates one at random and docs/DEPLOYMENT.md asks for 64 hex
// characters, so nothing this project produces is anywhere near the limit.
const minAuthSecretLength = 32

// The refresh lifetime is bounded so that a typo cannot make sessions last a
// few minutes or for years.
const (
	minRefreshTokenTTL     = time.Hour
	maxRefreshTokenTTL     = 90 * 24 * time.Hour
	defaultRefreshTokenTTL = 30 * 24 * time.Hour
)

// environments are the values TEAMUP_ENV may take. Anything else, "prod" or
// "Production" included, would otherwise skip every production check.
var environments = []string{"development", "test", "production"}

// Validate checks that the settings the server was handed can actually be
// used, and names the variable that cannot.
//
// `env:"...,required"` asserts only that a variable exists. Everything below
// was accepted as it stands and surfaced somewhere else entirely: a malformed
// TEAMUP_BASE_URL as an OIDC redirect the provider rejects and as broken links
// in outbound mail, a malformed database or Redis URL as a driver error at
// dial time that names no setting, TEAMUP_INSECURE_COOKIES as session tokens
// travelling in the clear on a production deployment.
//
// It runs at boot, before anything is dialled, so a misconfigured server dies
// on the spot rather than on the first request that needs the broken piece.
func (c Config) Validate() error {
	var problems []string
	report := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	// pgx and go-redis are the parsers that will be handed these strings a few
	// lines into runServer. Asking them now costs nothing, accepts every form
	// they accept — a keyword/value DSN as readily as a URL — and turns a
	// failure into a message with the variable's name on it.
	if _, err := pgxpool.ParseConfig(c.DatabaseURL); err != nil {
		report("TEAMUP_DATABASE_URL is not a usable PostgreSQL connection string: %v", err)
	}
	if _, err := redis.ParseURL(c.RedisURL); err != nil {
		report("TEAMUP_REDIS_URL is not a usable Redis URL: %v", err)
	}

	production := c.Environment == "production"
	if !slices.Contains(environments, c.Environment) {
		report("TEAMUP_ENV %q is not one of %s; any other value would silently turn off every production check",
			c.Environment, strings.Join(environments, ", "))
	}

	if err := checkWebURL(c.BaseURL, "http", "https"); err != nil {
		report("TEAMUP_BASE_URL %v; it is the base for OIDC redirects and for the links in outbound email", err)
	} else if production {
		if err := checkPublicHTTPS(c.BaseURL); err != nil {
			report("TEAMUP_BASE_URL %v; on TEAMUP_ENV=production it is what every emailed link and the WebSocket origin check are built from", err)
		}
	}
	// Written as a websocket or an http address depending on who wrote it;
	// liveKitProxyTarget accepts either and silently gives up on anything else,
	// which takes the /livekit proxy and the LiveKit readiness check with it.
	if err := checkWebURL(c.LiveKitURL, "ws", "wss", "http", "https"); err != nil {
		report("TEAMUP_LIVEKIT_URL %v", err)
	}

	if err := checkHostPort(c.MinIOEndpoint); err != nil {
		report("TEAMUP_MINIO_ENDPOINT %v", err)
	}
	// The key is optional as a pair: neither part means the machine's IAM role
	// signs (on AWS, the EC2 instance profile). Half a key would only fail at
	// the first upload, so it stops the boot here.
	if (strings.TrimSpace(c.MinIOAccessKey) == "") != (strings.TrimSpace(c.MinIOSecretKey) == "") {
		report("TEAMUP_MINIO_ACCESS_KEY and TEAMUP_MINIO_SECRET_KEY go together: set both, or neither to use the machine's IAM role")
	}
	// Optional: only set when object storage is reachable on a second, internal
	// address. Empty means the server uses the same endpoint as the browser.
	if c.MinIOInternalEndpoint != "" {
		if err := checkHostPort(c.MinIOInternalEndpoint); err != nil {
			report("TEAMUP_MINIO_INTERNAL_ENDPOINT %v", err)
		}
	}
	if c.MaxUploadBytes <= 0 {
		report("TEAMUP_MAX_UPLOAD_BYTES must be a positive number of bytes, got %d", c.MaxUploadBytes)
	}
	if c.VirusScanMaxBytes <= 0 {
		report("TEAMUP_VIRUS_SCAN_MAX_BYTES must be a positive number of bytes, got %d", c.VirusScanMaxBytes)
	}
	// clamd takes no stream past its StreamMaxLength (260M in
	// scripts/clamav/clamd.conf); a larger limit would send files it refuses.
	if c.VirusScanMaxBytes > clamdStreamMaxLength {
		report("TEAMUP_VIRUS_SCAN_MAX_BYTES (%d) is above clamd's StreamMaxLength (%d bytes, 260M); files that large could not be scanned",
			c.VirusScanMaxBytes, clamdStreamMaxLength)
	}
	if c.MultipartThresholdBytes <= 0 {
		report("TEAMUP_MULTIPART_THRESHOLD_BYTES must be a positive number of bytes, got %d", c.MultipartThresholdBytes)
	}
	// A threshold above the ceiling would mean nothing ever used multipart,
	// which is a configuration mistake worth failing on rather than clamping
	// silently at run time.
	if c.MultipartThresholdBytes > c.MaxUploadBytes && c.MaxUploadBytes > 0 {
		report("TEAMUP_MULTIPART_THRESHOLD_BYTES (%d) is above TEAMUP_MAX_UPLOAD_BYTES (%d), so no file would ever use multipart",
			c.MultipartThresholdBytes, c.MaxUploadBytes)
	}

	if err := checkPort(c.Port); err != nil {
		report("TEAMUP_PORT %v", err)
	}
	// The virus scanner's addresses (stage 11): a malformed one would only
	// show as every upload refused, or the engine answering every message
	// 451, so it stops the boot here.
	if c.ClamdAddr != "" {
		if err := checkAddr(c.ClamdAddr); err != nil {
			report("TEAMUP_CLAMD_ADDR %v (such as clamav:3310)", err)
		}
	}
	if c.ClamavMilter != "" {
		if err := checkAddr(c.ClamavMilter); err != nil {
			report("TEAMUP_CLAMAV_MILTER %v (such as clamav:7357)", err)
		}
	}
	switch c.SweepUnheld {
	case "", files.SweepUnheldOff, files.SweepUnheldLog, files.SweepUnheldMove:
	default:
		report("TEAMUP_SWEEP_UNHELD is %q; it is off, log or move", c.SweepUnheld)
	}
	if c.ClamavMilterCheck != "" {
		if err := checkAddr(c.ClamavMilterCheck); err != nil {
			report("TEAMUP_CLAMAV_MILTER_CHECK %v (such as 127.0.0.1:7357)", err)
		}
		if c.ClamavMilter == "" {
			report("TEAMUP_CLAMAV_MILTER_CHECK is set without TEAMUP_CLAMAV_MILTER: there is no milter in front of the mail engine to look at")
		}
	}
	// The port only matters when there is a host to send mail to.
	if c.SMTPHost != "" && (c.SMTPPort < 1 || c.SMTPPort > 65535) {
		report("TEAMUP_SMTP_PORT %d is not a port number", c.SMTPPort)
	}

	// Optional, but a short one is worse than none: it looks like the stored
	// signing key is protected when it is guessable.
	if secret := strings.TrimSpace(c.AuthSecret); secret != "" && len(secret) < minAuthSecretLength {
		report("TEAMUP_AUTH_SECRET is %d characters; it wraps the stored signing key and needs at least %d (generate one with `openssl rand -hex 32`)",
			len(secret), minAuthSecretLength)
	}

	// Sealing every stored secret needs a key; a production server that quietly
	// stored them in the clear would carry working API keys in every backup.
	if production && strings.TrimSpace(c.AuthSecret) == "" {
		report("TEAMUP_AUTH_SECRET is required on TEAMUP_ENV=production; it seals the stored signing key and every secret setting (generate one with `openssl rand -hex 32`)")
	}

	// The call server's secret signs every call token; the example one, or
	// anything short, lets whoever guesses it join any call as anybody.
	if c.Environment == "production" && !c.WeakLiveKitSecretForTests {
		lk := strings.TrimSpace(c.LiveKitAPISecret)
		if len(lk) < 32 || strings.Contains(strings.ToLower(lk), "devsecret") || strings.Contains(strings.ToLower(lk), "changeme") {
			report("TEAMUP_LIVEKIT_API_SECRET must be at least 32 characters and not an example value on TEAMUP_ENV=production (generate one with `openssl rand -hex 32`)")
		}
	}

	if ttl, err := time.ParseDuration(strings.TrimSpace(c.RefreshTokenTTLText)); err != nil {
		report("TEAMUP_REFRESH_TOKEN_TTL %q is not a duration such as 720h; it must be between %s and %s",
			c.RefreshTokenTTLText, minRefreshTokenTTL, maxRefreshTokenTTL)
	} else if ttl < minRefreshTokenTTL || ttl > maxRefreshTokenTTL {
		report("TEAMUP_REFRESH_TOKEN_TTL %s is outside the range %s to %s", ttl, minRefreshTokenTTL, maxRefreshTokenTTL)
	}

	// A host may be left out (":9091" listens everywhere); a port may not.
	if host, port, err := net.SplitHostPort(c.MetricsAddr); err != nil {
		report("TEAMUP_METRICS_ADDR %q must be a host and port, such as 127.0.0.1:9091", c.MetricsAddr)
	} else if portNumber, convErr := strconv.Atoi(port); convErr != nil || portNumber < 0 || portNumber > 65535 {
		report("TEAMUP_METRICS_ADDR %q has a port that is not 0-65535", c.MetricsAddr)
	} else if strings.ContainsAny(host, " /") {
		report("TEAMUP_METRICS_ADDR %q has no usable host", c.MetricsAddr)
	}

	for _, origin := range c.AllowedWSOrigins {
		if err := checkWSOrigin(origin, production); err != nil {
			report("TEAMUP_ALLOWED_WS_ORIGINS entry %q %v", origin, err)
		}
	}

	// A base URL that is not https is refused above, and the subject it would
	// have given is no news on top of that.
	if production && c.vapidSubjectSource() != "development default" {
		if err := checkVAPIDSubject(c.VAPIDSubjectInUse(), strings.TrimSpace(c.VAPIDSubject) != ""); err != nil {
			if strings.TrimSpace(c.VAPIDSubject) == "" {
				report("TEAMUP_VAPID_SUBJECT is not set, so web push would sign as %q, taken from TEAMUP_BASE_URL, and %v; set TEAMUP_VAPID_SUBJECT to mailto:someone@your-domain", c.VAPIDSubjectInUse(), err)
			} else {
				report("TEAMUP_VAPID_SUBJECT %q %v; use mailto:someone@your-domain or your https:// address, or leave it empty to use TEAMUP_BASE_URL", c.VAPIDSubject, err)
			}
		}
	}

	if c.InsecureCookies && c.Environment == "production" {
		problems = append(problems,
			"TEAMUP_INSECURE_COOKIES=true drops the Secure flag from session cookies, which sends them in the clear; it cannot be used with TEAMUP_ENV=production")
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}
	return nil
}

// checkWebURL requires an absolute URL with one of the given schemes. The
// error reads as the tail of a sentence beginning with the variable's name.
func checkWebURL(raw string, schemes ...string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("is not a URL: %v", err)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%q has no host; it must be an absolute URL such as %s://teamup.example.com", raw, schemes[0])
	}
	for _, scheme := range schemes {
		if parsed.Scheme == scheme {
			return nil
		}
	}
	return fmt.Errorf("%q must use one of these schemes: %s", raw, strings.Join(schemes, ", "))
}

// checkHostPort validates an object storage endpoint. MinIO's client wants a
// bare host with an optional port — a scheme makes it fail with "Endpoint url
// cannot have fully qualified paths", which says nothing about which setting
// is at fault or that TEAMUP_MINIO_SECURE is where the scheme belongs.
// checkAddr checks a host and port both given, as a TCP client dials them.
func checkAddr(raw string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%q is not a host and port: %v", raw, err)
	}
	if host == "" {
		return fmt.Errorf("%q has no host", raw)
	}
	if err := checkPort(port); err != nil {
		return fmt.Errorf("%q: port %v", raw, err)
	}
	return nil
}

func checkHostPort(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("is empty")
	}
	if strings.Contains(raw, "://") {
		return fmt.Errorf("%q must be a host and port with no scheme, such as minio:9000; use TEAMUP_MINIO_SECURE to choose TLS", raw)
	}
	if strings.Contains(raw, "/") {
		return fmt.Errorf("%q must be a host and port with no path", raw)
	}

	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		// No port at all is fine: the client falls back to 80 or 443.
		return nil
	}
	if host == "" {
		return fmt.Errorf("%q has no host", raw)
	}
	if err := checkPort(port); err != nil {
		return fmt.Errorf("%q: port %v", raw, err)
	}
	return nil
}

func checkPort(raw string) error {
	port, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("%q is not a number", raw)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("%d is outside the range 1-65535", port)
	}
	return nil
}

// checkPublicHTTPS requires an https URL whose host is not this machine.
func checkPublicHTTPS(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("is not a URL: %v", err)
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("%q must use https", raw)
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return fmt.Errorf("%q points at this machine, not at where people reach TeamUp", raw)
	}
	return nil
}

// checkWSOrigin validates one allowed WebSocket origin: a host pattern as
// path.Match reads it, with no path of its own. A lone "*" lets any site open a
// socket, so production refuses it.
func checkWSOrigin(origin string, production bool) error {
	if strings.TrimSpace(origin) == "" {
		return fmt.Errorf("is empty")
	}
	if strings.Contains(origin, "/") {
		return fmt.Errorf("must be a host pattern with no path")
	}
	if _, err := path.Match(origin, ""); err != nil {
		return fmt.Errorf("is not a valid pattern: %v", err)
	}
	if origin == "*" && production {
		return fmt.Errorf("would accept a WebSocket from any site; list the hosts instead")
	}
	return nil
}

// clamdStreamMaxLength is clamd's StreamMaxLength in scripts/clamav/clamd.conf,
// 260M: the most TEAMUP_VIRUS_SCAN_MAX_BYTES may be.
const clamdStreamMaxLength = 260 << 20

// MilterCheckAddr is where the virus scanner's monitor opens clamav-milter's
// port: TEAMUP_CLAMAV_MILTER_CHECK, else TEAMUP_CLAMAV_MILTER; empty on a
// server without the milter.
func (c *Config) MilterCheckAddr() string {
	if c.ClamavMilter == "" {
		return ""
	}
	if c.ClamavMilterCheck != "" {
		return c.ClamavMilterCheck
	}
	return c.ClamavMilter
}

// devVAPIDSubject is the subject when there is no https address to use, as on
// a developer's http://localhost. Apple's push service refuses it, which only
// matters to somebody testing on an iPhone; they can set TEAMUP_VAPID_SUBJECT.
const devVAPIDSubject = "mailto:admin@teamup.local"

// VAPIDSubjectInUse is the contact every web push is signed with: the one set,
// or else the origin people reach TeamUp at. Push services want a way to reach
// whoever is sending, and Apple's refuses a push whose subject is not a real
// mailto: or https:// address. Production signed every push as
// mailto:admin@teamup.local for want of one, and no iPhone ever got a push.
func (c Config) VAPIDSubjectInUse() string {
	if subject := strings.TrimSpace(c.VAPIDSubject); subject != "" {
		return subject
	}
	u, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return devVAPIDSubject
	}
	return "https://" + u.Host
}

func (c Config) vapidSubjectSource() string {
	if strings.TrimSpace(c.VAPIDSubject) != "" {
		return "TEAMUP_VAPID_SUBJECT"
	}
	if c.VAPIDSubjectInUse() == devVAPIDSubject {
		return "development default"
	}
	return "TEAMUP_BASE_URL"
}

// checkVAPIDSubject requires a subject a push service will take: mailto: with
// an address on a real domain, or an https:// URL on a real host. Names that
// never resolve on the internet (.local, localhost, .test, .invalid) and
// loopback addresses are refused. The documentation domains example.com, .org
// and .net are refused only in a subject somebody wrote: one derived from
// TEAMUP_BASE_URL is the address the server is already reached at.
func checkVAPIDSubject(subject string, written bool) error {
	var host string
	switch {
	case strings.HasPrefix(subject, "mailto:"):
		address := strings.TrimPrefix(subject, "mailto:")
		local, domain, ok := strings.Cut(address, "@")
		if !ok || local == "" || domain == "" || strings.ContainsAny(address, " /?") {
			return fmt.Errorf("is not mailto: followed by an email address")
		}
		host = domain
	case strings.HasPrefix(subject, "https://"):
		u, err := url.Parse(subject)
		if err != nil || u.Hostname() == "" {
			return fmt.Errorf("is not an https URL with a host")
		}
		host = u.Hostname()
	default:
		return fmt.Errorf("must start with mailto: or https://")
	}

	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return fmt.Errorf("names this machine, which no push service can reach anybody at")
		}
		return nil
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("has no real domain (%q), which Apple's push service refuses", host)
	}
	for _, private := range []string{"local", "localhost", "test", "invalid"} {
		if host == private || strings.HasSuffix(host, "."+private) {
			return fmt.Errorf("is on %q, a name that does not exist outside a private network, which Apple's push service refuses", host)
		}
	}
	if written {
		for _, placeholder := range []string{"example.com", "example.org", "example.net"} {
			if host == placeholder || strings.HasSuffix(host, "."+placeholder) {
				return fmt.Errorf("is on %s, a placeholder domain nobody can be reached at", placeholder)
			}
		}
	}
	return nil
}
