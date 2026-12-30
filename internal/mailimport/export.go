package mailimport

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// Taking mail out (spec section 10, "Export"; slice 10e is "Download my
// mail"). An export is built in the background, one at a time on the
// server, as a .zip holding one .mbox per folder and manifest.json, streamed
// straight into the bucket as it is made (never onto the server's disk), and
// handed to the person who asked as a short-lived link. The file is deleted 7
// days after it is ready, or at once with Delete; the row stays.

const (
	// ExportRetention is how long a ready export is kept.
	ExportRetention = 7 * 24 * time.Hour
	// ExportLinkExpiry is how long a link to an export works.
	ExportLinkExpiry = 10 * time.Minute
	// ExportKeyPrefix is the bucket prefix the generic file routes never
	// serve: exports are reached only through their own download.
	ExportKeyPrefix = "mail-exports/"
	// exportIDPageSize is how many ids of a folder are asked of the engine at
	// once, and exportGetSize how many messages are read by id at once.
	exportIDPageSize = 5000
	exportGetSize    = 200
	// exportListTries is how often a folder is listed again when it changes
	// while it is being listed.
	exportListTries = 5
	// exportUploadsStale is how old an upload that never finished must be
	// before the sweep clears it: one that is young may be a build running.
	exportUploadsStale = 24 * time.Hour
	// exportsListed is the most exports a person's list shows.
	exportsListed = 20

	ExportKindOwn   = "own"
	ExportKindAdmin = "admin"
	ExportKindAll   = "all"

	ExportQueued  = "queued"
	ExportRunning = "running"
	ExportReady   = "ready"
	ExportFailed  = "failed"
	ExportDeleted = "deleted"

	// SentenceNotifyExport is the kind of the notification that says an
	// export is ready.
	SentenceNotifyExport = "mail.export"
	// EventExport is the live progress of an export over the WebSocket.
	EventExport = "mail.export"
)

// Sentences the screens show.
const (
	SentenceExportBusy     = "A download of your mail is already being prepared."
	SentenceExportFailed   = "Your mail could not be put together; try again."
	SentenceExportNotFound = "That download was not found."
	SentenceNoMailbox      = "You do not have a mailbox to download."
)

// SentenceExportFolder refuses a folder that cannot be downloaded.
func SentenceExportFolder(name string) string {
	return fmt.Sprintf("%q is not a folder that can be downloaded.", name)
}

// ExportStore is the bucket an export is built into. *files.Service
// satisfies it.
type ExportStore interface {
	// PutExport streams body into the bucket under key and answers its size.
	PutExport(ctx context.Context, key string, body io.Reader) (int64, error)
	// PresignExport is a link to the object that works for expiry and
	// downloads it as filename.
	PresignExport(ctx context.Context, key, filename string, expiry time.Duration) (string, error)
	// DeleteStored removes the object.
	DeleteStored(ctx context.Context, key string) error
	// AbortIncompleteExports clears the uploads under prefix that were
	// started before the given time and never finished, which a build killed
	// halfway leaves in the bucket.
	AbortIncompleteExports(ctx context.Context, prefix string, before time.Time) error
}

// SetExportStore wires the bucket; without it exports are off.
func (s *Service) SetExportStore(st ExportStore) { s.exports = st }

// ExportsInstalled says whether exports can be made: the engine to read from
// and the bucket to write to.
func (s *Service) ExportsInstalled() bool { return s.engine != nil && s.exports != nil }

// ExportRequest is what a person asks for.
type ExportRequest struct {
	// Folders are the folders to download, by their path ("Archive/2024");
	// empty is every folder but Spam.
	Folders []string `json:"folders"`
	// Kind is "own" (the default), "admin" (chosen mailboxes, needs
	// mail.access) or "all" (every mailbox, the owner alone).
	Kind string `json:"kind"`
	// MailboxIDs and Reason are for "admin" and "all".
	MailboxIDs []uuid.UUID `json:"mailboxIds"`
	Reason     string      `json:"reason"`
}

// Export is an export as the screens see it.
type Export struct {
	ID          uuid.UUID `json:"id"`
	Kind        string    `json:"kind"`
	State       string    `json:"state"`
	StateReason string    `json:"stateReason,omitempty"`
	Folders     []string  `json:"folders,omitempty"`
	Messages    int       `json:"messages"`
	Size        int64     `json:"size"`
	// Reason and People are an administrator's export: why, and whose mail.
	Reason    string     `json:"reason,omitempty"`
	People    []string   `json:"people,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadyAt   *time.Time `json:"readyAt,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// ExportPayload is EventExport's payload.
type ExportPayload struct {
	ID       uuid.UUID `json:"id"`
	State    string    `json:"state"`
	Messages int       `json:"messages"`
	Size     int64     `json:"size"`
}

// Manifest is manifest.json: what an .mbox cannot hold, the flags and the
// dates, once for each message however many folders it is in.
type Manifest struct {
	Version int `json:"version"`
	// Mailbox is the address the mail was exported from.
	Mailbox    string    `json:"mailbox"`
	ExportedAt time.Time `json:"exportedAt"`
	// Part and Parts say which part of how many this is, when the manifest
	// would pass manifestMaxBytes and is split (the owner's decision of 30
	// December 2026): manifest.json is part 1, manifest-2.json part 2, and
	// so on. A manifest in one piece names no parts.
	Part     int               `json:"part,omitempty"`
	Parts    int               `json:"parts,omitempty"`
	Messages []ManifestMessage `json:"messages"`
}

// ManifestMessage is one message of the manifest.
type ManifestMessage struct {
	// File and Offset say where its first copy is: the zip entry of the
	// first folder it was written in, and the offset of its "From " line in
	// that entry. A message in several folders is written in each folder's
	// file, with the same bytes.
	File   string `json:"file"`
	Offset int64  `json:"offset"`
	// MessageID is the Message-ID header without its angle brackets.
	MessageID  string    `json:"messageId"`
	ReceivedAt time.Time `json:"receivedAt"`
	Keywords   []string  `json:"keywords"`
	// Folders are the paths of every folder the message is in.
	Folders []string `json:"folders"`
}

const exportColumns = `id, kind, state, COALESCE(state_reason, ''), folders, COALESCE(messages, 0), COALESCE(size, 0), created_at, ready_at, expires_at, COALESCE(reason, '')`

func scanExport(row pgx.Row) (*Export, error) {
	var e Export
	if err := row.Scan(&e.ID, &e.Kind, &e.State, &e.StateReason, &e.Folders, &e.Messages, &e.Size, &e.CreatedAt, &e.ReadyAt, &e.ExpiresAt, &e.Reason); err != nil {
		return nil, err
	}
	return &e, nil
}

func notFoundExport() error { return apperrors.New(apperrors.CodeNotFound, SentenceExportNotFound) }

// exportFolder is a folder of the account as an export names it.
type exportFolder struct {
	ID    string
	Path  string
	Total int
}

// roleTitle is what the six standard folders are called in an export,
// whatever the engine calls them.
var roleTitle = map[string]string{
	"inbox": "Inbox", "sent": "Sent", "drafts": "Drafts", "trash": "Trash", "archive": "Archive", "junk": "Spam",
}

// exportFolders is the folders of an account that an export may take, by
// path. Spam and what is inside it never leave.
func exportFolders(all []mailhost.Folder) []exportFolder {
	byID := map[string]mailhost.Folder{}
	for _, f := range all {
		byID[f.ID] = f
	}
	var out []exportFolder
	for _, f := range all {
		path, junk := "", false
		for cur, depth := f, 0; ; depth++ {
			// A slash in a name would read back as a second folder.
			title := strings.ReplaceAll(cur.Name, "/", "_")
			if t, ok := roleTitle[cur.Role]; ok {
				title = t
			}
			if cur.Role == "junk" {
				junk = true
			}
			if path == "" {
				path = title
			} else {
				path = title + "/" + path
			}
			parent, ok := byID[cur.ParentID]
			if cur.ParentID == "" || !ok || depth > 20 {
				break
			}
			cur = parent
		}
		if !junk {
			out = append(out, exportFolder{ID: f.ID, Path: path, Total: f.TotalEmails})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ExportFolderChoice is a folder a person may download, with how many
// messages it holds.
type ExportFolderChoice struct {
	Path     string `json:"path"`
	Messages int    `json:"messages"`
}

// ExportFolders lists the folders of the caller's own mailbox that a download
// may take, by path: every folder but Spam and what is inside it.
func (s *Service) ExportFolders(ctx context.Context, orgID, callerID uuid.UUID) ([]ExportFolderChoice, error) {
	var engineID string
	err := s.db.QueryRow(ctx, `SELECT engine_id FROM mailboxes
		WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active' AND engine_id IS NOT NULL`,
		orgID, callerID).Scan(&engineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.New(apperrors.CodeNotFound, SentenceNoMailbox)
	}
	if err != nil {
		return nil, err
	}
	all, err := s.engine.Folders(ctx, engineID)
	if err != nil {
		return nil, err
	}
	out := []ExportFolderChoice{}
	for _, f := range exportFolders(all) {
		out = append(out, ExportFolderChoice{Path: f.Path, Messages: f.Total})
	}
	return out, nil
}

// StartExport queues the download of the caller's own mailbox: every folder
// but Spam, or the folders chosen.
func (s *Service) StartExport(ctx context.Context, orgID, callerID uuid.UUID, req ExportRequest) (*Export, error) {
	var mailboxID uuid.UUID
	var engineID string
	err := s.db.QueryRow(ctx, `SELECT id, engine_id FROM mailboxes
		WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active' AND engine_id IS NOT NULL`,
		orgID, callerID).Scan(&mailboxID, &engineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.New(apperrors.CodeNotFound, SentenceNoMailbox)
	}
	if err != nil {
		return nil, err
	}
	var chosen []string
	if len(req.Folders) > 0 {
		all, err := s.engine.Folders(ctx, engineID)
		if err != nil {
			return nil, err
		}
		allowed := map[string]bool{}
		for _, f := range exportFolders(all) {
			allowed[f.Path] = true
		}
		seen := map[string]bool{}
		for _, name := range req.Folders {
			name = strings.Trim(strings.TrimSpace(name), "/")
			if !allowed[name] {
				return nil, bad(SentenceExportFolder(name))
			}
			if !seen[name] {
				seen[name] = true
				chosen = append(chosen, name)
			}
		}
	}
	var busy bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail_exports
		WHERE requested_by = $1 AND kind = 'own' AND state IN ('queued', 'running'))`, callerID).Scan(&busy); err != nil {
		return nil, err
	}
	if busy {
		return nil, bad(SentenceExportBusy)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// A new download replaces the last one: a person keeps one file.
	replaced, err := s.replaceOwnExports(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	ex, err := scanExport(tx.QueryRow(ctx, `INSERT INTO mail_exports (org_id, requested_by, kind, mailbox_ids, folders, created_at)
		VALUES ($1, $2, 'own', $3, $4, $5) RETURNING `+exportColumns, orgID, callerID, []uuid.UUID{mailboxID}, chosen, s.Now()))
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, bad(SentenceExportBusy)
	}
	if err != nil {
		return nil, err
	}
	id := ex.ID
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.exported", ResourceType: "mail",
		ResourceID: &id, New: map[string]any{"exportId": ex.ID, "kind": ExportKindOwn, "mailboxId": mailboxID, "folders": chosen}}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	for _, key := range replaced {
		s.deleteFile(ctx, key)
	}
	s.nudgeExport()
	return ex, nil
}

// replaceOwnExports marks the caller's earlier downloads deleted and answers
// the files that are to go.
func (s *Service) replaceOwnExports(ctx context.Context, tx pgx.Tx, callerID uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH old AS (
			SELECT id, object_key FROM mail_exports
			WHERE requested_by = $1 AND kind = 'own' AND state IN ('ready', 'failed') FOR UPDATE)
		UPDATE mail_exports x SET state = 'deleted', deleted_at = $2, object_key = NULL, lease_until = NULL
		FROM old WHERE x.id = old.id RETURNING old.object_key`, callerID, s.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key *string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if key != nil {
			keys = append(keys, *key)
		}
	}
	return keys, rows.Err()
}

// deleteFile removes a file of the bucket, and says in the log when it
// cannot.
func (s *Service) deleteFile(ctx context.Context, key string) {
	if s.exports == nil {
		return
	}
	if err := s.exports.DeleteStored(ctx, key); err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("mail export: could not delete the file")
	}
}

func (s *Service) nudgeExport() {
	select {
	case s.exportWake <- struct{}{}:
	default:
	}
}

// Exports lists the caller's exports that are not deleted, newest first.
func (s *Service) Exports(ctx context.Context, orgID, callerID uuid.UUID) ([]Export, error) {
	rows, err := s.db.Query(ctx, `SELECT `+exportColumns+` FROM mail_exports
		WHERE org_id = $1 AND requested_by = $2 AND state <> 'deleted' ORDER BY created_at DESC LIMIT $3`, orgID, callerID, exportsListed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Export{}
	for rows.Next() {
		e, err := scanExport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Kind != ExportKindOwn {
			if out[i].People, err = s.exportPeople(ctx, out[i].ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// GetExport is one of the caller's exports; anybody else's is not found.
func (s *Service) GetExport(ctx context.Context, orgID, callerID, id uuid.UUID) (*Export, error) {
	e, err := scanExport(s.db.QueryRow(ctx, `SELECT `+exportColumns+` FROM mail_exports
		WHERE id = $1 AND org_id = $2 AND requested_by = $3`, id, orgID, callerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFoundExport()
	}
	if err == nil && e.Kind != ExportKindOwn {
		e.People, err = s.exportPeople(ctx, e.ID)
	}
	return e, err
}

// DeleteExport deletes the file now and keeps the row with its size and
// dates.
//
// A holder of mail.access (access) may also delete an administrator's export
// somebody else asked for; a person's own download is only theirs to delete.
func (s *Service) DeleteExport(ctx context.Context, orgID, callerID, id uuid.UUID, access bool) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var key *string
	var kind string
	err = tx.QueryRow(ctx, `UPDATE mail_exports x SET state = 'deleted', deleted_at = $4, object_key = NULL, lease_until = NULL, lease_token = NULL
		FROM mail_exports old WHERE x.id = old.id AND x.id = $1 AND x.org_id = $2 AND x.state <> 'deleted'
		AND (x.requested_by = $3 OR ($5 AND x.kind <> 'own'))
		RETURNING old.object_key, x.kind`, id, orgID, callerID, s.Now(), access).Scan(&key, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFoundExport()
	}
	if err != nil {
		return err
	}
	// Whoever removes an administrator's export is on the record, even when
	// they are not the one who asked for it.
	if kind != ExportKindOwn {
		if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: ActionExportDeleted,
			ResourceType: ResourceAccess, ResourceID: &id, New: map[string]any{"exportId": id}}); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if key != nil {
		s.deleteFile(ctx, *key)
	}
	return nil
}

// ExportLink is a link to a ready export that works for ExportLinkExpiry,
// handed out per press of Download to the person who asked, and recorded.
//
// An administrator's export is handed out only while its requester still
// holds mail.access (access), and each press is written to the trail that
// cannot be changed.
func (s *Service) ExportLink(ctx context.Context, orgID, callerID, id uuid.UUID, access bool) (string, error) {
	var key, kind string
	var readyAt time.Time
	var mailboxIDs []uuid.UUID
	err := s.db.QueryRow(ctx, `SELECT object_key, ready_at, kind, mailbox_ids FROM mail_exports
		WHERE id = $1 AND org_id = $2 AND requested_by = $3 AND state = 'ready' AND object_key IS NOT NULL AND expires_at > $4`,
		id, orgID, callerID, s.Now()).Scan(&key, &readyAt, &kind, &mailboxIDs)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && kind == ExportKindOwn && len(mailboxIDs) != 1) {
		return "", notFoundExport()
	}
	if err != nil {
		return "", err
	}
	if kind != ExportKindOwn && !access {
		return "", apperrors.New(apperrors.CodeForbidden, SentenceExportNeedsAccess)
	}
	file, err := s.exportDownloadName(ctx, orgID, callerID, kind, mailboxIDs, readyAt)
	if err != nil {
		return "", notFoundExport()
	}
	link, err := s.exports.PresignExport(ctx, key, file, ExportLinkExpiry)
	if err != nil {
		return "", err
	}
	entry := audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.export_downloaded", ResourceType: "mail",
		ResourceID: &id, New: map[string]any{"exportId": id}}
	if kind != ExportKindOwn {
		entry.Action, entry.ResourceType = ActionExportDownloaded, ResourceAccess
	}
	if err := audit.Write(ctx, s.db, entry); err != nil {
		return "", err
	}
	return link, nil
}

// exportFileName is what a download is saved as: the address and the day it
// was made, "asha@example.com-mail-2026-12-29.zip".
func exportFileName(address string, readyAt time.Time) string {
	return safeComponent(address) + "-mail-" + readyAt.UTC().Format("2006-01-02") + ".zip"
}

// exportRun is an export a worker holds, by the lease it was given: only the
// holder of that lease may renew it or settle the export.
type exportRun struct {
	id, orgID, requester uuid.UUID
	kind                 string
	mailboxIDs           []uuid.UUID
	folders              []string
	lease                time.Time
	token                uuid.UUID
}

// RunExportOnce claims the next export that is queued, or running on a lease
// nobody renewed, and builds it. It answers whether it claimed one.
func (s *Service) RunExportOnce(ctx context.Context) (bool, error) {
	r, err := s.claimExport(ctx)
	if err != nil || r == nil {
		return false, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.keepExportLease(runCtx, cancel, r)
	messages, size, key, err := s.buildExport(runCtx, r)
	return true, s.settleExport(ctx, runCtx, r, key, messages, size, err)
}

func (s *Service) claimExport(ctx context.Context) (*exportRun, error) {
	now := s.Now()
	r := &exportRun{lease: now.Add(leaseFor), token: uuid.New()}
	err := s.db.QueryRow(ctx, `UPDATE mail_exports SET state = 'running', lease_until = $2, lease_token = $3
		WHERE id = (SELECT id FROM mail_exports
			WHERE (state = 'queued' OR (state = 'running' AND lease_until < $1))
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, org_id, requested_by, kind, mailbox_ids, COALESCE(folders, '{}')`, now, r.lease, r.token).
		Scan(&r.id, &r.orgID, &r.requester, &r.kind, &r.mailboxIDs, &r.folders)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// keepExportLease renews the lease until ctx ends, and stops the build when
// the export was deleted, or taken over, meanwhile.
func (s *Service) keepExportLease(ctx context.Context, cancel context.CancelFunc, r *exportRun) {
	t := time.NewTicker(leaseEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET lease_until = $2 WHERE id = $1 AND state = 'running' AND lease_token = $3`,
				r.id, s.Now().Add(leaseFor), r.token)
			if err == nil && tag.RowsAffected() == 0 {
				cancel()
				return
			}
		}
	}
}

// buildExport makes the zip and streams it into the bucket, answering the
// messages in it, its size and its key.
func (s *Service) buildExport(ctx context.Context, r *exportRun) (messages int, size int64, key string, err error) {
	key = fmt.Sprintf("%s%s/%s.zip", ExportKeyPrefix, r.orgID, r.id)
	boxes, err := s.exportSources(ctx, r)
	if err != nil {
		return 0, 0, key, err
	}
	pr, pw := io.Pipe()
	type built struct {
		messages int
		err      error
	}
	done := make(chan built, 1)
	go func() {
		n, err := s.writeExportZip(ctx, boxes, r.folders, pw)
		_ = pw.CloseWithError(err)
		done <- built{n, err}
	}()
	size, putErr := s.exports.PutExport(ctx, key, pr)
	if putErr != nil {
		_ = pr.CloseWithError(putErr)
	} else {
		_ = pr.Close()
	}
	b := <-done
	switch {
	case b.err != nil:
		return 0, 0, key, b.err
	case putErr != nil:
		return 0, 0, key, putErr
	}
	return b.messages, size, key, nil
}

// listFolder is the ids of a folder's messages, oldest first. A folder that
// changes while it is listed (a message deleted or moved shifts the rest) is
// listed again, so none is skipped.
func (s *Service) listFolder(ctx context.Context, engineID string, f exportFolder) ([]string, error) {
	page := s.exportIDPage
	if page <= 0 {
		page = exportIDPageSize
	}
	var ids []string
	for try := 1; ; try++ {
		ids = ids[:0]
		var state string
		var total int
		changed := false
		for position := 0; ; {
			got, n, qs, err := s.engine.ExportIDs(ctx, engineID, f.ID, position, page)
			if err != nil {
				return nil, err
			}
			if position == 0 {
				state, total = qs, n
			} else if qs != state || n != total {
				changed = true
			}
			ids = append(ids, got...)
			position += len(got)
			if s.afterExportIDPage != nil {
				s.afterExportIDPage(f.Path)
			}
			if changed || len(got) == 0 || position >= total {
				break
			}
		}
		if !changed || try >= exportListTries {
			return ids, nil
		}
	}
}

// writeExportZip writes the zip of an account's folders to w: one .mbox per
// folder in order, each message read from the engine as it is written, then
// manifest.json, which needs every offset. It answers how many messages it
// wrote.
func (s *Service) writeExportZip(ctx context.Context, boxes []exportSource, chosen []string, w io.Writer) (int, error) {
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) { return flate.NewWriter(out, flate.BestSpeed) })
	total := 0
	for _, b := range boxes {
		n, err := s.writeMailbox(ctx, zw, b, chosen)
		if err != nil {
			return 0, err
		}
		total += n
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	return total, nil
}

// writeMailbox writes one account's .mbox files and its manifest.json into
// the zip, under its directory (empty for the person's own download), and
// answers how many messages it wrote.
func (s *Service) writeMailbox(ctx context.Context, zw *zip.Writer, box exportSource, chosen []string) (int, error) {
	dir, engineID := box.Dir, box.EngineID
	all, err := s.engine.Folders(ctx, engineID)
	if err != nil {
		return 0, err
	}
	var folders []exportFolder
	if len(chosen) == 0 {
		folders = exportFolders(all)
	} else {
		want := map[string]bool{}
		for _, c := range chosen {
			want[c] = true
		}
		for _, f := range exportFolders(all) {
			if want[f.Path] {
				folders = append(folders, f)
			}
		}
	}
	now := s.Now()
	manifest := Manifest{Version: 1, Mailbox: box.Address, ExportedAt: now.UTC(), Messages: []ManifestMessage{}}
	index := map[string]int{} // engine id -> position in manifest.Messages
	used := map[string]bool{"manifest.json": true}
	for _, f := range folders {
		ids, err := s.listFolder(ctx, engineID, f)
		if err != nil {
			return 0, err
		}
		// A folder with nothing in it has no file: it is made with its
		// first message.
		var name string
		var cw *countWriter
		seen := map[string]bool{}
		for from := 0; from < len(ids); from += exportGetSize {
			batch := ids[from:min(from+exportGetSize, len(ids))]
			emails, err := s.engine.ExportEmails(ctx, engineID, batch)
			if err != nil {
				return 0, err
			}
			byID := make(map[string]mailhost.Email, len(emails))
			for _, em := range emails {
				byID[em.ID] = em
			}
			for _, id := range batch {
				em, ok := byID[id]
				if !ok || seen[id] {
					continue // deleted while the export ran
				}
				seen[id] = true
				blob, err := s.engine.Download(ctx, engineID, em.BlobID, "message.eml", "message/rfc822")
				if errors.Is(err, mailhost.ErrNotFound) {
					continue
				}
				if err != nil {
					return 0, err
				}
				if cw == nil {
					name = uniqueEntryName(f.Path, used)
					ew, err := zw.CreateHeader(&zip.FileHeader{Name: dir + name, Method: zip.Deflate, Modified: now})
					if err != nil {
						_ = blob.Body.Close()
						return 0, err
					}
					cw = &countWriter{w: ew}
				}
				offset := cw.n
				err = writeMboxMessage(cw, em.ReceivedAt, blob.Body)
				_ = blob.Body.Close()
				if err != nil {
					return 0, err
				}
				at, ok := index[em.ID]
				if !ok {
					at = len(manifest.Messages)
					index[em.ID] = at
					manifest.Messages = append(manifest.Messages, ManifestMessage{
						File: name, Offset: offset, MessageID: messageIDOf(em), ReceivedAt: em.ReceivedAt.UTC(), Keywords: keywordList(em.Keywords),
					})
				}
				manifest.Messages[at].Folders = append(manifest.Messages[at].Folders, f.Path)
			}
		}
	}
	if err := writeManifest(zw, dir, manifest, now, s.manifestCap()); err != nil {
		return 0, err
	}
	return len(manifest.Messages), nil
}

// manifestPartName is the zip entry of part n of a manifest.
func manifestPartName(n int) string {
	if n <= 1 {
		return "manifest.json"
	}
	return "manifest-" + strconv.Itoa(n) + ".json"
}

// writeManifest writes the manifest into the zip under dir, in one
// manifest.json when it fits within limit bytes, and otherwise split by
// whole messages into manifest.json, manifest-2.json and on, each within
// limit, so an import reads every part within the same cap. A mailbox too
// large for an import to read back whole is still exported whole: the
// .mbox files are what a person leaving takes.
func writeManifest(zw *zip.Writer, dir string, m Manifest, now time.Time, limit int64) error {
	encoded := make([][]byte, len(m.Messages))
	total := int64(0)
	for i, msg := range m.Messages {
		b, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		encoded[i] = b
		total += int64(len(b)) + 1
	}
	// What a part's own fields take, at their longest: the rest of the
	// limit is for its messages.
	widest, err := json.Marshal(Manifest{Version: m.Version, Mailbox: m.Mailbox, ExportedAt: m.ExportedAt,
		Part: len(encoded) + 1, Parts: len(encoded) + 1})
	if err != nil {
		return err
	}
	budget := limit - int64(len(widest)-len("null}")+len("[]}\n"))
	// Each part's messages, as ranges of encoded.
	var cuts [][2]int
	if total <= budget {
		cuts = [][2]int{{0, len(encoded)}}
	} else {
		from, size := 0, int64(0)
		for i, b := range encoded {
			n := int64(len(b)) + 1
			if i > from && size+n > budget {
				cuts = append(cuts, [2]int{from, i})
				from, size = i, 0
			}
			size += n
		}
		cuts = append(cuts, [2]int{from, len(encoded)})
	}
	for k, c := range cuts {
		head := Manifest{Version: m.Version, Mailbox: m.Mailbox, ExportedAt: m.ExportedAt}
		if len(cuts) > 1 {
			head.Part, head.Parts = k+1, len(cuts)
		}
		h, err := json.Marshal(head)
		if err != nil {
			return err
		}
		// The head ends `"messages":null}`: the part's messages go in its place.
		h = bytes.TrimSuffix(h, []byte(`null}`))
		w, err := zw.CreateHeader(&zip.FileHeader{Name: dir + manifestPartName(k+1), Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		buf.Write(h)
		buf.WriteByte('[')
		for i := c[0]; i < c[1]; i++ {
			if i > c[0] {
				buf.WriteByte(',')
			}
			buf.Write(encoded[i])
		}
		buf.WriteString("]}\n")
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

func messageIDOf(e mailhost.Email) string {
	if len(e.MessageID) == 0 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(e.MessageID[0]), "<>")
}

// derivedKeywords are the keywords the engine sets itself from a message's
// content; they are not flags anybody chose, and the engine makes them again
// wherever the message is read back.
var derivedKeywords = map[string]bool{"$hasattachment": true, "$hasnoattachment": true}

func keywordList(m map[string]bool) []string {
	out := []string{}
	for k, on := range m {
		if on && !derivedKeywords[strings.ToLower(k)] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// settleExport records how a build ended. A build stopped by a restart or by
// Delete is not a failure: the first is picked up again after its lease, the
// second has nothing left to say. A worker whose lease lapsed and was taken
// over settles nothing and touches no file, which now belong to the other.
func (s *Service) settleExport(ctx, runCtx context.Context, r *exportRun, key string, messages int, size int64, buildErr error) error {
	bg := context.WithoutCancel(ctx)
	if buildErr != nil {
		if ctx.Err() != nil || runCtx.Err() != nil {
			s.dropFileIfDeleted(bg, r, key)
			return nil
		}
		s.logger.Warn().Err(buildErr).Str("export", r.id.String()).Msg("mail export: building failed")
		tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET state = 'failed', state_reason = $2, lease_until = NULL, lease_token = NULL
			WHERE id = $1 AND state = 'running' AND lease_token = $3`, r.id, SentenceExportFailed, r.token)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			s.deleteFile(bg, key)
			s.exportProgressed(r, ExportFailed, 0, 0)
			s.notifyExport(ctx, r, exportWords(r.kind).failed, SentenceExportFailed)
			return nil
		}
		s.dropFileIfDeleted(bg, r, key)
		return nil
	}
	now := s.Now()
	tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET state = 'ready', object_key = $2, size = $3, messages = $4, ready_at = $5, expires_at = $6,
			lease_until = NULL, lease_token = NULL, state_reason = NULL
		WHERE id = $1 AND state = 'running' AND lease_token = $7`, r.id, key, size, messages, now, now.Add(ExportRetention), r.token)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		s.dropFileIfDeleted(bg, r, key)
		return nil
	}
	s.exportProgressed(r, ExportReady, messages, size)
	s.notifyExport(ctx, r, exportWords(r.kind).ready, fmt.Sprintf("%d messages are ready to download for 7 days.", messages))
	return nil
}

// dropFileIfDeleted removes the file of a build whose export was deleted
// meanwhile: it has no row to belong to. A file of an export another worker
// now holds is left alone.
func (s *Service) dropFileIfDeleted(ctx context.Context, r *exportRun, key string) {
	var state string
	if err := s.db.QueryRow(ctx, `SELECT state FROM mail_exports WHERE id = $1`, r.id).Scan(&state); err != nil || state == ExportDeleted {
		s.deleteFile(ctx, key)
	}
}

func (s *Service) exportProgressed(r *exportRun, state string, messages int, size int64) {
	if s.hub == nil {
		return
	}
	s.hub.BroadcastToUser(r.requester.String(), protocol.NewMessage(EventExport, ExportPayload{ID: r.id, State: state, Messages: messages, Size: size}))
}

// exportWords are the titles of the notifications about an export: a person's
// own download, or an administrator's export of other people's mail.
func exportWords(kind string) struct{ ready, failed string } {
	if kind == ExportKindOwn {
		return struct{ ready, failed string }{"Your mail download is ready", "Your mail could not be put together"}
	}
	return struct{ ready, failed string }{"Your export is ready", "Your export could not be put together"}
}

// notifyExport tells the requester how their export ended.
func (s *Service) notifyExport(ctx context.Context, r *exportRun, title, body string) {
	if s.notes == nil {
		return
	}
	if err := s.notes.Notify(ctx, r.orgID, r.requester, SentenceNotifyExport, title, body, map[string]any{"exportId": r.id}); err != nil {
		s.logger.Warn().Err(err).Msg("mail export: could not notify the person")
	}
}

// sweepExports deletes the file of every export whose 7 days are over; its
// row stays with its size and dates.
func (s *Service) sweepExports(ctx context.Context) error {
	if s.exports == nil {
		return nil
	}
	now := s.Now()
	// What a build killed halfway left in the bucket.
	abortErr := s.exports.AbortIncompleteExports(ctx, ExportKeyPrefix, now.Add(-exportUploadsStale))
	if abortErr != nil {
		s.logger.Warn().Err(abortErr).Msg("mail export: could not clear unfinished uploads")
	}
	rows, err := s.db.Query(ctx, `SELECT id, object_key FROM mail_exports
		WHERE state = 'ready' AND object_key IS NOT NULL AND expires_at <= $1`, now)
	if err != nil {
		return err
	}
	type due struct {
		id  uuid.UUID
		key string
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.key); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range list {
		if err := s.exports.DeleteStored(ctx, d.key); err != nil {
			s.logger.Warn().Err(err).Str("object", d.key).Msg("mail export: could not delete an expired file")
			continue
		}
		if _, err := s.db.Exec(ctx, `UPDATE mail_exports SET state = 'deleted', deleted_at = $2, object_key = NULL
			WHERE id = $1 AND state = 'ready'`, d.id, now); err != nil {
			return err
		}
	}
	return nil
}
