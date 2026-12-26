package mailbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
// mail_access.opened; while it lasts, and while the actor still holds
// mail.access, mailbox.Open lets the actor read that mailbox as KindAccess,
// and the mail screens record every page listed (mail_access.listed), every
// search page (mail_access.searched), every conversation opened
// (mail_access.read) and every download (mail_access.downloaded). Every one
// of those rows has resource_type mail_access and the session's id as
// resource_id, and the database refuses to change or delete them (migration
// 0086's trigger). Nothing tells the person.
//
// A leaver's mailbox read by its receiver (KindLeft) is recorded the same
// way, without the red band (owner's decision, 26 December 2026): the rows
// are the receiver's, carry "left": true and name the leaver's mailbox as
// resource_id, and what the receiver changes (marks, moves, Mark handled) and
// copies out (a task, a chat card, Save to Drive) is recorded too, as
// mail_access.changed and mail_access.copied.
//
// The owner's mailbox is never opened this way (owner's decision, 26
// December 2026).

// Audit actions of the mail access trail.
const (
	ActionAccessOpened     = "mail_access.opened"
	ActionAccessListed     = "mail_access.listed"
	ActionAccessRead       = "mail_access.read"
	ActionAccessSearched   = "mail_access.searched"
	ActionAccessDownloaded = "mail_access.downloaded"
	ActionAccessChanged    = "mail_access.changed"
	ActionAccessCopied     = "mail_access.copied"
	ActionAccessEnded      = "mail_access.ended"
	// ResourceAccess is the resource_type of every row of the trail.
	ResourceAccess = "mail_access"
)

// Limits of an access session.
const (
	MinAccessReason = 10
	MaxAccessReason = 1000
	MinAccessHours  = 1
	MaxAccessHours  = 7 * 24
)

// RereadWindow is how long a conversation read again by the same person in
// the same session (or the same leaver's mailbox) adds no row.
const RereadWindow = 10 * time.Minute

// Sentences of audited access.
const (
	SentenceAccessReason   = "Write why, in at least 10 characters."
	SentenceAccessLong     = "Keep the reason under 1000 characters."
	SentenceAccessHours    = "Choose from 1 hour to 7 days."
	SentenceAccessOwn      = "That is your own mailbox."
	SentenceAccessNoBox    = "That person has no mailbox."
	SentenceAccessNotFound = "That access was not found."
	SentenceAccessOwner    = "The owner's mailbox cannot be opened this way."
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

// Record writes one row of the trail about what actorID did in a recorded
// mailbox (o.Recorded()); values say what, with the mailbox added (and
// "left" for a leaver's mailbox). The read, list or download it records must
// not go ahead without it; a change is recorded before it is made.
func (s *Service) Record(ctx context.Context, o *Opened, actorID uuid.UUID, action string, values map[string]any) error {
	if !o.Recorded() {
		return nil
	}
	v := map[string]any{"mailboxId": o.ID}
	for k, x := range values {
		v[k] = x
	}
	id := o.SessionID
	if o.Kind == KindLeft {
		v["left"] = true
		id = o.ID
	}
	return audit.Write(ctx, s.db, audit.Entry{OrgID: o.OrgID, ActorID: actorID, Action: action,
		ResourceType: ResourceAccess, ResourceID: &id, New: v})
}

// RecordPage records a page listed or searched in a recorded mailbox
// (action ActionAccessListed or ActionAccessSearched), unless the same person
// was shown the very same page there within RereadWindow (a reload).
func (s *Service) RecordPage(ctx context.Context, o *Opened, actorID uuid.UUID, action string, values map[string]any) error {
	if !o.Recorded() {
		return nil
	}
	resource := o.SessionID
	if o.Kind == KindLeft {
		resource = o.ID
	}
	page := map[string]any{}
	for _, k := range []string{"folder", "cursor", "query", "threadIds"} {
		if v, ok := values[k]; ok {
			page[k] = v
		}
	}
	same, err := json.Marshal(page)
	if err != nil {
		return err
	}
	var recent bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM audit_logs
		               WHERE org_id = $1 AND resource_type = 'mail_access' AND resource_id = $2 AND user_id = $3
		                 AND action = $4 AND new_value @> $5::jsonb AND created_at > $6)`,
		o.OrgID, resource, actorID, action, same, s.Now().Add(-RereadWindow)).Scan(&recent); err != nil {
		return err
	}
	if recent {
		return nil
	}
	return s.Record(ctx, o, actorID, action, values)
}

// RecordRead records a conversation read in a recorded mailbox, unless the
// same person read it there within RereadWindow (in the same session, for
// audited access).
func (s *Service) RecordRead(ctx context.Context, o *Opened, actorID uuid.UUID, threadID string, values map[string]any) error {
	if !o.Recorded() {
		return nil
	}
	resource := o.SessionID
	if o.Kind == KindLeft {
		resource = o.ID
	}
	var recent bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM audit_logs
		               WHERE org_id = $1 AND resource_type = 'mail_access' AND resource_id = $2 AND user_id = $3
		                 AND action = 'mail_access.read' AND new_value->>'threadId' = $4 AND created_at > $5)`,
		o.OrgID, resource, actorID, threadID, s.Now().Add(-RereadWindow)).Scan(&recent); err != nil {
		return err
	}
	if recent {
		return nil
	}
	v := map[string]any{"threadId": threadID}
	for k, x := range values {
		v[k] = x
	}
	return s.Record(ctx, o, actorID, ActionAccessRead, v)
}

// isOwner says whether somebody holds the owner role.
func isOwner(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, userID uuid.UUID) (bool, error) {
	var owner bool
	err := q.QueryRow(ctx, `SELECT `+ownerSQL("$1"), userID).Scan(&owner)
	return owner, err
}

// OpenAccess opens person's mailbox for actorID, read-only, for hours, for
// reason; the caller has checked mail.access. It refuses a reason shorter
// than 10 characters (spaces at either end not counted), a time outside 1
// hour to 7 days, the actor's own mailbox, the owner's mailbox (403), and
// somebody with no mailbox.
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
		owner, err := isOwner(ctx, tx, personID)
		if err != nil {
			return err
		}
		if owner {
			return apperrors.New(apperrors.CodeForbidden, SentenceAccessOwner)
		}
		err = tx.QueryRow(ctx, `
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
			New: map[string]any{"mailboxId": out.MailboxID, "userId": personID, "name": out.Name, "reason": reason, "until": out.EndsAt}})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EndAccess ends a running session of the organization now, before its
// time; the caller holds mail.access (the owner holds it through "*"), so the
// owner and every holder may end anybody's session. Who ended it, and whose
// session it was, are recorded.
func (s *Service) EndAccess(ctx context.Context, orgID, enderID, sessionID uuid.UUID) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		now := s.Now().UTC()
		var box, actor uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE mail_access_sessions SET ends_at = GREATEST($3, started_at)
			WHERE id = $1 AND org_id = $2 AND ends_at > $3
			RETURNING mailbox_id, actor_id`, sessionID, orgID, now).Scan(&box, &actor)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceAccessNotFound)
		}
		if err != nil {
			return err
		}
		id := sessionID
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: enderID, Action: ActionAccessEnded,
			ResourceType: ResourceAccess, ResourceID: &id,
			New: map[string]any{"mailboxId": box, "until": now, "endedBy": enderID, "sessionActorId": actor}})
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
// the caller and the owner, by name: who the "Read a mailbox" card offers.
func (s *Service) AccessPeople(ctx context.Context, orgID, callerID uuid.UUID) ([]AccessPerson, error) {
	rows, err := s.db.Query(ctx, `
		SELECT mb.user_id, COALESCE(NULLIF(u.name, ''), mb.name), mb.state = 'leaver',
		       COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
		                 AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')
		FROM mailboxes mb JOIN users u ON u.id = mb.user_id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state IN ('active', 'leaver')
		  AND mb.engine_id IS NOT NULL AND mb.user_id <> $2 AND NOT `+ownerSQL("mb.user_id")+`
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

// AccessEvent is one thing done in an opened or left mailbox.
type AccessEvent struct {
	Action     string    `json:"action"`
	At         time.Time `json:"at"`
	ThreadID   string    `json:"threadId,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	MessageID  string    `json:"messageId,omitempty"`
	Attachment string    `json:"attachment,omitempty"`
	Query      string    `json:"query,omitempty"`
	Folder     string    `json:"folder,omitempty"`
	Subjects   []string  `json:"subjects,omitempty"`
	Change     string    `json:"change,omitempty"`
	Copy       string    `json:"copy,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	By         string    `json:"by,omitempty"`
}

// AccessLogEntry is one opening, or one receiver's reading of a leaver's
// mailbox, as the audit list shows it, with what was done in it, newest
// first.
type AccessLogEntry struct {
	ID uuid.UUID `json:"id"`
	// Kind is "access" (an opening) or "left" (a receiver reading a
	// leaver's mailbox; no reason, StartedAt and EndsAt are its first and
	// last row).
	Kind      string        `json:"kind"`
	SessionID *uuid.UUID    `json:"sessionId,omitempty"`
	Actor     Named         `json:"actor"`
	Person    Named         `json:"person"`
	Mailbox   Named         `json:"mailbox"`
	Address   string        `json:"address"`
	Reason    string        `json:"reason"`
	StartedAt time.Time     `json:"startedAt"`
	EndsAt    time.Time     `json:"endsAt"`
	Active    bool          `json:"active"`
	Events    []AccessEvent `json:"events"`
	// MoreEvents is how many older events are not listed.
	MoreEvents int `json:"moreEvents"`
	sortAt     time.Time
}

// Pages of the audit list.
const (
	// AccessLogLimit is how many entries the audit list shows, newest
	// first.
	AccessLogLimit = 50
	// AccessEventsLimit is how many events one entry lists, newest first.
	AccessEventsLimit = 100
)

// trailRow is one row of the trail as the log reads it.
type trailRow struct {
	resource uuid.UUID
	actor    *uuid.UUID
	action   string
	at       time.Time
	value    struct {
		MailboxID      uuid.UUID  `json:"mailboxId"`
		UserID         *uuid.UUID `json:"userId"`
		Name           string     `json:"name"`
		Reason         string     `json:"reason"`
		Until          *time.Time `json:"until"`
		Left           bool       `json:"left"`
		ThreadID       string     `json:"threadId"`
		Subject        string     `json:"subject"`
		MessageID      string     `json:"messageId"`
		Attachment     string     `json:"attachment"`
		Query          string     `json:"query"`
		Folder         string     `json:"folder"`
		Subjects       []string   `json:"subjects"`
		Change         string     `json:"change"`
		Copy           string     `json:"copy"`
		EndedBy        *uuid.UUID `json:"endedBy"`
		SessionActorID *uuid.UUID `json:"sessionActorId"`
	}
}

// AccessLog is the organization's trail as the audit list shows it: the
// openings, and each receiver's reading of a leaver's mailbox, newest first,
// each with what was done in it, newest first. It reads only the audit rows,
// which cannot be changed or deleted; who acted and whose mailbox it was are
// named as they are now, falling back to the names the rows kept.
func (s *Service) AccessLog(ctx context.Context, orgID uuid.UUID) ([]AccessLogEntry, error) {
	now := s.Now()
	rows, err := s.db.Query(ctx, `
		SELECT resource_id, user_id, action, created_at, COALESCE(new_value, '{}'::jsonb)
		FROM audit_logs
		WHERE org_id = $1 AND resource_type = 'mail_access' AND resource_id IS NOT NULL
		ORDER BY created_at DESC, id`, orgID)
	if err != nil {
		return nil, err
	}
	var trail []trailRow
	for rows.Next() {
		var r trailRow
		var raw []byte
		if err := rows.Scan(&r.resource, &r.actor, &r.action, &r.at, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.value)
		trail = append(trail, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byKey := map[string]*AccessLogEntry{}
	var order []*AccessLogEntry
	entry := func(key string, make func() *AccessLogEntry) *AccessLogEntry {
		if e, ok := byKey[key]; ok {
			return e
		}
		e := make()
		e.Events = []AccessEvent{}
		byKey[key] = e
		order = append(order, e)
		return e
	}
	// The openings first, so every session's events find their entry.
	for _, r := range trail {
		if r.action != ActionAccessOpened {
			continue
		}
		sid := r.resource
		e := entry(sid.String(), func() *AccessLogEntry {
			return &AccessLogEntry{ID: sid, Kind: KindAccess, SessionID: &sid}
		})
		if r.actor != nil {
			e.Actor.ID = *r.actor
		}
		e.Mailbox.ID = r.value.MailboxID
		if r.value.UserID != nil {
			e.Person.ID = *r.value.UserID
		}
		e.Person.Name, e.Reason, e.StartedAt, e.sortAt = r.value.Name, r.value.Reason, r.at, r.at
		if r.value.Until != nil {
			e.EndsAt = *r.value.Until
		}
	}
	for _, r := range trail {
		if r.action == ActionAccessOpened {
			continue
		}
		var e *AccessLogEntry
		if r.value.Left {
			if r.actor == nil {
				continue
			}
			actor, box := *r.actor, r.resource
			e = entry("left:"+box.String()+":"+actor.String(), func() *AccessLogEntry {
				return &AccessLogEntry{ID: uuid.NewSHA1(box, actor[:]), Kind: KindLeft,
					Actor: Named{ID: actor}, Mailbox: Named{ID: box}, StartedAt: r.at, EndsAt: r.at, sortAt: r.at}
			})
			if r.at.Before(e.StartedAt) {
				e.StartedAt = r.at
			}
		} else {
			var ok bool
			if e, ok = byKey[r.resource.String()]; !ok {
				continue
			}
		}
		if r.action == ActionAccessEnded && r.value.Until != nil && r.value.Until.Before(e.EndsAt) {
			e.EndsAt = *r.value.Until
		}
		if len(e.Events) >= AccessEventsLimit {
			e.MoreEvents++
			continue
		}
		ev := AccessEvent{Action: r.action, At: r.at, ThreadID: r.value.ThreadID, Subject: r.value.Subject,
			MessageID: r.value.MessageID, Attachment: r.value.Attachment, Query: r.value.Query, Folder: r.value.Folder,
			Subjects: r.value.Subjects, Change: r.value.Change, Copy: r.value.Copy}
		if r.action == ActionAccessEnded {
			// Why it ended ("permission removed"), or who ended it.
			ev.Reason = r.value.Reason
			if r.value.EndedBy != nil {
				ev.By = r.value.EndedBy.String()
			}
		}
		e.Events = append(e.Events, ev)
	}
	for _, e := range order {
		e.Active = e.Kind == KindAccess && !now.Before(e.StartedAt) && now.Before(e.EndsAt)
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].sortAt.After(order[j].sortAt) })
	if len(order) > AccessLogLimit {
		order = order[:AccessLogLimit]
	}
	if err := s.nameEntries(ctx, order); err != nil {
		return nil, err
	}
	out := make([]AccessLogEntry, 0, len(order))
	for _, e := range order {
		out = append(out, *e)
	}
	return out, nil
}

// nameEntries names who acted, whose mailbox it was and its address as they
// are now.
func (s *Service) nameEntries(ctx context.Context, entries []*AccessLogEntry) error {
	var users, boxes []uuid.UUID
	for _, e := range entries {
		users = append(users, e.Actor.ID, e.Person.ID)
		boxes = append(boxes, e.Mailbox.ID)
	}
	names := map[uuid.UUID]string{}
	rows, err := s.db.Query(ctx, `SELECT id, COALESCE(name, '') FROM users WHERE id = ANY($1)`, users)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		names[id] = n
	}
	rows.Close()
	type boxInfo struct {
		name, address string
		user          *uuid.UUID
	}
	info := map[uuid.UUID]boxInfo{}
	rows, err = s.db.Query(ctx, `
		SELECT mb.id, mb.name, mb.user_id,
		       COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
		                 AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')
		FROM mailboxes mb WHERE mb.id = ANY($1)`, boxes)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var b boxInfo
		if err := rows.Scan(&id, &b.name, &b.user, &b.address); err != nil {
			rows.Close()
			return err
		}
		info[id] = b
	}
	rows.Close()
	for _, e := range entries {
		e.Actor.Name = names[e.Actor.ID]
		b := info[e.Mailbox.ID]
		e.Mailbox.Name, e.Address = b.name, b.address
		if e.Person.ID == uuid.Nil && b.user != nil {
			e.Person.ID = *b.user
		}
		if n := names[e.Person.ID]; n != "" {
			e.Person.Name = n
		}
		if e.Person.Name == "" {
			e.Person.Name = b.name
		}
	}
	return nil
}

// AccessAction is one thing done, as the audit list on the Organization page
// shows it: "read" (what is the conversation's subject), "listed" (what is
// the folder; subjects the conversations listed), "searched" (what is the
// query), "downloaded" (what is the file's name), "changed" (what the
// change was), "copied" (where to) or "ended" (why, or by whom).
type AccessAction struct {
	Kind     string    `json:"kind"`
	What     string    `json:"what"`
	At       time.Time `json:"at"`
	Subjects []string  `json:"subjects,omitempty"`
}

// AccessListEntry is one entry as the audit list on the Organization page
// shows it.
type AccessListEntry struct {
	ID          uuid.UUID      `json:"id"`
	Kind        string         `json:"kind"`
	SessionID   *uuid.UUID     `json:"sessionId,omitempty"`
	ActorID     uuid.UUID      `json:"actorId"`
	ActorName   string         `json:"actorName"`
	MailboxName string         `json:"mailboxName"`
	Reason      string         `json:"reason"`
	StartedAt   time.Time      `json:"startedAt"`
	Until       time.Time      `json:"until"`
	Active      bool           `json:"active"`
	Actions     []AccessAction `json:"actions"`
	MoreActions int            `json:"moreActions"`
}

// AccessList is AccessLog as the Organization page's audit list reads it.
func (s *Service) AccessList(ctx context.Context, orgID uuid.UUID) ([]AccessListEntry, error) {
	log, err := s.AccessLog(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]AccessListEntry, 0, len(log))
	for _, e := range log {
		l := AccessListEntry{ID: e.ID, Kind: e.Kind, SessionID: e.SessionID, ActorID: e.Actor.ID, ActorName: e.Actor.Name,
			MailboxName: e.Person.Name, Reason: e.Reason, StartedAt: e.StartedAt, Until: e.EndsAt, Active: e.Active,
			Actions: []AccessAction{}, MoreActions: e.MoreEvents}
		for _, ev := range e.Events {
			a := AccessAction{Kind: strings.TrimPrefix(ev.Action, "mail_access."), At: ev.At}
			switch ev.Action {
			case ActionAccessRead:
				a.What = ev.Subject
			case ActionAccessListed:
				a.What, a.Subjects = folderWords(ev.Folder), ev.Subjects
			case ActionAccessSearched:
				a.What, a.Subjects = ev.Query, ev.Subjects
			case ActionAccessDownloaded:
				a.What = ev.Attachment
			case ActionAccessChanged:
				a.What = ev.Change
			case ActionAccessCopied:
				a.What = ev.Copy
			case ActionAccessEnded:
				a.What = ev.Reason
			default:
				continue
			}
			l.Actions = append(l.Actions, a)
		}
		out = append(out, l)
	}
	return out, nil
}

// folderWords is a folder as the log names it.
func folderWords(folder string) string {
	switch folder {
	case "", "inbox":
		return "Inbox"
	case "sent":
		return "Sent"
	case "drafts":
		return "Drafts"
	case "archive":
		return "Archive"
	case "trash":
		return "Trash"
	}
	return fmt.Sprintf("folder %s", folder)
}
