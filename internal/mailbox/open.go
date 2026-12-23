package mailbox

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Who may open which mailbox (spec, "How Go talks to Stalwart"): the one
// check every reader of mail goes through before acting as an account in
// the engine. Until stage 5 a person opens only their own active mailbox;
// shared inboxes and audited access add their grants here.

// Purpose says why a mailbox is opened: to read it, or to send from it.
type Purpose string

// Purposes a mailbox is opened for.
const (
	// PurposeRead is reading and tidying one's mail in TeamUp's screens.
	PurposeRead Purpose = "read"
	// PurposeSend is writing and sending from the mailbox: drafts, uploads
	// and sends. A grant that only lets somebody read (stage 5's read-only
	// shared inboxes, stage 8's audited access) never opens a mailbox for it.
	PurposeSend Purpose = "send"
)

// SentenceMailboxNotFound answers a mailbox the caller may not open, the
// same as one that does not exist.
const SentenceMailboxNotFound = "That mailbox was not found."

var errMailboxNotFound = apperrors.New(apperrors.CodeNotFound, SentenceMailboxNotFound)

// Opened is a mailbox the caller may act on, and the engine's account for it.
type Opened struct {
	ID       uuid.UUID `json:"id"`
	OrgID    uuid.UUID `json:"-"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	EngineID string    `json:"-"`
}

const openedColumns = `
	mb.id, mb.org_id, mb.kind, mb.name, mb.engine_id,
	COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
	          AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')`

func scanOpened(row pgx.Row) (*Opened, error) {
	var o Opened
	var engineID *string
	if err := row.Scan(&o.ID, &o.OrgID, &o.Kind, &o.Name, &engineID, &o.Address); err != nil {
		return nil, err
	}
	if engineID != nil {
		o.EngineID = *engineID
	}
	return &o, nil
}

// Open answers the mailbox the caller may open for purpose, or 404 when it
// does not exist, is not theirs, is not active, or has no account in the
// engine yet.
func (s *Service) Open(ctx context.Context, orgID, callerID, mailboxID uuid.UUID, _ Purpose) (*Opened, error) {
	o, err := scanOpened(s.db.QueryRow(ctx, `SELECT `+openedColumns+`
		FROM mailboxes mb
		WHERE mb.id = $1 AND mb.org_id = $2 AND mb.kind = 'personal' AND mb.user_id = $3
		  AND mb.state = 'active' AND mb.engine_id IS NOT NULL`, mailboxID, orgID, callerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errMailboxNotFound
	}
	return o, err
}

// Openable is every mailbox the caller may open for purpose: their own
// once the engine has it.
func (s *Service) Openable(ctx context.Context, orgID, callerID uuid.UUID, _ Purpose) ([]*Opened, error) {
	rows, err := s.db.Query(ctx, `SELECT `+openedColumns+`
		FROM mailboxes mb
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.user_id = $2
		  AND mb.state = 'active' AND mb.engine_id IS NOT NULL
		ORDER BY mb.created_at`, orgID, callerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Opened{}
	for rows.Next() {
		o, err := scanOpened(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Delivered is a mailbox that mail was delivered into, with the people who
// read it.
type Delivered struct {
	Opened
	// Readers are told about new mail: the owner of a personal mailbox.
	Readers []uuid.UUID
}

// DeliveredTo is the active mailboxes the addresses deliver into, each once.
func (s *Service) DeliveredTo(ctx context.Context, addresses []string) ([]*Delivered, error) {
	lower := make([]string, 0, len(addresses))
	for _, a := range addresses {
		lower = append(lower, strings.ToLower(strings.TrimSpace(a)))
	}
	rows, err := s.db.Query(ctx, `SELECT `+openedColumns+`, mb.user_id
		FROM mailboxes mb
		WHERE mb.state = 'active' AND mb.engine_id IS NOT NULL AND mb.id IN (
			SELECT mailbox_id FROM mail_addresses
			WHERE lower(address) = ANY($1) AND released_at IS NULL AND mailbox_id IS NOT NULL)`, lower)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Delivered
	for rows.Next() {
		var d Delivered
		var engineID *string
		var user *uuid.UUID
		if err := rows.Scan(&d.ID, &d.OrgID, &d.Kind, &d.Name, &engineID, &d.Address, &user); err != nil {
			return nil, err
		}
		if engineID != nil {
			d.EngineID = *engineID
		}
		if d.Kind == "personal" && user != nil {
			d.Readers = []uuid.UUID{*user}
		}
		out = append(out, &d)
	}
	return out, rows.Err()
}
