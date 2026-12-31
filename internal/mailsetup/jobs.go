package mailsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
)

// The outbox: changes for the engine, written in the same transaction as
// TeamUp's own change and applied in order by RunJobs.

// Job is one outbox row, as a handler of another package receives it.
type Job struct {
	ID      int64
	OrgID   uuid.UUID
	Kind    string
	Subject *uuid.UUID
	Payload json.RawMessage
}

// JobHandler applies one kind of job to the engine inside the transaction
// that marks it done; it must be safe to repeat.
type JobHandler func(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, j Job) error

// HandleJobs registers the handler for every job whose kind starts with
// prefix (such as "mailbox."), so a package built on mail setup (mailboxes,
// stage 2) puts its own changes through the same ordered outbox.
func (s *Service) HandleJobs(prefix string, h JobHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[prefix] = h
}

func (s *Service) handlerFor(kind string) JobHandler {
	s.mu.Lock()
	defer s.mu.Unlock()
	for prefix, h := range s.handlers {
		if strings.HasPrefix(kind, prefix) {
			return h
		}
	}
	return nil
}

// Enqueue adds a job for the engine inside the caller's transaction, which
// writes TeamUp's own change; RunSoon applies it once that has committed.
func Enqueue(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, kind string, subject *uuid.UUID, payload any) error {
	return enqueue(ctx, tx, orgID, kind, subject, payload)
}

// RunSoon applies the outbox now, as far as the engine lets it.
func (s *Service) RunSoon(ctx context.Context) { s.runSoon(ctx) }

// enqueue adds a job for the engine.
func enqueue(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, kind string, subject *uuid.UUID, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO mail_engine_jobs (org_id, kind, subject_id, payload) VALUES ($1, $2, $3, $4)`, orgID, kind, subject, raw)
	return err
}

// enqueueNoreplySync brings the noreply@ account's addresses to the
// organization's verified domains, once it has one.
func (s *Service) enqueueNoreplySync(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	var has bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM org_mail_settings WHERE org_id = $1 AND noreply_account_id IS NOT NULL)`, orgID).Scan(&has); err != nil {
		return err
	}
	if !has {
		return nil
	}
	return enqueue(ctx, tx, orgID, "noreply.sync", nil, map[string]any{})
}

// runSoon applies the outbox now, as far as the engine lets it; whatever it
// cannot do waits for the worker.
func (s *Service) runSoon(ctx context.Context) {
	if _, err := s.RunJobs(ctx); err != nil {
		s.logger.Warn().Err(err).Msg("mail: the engine's changes wait for the next pass")
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

type job struct {
	ID       int64
	OrgID    uuid.UUID
	Kind     string
	Subject  *uuid.UUID
	Payload  json.RawMessage
	Attempts int
}

// backoff is how long a failed job waits before its next try.
func backoff(attempts int) time.Duration {
	d := 5 * time.Second
	for i := 1; i < attempts && d < 5*time.Minute; i++ {
		d *= 2
	}
	return min(d, 5*time.Minute)
}

// RunJobs is one pass of the worker: every due job, oldest first. A job that
// fails holds back the later jobs of its organization until it succeeds, so
// changes reach the engine in the order they were made. Once the engine is
// back after being down, every waiting job is due at once. It answers how
// many jobs it applied.
func (s *Service) RunJobs(ctx context.Context) (int, error) {
	if s.engine == nil {
		return 0, nil
	}
	s.mu.Lock()
	wasDown := s.engineWasDown
	s.mu.Unlock()
	if wasDown {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.engine.Ready(pingCtx)
		cancel()
		if err != nil {
			return 0, err
		}
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id, kind, subject_id, payload, attempts FROM mail_engine_jobs
		WHERE done_at IS NULL AND (next_at <= GREATEST($1::timestamptz, NOW()) OR $2::boolean)
		ORDER BY id LIMIT 100`, s.Now(), wasDown)
	if err != nil {
		return 0, err
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.ID, &j.OrgID, &j.Kind, &j.Subject, &j.Payload, &j.Attempts); err != nil {
			rows.Close()
			return 0, err
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	held := map[uuid.UUID]bool{}
	done := 0
	var firstErr error
	for _, j := range jobs {
		if held[j.OrgID] {
			continue
		}
		// Taken under a row lock, so two servers never apply one job twice.
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			var still bool
			if err := tx.QueryRow(ctx, `SELECT done_at IS NULL FROM mail_engine_jobs WHERE id = $1 FOR UPDATE SKIP LOCKED`, j.ID).Scan(&still); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return err
			}
			if !still {
				return nil
			}
			if err := s.apply(ctx, tx, j); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE mail_engine_jobs SET done_at = NOW(), attempts = attempts + 1, last_error = NULL WHERE id = $1`, j.ID)
			return err
		})
		if err == nil {
			done++
			continue
		}
		held[j.OrgID] = true
		if firstErr == nil {
			firstErr = err
		}
		if errors.Is(err, mailhost.ErrUnavailable) {
			s.mu.Lock()
			s.engineWasDown = true
			s.mu.Unlock()
		}
		msg := err.Error()
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		if _, uerr := s.db.Exec(ctx, `UPDATE mail_engine_jobs SET attempts = attempts + 1, next_at = $2, last_error = $3 WHERE id = $1`,
			j.ID, s.Now().Add(backoff(j.Attempts+1)), msg); uerr != nil {
			return done, uerr
		}
	}
	if firstErr == nil {
		s.mu.Lock()
		s.engineWasDown = false
		s.mu.Unlock()
	}
	return done, firstErr
}

// apply does one job against the engine. Every kind is safe to repeat.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, j job) error {
	switch j.Kind {
	case "domain.create":
		var p struct {
			DomainID uuid.UUID `json:"domainId"`
		}
		if err := json.Unmarshal(j.Payload, &p); err != nil {
			return err
		}
		return s.applyDomainCreate(ctx, tx, j.OrgID, p.DomainID)
	case "domain.delete":
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(j.Payload, &p); err != nil {
			return err
		}
		d, err := s.engine.DomainByName(ctx, p.Name)
		if errors.Is(err, mailhost.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// The role addresses on it (stage 2) go with it: a domain is removed
		// only once no address of a person is on it.
		lists, err := s.engine.ListsOnDomain(ctx, d.ID)
		if err != nil {
			return err
		}
		for _, id := range lists {
			if err := s.engine.DeleteMailingList(ctx, id); err != nil {
				return err
			}
		}
		err = s.engine.DeleteDomain(ctx, d.ID)
		if errors.Is(err, mailhost.ErrDomainIsDefault) {
			s.logger.Info().Str("domain", p.Name).Msg("mail: the engine keeps its last domain as its default; it holds nothing")
			return nil
		}
		return err
	case "noreply.sync":
		return s.applyNoreplySync(ctx, tx, j.OrgID)
	case "relay.apply":
		return s.applyRelay(ctx, tx, j.OrgID)
	default:
		if h := s.handlerFor(j.Kind); h != nil {
			return h(ctx, tx, s.engine, Job{ID: j.ID, OrgID: j.OrgID, Kind: j.Kind, Subject: j.Subject, Payload: j.Payload})
		}
		return fmt.Errorf("mail: unknown engine job %q", j.Kind)
	}
}

func (s *Service) applyDomainCreate(ctx context.Context, tx pgx.Tx, orgID, domainID uuid.UUID) error {
	var name string
	var removed bool
	if err := tx.QueryRow(ctx, `SELECT name, removed_at IS NOT NULL FROM mail_domains WHERE id = $1 AND org_id = $2`, domainID, orgID).Scan(&name, &removed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if removed {
		return nil
	}
	d, err := s.engine.DomainByName(ctx, name)
	if errors.Is(err, mailhost.ErrNotFound) {
		d, err = s.engine.CreateDomain(ctx, name)
	}
	if err != nil {
		return err
	}
	keys, err := s.engine.WaitForDKIM(ctx, d.ID, 20*time.Second)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE mail_domains SET engine_id = $2, dkim_keys = $3 WHERE id = $1`, domainID, d.ID, fromEngine(keys))
	return err
}

// ── noreply@ ───────────────────────────────────────────────────────────────

// noreplyDomains is the organization's verified domains the engine has, the
// primary first.
func (s *Service) noreplyDomains(ctx context.Context, q pgx.Tx, orgID uuid.UUID) ([]Domain, error) {
	rows, err := q.Query(ctx, `
		SELECT name, COALESCE(engine_id, ''), is_primary FROM mail_domains
		WHERE org_id = $1 AND verified_at IS NOT NULL AND removed_at IS NULL AND engine_id IS NOT NULL
		ORDER BY is_primary DESC, name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Domain
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.Name, &d.engineID, &d.Primary); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// noreplyName is the noreply@ account's own name: like every account, it is
// named after its address (owner decision 6), on the first of domains, and
// noreplyAliases puts noreply@ on the others.
const noreplyName = "noreply"

func noreplyAliases(domains []Domain) []mailhost.Alias {
	out := make([]mailhost.Alias, 0, len(domains))
	for _, d := range domains[min(1, len(domains)):] {
		out = append(out, mailhost.Alias{Name: noreplyName, DomainID: d.engineID})
	}
	return out
}

// errNoDomainYet is noreply@ asked for before the engine has a domain.
var errNoDomainYet = refuse("Prove a domain first, and wait until it shows no \"Waiting for the mail server\", so the message can come from noreply@ on it.")

// ensureNoreply makes the organization's noreply@ account in the engine, with
// the one app password TeamUp sends with, the first time it is needed, and
// answers its engine id.
func (s *Service) ensureNoreply(ctx context.Context, orgID uuid.UUID) (string, error) {
	var accountID string
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, orgID); err != nil {
			return err
		}
		// One maker at a time for an organization.
		r, err := s.settingsRowForUpdate(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if r.NoreplyAccountID != nil && len(r.NoreplySecret) > 0 {
			if _, err := s.engine.Account(ctx, *r.NoreplyAccountID); err == nil {
				accountID = *r.NoreplyAccountID
				return s.noreplyReply(ctx, accountID)
			} else if !errors.Is(err, mailhost.ErrNotFound) {
				return err
			}
		}
		domains, err := s.noreplyDomains(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if len(domains) == 0 || !domains[0].Primary {
			return errNoDomainYet
		}
		// Named after its address, noreply@ the primary domain; TeamUp keeps
		// its engine id, never relying on the name (spec, "Identity").
		acc, err := s.engine.AccountAt(ctx, noreplyName, domains[0].engineID)
		if errors.Is(err, mailhost.ErrNotFound) {
			acc, err = s.engine.CreateAccount(ctx, mailhost.Account{
				Name: noreplyName, DomainID: domains[0].engineID, Aliases: noreplyAliases(domains),
				Description: "TeamUp's own messages",
			})
		}
		if err != nil {
			return err
		}
		pw, err := s.engine.CreateAppPassword(ctx, acc.ID, "TeamUp's own messages")
		if err != nil {
			return err
		}
		sealed, err := s.box.Seal(pw.Secret)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE org_mail_settings SET noreply_account_id = $2, noreply_secret = $3 WHERE org_id = $1`, orgID, acc.ID, sealed); err != nil {
			return err
		}
		accountID = acc.ID
		return s.noreplyReply(ctx, accountID)
	})
	return accountID, err
}

// The automatic reply mail to noreply@ gets (spec, "noreply@"): the engine
// answers each sender once, through the account's vacation response.
const (
	noreplyReplySubject = "This address does not read replies."
	noreplyReplyText    = "This address does not read replies. Reply to the person who wrote to you, or sign in to TeamUp.\n"
)

// noreplyReply turns the automatic reply on for the noreply@ account.
func (s *Service) noreplyReply(ctx context.Context, accountID string) error {
	return s.engine.SetVacation(ctx, accountID, noreplyReplySubject, noreplyReplyText)
}

func (s *Service) settingsRowForUpdate(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) (row, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM org_mail_settings WHERE org_id = $1 FOR UPDATE`, orgID); err != nil {
		return row{}, err
	}
	return s.settingsRow(ctx, tx, orgID)
}

// applyNoreplySync puts noreply@ on every verified domain of the account.
func (s *Service) applyNoreplySync(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	r, err := s.settingsRow(ctx, tx, orgID)
	if err != nil || r.NoreplyAccountID == nil {
		return err
	}
	domains, err := s.noreplyDomains(ctx, tx, orgID)
	if err != nil {
		return err
	}
	if len(domains) == 0 {
		return s.engine.DeleteAccount(ctx, *r.NoreplyAccountID)
	}
	if err := s.engine.SetAddresses(ctx, *r.NoreplyAccountID, noreplyName, domains[0].engineID, noreplyAliases(domains)); err != nil {
		return err
	}
	return s.noreplyReply(ctx, *r.NoreplyAccountID)
}

// NoreplySender is how TeamUp's own messages reach the engine for one
// organization.
type NoreplySender struct {
	Addr     string // host:port of the engine's submission over TLS
	Username string // noreply@<primary domain>
	Password string
	From     string // TeamUp <noreply@<primary domain>>
}

// Noreply answers how to send the organization's own messages through the
// engine, when it has switched noreply@ on.
func (s *Service) Noreply(ctx context.Context, orgID uuid.UUID) (NoreplySender, bool) {
	if !s.Installed() || s.box == nil || s.cfg.Submission == "" {
		return NoreplySender{}, false
	}
	r, err := s.settingsRow(ctx, s.db, orgID)
	if err != nil || !r.NoreplyOn || len(r.NoreplySecret) == 0 {
		return NoreplySender{}, false
	}
	d, err := s.primary(ctx, s.db, orgID)
	if err != nil || d == nil {
		return NoreplySender{}, false
	}
	var password string
	if err := s.box.Open(r.NoreplySecret, &password); err != nil {
		s.logger.Warn().Err(err).Msg("mail: the noreply@ password could not be opened")
		return NoreplySender{}, false
	}
	addr := "noreply@" + d.Name
	return NoreplySender{Addr: s.cfg.Submission, Username: addr, Password: password, From: "TeamUp <" + addr + ">"}, true
}

// ── the worker ─────────────────────────────────────────────────────────────

// Declaration is the engine's settings as TeamUp declares them: the spec's
// defaults, the events webhook, and the largest daily cap any organization set.
func (s *Service) Declaration(ctx context.Context) (mailhost.Declaration, error) {
	d := mailhost.DefaultDeclaration()
	d.Hostname = s.cfg.MailHostname
	d.EventsURL, d.EventsSecret = s.cfg.EventsURL, s.cfg.EventsSecret
	d.CertFile, d.KeyFile = s.cfg.CertFile, s.cfg.KeyFile
	d.Blobs = s.cfg.Blobs
	d.DNSResolver = s.cfg.EngineDNS
	d.Milter = s.cfg.Milter
	// Every domain the engine has, and the mail host name: the spam filter
	// never counts a link to one of them against a message.
	rows, err := s.db.Query(ctx, `SELECT name FROM mail_domains WHERE removed_at IS NULL AND engine_id IS NOT NULL ORDER BY name`)
	if err != nil {
		return d, err
	}
	if d.LocalDomains, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return d, err
	}
	if s.cfg.MailHostname != "" {
		d.LocalDomains = append(d.LocalDomains, s.cfg.MailHostname)
	}
	var limit *int
	var attachments *int64
	if err := s.db.QueryRow(ctx, `SELECT max(daily_send_limit), max(max_attachment_bytes) FROM org_mail_settings`).Scan(&limit, &attachments); err != nil {
		return d, err
	}
	if attachments != nil {
		d.MaxMessageBytes = LargestMessage(*attachments)
	}
	// The first primary domain the engine has: the engine's default domain.
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE((SELECT engine_id FROM mail_domains
		                 WHERE is_primary AND removed_at IS NULL AND engine_id IS NOT NULL
		                 ORDER BY verified_at LIMIT 1), '')`).Scan(&d.DefaultDomainID); err != nil {
		return d, err
	}
	if limit != nil {
		d.DailySendLimit = *limit
	}
	return d, nil
}

// LargestMessage is the largest message the engine takes for an
// organization whose attachments in one mail may add up to attachments
// bytes: base64 makes them a third bigger, and the rest is room for the text
// and headers, so 25 MB of attachments is a 36 MB message (spec, "Limits").
func LargestMessage(attachments int64) int64 {
	return attachments * 36 / 25
}

// ApplyEngine brings the engine's settings to the declared ones.
func (s *Service) ApplyEngine(ctx context.Context) error {
	if s.engine == nil {
		return nil
	}
	d, err := s.Declaration(ctx)
	if err != nil {
		return err
	}
	res, err := s.engine.Apply(ctx, d)
	if err != nil {
		return err
	}
	if len(res.Changed) > 0 {
		s.logger.Info().Strs("changed", res.Changed).Msg("mail: the engine's settings were brought to the declared ones")
	}
	for _, w := range res.Warnings {
		s.logger.Error().Str("warning", w).Msg("mail: an engine setting was left as it is")
	}
	if res.RestartNeeded {
		s.logger.Warn().Strs("changed", res.Changed).Msg("mail: the engine has a new listener (587) or blob store; restart it once to take them: docker compose restart stalwart")
	}
	return nil
}

// Run is the background work of mail setup until ctx ends: the outbox every
// few seconds (at once when kicked), the engine's settings at start and every
// 10 minutes while it answers, and the daily recheck.
func (s *Service) Run(ctx context.Context) {
	if s.engine == nil {
		return
	}
	jobs := time.NewTicker(5 * time.Second)
	settings := time.NewTicker(10 * time.Minute)
	recheck := time.NewTicker(5 * time.Minute)
	defer jobs.Stop()
	defer settings.Stop()
	defer recheck.Stop()
	applied := false
	apply := func() {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.engine.Ready(pingCtx)
		cancel()
		if err != nil {
			return
		}
		if err := s.ApplyEngine(ctx); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not apply the engine's settings")
			return
		}
		applied = true
	}
	apply()
	for {
		select {
		case <-ctx.Done():
			return
		case <-jobs.C:
			if !applied {
				apply()
			}
		case <-s.kick:
		case <-s.applyKick:
			apply()
			continue
		case <-settings.C:
			apply()
			continue
		case <-recheck.C:
			if err := s.Recheck(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: the daily DNS recheck failed")
			}
			continue
		}
		if _, err := s.RunJobs(ctx); err != nil && !strings.Contains(err.Error(), "unavailable") {
			s.logger.Warn().Err(err).Msg("mail: an engine change failed and will be tried again")
		}
	}
}
