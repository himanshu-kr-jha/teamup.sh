package mailimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailbox"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The organization's connections (slice 10d, the spec's "Sources" and
// "What the organization's administrator sets up"): an administrator with
// mail.manage connects the old Google Workspace or Microsoft 365 once, with
// the organization's own key, matches people to their old addresses and
// copies everybody's mail at once (owner decision 14). The key is sealed,
// never answered, and kept until removed; the screen reminds 30 days after
// the last import through it ended (owner decision 15).

// Sentences of the connections.
const (
	SentenceConnectionOnly     = "Only an administrator with mail.manage can copy mail through the organization's connection."
	SentenceConnectionRemoved  = "The organization's connection was removed; add it again, then Resume the copy through it."
	SentenceConnectionNotFound = "That connection was not found."
	SentenceConnectionLabel    = "Give the connection a name of up to 100 characters."
	SentenceConnectionProvider = "Connect Google Workspace or Microsoft 365."
	SentenceOldAddress         = "Type the old address, such as name@example.com."
	// SentenceNotYourOldAddress refuses an administrator copying an old
	// mailbox that is not theirs into their own: reading somebody else's
	// mail needs mail.access (owner decision 8).
	SentenceNotYourOldAddress = "Into your own mailbox you can copy only an old address of your own; another administrator can start it for you."
)

// ConnectionReminderAfter is how long after the last import through a
// connection ended the screen reminds to remove it.
const ConnectionReminderAfter = 30 * 24 * time.Hour

// maxBulk is the most people one bulk copy starts.
const maxBulk = 1000

// connected says a source reads through the organization's connection.
func connected(source string) bool {
	return source == SourceGoogleWorkspace || source == SourceMicrosoft365
}

// ConnectionRequest is POST /api/mail/import/connections: for Google the
// service account's JSON key file, for Microsoft {tenantId, clientId,
// clientSecret}.
type ConnectionRequest struct {
	Provider string          `json:"provider"`
	Label    string          `json:"label"`
	Key      json.RawMessage `json:"key"`
}

// Connection is a connection as the screen sees it; never its secret.
type Connection struct {
	ID         uuid.UUID  `json:"id"`
	Provider   string     `json:"provider"`
	Label      string     `json:"label"`
	CreatedAt  time.Time  `json:"createdAt"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
	CheckError string     `json:"checkError,omitempty"`
	// Imports is how many imports read through it, Live how many have not
	// ended.
	Imports           int        `json:"imports"`
	Live              int        `json:"live"`
	LastImportEndedAt *time.Time `json:"lastImportEndedAt,omitempty"`
	// Remind is whether the screen reminds to remove it.
	Remind bool `json:"remind"`
}

// ConnectionCheck is what a Test found: the old mailbox's folders and size,
// or the error in words.
type ConnectionCheck struct {
	OK      bool            `json:"ok"`
	Error   string          `json:"error,omitempty"`
	Folders []CheckedFolder `json:"folders"`
	Count   int             `json:"count"`
	Bytes   int64           `json:"bytes"`
}

// CheckedFolder is one old folder a Test lists.
type CheckedFolder struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// connectionSecret is what a connection keeps sealed.
type connectionSecret struct {
	Google    *googleKey `json:"google,omitempty"`
	Microsoft *msKey     `json:"microsoft,omitempty"`
}

var errConnectionNotFound = apperrors.New(apperrors.CodeNotFound, SentenceConnectionNotFound)

// AddConnection checks and seals the key, and keeps the connection.
func (s *Service) AddConnection(ctx context.Context, orgID, callerID uuid.UUID, req ConnectionRequest) (*Connection, error) {
	label := strings.TrimSpace(req.Label)
	if label == "" || len([]rune(label)) > 100 {
		return nil, bad(SentenceConnectionLabel)
	}
	var sec connectionSecret
	var err error
	switch req.Provider {
	case SourceGoogleWorkspace:
		sec.Google, err = parseGoogleKey(req.Key)
	case SourceMicrosoft365:
		sec.Microsoft, err = parseMicrosoftKey(req.Key)
	default:
		return nil, bad(SentenceConnectionProvider)
	}
	if err != nil {
		return nil, err
	}
	sealed, err := s.secrets.Seal(sec)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO mail_import_connections (org_id, provider, label, secret, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, orgID, req.Provider, label, sealed, callerID, s.Now()).Scan(&id); err != nil {
		return nil, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_connection_added",
		ResourceType: "mail", ResourceID: &id, New: map[string]any{"provider": req.Provider, "label": label}}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.connection(ctx, orgID, id)
}

const connectionColumns = `c.id, c.provider, c.label, c.created_at, c.checked_at, COALESCE(c.check_error, ''),
	count(i.id), count(i.id) FILTER (WHERE i.state IN ('queued', 'running', 'paused', 'needs_you')), max(i.finished_at)`

func (s *Service) scanConnection(row pgx.Row) (*Connection, error) {
	var c Connection
	if err := row.Scan(&c.ID, &c.Provider, &c.Label, &c.CreatedAt, &c.CheckedAt, &c.CheckError, &c.Imports, &c.Live,
		&c.LastImportEndedAt); err != nil {
		return nil, err
	}
	c.Remind = c.Live == 0 && c.LastImportEndedAt != nil && !s.Now().Before(c.LastImportEndedAt.Add(ConnectionReminderAfter))
	return &c, nil
}

func (s *Service) connection(ctx context.Context, orgID, id uuid.UUID) (*Connection, error) {
	c, err := s.scanConnection(s.db.QueryRow(ctx, `SELECT `+connectionColumns+` FROM mail_import_connections c
		LEFT JOIN mail_imports i ON i.connection_id = c.id WHERE c.org_id = $1 AND c.id = $2 GROUP BY c.id`, orgID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errConnectionNotFound
	}
	return c, err
}

// Connections is the organization's connections, oldest first.
func (s *Service) Connections(ctx context.Context, orgID uuid.UUID) ([]*Connection, error) {
	rows, err := s.db.Query(ctx, `SELECT `+connectionColumns+` FROM mail_import_connections c
		LEFT JOIN mail_imports i ON i.connection_id = c.id WHERE c.org_id = $1 GROUP BY c.id ORDER BY c.created_at, c.id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Connection{}
	for rows.Next() {
		c, err := s.scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// openConnection reads a connection's provider and opens its secret.
func (s *Service) openConnection(ctx context.Context, orgID, id uuid.UUID) (string, *connectionSecret, error) {
	var provider string
	var sealed []byte
	err := s.db.QueryRow(ctx, `SELECT provider, secret FROM mail_import_connections WHERE org_id = $1 AND id = $2`, orgID, id).
		Scan(&provider, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, errConnectionNotFound
	}
	if err != nil {
		return "", nil, err
	}
	var sec connectionSecret
	if err := s.secrets.Open(sealed, &sec); err != nil {
		return "", nil, err
	}
	return provider, &sec, nil
}

// connectionFor is the secret of the connection a run reads through.
func (s *Service) connectionFor(ctx context.Context, r *run) (*connectionSecret, error) {
	if r.connectionID == nil {
		return nil, &sourceError{state: StateNeedsYou, sentence: SentenceConnectionRemoved}
	}
	provider, sec, err := s.openConnection(ctx, r.orgID, *r.connectionID)
	if errors.Is(err, errConnectionNotFound) || (err == nil && provider != r.source) {
		return nil, &sourceError{state: StateNeedsYou, sentence: SentenceConnectionRemoved}
	}
	return sec, err
}

// check signs in through a connection as one old address and counts what
// it holds.
func (s *Service) check(ctx context.Context, provider string, sec *connectionSecret, address string, opts Options) (*ConnectionCheck, error) {
	switch {
	case provider == SourceGoogleWorkspace && sec.Google != nil:
		return s.checkWorkspace(ctx, sec.Google, address, opts)
	case provider == SourceMicrosoft365 && sec.Microsoft != nil:
		return s.checkMicrosoft(ctx, sec.Microsoft, address, opts)
	}
	return nil, &sourceError{state: StateNeedsYou, sentence: SentenceConnectionRemoved}
}

// oldAddress is an old address as kept: trimmed and in lower case, of
// printable characters only (XOAUTH2 separates its fields with \x01).
func oldAddress(a string) (string, error) {
	a = strings.ToLower(strings.TrimSpace(a))
	if len(a) > 255 || strings.Count(a, "@") != 1 || strings.HasPrefix(a, "@") || strings.HasSuffix(a, "@") || strings.ContainsAny(a, "/\\") {
		return "", bad(SentenceOldAddress)
	}
	for _, r := range a {
		if r <= ' ' || r == 0x7f || !unicode.IsPrint(r) {
			return "", bad(SentenceOldAddress)
		}
	}
	return a, nil
}

// providerName is a connection's provider in words.
func providerName(source string) string {
	return map[string]string{SourceGoogleWorkspace: "Google Workspace", SourceMicrosoft365: "Microsoft 365"}[source]
}

// mayCopyInto refuses an import through a connection into the caller's own
// mailbox from an old address that is not one of theirs: their sign-in
// email or an address their mailbox has or had. Into somebody else's
// mailbox the administrator matches the address, and that person is told.
func (s *Service) mayCopyInto(ctx context.Context, orgID, callerID uuid.UUID, target *mailbox.ImportTarget, address string) error {
	if target.UserID != callerID {
		return nil
	}
	var own bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND org_id = $2 AND lower(email) = $4)
		OR EXISTS (SELECT 1 FROM mail_addresses WHERE mailbox_id = $3 AND lower(address) = $4)`,
		callerID, orgID, target.ID, address).Scan(&own); err != nil {
		return err
	}
	if !own {
		return apperrors.New(apperrors.CodeForbidden, SentenceNotYourOldAddress)
	}
	return nil
}

// TestConnection is the screen's Test: it signs in as address and lists
// its folders and size, or says what is wrong, and records the result.
func (s *Service) TestConnection(ctx context.Context, orgID, callerID, id uuid.UUID, address string) (*ConnectionCheck, error) {
	address, err := oldAddress(address)
	if err != nil {
		return nil, err
	}
	provider, sec, err := s.openConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	check, err := s.check(ctx, provider, sec, address, Options{})
	if err != nil {
		var se *sourceError
		var de *dialError
		switch {
		case errors.As(err, &se):
			check = &ConnectionCheck{Error: se.sentence, Folders: []CheckedFolder{}}
		case errors.As(err, &de):
			check = &ConnectionCheck{Error: de.sentence, Folders: []CheckedFolder{}}
		default:
			return nil, err
		}
	}
	var checkErr *string
	if !check.OK {
		checkErr = &check.Error
	}
	if _, err := s.db.Exec(ctx, `UPDATE mail_import_connections SET checked_at = $3, check_error = $4 WHERE org_id = $1 AND id = $2`,
		orgID, id, s.Now(), checkErr); err != nil {
		return nil, err
	}
	// The Test signs in to an old mailbox and lists it: who looked at which
	// is kept, as a start is.
	if err := audit.Write(ctx, s.db, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_connection_tested",
		ResourceType: "mail", ResourceID: &id, New: map[string]any{"provider": provider, "sourceAddress": address, "ok": check.OK}}); err != nil {
		return nil, err
	}
	return check, nil
}

// RemoveConnection deletes the connection and its secret; imports through
// it that have not ended need somebody.
func (s *Service) RemoveConnection(ctx context.Context, orgID, callerID, id uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var provider, label string
	if err := tx.QueryRow(ctx, `SELECT provider, label FROM mail_import_connections WHERE org_id = $1 AND id = $2 FOR UPDATE`, orgID, id).
		Scan(&provider, &label); errors.Is(err, pgx.ErrNoRows) {
		return errConnectionNotFound
	} else if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_imports SET state = 'needs_you', state_reason = $2, lease_until = NULL, resume_at = NULL,
		state_changed_at = $3 WHERE connection_id = $1 AND state IN ('queued', 'running', 'paused')`, id, SentenceConnectionRemoved, s.Now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM mail_import_connections WHERE id = $1`, id); err != nil {
		return err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_connection_removed",
		ResourceType: "mail", ResourceID: &id, New: map[string]any{"provider": provider, "label": label}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// startConnection checks an import through a connection: the connection is
// the organization's and of the source's provider, the old address is
// signed in as and counted.
func (s *Service) startConnection(ctx context.Context, orgID, callerID uuid.UUID, target *mailbox.ImportTarget, req *StartRequest) (int, int64, error) {
	if req.ConnectionID == nil {
		return 0, 0, bad("Choose the organization's connection to copy through.")
	}
	given := req.SourceAddress
	if given == "" {
		given = req.Address
	}
	address, err := oldAddress(given)
	if err != nil {
		return 0, 0, err
	}
	if err := s.mayCopyInto(ctx, orgID, callerID, target, address); err != nil {
		return 0, 0, err
	}
	provider, sec, err := s.openConnection(ctx, orgID, *req.ConnectionID)
	if err != nil {
		return 0, 0, err
	}
	if provider != req.Source {
		return 0, 0, bad("That connection is not for " + providerName(req.Source) + ".")
	}
	req.Address, req.SourceAddress, req.Host, req.Port = address, address, "", 0
	check, err := s.check(ctx, provider, sec, address, req.Options)
	if err != nil {
		return 0, 0, refusal(err)
	}
	return check.Count, check.Bytes, nil
}

// BulkRequest is POST /api/mail/imports/bulk: one import per person through
// a connection, each from the old address the administrator matched.
type BulkRequest struct {
	ConnectionID uuid.UUID    `json:"connectionId"`
	People       []BulkPerson `json:"people"`
	Options      Options      `json:"options"`
}

// BulkPerson is one person of a bulk copy.
type BulkPerson struct {
	UserID        uuid.UUID `json:"userId"`
	SourceAddress string    `json:"sourceAddress"`
}

// Bulk starts one import per person through a connection. Nothing is
// signed in to here, so a large organization starts at once; each run
// counts its source first.
func (s *Service) Bulk(ctx context.Context, orgID, callerID uuid.UUID, req BulkRequest) ([]*Import, error) {
	if len(req.People) == 0 {
		return nil, bad("Tick the people whose mail to copy.")
	}
	if len(req.People) > maxBulk {
		return nil, bad(fmt.Sprintf("Copy at most %d people at once.", maxBulk))
	}
	provider, _, err := s.openConnection(ctx, orgID, req.ConnectionID)
	if err != nil {
		return nil, err
	}
	type planned struct {
		target  *mailbox.ImportTarget
		address string
	}
	var plan []planned
	seenUser, seenAddress := map[uuid.UUID]bool{}, map[string]bool{}
	for _, p := range req.People {
		address, err := oldAddress(p.SourceAddress)
		if err != nil {
			return nil, err
		}
		if seenUser[p.UserID] {
			return nil, bad("A person is ticked twice.")
		}
		if seenAddress[address] {
			return nil, bad("Two people are matched to " + address + "; each old address goes to one person.")
		}
		seenUser[p.UserID], seenAddress[address] = true, true
		var box uuid.UUID
		err = s.db.QueryRow(ctx, `SELECT id FROM mailboxes WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active'`,
			orgID, p.UserID).Scan(&box)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, bad("Somebody ticked has no mailbox in TeamUp yet; make it first.")
		}
		if err != nil {
			return nil, err
		}
		target, err := s.boxes.OpenForImport(ctx, orgID, callerID, box, true)
		if err != nil {
			return nil, err
		}
		if err := s.mayCopyInto(ctx, orgID, callerID, target, address); err != nil {
			return nil, err
		}
		plan = append(plan, planned{target: target, address: address})
	}
	// All or nobody: a copy refused for one person queues none of the
	// others, so trying again doubles nothing.
	connID := req.ConnectionID
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ids := make([]uuid.UUID, 0, len(plan))
	for _, p := range plan {
		id, err := s.queueIn(ctx, tx, orgID, callerID, p.target, queued{source: provider, address: p.address, connectionID: &connID,
			options: req.Options})
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := make([]*Import, 0, len(plan))
	for i, p := range plan {
		s.tellQueued(ctx, orgID, callerID, p.target, p.address, ids[i])
		im, err := s.get(ctx, orgID, callerID, true, ids[i], false)
		if err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	s.nudge()
	return out, nil
}

// ImportPerson is a row of the bulk copy's people table: a person with a
// mailbox, and the old address the screen fills in for them.
type ImportPerson struct {
	UserID    uuid.UUID `json:"userId"`
	Name      string    `json:"name"`
	MailboxID uuid.UUID `json:"mailboxId"`
	Address   string    `json:"address"`
	// Suggested is the default match: the main address. Others are their
	// old addresses, then their personal email, offered after it.
	Suggested string   `json:"suggested"`
	Others    []string `json:"others"`
}

// People is the organization's people with an active personal mailbox,
// with the default match for each.
func (s *Service) People(ctx context.Context, orgID uuid.UUID) ([]ImportPerson, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, COALESCE(NULLIF(u.name, ''), u.email), mb.id, lower(u.email),
			COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
				AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), ''),
			ARRAY(SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'old' ORDER BY a.created_at DESC)
		FROM mailboxes mb JOIN users u ON u.id = mb.user_id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'active' AND mb.engine_id IS NOT NULL
		ORDER BY lower(COALESCE(NULLIF(u.name, ''), u.email)), u.id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportPerson{}
	for rows.Next() {
		var p ImportPerson
		var email string
		var old []string
		if err := rows.Scan(&p.UserID, &p.Name, &p.MailboxID, &email, &p.Address, &old); err != nil {
			return nil, err
		}
		p.Suggested = p.Address
		if p.Suggested == "" {
			p.Suggested = email
		}
		p.Others = []string{}
		for _, a := range append(old, email) {
			a = strings.ToLower(a)
			if a != "" && !strings.EqualFold(a, p.Suggested) && !slicesContains(p.Others, a) {
				p.Others = append(p.Others, a)
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
