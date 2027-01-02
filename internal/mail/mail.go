// Package mail sends the few messages TeamUp needs to put in somebody's inbox.
//
// Settings come from the organization rather than the process, because the
// setup wizard is where they are entered. Sending is best effort by design: an
// installation with no mail server is a supported configuration, and the
// administrator is always shown the credentials on screen as well.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/safedial"
)

// ConfigReader reads a stored organization setting. An interface so this
// package does not depend on org.
type ConfigReader interface {
	GetConfigInto(ctx context.Context, orgID uuid.UUID, key string, dst interface{}) error
}

// Settings is the shape stored under the "smtp" key by the setup wizard.
type Settings struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	Pass string `json:"pass"`
	From string `json:"from"`
}

func (s Settings) configured() bool { return s.Host != "" && s.From != "" }

// Validate says what is wrong with settings an administrator typed, in words they
// can act on. The password is not checked here: only the server can say.
func (s Settings) Validate() error {
	if strings.TrimSpace(s.Host) == "" || strings.ContainsAny(s.Host, " /:") {
		return fmt.Errorf("enter the mail server's host name, such as smtp.gmail.com")
	}
	if s.Port < 0 || s.Port > 65535 {
		return fmt.Errorf("the port must be a number from 1 to 65535, usually 587 or 465")
	}
	if _, err := netmail.ParseAddress(s.From); err != nil {
		return fmt.Errorf("the from address must be an email address, such as teamup@example.com or TeamUp <teamup@example.com>")
	}
	return nil
}

// implicitTLS says whether a server on this port speaks TLS from the first byte,
// as on 465, rather than upgrading with STARTTLS. A variable so a test's server,
// which cannot listen on 465, can stand in for one.
var implicitTLS = func(port int) bool { return port == 465 }

// tlsConfig is how the server's certificate is checked. A variable so a test can
// trust its own server.
var tlsConfig = func(host string) *tls.Config { return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12} }

// dialAddress is where a connection goes. A variable so a test can reach its own
// server under another name.
var dialAddress = func(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

func isLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type Service struct {
	config ConfigReader
	logger zerolog.Logger
	// baseURL is where people should go to sign in.
	baseURL string
	// noreply, when set, says how an organization that switched on TeamUp
	// Mail's noreply@ sends its own messages through the mail engine.
	noreply NoreplySource
	// failed, when set, hears of every message that could not be sent, so the
	// weekly health check can count them.
	failed func(ctx context.Context, orgID uuid.UUID)
}

// SetFailures says who to tell when a message could not be sent.
func (s *Service) SetFailures(f func(ctx context.Context, orgID uuid.UUID)) { s.failed = f }

// EngineSender is how one organization's own messages reach the mail
// engine (TeamUp Mail, internal/mailsetup): its submission port over TLS,
// signed in as noreply@ the primary domain with the app password TeamUp
// holds for it.
type EngineSender struct {
	Addr     string // host:port, on the compose network
	Username string
	Password string
	From     string
}

// NoreplySource answers an organization's EngineSender when it has switched
// noreply@ on, and false otherwise.
type NoreplySource func(ctx context.Context, orgID uuid.UUID) (EngineSender, bool)

// SetNoreply lets organizations send their own messages from noreply@ on
// their own domain through the mail engine. Organizations that have not
// switched it on keep the setup wizard's mail server exactly as before.
func (s *Service) SetNoreply(src NoreplySource) { s.noreply = src }

func NewService(config ConfigReader, baseURL string, logger zerolog.Logger) *Service {
	return &Service{config: config, baseURL: baseURL, logger: logger}
}

// ErrNotConfigured means this installation has no mail server, which is a
// normal state rather than a failure. Callers report it rather than retry.
var ErrNotConfigured = fmt.Errorf("no mail server is configured")

// ErrNotSent is wrapped by an error that says a message definitely did not
// go, so it may be sent another way without reaching anybody twice. An
// error without it leaves open whether it went.
var ErrNotSent = errors.New("the message was not sent")

// The kinds of failure an administrator is told about. Send's errors carry the
// mail server's own words for the log; Problem turns them into one of these for
// the browser, because the host and port are typed by the administrator and a
// detailed answer ("connection refused" against "i/o timeout", a server banner)
// would make the settings page a port scanner.
var (
	ErrUnreachable  = errors.New("could not connect to the mail server")
	ErrSignIn       = errors.New("the mail server refused the sign-in")
	ErrNoEncryption = errors.New("the mail server offers no encrypted connection on that port, so the password was not sent; try port 587 or 465")
	errRefused      = errors.New("the mail server did not take the message")
)

// failure is an error of one of the kinds above, keeping the detail for the log.
type failure struct {
	kind, err error
}

func (f *failure) Error() string   { return f.err.Error() }
func (f *failure) Unwrap() []error { return []error{f.kind, f.err} }

func failed(kind error, format string, args ...any) error {
	return &failure{kind: kind, err: fmt.Errorf(format, args...)}
}

// Problem is what to tell the administrator about an error from Send or
// SendTest: a short, fixed sentence that says what to look at without saying
// anything the server answered. Log the error itself for the detail.
func Problem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotConfigured):
		return ErrNotConfigured.Error()
	case errors.Is(err, ErrUnreachable):
		return ErrUnreachable.Error()
	case errors.Is(err, ErrSignIn):
		return ErrSignIn.Error()
	case errors.Is(err, ErrNoEncryption):
		return ErrNoEncryption.Error()
	default:
		return errRefused.Error()
	}
}

// Message is one email. Body is plain text and is always sent; HTML and
// Calendar are optional, and turn the message into a multipart one (mime.go).
type Message struct {
	To      string
	Subject string
	Body    string
	// HTML is the same message for mail programs that show HTML. Every piece
	// of text in it must already be escaped.
	HTML string
	// FromName replaces the name in the From header, keeping the address the
	// organization sends from, as "Olivia Owner via Acme".
	FromName string
	// ReplyTo is where an answer goes, when not to the sender.
	ReplyTo string
	// Calendar is an iCalendar invitation or cancellation that mail programs
	// show as an event, with buttons to answer it and add it to a calendar.
	Calendar *Calendar
}

// Calendar is an iCalendar object sent with a message (RFC 6047).
type Calendar struct {
	// Method is REQUEST for an invitation or a change, CANCEL to take it away.
	Method string
	// ICS is the whole VCALENDAR, as Event.ICS writes it.
	ICS string
}

// Send delivers a message using the organization's own settings: from
// noreply@ through the mail engine when the organization switched that on,
// otherwise (and whenever the engine cannot take it) through the setup
// wizard's mail server.
func (s *Service) Send(ctx context.Context, orgID uuid.UUID, msg Message) error {
	err := s.send(ctx, orgID, msg)
	if err != nil && !errors.Is(err, ErrNotConfigured) && s.failed != nil {
		s.failed(ctx, orgID)
	}
	return err
}

func (s *Service) send(ctx context.Context, orgID uuid.UUID, msg Message) error {
	var settings Settings
	wizard := s.config.GetConfigInto(ctx, orgID, "smtp", &settings) == nil && settings.configured()
	if s.noreply != nil {
		if engine, ok := s.noreply(ctx, orgID); ok {
			err := sendToEngine(engine, msg)
			if err == nil {
				return nil
			}
			if !wizard {
				return err
			}
			s.logger.Warn().Err(err).Str("org_id", orgID.String()).
				Msg("mail: the mail engine did not take the message from noreply@; sending through the setup wizard's mail server instead")
		}
	}
	if !wizard {
		return ErrNotConfigured
	}
	return send(settings, msg)
}

// SendTest posts a short message with the organization's saved settings, so an
// administrator finds out now whether mail works. Show them Problem(err), not
// the error itself, which holds the server's own words for the log.
func (s *Service) SendTest(ctx context.Context, orgID uuid.UUID, to string) error {
	var settings Settings
	if err := s.config.GetConfigInto(ctx, orgID, "smtp", &settings); err != nil || !settings.configured() {
		return ErrNotConfigured
	}
	return send(settings, Message{
		To:      to,
		Subject: "TeamUp can send email",
		Body: "This is a test from TeamUp.\n\nIt arrived, so new members will get their sign-in details by email.\n" +
			"Sign in here: " + strings.TrimSuffix(s.baseURL, "/") + "/login\n",
	})
}

// Configured reports whether mail can be sent for this organization, so a
// caller can tell somebody up front rather than after the fact.
func (s *Service) Configured(ctx context.Context, orgID uuid.UUID) bool {
	if s.noreply != nil {
		if _, ok := s.noreply(ctx, orgID); ok {
			return true
		}
	}
	var settings Settings
	if err := s.config.GetConfigInto(ctx, orgID, "smtp", &settings); err != nil {
		return false
	}
	return settings.configured()
}

// engineDialTimeout bounds reaching the mail engine on the compose network,
// so a stopped engine falls back quickly.
const engineDialTimeout = 5 * time.Second

// sendToEngine hands a message to the mail engine's submission port. The
// engine is TeamUp's own, on the compose network, at an address that comes
// from the server's configuration rather than from an administrator, so it
// is not dialled through safedial. Its certificate names the mail host, not
// the compose name, so it is not checked; the connection is still encrypted,
// and the password never crosses a network outside the server.
func sendToEngine(e EngineSender, msg Message) error {
	host, portText, err := net.SplitHostPort(e.Addr)
	if err != nil {
		return failed(ErrUnreachable, "the mail engine's address %q: %w", e.Addr, err)
	}
	port, _ := strconv.Atoi(portText)
	ctx, cancel := context.WithTimeout(context.Background(), engineDialTimeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: engineDialTimeout}).DialContext(ctx, "tcp", e.Addr)
	if err != nil {
		return failed(ErrUnreachable, "could not reach the mail engine at %s: %w", e.Addr, err)
	}
	tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}) //nolint:gosec // the engine on the compose network, see above
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return failed(ErrUnreachable, "could not reach the mail engine at %s over TLS: %w", e.Addr, err)
	}
	return deliver(tlsConn, Settings{Host: host, Port: port, User: e.Username, Pass: e.Password, From: e.From}, msg, true)
}

func send(settings Settings, msg Message) error {
	if !settings.configured() {
		return ErrNotConfigured
	}
	if _, err := netmail.ParseAddress(settings.From); err != nil {
		return fmt.Errorf("the from address %q is not an email address", settings.From)
	}
	port := settings.Port
	if port == 0 {
		port = 587
	}
	settings.Port = port
	addr := dialAddress(settings.Host, port)

	// The checked dialer refuses loopback, private and metadata addresses
	// unless TEAMUP_OUTBOUND_ALLOW lists them, so the host an administrator
	// types cannot reach the database, Redis or cloud metadata next to TeamUp.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := (&safedial.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return failed(ErrUnreachable, "could not reach %s: %w", addr, err)
	}
	encrypted := implicitTLS(port)
	if encrypted {
		tlsConn := tls.Client(conn, tlsConfig(settings.Host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return failed(ErrUnreachable, "could not reach %s over TLS: %w", addr, err)
		}
		conn = tlsConn
	}

	return deliver(conn, settings, msg, encrypted)
}

// deliver speaks SMTP on conn: STARTTLS when it is not encrypted yet and the
// server offers it, the sign-in, and the message. It closes conn.
func deliver(conn net.Conn, settings Settings, msg Message, encrypted bool) error {
	defer func() { _ = conn.Close() }() // nothing to recover if closing fails
	// A server that stops responding must not hold the request open.
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	port := settings.Port
	from, err := netmail.ParseAddress(settings.From)
	if err != nil {
		return fmt.Errorf("the from address %q is not an email address", settings.From)
	}
	client, err := smtp.NewClient(conn, settings.Host)
	if err != nil {
		return failed(ErrUnreachable, "smtp handshake: %w", err)
	}
	defer func() { _ = client.Close() }() // nothing to recover if closing fails
	if !encrypted {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig(settings.Host)); err != nil {
				return failed(ErrUnreachable, "starttls: %w", err)
			}
			encrypted = true
		}
	}
	if settings.User != "" {
		// Never send the password in the clear across a network.
		if !encrypted && !isLocal(settings.Host) {
			return failed(ErrNoEncryption, "%s offers no encrypted connection on port %d, so the password was not sent; try port 587 or 465", settings.Host, port)
		}
		if err := client.Auth(smtp.PlainAuth("", settings.User, settings.Pass, settings.Host)); err != nil {
			return failed(ErrSignIn, "smtp auth: %w", err)
		}
	}

	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("sender rejected: %w", err)
	}
	if err := client.Rcpt(msg.To); err != nil {
		return fmt.Errorf("recipient rejected: %w", err)
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("start message: %w", err)
	}
	if _, err := writer.Write([]byte(compose(settings.From, msg))); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish message: %w", err)
	}
	return client.Quit()
}

func sanitizeHeader(value string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(value)
}

// WelcomeMessage is what a new member receives: how to get in, and enough about
// the platform to know what they have been given access to. It goes to email;
// signIn is the address they sign in with, which is their work address while
// they have a mailbox (mail stage 9) and email otherwise. Paragraphs are one
// line each, so every mail program wraps them to its own width.
func (s *Service) WelcomeMessage(orgName, name, email, signIn, temporaryPassword string) Message {
	if signIn == "" {
		signIn = email
	}
	body := fmt.Sprintf(`Hello %s,

You have been added to %s on TeamUp, a private workspace your organization runs itself for chat, calls, meetings and work tracking.

Sign in to TeamUp with %s
Password: %s
Sign in here: %s

That password was generated for you. You will be asked to replace it with one of your own the first time you sign in, and it will stop working then, so there is no need to keep this message.

Once you are in you can:

  • Talk in channels, or one to one with anybody in the organization
  • Share files by attaching them to a message
  • Start or join a video call, and join the team's daily scrum
  • See your meetings on your own calendar, and block time for focused work
  • See the work assigned to you, and comment on it

If you were not expecting this, tell whoever runs %s. The account exists already and can be removed.
`, name, orgName, signIn, temporaryPassword, s.link("/login"), orgName)

	return Message{
		To:      email,
		Subject: fmt.Sprintf("Your %s account on TeamUp", orgName),
		Body:    body,
	}
}

// PasswordResetMessage carries the link that lets somebody who forgot their
// password choose a new one. The token is in the fragment, after #, which a
// browser never sends to a server, so it stays out of access logs and of any
// Referer header the reset page might send.
func (s *Service) PasswordResetMessage(orgName, name, email, token string, validFor time.Duration) Message {
	link := strings.TrimSuffix(s.baseURL, "/") + "/reset-password#token=" + token
	minutes := int(validFor.Round(time.Minute) / time.Minute)

	body := fmt.Sprintf(`Hello %s,

Somebody asked to reset the password of your %s account on TeamUp. If it was you, choose a new password here:

%s

The link works once, for the next %d minutes. Using it signs you out everywhere you are signed in.

If you did not ask for this, you can ignore this message: your password has not changed, and nobody can change it without this link.
`, name, orgName, link, minutes)

	return Message{
		To:      email,
		Subject: fmt.Sprintf("Reset your %s password on TeamUp", orgName),
		Body:    body,
	}
}

// PasswordChangedMessage tells somebody their password was just reset with a
// link, so that a reset they did not make does not go unnoticed.
func (s *Service) PasswordChangedMessage(orgName, name, email string) Message {
	signIn := strings.TrimSuffix(s.baseURL, "/") + "/login"

	body := fmt.Sprintf(`Hello %s,

The password of your %s account on TeamUp was just changed, using a reset link sent to this address. Every place you were signed in has been signed out.

If that was you, there is nothing to do. Sign in here: %s

If it was not you, tell whoever runs %s straight away, so they can reset your password and look into it.
`, name, orgName, signIn, orgName)

	return Message{
		To:      email,
		Subject: fmt.Sprintf("Your %s password on TeamUp was changed", orgName),
		Body:    body,
	}
}
