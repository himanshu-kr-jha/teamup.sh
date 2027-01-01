package mailsetup

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
)

// Sentences the screen and the tests share.
const (
	SentencePort25Blocked = "This server cannot send mail directly: its provider blocks port 25 (AWS does until asked). Ask your provider to lift it, or send through a relay below."
	SentencePort25Open    = "This server can send mail directly."
	SentenceWarmUp        = "A new mail server's mail can land in spam for its first weeks, until receivers learn to trust it. Send a little at first, and keep every check above green."
)

// port25Wait is how long the port-25 test waits for a greeting.
const port25Wait = 10 * time.Second

// Port25Test opens a connection from this server to port 25 of a large
// receiver, waits for its 220 greeting and says QUIT. A greeting within 10
// seconds is "open", anything else "blocked".
func (s *Service) Port25Test(ctx context.Context, orgID, actor uuid.UUID) (*Port25View, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	state := "blocked"
	if s.port25Open(ctx) {
		state = "open"
	}
	now := s.Now()
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, orgID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE org_mail_settings SET port25_state = $2, port25_checked_at = $3 WHERE org_id = $1`, orgID, state, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &Port25View{State: state, CheckedAt: &now}, nil
}

func (s *Service) port25Open(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, port25Wait)
	defer cancel()
	probe := s.cfg.Port25Probe
	if probe == "" {
		mx, err := s.resolver.MX(ctx, "gmail.com")
		if err != nil || len(mx) == 0 {
			return false
		}
		probe = net.JoinHostPort(mx[0], "25")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", probe)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "220") {
		return false
	}
	_, _ = conn.Write([]byte("QUIT\r\n"))
	return true
}

// RelayInput is PUT /api/mail/admin/relay. A secret left out keeps the
// stored one.
type RelayInput struct {
	Kind     string `json:"kind"`
	Region   string `json:"region"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`)

// SetRelay saves the organization's relay, or removes it with kind "none",
// and applies it in the engine.
func (s *Service) SetRelay(ctx context.Context, orgID, actor uuid.UUID, in RelayInput) (*Settings, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	switch in.Kind {
	case "none":
	case "ses":
		in.Region = strings.ToLower(strings.TrimSpace(in.Region))
		if !regionPattern.MatchString(in.Region) {
			return nil, refuse("Type the Amazon SES region, such as ap-south-1.")
		}
		in.Host, in.Port = "email-smtp."+in.Region+".amazonaws.com", 587
		if in.Username == "" {
			return nil, refuse("Type the SES SMTP user name.")
		}
	case "postmark":
		in.Host, in.Port = "smtp.postmarkapp.com", 587
		in.Username = ""
	case "other":
		if in.Host == "" || strings.ContainsAny(in.Host, " /:@") {
			return nil, refuse("Type the relay's host name, such as smtp.example.com.")
		}
		if in.Port < 1 || in.Port > 65535 {
			return nil, refuse("The port is a number from 1 to 65535, usually 587.")
		}
	default:
		return nil, refuse("Choose None, Amazon SES, Postmark or Other.")
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, orgID); err != nil {
			return err
		}
		old, err := s.settingsRowForUpdate(ctx, tx, orgID)
		if err != nil {
			return err
		}
		sealed := old.RelaySecret
		if in.Kind == "none" {
			sealed = nil
		} else if in.Secret != "" {
			if sealed, err = s.box.Seal(in.Secret); err != nil {
				return err
			}
		} else if old.RelayKind != in.Kind || len(sealed) == 0 {
			if in.Kind == "postmark" {
				return refuse("Type the Postmark server token.")
			}
			if in.Kind == "ses" || in.Username != "" {
				return refuse("Type the relay's password.")
			}
		}
		var host, user *string
		var port *int
		if in.Kind != "none" {
			host, port = &in.Host, &in.Port
			if in.Username != "" {
				user = &in.Username
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE org_mail_settings SET relay_kind = $2, relay_host = $3, relay_port = $4, relay_username = $5, relay_secret = $6,
			       updated_at = NOW(), updated_by = $7
			WHERE org_id = $1`, orgID, in.Kind, host, port, user, sealed, actor); err != nil {
			return err
		}
		if err := enqueue(ctx, tx, orgID, "relay.apply", nil, map[string]any{}); err != nil {
			return err
		}
		// Never the secret.
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.relay_changed", ResourceType: "mail",
			Old: map[string]any{"kind": old.RelayKind, "host": str(old.RelayHost), "username": str(old.RelayUsername)},
			New: map[string]any{"kind": in.Kind, "host": in.Host, "username": in.Username}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.GetSettings(ctx, orgID)
}

// applyRelay makes the engine's relay route match the organization's relay.
// The engine carries one organization, so its relay is the server's.
func (s *Service) applyRelay(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	r, err := s.settingsRow(ctx, tx, orgID)
	if err != nil {
		return err
	}
	if r.RelayKind == "none" || r.RelayHost == nil {
		return s.engine.SetRelay(ctx, nil, s.cfg.DefaultRoute)
	}
	relay := &mailhost.Relay{Host: *r.RelayHost, Username: str(r.RelayUsername)}
	if r.RelayPort != nil {
		relay.Port = *r.RelayPort
	}
	relay.ImplicitTLS = relay.Port == 465
	if len(r.RelaySecret) > 0 {
		if err := s.box.Open(r.RelaySecret, &relay.Secret); err != nil {
			return fmt.Errorf("open the relay's secret: %w", err)
		}
	}
	if r.RelayKind == "postmark" {
		relay.Username = relay.Secret // the server token is both
	}
	return s.engine.SetRelay(ctx, relay, s.cfg.DefaultRoute)
}

// RelayTest sends a short message from noreply@ to the administrator's own
// address, through the engine and so through the relay.
func (s *Service) RelayTest(ctx context.Context, orgID uuid.UUID, to string) (string, error) {
	if !s.Installed() {
		return "", errNotInstalled
	}
	r, err := s.settingsRow(ctx, s.db, orgID)
	if err != nil {
		return "", err
	}
	if r.RelayKind == "none" {
		return "", refuse("Save a relay first.")
	}
	accountID, err := s.ensureNoreply(ctx, orgID)
	if err != nil {
		return "", err
	}
	d, err := s.primary(ctx, s.db, orgID)
	if err != nil || d == nil {
		return "", errNoDomainYet
	}
	if err := s.engine.Send(ctx, accountID, "noreply@"+d.Name, to, "TeamUp can send mail through your relay",
		"This is a test from TeamUp.\n\nIt came from noreply@"+d.Name+" through the relay you saved, so TeamUp's own messages can go the same way.\n"); err != nil {
		return "", err
	}
	return fmt.Sprintf("Sent to %s through the relay. If it does not arrive in a few minutes, check the relay's settings and its own activity log.", to), nil
}

// noreplyNeeds is what is missing before noreply@ can be switched on: the
// primary domain's ownership, mail host, SPF and DKIM checks green, and
// sending either open on port 25 or through a relay.
func (s *Service) noreplyNeeds(ctx context.Context, orgID uuid.UUID, r row) ([]string, error) {
	d, err := s.primary(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return []string{"a proved domain"}, nil
	}
	states := map[string]string{}
	rows, err := s.db.Query(ctx, `SELECT record, state FROM mail_dns_checks WHERE domain_id = $1`, d.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rec, st string
		if err := rows.Scan(&rec, &st); err != nil {
			rows.Close()
			return nil, err
		}
		states[rec] = st
	}
	rows.Close()
	needs := []string{}
	for _, rec := range []string{"verify", "host", "spf", "dkim"} {
		if states[rec] != string(StateOK) {
			needs = append(needs, RecordName(rec))
		}
	}
	if d.engineID == "" {
		needs = append(needs, "the mail server")
	}
	if r.Port25State != "open" && r.RelayKind == "none" {
		needs = append(needs, "sending (port 25 open, or a relay)")
	}
	return needs, nil
}

// SetNoreply switches TeamUp's own messages to noreply@ the primary domain,
// through the engine, or back to the setup wizard's mail server.
func (s *Service) SetNoreply(ctx context.Context, orgID, actor uuid.UUID, on bool) (*Settings, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	if on {
		// The checks as they are now, not as they were.
		if d, err := s.primary(ctx, s.db, orgID); err == nil && d != nil && d.Verified {
			if _, err := s.runDomainChecks(ctx, d); err != nil {
				return nil, err
			}
		}
		r, err := s.settingsRow(ctx, s.db, orgID)
		if err != nil {
			return nil, err
		}
		needs, err := s.noreplyNeeds(ctx, orgID, r)
		if err != nil {
			return nil, err
		}
		if len(needs) > 0 {
			return nil, refuse("Needs: " + strings.Join(needs, ", "))
		}
		if _, err := s.ensureNoreply(ctx, orgID); err != nil {
			return nil, err
		}
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, orgID); err != nil {
			return err
		}
		old, err := s.settingsRowForUpdate(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if old.NoreplyOn == on {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE org_mail_settings SET noreply_on = $2, updated_at = NOW(), updated_by = $3 WHERE org_id = $1`, orgID, on, actor); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.noreply_changed", ResourceType: "mail",
			Old: map[string]bool{"on": old.NoreplyOn}, New: map[string]bool{"on": on}})
	})
	if err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, orgID)
}

// OnEvents adds a listener for the engine's events, such as the mailboxes'
// usage, which is measured again after each delivery.
func (s *Service) OnEvents(fn func(context.Context, []mailhost.Event)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners = append(s.listeners, fn)
}

// HandleEvents is what the engine tells TeamUp: delivery failures from
// noreply@ are logged, and every listener (OnEvents) hears every event.
func (s *Service) HandleEvents(ctx context.Context, events []mailhost.Event) {
	s.mu.Lock()
	listeners := append([]func(context.Context, []mailhost.Event){}, s.listeners...)
	s.mu.Unlock()
	for _, fn := range listeners {
		fn(ctx, events)
	}
	// A refusal by the virus scanner's milter is counted (virus.go).
	s.countMilterRefusals(ctx, events)
	for _, e := range events {
		if e.Type != "delivery.dsn-perm-fail" && e.Type != "delivery.dsn-temp-fail" {
			continue
		}
		f := e.Fields()
		if strings.HasPrefix(strings.ToLower(f.From), "noreply@") {
			s.logger.Warn().Str("event", e.Type).Str("from", f.From).Strs("to", f.Recipients()).Str("details", f.Details).
				Msg("mail: a message from noreply@ could not be delivered")
		}
	}
}
