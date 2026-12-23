package mailbox

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Who may open which mailbox (spec, "How Go talks to Stalwart"): the one
// check every reader of mail goes through before acting as an account in
// the engine. A person opens their own active mailbox and, from stage 5, the
// shared inboxes granted to them or to a team of theirs; stage 8's audited
// access adds its grants here.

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
	// PurposeDelete is deleting mail for good (emptying Trash). A shared
	// inbox's read grant moves mail to Trash but never deletes it for good
	// (owner's decision, 24 December 2026), so it needs the reply grant.
	PurposeDelete Purpose = "delete"
)

// Mailbox kinds.
const (
	KindPersonal = "personal"
	KindShared   = "shared"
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
	// Role is what a shared inbox's grants let the caller do, "read" or
	// "reply"; "" for their own mailbox.
	Role string `json:"role,omitempty"`
	// Watching is whether the caller is notified of new mail in a shared
	// inbox; always false for their own mailbox, whose notifications their
	// level alone decides.
	Watching bool `json:"watching"`
}

const openedColumns = `
	mb.id, mb.org_id, mb.kind, mb.name, mb.engine_id,
	COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
	          AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')`

// fmtRank is the SQL rank shared inbox mb's grants give user (an SQL
// expression such as "$2"): 2 to reply, 1 to read, 0 for nothing. A grant
// reaches the person given it, and everybody who is a direct member or the
// manager of the team given it while that team is not deleted, read on every
// request, so a person taken off a team loses what it gave them at once.
func fmtRank(user string) string {
	return fmt.Sprintf(`COALESCE((SELECT MAX(CASE g.role WHEN 'reply' THEN 2 ELSE 1 END) FROM mail_inbox_grants g
		WHERE g.mailbox_id = mb.id AND (g.user_id = %[1]s OR g.team_id IN (
			SELECT t.id FROM teams t WHERE t.org_id = mb.org_id AND t.deleted_at IS NULL AND (t.manager_id = %[1]s
			   OR EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = t.id AND tm.user_id = %[1]s))))), 0)`, user)
}

// openableSQL is every mailbox user $2 may open in organization $1, each
// with the rank the caller has in it (3 for their own) and whether they
// watch it.
var openableSQL = `SELECT ` + openedColumns + `, r.rank,
		EXISTS (SELECT 1 FROM mail_inbox_watchers w WHERE w.mailbox_id = mb.id AND w.user_id = $2)
	FROM mailboxes mb
	CROSS JOIN LATERAL (SELECT CASE WHEN mb.kind = 'personal' THEN 3 ELSE ` + fmtRank("$2") + ` END AS rank) r
	WHERE mb.org_id = $1 AND mb.state = 'active' AND mb.engine_id IS NOT NULL
	  AND ((mb.kind = 'personal' AND mb.user_id = $2) OR (mb.kind = 'shared' AND r.rank > 0))`

func scanOpened(row pgx.Row) (*Opened, error) {
	var o Opened
	var engineID *string
	var rank int
	if err := row.Scan(&o.ID, &o.OrgID, &o.Kind, &o.Name, &engineID, &o.Address, &rank, &o.Watching); err != nil {
		return nil, err
	}
	if engineID != nil {
		o.EngineID = *engineID
	}
	switch {
	case o.Kind == KindPersonal:
		o.Watching = false
	case rank >= 2:
		o.Role = RoleReply
	default:
		o.Role = RoleRead
	}
	return &o, nil
}

// Open answers the mailbox the caller may open for purpose, or 404 when it
// does not exist, is neither theirs nor a shared inbox granted to them (or to
// a team of theirs), is not active, or has no account in the engine yet. A
// shared inbox the caller may only read is refused for PurposeSend and
// PurposeDelete with 403.
func (s *Service) Open(ctx context.Context, orgID, callerID, mailboxID uuid.UUID, purpose Purpose) (*Opened, error) {
	o, err := scanOpened(s.db.QueryRow(ctx, openableSQL+` AND mb.id = $3`, orgID, callerID, mailboxID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errMailboxNotFound
	}
	if err != nil {
		return nil, err
	}
	if o.Kind == KindShared && o.Role != RoleReply {
		switch purpose {
		case PurposeSend:
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceCannotSendFrom(o.Name))
		case PurposeDelete:
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceCannotDeleteFrom(o.Name))
		}
	}
	return o, nil
}

// Openable is every mailbox the caller may open for purpose: their own once
// the engine has it, then the shared inboxes granted to them, by name (for
// PurposeSend only those they may reply from).
func (s *Service) Openable(ctx context.Context, orgID, callerID uuid.UUID, purpose Purpose) ([]*Opened, error) {
	rows, err := s.db.Query(ctx, openableSQL+`
		ORDER BY mb.kind <> 'personal', lower(mb.name), mb.created_at`, orgID, callerID)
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
		if purpose == PurposeSend && o.Kind == KindShared && o.Role != RoleReply {
			continue
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Delivered is a mailbox that mail was delivered into, with the people who
// read it.
type Delivered struct {
	Opened
	// Readers hear of new mail on their screens: the owner of a personal
	// mailbox, everybody who may open a shared inbox.
	Readers []uuid.UUID
	// Watchers are notified of it, each as their level says: the owner of a
	// personal mailbox, the readers of a shared inbox who watch it.
	Watchers []uuid.UUID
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
	var out []*Delivered
	for rows.Next() {
		var d Delivered
		var engineID *string
		var user *uuid.UUID
		if err := rows.Scan(&d.ID, &d.OrgID, &d.Kind, &d.Name, &engineID, &d.Address, &user); err != nil {
			rows.Close()
			return nil, err
		}
		if engineID != nil {
			d.EngineID = *engineID
		}
		if d.Kind == KindPersonal && user != nil {
			d.Readers = []uuid.UUID{*user}
			d.Watchers = []uuid.UUID{*user}
		}
		out = append(out, &d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, d := range out {
		if d.Kind != KindShared {
			continue
		}
		if d.Readers, d.Watchers, err = s.sharedPeople(ctx, d.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}
