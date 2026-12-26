package mailbox

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/auth"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Who may open which mailbox (spec, "How Go talks to Stalwart"): the one
// check every reader of mail goes through before acting as an account in
// the engine. A person opens their own active mailbox and, from stage 5, the
// shared inboxes granted to them or to a team of theirs; from stage 8, a
// leaver's mailbox they were chosen to receive (read-only, as a read grant),
// and a mailbox they hold an audited access session on (read-only, nothing
// changed, every conversation and download recorded).

// Purpose says why a mailbox is opened: to read it, or to send from it.
type Purpose string

// Purposes a mailbox is opened for.
const (
	// PurposeRead is reading one's mail in TeamUp's screens.
	PurposeRead Purpose = "read"
	// PurposeChange is tidying it: marking read or flagged, moving, marking
	// a conversation handled. A read grant may; audited access may not.
	PurposeChange Purpose = "change"
	// PurposeCopy is copying a message out into the rest of TeamUp (a task,
	// a chat card, Save to Drive). A read grant may; audited access may not,
	// as a copy would carry the mail out of the record.
	PurposeCopy Purpose = "copy"
	// PurposeSend is writing and sending from the mailbox: drafts, uploads
	// and sends. A grant that only lets somebody read (stage 5's read-only
	// shared inboxes, stage 8's leavers and audited access) never opens a
	// mailbox for it.
	PurposeSend Purpose = "send"
	// PurposeDelete is deleting mail for good (emptying Trash). A shared
	// inbox's read grant moves mail to Trash but never deletes it for good
	// (owner's decision, 24 December 2026), so it needs the reply grant.
	PurposeDelete Purpose = "delete"
)

// Mailbox kinds, as the screens are told them. A leaver's mailbox and one
// opened for audited access are personal mailboxes in the database; they are
// told apart here so nothing takes them for the caller's own.
const (
	KindPersonal = "personal"
	KindShared   = "shared"
	// KindLeft is a leaver's mailbox, read-only for the receiver chosen when
	// they were deactivated ("Asha Patel (left)").
	KindLeft = "left"
	// KindAccess is somebody's mailbox opened for audited access ("Asha
	// Patel (read-only)").
	KindAccess = "access"
)

// SentenceMailboxNotFound answers a mailbox the caller may not open, the
// same as one that does not exist.
const SentenceMailboxNotFound = "That mailbox was not found."

// SentenceAccessReadOnly refuses anything but reading during audited access.
func SentenceAccessReadOnly(name string) string {
	return "You are reading " + name + "'s mail read-only."
}

var errMailboxNotFound = apperrors.New(apperrors.CodeNotFound, SentenceMailboxNotFound)

// Opened is a mailbox the caller may act on, and the engine's account for it.
type Opened struct {
	ID       uuid.UUID `json:"id"`
	OrgID    uuid.UUID `json:"-"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	EngineID string    `json:"-"`
	// Role is what the caller may do in a mailbox not their own, "read" or
	// "reply"; "" for their own mailbox.
	Role string `json:"role,omitempty"`
	// Watching is whether the caller is notified of new mail in a shared
	// inbox; always false for their own mailbox, whose notifications their
	// level alone decides.
	Watching bool `json:"watching"`
	// Until is when the caller's audited access ends (KindAccess only).
	Until *time.Time `json:"until,omitempty"`
	// SessionID is the caller's audited access session (KindAccess only),
	// the resource every record of what they read names.
	SessionID uuid.UUID `json:"-"`
}

// ReadOnly says whether nothing in the mailbox may be changed: audited
// access.
func (o *Opened) ReadOnly() bool { return o.Kind == KindAccess }

// Recorded says whether what the caller reads, lists, searches, downloads
// and changes in the mailbox goes into the permanent mail_access trail:
// audited access, and a leaver's mailbox read by its receiver (owner's
// decision, 26 December 2026).
func (o *Opened) Recorded() bool { return o.Kind == KindAccess || o.Kind == KindLeft }

// ownerSQL says whether user (an SQL expression) holds the owner role.
func ownerSQL(user string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = %s AND r.is_system AND r.name = 'owner')`, user)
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

// openableSQL is every mailbox user $2 may open in organization $1 at time
// $3 ($4 says whether they hold mail.access on this request): each with the rank the caller has in it (3 for their own), whether they
// watch it, how they reach it (personal, shared, left or access) and, for
// audited access, when it ends and its session. A mailbox reached two ways
// has a row for each.
var openableSQL = `SELECT * FROM (
	SELECT ` + openedColumns + ` AS address, r.rank,
		EXISTS (SELECT 1 FROM mail_inbox_watchers w WHERE w.mailbox_id = mb.id AND w.user_id = $2) AS watching,
		mb.kind::text AS via, NULL::timestamptz AS until, NULL::uuid AS session
	FROM mailboxes mb
	CROSS JOIN LATERAL (SELECT CASE WHEN mb.kind = 'personal' THEN 3 ELSE ` + fmtRank("$2") + ` END AS rank) r
	WHERE mb.org_id = $1 AND mb.state = 'active' AND mb.engine_id IS NOT NULL
	  AND ((mb.kind = 'personal' AND mb.user_id = $2) OR (mb.kind = 'shared' AND r.rank > 0))
	UNION ALL
	SELECT ` + openedColumns + `, 1, FALSE, 'left', NULL, NULL
	FROM mailboxes mb
	WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'leaver' AND mb.engine_id IS NOT NULL
	  AND mb.leaver_receiver = $2 AND mb.leaver_mode IN ('forward', 'keep')
	UNION ALL
	SELECT ` + openedColumns + `, 1, FALSE, 'access', s.ends_at, s.id
	FROM mailboxes mb
	CROSS JOIN LATERAL (
		SELECT x.id, x.ends_at FROM mail_access_sessions x
		WHERE x.org_id = $1 AND x.mailbox_id = mb.id AND x.actor_id = $2 AND x.started_at <= $3 AND x.ends_at > $3
		ORDER BY x.ends_at DESC LIMIT 1) s
	WHERE $4::bool AND mb.org_id = $1 AND mb.kind = 'personal' AND mb.state IN ('active', 'leaver') AND mb.engine_id IS NOT NULL
	  AND mb.user_id IS DISTINCT FROM $2 AND NOT ` + ownerSQL("mb.user_id") + `
) mb`

func scanOpened(row pgx.Row) (*Opened, error) {
	var o Opened
	var engineID *string
	var rank int
	var via string
	var session *uuid.UUID
	if err := row.Scan(&o.ID, &o.OrgID, &o.Kind, &o.Name, &engineID, &o.Address, &rank, &o.Watching, &via, &o.Until, &session); err != nil {
		return nil, err
	}
	if engineID != nil {
		o.EngineID = *engineID
	}
	switch {
	case via == KindLeft:
		o.Kind, o.Role, o.Watching, o.Until = KindLeft, RoleRead, false, nil
	case via == KindAccess:
		o.Kind, o.Role, o.Watching = KindAccess, RoleRead, false
		if session != nil {
			o.SessionID = *session
		}
	case o.Kind == KindPersonal:
		o.Watching, o.Until = false, nil
	case rank >= 2:
		o.Role = RoleReply
	default:
		o.Role = RoleRead
	}
	return &o, nil
}

// precedence is which way of reaching a mailbox wins when there are several:
// the caller's own, then a grant or a leaver's, and audited access last, so
// a mailbox somebody may read anyway is never recorded as audited reading.
func precedence(o *Opened) int {
	switch o.Kind {
	case KindAccess:
		return 0
	case KindLeft:
		return 1
	case KindShared:
		if o.Role == RoleReply {
			return 3
		}
		return 2
	}
	return 4
}

// openable runs openableSQL with more after it and answers each mailbox
// once, reached the best way, where its first row came.
func (s *Service) openable(ctx context.Context, more string, args ...any) ([]*Opened, error) {
	rows, err := s.db.Query(ctx, openableSQL+more, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Opened
	at := map[uuid.UUID]int{}
	for rows.Next() {
		o, err := scanOpened(rows)
		if err != nil {
			return nil, err
		}
		if i, ok := at[o.ID]; ok {
			if precedence(o) > precedence(out[i]) {
				out[i] = o
			}
			continue
		}
		at[o.ID] = len(out)
		out = append(out, o)
	}
	return out, rows.Err()
}

// Open answers the mailbox the caller may open for purpose, or 404 when it
// does not exist; is not theirs, granted to them (or to a team of theirs),
// left to them, or opened by them for audited access now; is not active; or
// has no account in the engine yet. A mailbox the caller may only read is
// refused for PurposeSend and PurposeDelete with 403; audited access is
// refused for everything but PurposeRead.
func (s *Service) Open(ctx context.Context, orgID, callerID, mailboxID uuid.UUID, purpose Purpose) (*Opened, error) {
	may, err := s.mayAccess(ctx, orgID, callerID)
	if err != nil {
		return nil, err
	}
	list, err := s.openable(ctx, ` WHERE mb.id = $5`, orgID, callerID, s.Now(), may, mailboxID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errMailboxNotFound
	}
	o := list[0]
	if o.Kind == KindAccess && purpose != PurposeRead {
		return nil, apperrors.New(apperrors.CodeForbidden, SentenceAccessReadOnly(o.Name))
	}
	if o.Kind != KindPersonal && o.Role != RoleReply {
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
// the engine has it, then the others by name (for PurposeSend only the
// shared inboxes they may reply from; for anything but PurposeRead none
// opened for audited access).
func (s *Service) Openable(ctx context.Context, orgID, callerID uuid.UUID, purpose Purpose) ([]*Opened, error) {
	may, err := s.mayAccess(ctx, orgID, callerID)
	if err != nil {
		return nil, err
	}
	list, err := s.openable(ctx, `
		ORDER BY mb.via <> 'personal', lower(mb.name), mb.via, mb.id`, orgID, callerID, s.Now(), may)
	if err != nil {
		return nil, err
	}
	out := []*Opened{}
	for _, o := range list {
		if o.Kind == KindAccess && purpose != PurposeRead {
			continue
		}
		if purpose == PurposeSend && o.Kind != KindPersonal && o.Role != RoleReply {
			continue
		}
		out = append(out, o)
	}
	return out, nil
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

// mayAccess says whether the caller holds mail.access on this request, as the
// session the route carried says (read from their roles on every request, so
// a role taken away counts at once). Somebody whose session says they do not
// has every session of theirs ended now, recorded as ended because the
// permission was removed. With no session on the context (work of the server
// itself) nobody has audited access and nothing is ended.
func (s *Service) mayAccess(ctx context.Context, orgID, callerID uuid.UUID) (bool, error) {
	sess := auth.SessionFrom(ctx)
	if sess == nil {
		return false, nil
	}
	if sess.Can(auth.PermMailAccess) {
		return true, nil
	}
	return false, s.endSessionsOf(ctx, orgID, callerID, "permission removed")
}

// endSessionsOf ends every running session of actorID now, each recorded as
// mail_access.ended with the reason.
func (s *Service) endSessionsOf(ctx context.Context, orgID, actorID uuid.UUID, reason string) error {
	now := s.Now().UTC()
	var running bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_access_sessions WHERE org_id = $1 AND actor_id = $2 AND ends_at > $3)`,
		orgID, actorID, now).Scan(&running); err != nil || !running {
		return err
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE mail_access_sessions SET ends_at = GREATEST($3, started_at)
			WHERE org_id = $1 AND actor_id = $2 AND ends_at > $3
			RETURNING id, mailbox_id`, orgID, actorID, now)
		if err != nil {
			return err
		}
		type ended struct{ id, box uuid.UUID }
		var list []ended
		for rows.Next() {
			var e ended
			if err := rows.Scan(&e.id, &e.box); err != nil {
				rows.Close()
				return err
			}
			list = append(list, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, e := range list {
			id := e.id
			if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, Action: ActionAccessEnded, ResourceType: ResourceAccess, ResourceID: &id,
				New: map[string]any{"mailboxId": e.box, "until": now, "reason": reason, "sessionActorId": actorID}}); err != nil {
				return err
			}
		}
		return nil
	})
}
