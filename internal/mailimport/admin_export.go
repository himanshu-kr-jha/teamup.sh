package mailimport

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailbox"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// An administrator's export (spec section 10, "Export", slice 10f). It is
// audited access by another name: it needs mail.access and a reason, it is
// written to the stage 8 trail that nobody can change or delete, the owner's
// mailbox is never in it, and the person whose mail it is is not told (owner
// decision 9). Only the owner may export every mailbox, to leave TeamUp.

const (
	// ResourceAccess is the resource type of the stage 8 trail.
	ResourceAccess = mailbox.ResourceAccess
	// ActionExported is written once for each mailbox when an export is
	// asked for, before anything is built.
	ActionExported = "mail_access.exported"
	// ActionExportDownloaded is written on every press of Download.
	ActionExportDownloaded = "mail_access.export_downloaded"
	// ActionExportDeleted is written when somebody removes the file of an
	// administrator's export, whoever asked for it.
	ActionExportDeleted = "mail_access.export_deleted"
	// exportTrailLimit is how many exports the trail on the screen lists.
	exportTrailLimit = 50
)

// Sentences the administrator's screens show.
const (
	SentenceExportNeedsAccess = "Exporting somebody else's mail needs the permission to read other people's mail."
	SentenceExportReason      = "Say why in at least 10 characters; the reason is recorded permanently."
	SentenceExportReasonLong  = "Keep the reason under 1000 characters."
	SentenceExportOwnerBox    = "The owner's mailbox cannot be exported this way."
	SentenceExportOwnBox      = "Your own mail is downloaded with Download my mail."
	SentenceExportNoBoxes     = "Choose at least one mailbox."
	SentenceExportAllOwner    = "Only the owner may export every mailbox."
	SentenceExportKind        = "That kind of download is not known."
	SentenceExportOneAtATime  = "You already have an export waiting or being made. Wait until it is ready."
)

// ExportMailbox is a mailbox an administrator may pick.
type ExportMailbox struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
	// Kind is "personal", "shared" or "left" (a leaver's mailbox).
	Kind string `json:"kind"`
}

// ExportTrailEntry is one export in the permanent trail, as the Organization
// screen lists it.
type ExportTrailEntry struct {
	ID        uuid.UUID   `json:"id"`
	Kind      string      `json:"kind"`
	ActorID   uuid.UUID   `json:"actorId"`
	ActorName string      `json:"actorName"`
	People    []string    `json:"people"`
	Reason    string      `json:"reason"`
	At        time.Time   `json:"at"`
	Downloads []time.Time `json:"downloads"`
	// Deletions are the times the file was removed, and by whom.
	Deletions []ExportDeletion `json:"deletions"`
}

// ExportDeletion is somebody removing an administrator's export file.
type ExportDeletion struct {
	ActorID   uuid.UUID `json:"actorId"`
	ActorName string    `json:"actorName"`
	At        time.Time `json:"at"`
}

// exportSource is one account an export reads, and the directory of the zip
// it goes into ("" for a person's own download).
type exportSource struct {
	EngineID string
	Address  string
	Dir      string
}

// exportableSQL selects the mailboxes an administrator's export may reach:
// personal and shared inboxes that are active or belong to a leaver. It
// gives the id, kind, state, the person, the name shown, the main address,
// whether the person holds the owner role and the account in the engine.
const exportableSQL = `
	SELECT mb.id, mb.kind, mb.state, mb.user_id, COALESCE(NULLIF(u.name, ''), mb.name),
	       COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
	                 AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), ''),
	       EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	               WHERE ur.user_id = mb.user_id AND r.is_system AND r.name = 'owner'),
	       mb.engine_id
	FROM mailboxes mb LEFT JOIN users u ON u.id = mb.user_id
	WHERE mb.org_id = $1 AND mb.kind IN ('personal', 'shared') AND mb.state IN ('active', 'leaver') AND mb.engine_id IS NOT NULL`

type exportable struct {
	ID      uuid.UUID
	Kind    string
	State   string
	UserID  *uuid.UUID
	Name    string
	Address string
	Owner   bool
	// EngineID is the account in the mail engine.
	EngineID string
}

func (s *Service) exportableBoxes(ctx context.Context, orgID uuid.UUID, ids []uuid.UUID) ([]exportable, error) {
	q, args := exportableSQL, []any{orgID}
	if ids != nil {
		q += ` AND mb.id = ANY($2)`
		args = append(args, ids)
	}
	rows, err := s.db.Query(ctx, q+` ORDER BY lower(COALESCE(NULLIF(u.name, ''), mb.name)), mb.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exportable
	for rows.Next() {
		var e exportable
		if err := rows.Scan(&e.ID, &e.Kind, &e.State, &e.UserID, &e.Name, &e.Address, &e.Owner, &e.EngineID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// isOwnerRole says whether the person holds the owner role (not merely
// every permission).
func (s *Service) isOwnerRole(ctx context.Context, userID uuid.UUID) (bool, error) {
	var owner bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = $1 AND r.is_system AND r.name = 'owner')`, userID).Scan(&owner)
	return owner, err
}

// ExportableMailboxes is what the picker offers a holder of mail.access:
// everybody's mailbox but the owners' and the caller's own.
func (s *Service) ExportableMailboxes(ctx context.Context, orgID, callerID uuid.UUID) ([]ExportMailbox, error) {
	all, err := s.exportableBoxes(ctx, orgID, nil)
	if err != nil {
		return nil, err
	}
	out := []ExportMailbox{}
	for _, b := range all {
		if b.Owner || (b.UserID != nil && *b.UserID == callerID) {
			continue
		}
		kind := b.Kind
		if b.State == "leaver" {
			kind = "left"
		}
		out = append(out, ExportMailbox{ID: b.ID, Name: b.Name, Address: b.Address, Kind: kind})
	}
	return out, nil
}

// StartAdminExport queues an export of other people's mailboxes (kind
// "admin") or of every mailbox (kind "all", the owner alone). The caller's
// permission to read other people's mail is checked by the route; the owner
// role, the reason and the mailboxes are checked here. The trail is written in
// the same transaction as the request.
func (s *Service) StartAdminExport(ctx context.Context, orgID, callerID uuid.UUID, req ExportRequest) (*Export, error) {
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) < mailbox.MinAccessReason {
		return nil, bad(SentenceExportReason)
	}
	if utf8.RuneCountInString(reason) > mailbox.MaxAccessReason {
		return nil, bad(SentenceExportReasonLong)
	}
	var chosen []exportable
	switch req.Kind {
	case ExportKindAll:
		owner, err := s.isOwnerRole(ctx, callerID)
		if err != nil {
			return nil, err
		}
		if !owner {
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceExportAllOwner)
		}
		all, err := s.exportableBoxes(ctx, orgID, nil)
		if err != nil {
			return nil, err
		}
		for _, b := range all {
			// Another owner's mailbox is not the caller's to take.
			if b.Owner && (b.UserID == nil || *b.UserID != callerID) {
				continue
			}
			chosen = append(chosen, b)
		}
	case ExportKindAdmin:
		seen := map[uuid.UUID]bool{}
		var ids []uuid.UUID
		for _, id := range req.MailboxIDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return nil, bad(SentenceExportNoBoxes)
		}
		found, err := s.exportableBoxes(ctx, orgID, ids)
		if err != nil {
			return nil, err
		}
		if len(found) != len(ids) {
			return nil, apperrors.New(apperrors.CodeNotFound, mailbox.SentenceMailboxNotFound)
		}
		for _, b := range found {
			if b.Owner {
				return nil, apperrors.New(apperrors.CodeForbidden, SentenceExportOwnerBox)
			}
		}
		for _, b := range found {
			if b.UserID != nil && *b.UserID == callerID {
				return nil, bad(SentenceExportOwnBox)
			}
		}
		chosen = found
	default:
		return nil, bad(SentenceExportKind)
	}
	if len(chosen) == 0 {
		return nil, bad(SentenceExportNoBoxes)
	}
	ids := make([]uuid.UUID, len(chosen))
	for i, b := range chosen {
		ids[i] = b.ID
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One at a time for each requester, so org-wide builds cannot hold up
	// everybody's Download my mail. The lock makes two presses at once safe.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "mail-admin-export:"+callerID.String()); err != nil {
		return nil, err
	}
	var waiting bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail_exports WHERE requested_by = $1 AND kind <> 'own' AND state IN ('queued', 'running'))`,
		callerID).Scan(&waiting); err != nil {
		return nil, err
	}
	if waiting {
		return nil, apperrors.New(apperrors.CodeConflict, SentenceExportOneAtATime)
	}
	ex, err := scanExport(tx.QueryRow(ctx, `INSERT INTO mail_exports (org_id, requested_by, kind, mailbox_ids, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+exportColumns, orgID, callerID, req.Kind, ids, reason, s.Now()))
	if err != nil {
		return nil, err
	}
	id := ex.ID
	for _, b := range chosen {
		v := map[string]any{"exportId": id, "kind": req.Kind, "mailboxId": b.ID, "name": b.Name, "reason": reason}
		if b.UserID != nil {
			v["userId"] = *b.UserID
		}
		if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: ActionExported,
			ResourceType: ResourceAccess, ResourceID: &id, New: v}); err != nil {
			return nil, err
		}
		ex.People = append(ex.People, b.Name)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.nudgeExport()
	return ex, nil
}

// exportPeople names the mailboxes of an administrator's export as the
// mailboxes are named now.
func (s *Service) exportPeople(ctx context.Context, exportID uuid.UUID) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT COALESCE(NULLIF(u.name, ''), mb.name)
		FROM mail_exports x JOIN mailboxes mb ON mb.id = ANY(x.mailbox_ids) LEFT JOIN users u ON u.id = mb.user_id
		WHERE x.id = $1`, exportID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out, rows.Err()
}

// exportSources is the accounts an export reads, each with its directory in
// the zip: none for a person's own download, the main address for the
// administrator's.
func (s *Service) exportSources(ctx context.Context, r *exportRun) ([]exportSource, error) {
	if r.kind == ExportKindOwn {
		if len(r.mailboxIDs) != 1 {
			return nil, errors.New("an own export is of one mailbox")
		}
		// The mailbox must still be the requester's own, whatever it was
		// when they asked.
		box, err := s.boxes.OpenForExport(ctx, r.orgID, r.requester, r.mailboxIDs[0])
		if err != nil {
			return nil, err
		}
		return []exportSource{{EngineID: box.EngineID, Address: box.Address}}, nil
	}
	// The mailboxes are read as they are now, not as they were when asked:
	// one that was removed, or whose person has become an owner since, stops
	// the build.
	found, err := s.exportableBoxes(ctx, r.orgID, r.mailboxIDs)
	if err != nil {
		return nil, err
	}
	if len(found) != len(r.mailboxIDs) {
		return nil, errors.New("a mailbox of the export is gone")
	}
	var out []exportSource
	used := map[string]bool{}
	for _, b := range found {
		if b.Owner && (b.UserID == nil || *b.UserID != r.requester) {
			return nil, errors.New("a mailbox of the export is an owner's")
		}
		dir := exportDirName(b.Address, b.Name)
		base := dir
		for n := 2; used[strings.ToLower(dir)]; n++ {
			dir = base + " (" + strconv.Itoa(n) + ")"
		}
		used[strings.ToLower(dir)] = true
		out = append(out, exportSource{EngineID: b.EngineID, Address: b.Address, Dir: dir + "/"})
	}
	return out, nil
}

// ExportTrail is the exports in the permanent trail, newest first, each with
// who asked, whose mail, why, and when it was downloaded. It reads only the
// audit rows, which nobody can change.
func (s *Service) ExportTrail(ctx context.Context, orgID uuid.UUID) ([]ExportTrailEntry, error) {
	rows, err := s.db.Query(ctx, `SELECT a.resource_id, a.user_id, COALESCE(u.name, ''), a.created_at,
			COALESCE(a.new_value->>'kind', ''), COALESCE(a.new_value->>'reason', ''), COALESCE(a.new_value->>'name', '')
		FROM audit_logs a LEFT JOIN users u ON u.id = a.user_id
		WHERE a.org_id = $1 AND a.resource_type = 'mail_access' AND a.action = $2
		  AND a.resource_id IN (SELECT resource_id FROM audit_logs
		       WHERE org_id = $1 AND resource_type = 'mail_access' AND action = $2 AND resource_id IS NOT NULL
		       GROUP BY resource_id ORDER BY max(created_at) DESC, resource_id LIMIT $3)
		ORDER BY a.created_at DESC, a.id`, orgID, ActionExported, exportTrailLimit)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]*ExportTrailEntry{}
	var order []*ExportTrailEntry
	for rows.Next() {
		var id, actor uuid.UUID
		var actorName, kind, reason, name string
		var at time.Time
		if err := rows.Scan(&id, &actor, &actorName, &at, &kind, &reason, &name); err != nil {
			rows.Close()
			return nil, err
		}
		e, ok := byID[id]
		if !ok {
			if len(order) >= exportTrailLimit {
				continue
			}
			e = &ExportTrailEntry{ID: id, Kind: kind, ActorID: actor, ActorName: actorName, Reason: reason, At: at,
				People: []string{}, Downloads: []time.Time{}, Deletions: []ExportDeletion{}}
			byID[id] = e
			order = append(order, e)
		}
		if name != "" {
			e.People = append(e.People, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(order))
	for _, e := range order {
		sort.Strings(e.People)
		ids = append(ids, e.ID)
	}
	rows, err = s.db.Query(ctx, `SELECT resource_id, created_at FROM audit_logs
		WHERE org_id = $1 AND resource_type = 'mail_access' AND action = $2 AND resource_id = ANY($3)
		ORDER BY created_at DESC, id`, orgID, ActionExportDownloaded, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if e, ok := byID[id]; ok {
			e.Downloads = append(e.Downloads, at)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	rows, err = s.db.Query(ctx, `SELECT a.resource_id, a.user_id, COALESCE(u.name, ''), a.created_at
		FROM audit_logs a LEFT JOIN users u ON u.id = a.user_id
		WHERE a.org_id = $1 AND a.resource_type = 'mail_access' AND a.action = $2 AND a.resource_id = ANY($3)
		ORDER BY a.created_at DESC, a.id`, orgID, ActionExportDeleted, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var d ExportDeletion
		if err := rows.Scan(&id, &d.ActorID, &d.ActorName, &d.At); err != nil {
			return nil, err
		}
		if e, ok := byID[id]; ok {
			e.Deletions = append(e.Deletions, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ExportTrailEntry, 0, len(order))
	for _, e := range order {
		out = append(out, *e)
	}
	return out, nil
}

// exportDownloadName is what a download is saved as: "<address>-mail-<day>.zip".
// A person's own is named by their address, an administrator's of one mailbox
// by that mailbox's, and of several by "mailboxes".
func (s *Service) exportDownloadName(ctx context.Context, orgID, callerID uuid.UUID, kind string, mailboxIDs []uuid.UUID, readyAt time.Time) (string, error) {
	if kind == ExportKindOwn {
		box, err := s.boxes.OpenForExport(ctx, orgID, callerID, mailboxIDs[0])
		if err != nil {
			return "", err
		}
		return exportFileName(box.Address, readyAt), nil
	}
	name := "mailboxes"
	if kind == ExportKindAdmin && len(mailboxIDs) == 1 {
		var address string
		err := s.db.QueryRow(ctx, `SELECT COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = $1 AND a.kind = 'main'
			AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')`, mailboxIDs[0]).Scan(&address)
		if err == nil && address != "" {
			name = address
		}
	}
	return exportFileName(name, readyAt), nil
}

// exportDirName is the directory of a mailbox in an administrator's zip: its
// main address, or its name when it has none, made safe to be one plain
// directory on any system.
func exportDirName(address, name string) string {
	for _, c := range []string{address, name} {
		if strings.TrimSpace(c) != "" {
			return safeComponent(c)
		}
	}
	return "mailbox"
}
