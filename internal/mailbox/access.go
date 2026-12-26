package mailbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Audited access (spec section 8): somebody holding mail.access opens
// another person's mailbox read-only, for a reason and a while (1 hour to 7
// days). Each opening is a row of mail_access_sessions and an audit row
// mail_access.opened; while it lasts, mailbox.Open lets the actor read that
// mailbox as KindAccess, and the mail screens record every conversation
// opened (mail_access.read), search (mail_access.searched) and download
// (mail_access.downloaded). Every one of those rows has resource_type
// mail_access and the session's id as resource_id, and the database refuses
// to change or delete them (migration 0086's trigger). Nothing tells the
// person whose mail is read.

// Audit actions of audited access.
const (
	ActionAccessOpened     = "mail_access.opened"
	ActionAccessRead       = "mail_access.read"
	ActionAccessSearched   = "mail_access.searched"
	ActionAccessDownloaded = "mail_access.downloaded"
	ActionAccessEnded      = "mail_access.ended"
	// ResourceAccess is the resource_type of every row about audited access.
	ResourceAccess = "mail_access"
)

// Limits of an access session.
const (
	MinAccessReason = 10
	MaxAccessReason = 1000
	MinAccessHours  = 1
	MaxAccessHours  = 7 * 24
)

// Sentences of audited access.
const (
	SentenceAccessReason   = "Write why, in at least 10 characters."
	SentenceAccessLong     = "Keep the reason under 1000 characters."
	SentenceAccessHours    = "Choose from 1 hour to 7 days."
	SentenceAccessOwn      = "That is your own mailbox."
	SentenceAccessNoBox    = "That person has no mailbox."
	SentenceAccessNotFound = "That access was not found."
)

// AccessSession is one opening of somebody's mailbox.
type AccessSession struct {
	ID        uuid.UUID `json:"id"`
	MailboxID uuid.UUID `json:"mailboxId"`
	UserID    uuid.UUID `json:"userId"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Reason    string    `json:"reason"`
	StartedAt time.Time `json:"startedAt"`
	EndsAt    time.Time `json:"endsAt"`
	// SessionID and Until repeat ID and EndsAt under the names the screens
	// use.
	SessionID uuid.UUID `json:"sessionId"`
	Until     time.Time `json:"until"`
}

// RecordAccess writes one row about what actorID did in a mailbox opened for
// audited access (o.Kind is KindAccess); values say what (threadId and
// subject, messageId and attachment, query), with the mailbox added. The read
// or download it records must not go ahead without it.
func (s *Service) RecordAccess(ctx context.Context, o *Opened, actorID uuid.UUID, action string, values map[string]any) error {
	v := map[string]any{"mailboxId": o.ID}
	for k, x := range values {
		v[k] = x
	}
	id := o.SessionID
	return audit.Write(ctx, s.db, audit.Entry{OrgID: o.OrgID, ActorID: actorID, Action: action,
		ResourceType: ResourceAccess, ResourceID: &id, New: v})
}

// OpenAccess opens person's mailbox for actorID, read-only, for hours, for
// reason; the caller has checked mail.access. It refuses a reason shorter
// than 10 characters (spaces at either end not counted), a time outside 1
// hour to 7 days, the actor's own mailbox, and somebody with no mailbox.
func (s *Service) OpenAccess(ctx context.Context, orgID, actorID, personID uuid.UUID, reason string, hours int) (*AccessSession, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) < MinAccessReason {
		return nil, refuse(SentenceAccessReason)
	}
	if utf8.RuneCountInString(reason) > MaxAccessReason {
		return nil, refuse(SentenceAccessLong)
	}
	if hours < MinAccessHours || hours > MaxAccessHours {
		return nil, refuse(SentenceAccessHours)
	}
	if personID == actorID {
		return nil, refuse(SentenceAccessOwn)
	}
	out := &AccessSession{UserID: personID, Reason: reason}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT mb.id, COALESCE(NULLIF(u.name, ''), mb.name),
			       COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
			                 AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')
			FROM mailboxes mb JOIN users u ON u.id = mb.user_id
			WHERE mb.org_id = $1 AND mb.user_id = $2 AND mb.kind = 'personal'
			  AND mb.state IN ('active', 'leaver') AND mb.engine_id IS NOT NULL`, orgID, personID).
			Scan(&out.MailboxID, &out.Name, &out.Address)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceAccessNoBox)
		}
		if err != nil {
			return err
		}
		now := s.Now().UTC()
		out.StartedAt, out.EndsAt = now, now.Add(time.Duration(hours)*time.Hour)
		if err := tx.QueryRow(ctx, `
			INSERT INTO mail_access_sessions (org_id, actor_id, mailbox_id, reason, started_at, ends_at)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			orgID, actorID, out.MailboxID, reason, out.StartedAt, out.EndsAt).Scan(&out.ID); err != nil {
			return err
		}
		out.SessionID, out.Until = out.ID, out.EndsAt
		id := out.ID
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: ActionAccessOpened,
			ResourceType: ResourceAccess, ResourceID: &id,
			New: map[string]any{"mailboxId": out.MailboxID, "userId": personID, "reason": reason, "until": out.EndsAt}})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EndAccess ends actorID's own session now, before its time.
func (s *Service) EndAccess(ctx context.Context, orgID, actorID, sessionID uuid.UUID) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		now := s.Now().UTC()
		var box uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE mail_access_sessions SET ends_at = $4
			WHERE id = $1 AND org_id = $2 AND actor_id = $3 AND ends_at > $4
			RETURNING mailbox_id`, sessionID, orgID, actorID, now).Scan(&box)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceAccessNotFound)
		}
		if err != nil {
			return err
		}
		id := sessionID
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: ActionAccessEnded,
			ResourceType: ResourceAccess, ResourceID: &id, New: map[string]any{"mailboxId": box, "until": now}})
	})
}

// AccessPerson is somebody whose mailbox may be opened.
type AccessPerson struct {
	UserID  uuid.UUID `json:"userId"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
	// Left says the person has been deactivated.
	Left bool `json:"left"`
}

// AccessPeople is everybody in the organization with a mailbox, other than
// the caller, by name: who the "Read a mailbox" card offers.
func (s *Service) AccessPeople(ctx context.Context, orgID, callerID uuid.UUID) ([]AccessPerson, error) {
	rows, err := s.db.Query(ctx, `
		SELECT mb.user_id, COALESCE(NULLIF(u.name, ''), mb.name), mb.state = 'leaver',
		       COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
		                 AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')
		FROM mailboxes mb JOIN users u ON u.id = mb.user_id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state IN ('active', 'leaver')
		  AND mb.engine_id IS NOT NULL AND mb.user_id <> $2
		ORDER BY lower(COALESCE(NULLIF(u.name, ''), mb.name)), mb.user_id`, orgID, callerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccessPerson{}
	for rows.Next() {
		var p AccessPerson
		if err := rows.Scan(&p.UserID, &p.Name, &p.Left, &p.Address); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Named is somebody or something with a name.
type Named struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// AccessEvent is one thing done during a session.
type AccessEvent struct {
	Action     string    `json:"action"`
	At         time.Time `json:"at"`
	ThreadID   string    `json:"threadId,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	MessageID  string    `json:"messageId,omitempty"`
	Attachment string    `json:"attachment,omitempty"`
	Query      string    `json:"query,omitempty"`
}

// AccessLogEntry is one session as the audit list shows it, with what was
// done in it, newest first.
type AccessLogEntry struct {
	ID        uuid.UUID     `json:"id"`
	Actor     Named         `json:"actor"`
	Person    Named         `json:"person"`
	Mailbox   Named         `json:"mailbox"`
	Address   string        `json:"address"`
	Reason    string        `json:"reason"`
	StartedAt time.Time     `json:"startedAt"`
	EndsAt    time.Time     `json:"endsAt"`
	Active    bool          `json:"active"`
	Events    []AccessEvent `json:"events"`
}

// AccessLogLimit is how many sessions the audit list shows, newest first.
const AccessLogLimit = 200

// AccessLog is the organization's access sessions, newest first, each with
// what was read, searched and downloaded in it, newest first. Who acted and
// whose mailbox it was are named as they are now; the audit rows keep the ids.
func (s *Service) AccessLog(ctx context.Context, orgID uuid.UUID) ([]AccessLogEntry, error) {
	now := s.Now()
	rows, err := s.db.Query(ctx, `
		SELECT x.id, x.actor_id, COALESCE(a.name, ''), COALESCE(mb.user_id, '00000000-0000-0000-0000-000000000000'::uuid),
		       COALESCE(NULLIF(p.name, ''), mb.name), mb.id, mb.name,
		       COALESCE((SELECT ad.address FROM mail_addresses ad WHERE ad.mailbox_id = mb.id AND ad.kind = 'main'
		                 AND ad.removed_at IS NULL AND ad.released_at IS NULL LIMIT 1), ''),
		       x.reason, x.started_at, x.ends_at
		FROM mail_access_sessions x
		JOIN mailboxes mb ON mb.id = x.mailbox_id
		LEFT JOIN users a ON a.id = x.actor_id
		LEFT JOIN users p ON p.id = mb.user_id
		WHERE x.org_id = $1
		ORDER BY x.started_at DESC, x.id
		LIMIT $2`, orgID, AccessLogLimit)
	if err != nil {
		return nil, err
	}
	out := []AccessLogEntry{}
	at := map[uuid.UUID]int{}
	for rows.Next() {
		var e AccessLogEntry
		if err := rows.Scan(&e.ID, &e.Actor.ID, &e.Actor.Name, &e.Person.ID, &e.Person.Name, &e.Mailbox.ID, &e.Mailbox.Name,
			&e.Address, &e.Reason, &e.StartedAt, &e.EndsAt); err != nil {
			rows.Close()
			return nil, err
		}
		e.Active = !now.Before(e.StartedAt) && now.Before(e.EndsAt)
		e.Events = []AccessEvent{}
		at[e.ID] = len(out)
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(out))
	for _, e := range out {
		ids = append(ids, e.ID)
	}
	evs, err := s.db.Query(ctx, `
		SELECT resource_id, action, created_at, COALESCE(new_value, '{}'::jsonb)
		FROM audit_logs
		WHERE org_id = $1 AND resource_type = 'mail_access' AND resource_id = ANY($2)
		  AND action IN ('mail_access.read', 'mail_access.searched', 'mail_access.downloaded', 'mail_access.ended')
		ORDER BY created_at DESC, id`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer evs.Close()
	for evs.Next() {
		var id uuid.UUID
		var ev AccessEvent
		var raw []byte
		if err := evs.Scan(&id, &ev.Action, &ev.At, &raw); err != nil {
			return nil, err
		}
		var v struct {
			ThreadID   string `json:"threadId"`
			Subject    string `json:"subject"`
			MessageID  string `json:"messageId"`
			Attachment string `json:"attachment"`
			Query      string `json:"query"`
		}
		_ = json.Unmarshal(raw, &v)
		ev.ThreadID, ev.Subject, ev.MessageID, ev.Attachment, ev.Query = v.ThreadID, v.Subject, v.MessageID, v.Attachment, v.Query
		if i, ok := at[id]; ok {
			out[i].Events = append(out[i].Events, ev)
		}
	}
	return out, evs.Err()
}

// AccessAction is one thing done in an opened mailbox as the audit list on
// the Organization page shows it: "read" (what is the conversation's
// subject), "searched" (what is the query) or "downloaded" (what is the
// file's name).
type AccessAction struct {
	Kind string    `json:"kind"`
	What string    `json:"what"`
	At   time.Time `json:"at"`
}

// AccessListEntry is one session as the audit list on the Organization page
// shows it.
type AccessListEntry struct {
	ID          uuid.UUID      `json:"id"`
	ActorName   string         `json:"actorName"`
	MailboxName string         `json:"mailboxName"`
	Reason      string         `json:"reason"`
	StartedAt   time.Time      `json:"startedAt"`
	Until       time.Time      `json:"until"`
	Active      bool           `json:"active"`
	Actions     []AccessAction `json:"actions"`
}

// AccessList is AccessLog as the Organization page's audit list reads it.
func (s *Service) AccessList(ctx context.Context, orgID uuid.UUID) ([]AccessListEntry, error) {
	log, err := s.AccessLog(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]AccessListEntry, 0, len(log))
	for _, e := range log {
		l := AccessListEntry{ID: e.ID, ActorName: e.Actor.Name, MailboxName: e.Person.Name, Reason: e.Reason,
			StartedAt: e.StartedAt, Until: e.EndsAt, Active: e.Active, Actions: []AccessAction{}}
		for _, ev := range e.Events {
			switch ev.Action {
			case ActionAccessRead:
				l.Actions = append(l.Actions, AccessAction{Kind: "read", What: ev.Subject, At: ev.At})
			case ActionAccessSearched:
				l.Actions = append(l.Actions, AccessAction{Kind: "searched", What: ev.Query, At: ev.At})
			case ActionAccessDownloaded:
				l.Actions = append(l.Actions, AccessAction{Kind: "downloaded", What: ev.Attachment, At: ev.At})
			}
		}
		out = append(out, l)
	}
	return out, nil
}
