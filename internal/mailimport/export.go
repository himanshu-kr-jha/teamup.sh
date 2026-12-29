package mailimport

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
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
	// exportPageSize is how many messages are asked of the engine at once.
	exportPageSize = 200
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
// dates, for each message once however many folders it is in.
type Manifest struct {
	Version  int               `json:"version"`
	Messages []ManifestMessage `json:"messages"`
}

// ManifestMessage is one message of the manifest.
type ManifestMessage struct {
	// MessageID is the Message-ID header without its angle brackets.
	MessageID  string             `json:"messageId"`
	ReceivedAt time.Time          `json:"receivedAt"`
	Keywords   []string           `json:"keywords"`
	Locations  []ManifestLocation `json:"locations"`
}

// ManifestLocation is where a message is written: the folder it is in, the
// zip entry of that folder and the offset of its "From " line in it.
type ManifestLocation struct {
	Folder string `json:"folder"`
	File   string `json:"file"`
	Offset int64  `json:"offset"`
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
	ID   string
	Path string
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
			title := cur.Name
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
			out = append(out, exportFolder{ID: f.ID, Path: path})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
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
	s.nudgeExport()
	return ex, nil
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
	var key *string
	err := s.db.QueryRow(ctx, `UPDATE mail_exports x SET state = 'deleted', deleted_at = $4, object_key = NULL, lease_until = NULL
		FROM mail_exports old WHERE x.id = old.id AND x.id = $1 AND x.org_id = $2 AND x.state <> 'deleted'
		AND (x.requested_by = $3 OR ($5 AND x.kind <> 'own'))
		RETURNING old.object_key`, id, orgID, callerID, s.Now(), access).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFoundExport()
	}
	if err != nil {
		return err
	}
	if key != nil && s.exports != nil {
		if err := s.exports.DeleteStored(ctx, *key); err != nil {
			s.logger.Warn().Err(err).Str("object", *key).Msg("mail export: could not delete the file")
		}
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
	err := s.db.QueryRow(ctx, `SELECT object_key, ready_at, kind FROM mail_exports
		WHERE id = $1 AND org_id = $2 AND requested_by = $3 AND state = 'ready' AND object_key IS NOT NULL AND expires_at > $4`,
		id, orgID, callerID, s.Now()).Scan(&key, &readyAt, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", notFoundExport()
	}
	if err != nil {
		return "", err
	}
	if kind != ExportKindOwn && !access {
		return "", apperrors.New(apperrors.CodeForbidden, SentenceExportNeedsAccess)
	}
	link, err := s.exports.PresignExport(ctx, key, "teamup-mail-"+readyAt.UTC().Format("2006-01-02")+".zip", ExportLinkExpiry)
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

// exportRun is an export a worker holds.
type exportRun struct {
	id, orgID, requester uuid.UUID
	kind                 string
	mailboxIDs           []uuid.UUID
	folders              []string
	lease                time.Time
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
	r := &exportRun{lease: now.Add(leaseFor)}
	err := s.db.QueryRow(ctx, `UPDATE mail_exports SET state = 'running', lease_until = $2
		WHERE id = (SELECT id FROM mail_exports
			WHERE (state = 'queued' OR (state = 'running' AND lease_until < $1))
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, org_id, requested_by, kind, mailbox_ids, COALESCE(folders, '{}')`, now, r.lease).
		Scan(&r.id, &r.orgID, &r.requester, &r.kind, &r.mailboxIDs, &r.folders)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// keepExportLease renews the lease until ctx ends, and stops the build when
// the export was deleted meanwhile.
func (s *Service) keepExportLease(ctx context.Context, cancel context.CancelFunc, r *exportRun) {
	t := time.NewTicker(leaseEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET lease_until = $2 WHERE id = $1 AND state = 'running'`, r.id, s.Now().Add(leaseFor))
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

// writeExportZip writes the zip of an account's folders to w: one .mbox per
// folder in order, each message read from the engine as it is written, then
// manifest.json, which needs every offset. It answers how many messages it
// wrote.
func (s *Service) writeExportZip(ctx context.Context, boxes []exportSource, chosen []string, w io.Writer) (int, error) {
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) { return flate.NewWriter(out, flate.BestSpeed) })
	total := 0
	for _, b := range boxes {
		n, err := s.writeMailbox(ctx, zw, b.Dir, b.EngineID, chosen)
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
// the zip, under dir (empty for the person's own download), and answers how
// many messages it wrote.
func (s *Service) writeMailbox(ctx context.Context, zw *zip.Writer, dir, engineID string, chosen []string) (int, error) {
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
	manifest := Manifest{Version: 1, Messages: []ManifestMessage{}}
	index := map[string]int{} // engine id -> position in manifest.Messages
	used := map[string]bool{"manifest.json": true}
	now := s.Now()
	for _, f := range folders {
		// A folder with nothing in it has no file: it is made with its
		// first message.
		var name string
		var cw *countWriter
		seen := map[string]bool{}
		for position := 0; ; {
			page, total, err := s.engine.ExportPage(ctx, engineID, f.ID, position, exportPageSize)
			if err != nil {
				return 0, err
			}
			if len(page) == 0 {
				break
			}
			position += len(page)
			for _, em := range page {
				if seen[em.ID] {
					continue
				}
				seen[em.ID] = true
				blob, err := s.engine.Download(ctx, engineID, em.BlobID, "message.eml", "message/rfc822")
				if errors.Is(err, mailhost.ErrNotFound) {
					continue // deleted while the export ran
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
						MessageID: messageIDOf(em), ReceivedAt: em.ReceivedAt.UTC(), Keywords: keywordList(em.Keywords),
					})
				}
				manifest.Messages[at].Locations = append(manifest.Messages[at].Locations, ManifestLocation{Folder: f.Path, File: name, Offset: offset})
			}
			if position >= total {
				break
			}
		}
	}
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: dir + "manifest.json", Method: zip.Deflate, Modified: now})
	if err != nil {
		return 0, err
	}
	if err := json.NewEncoder(mw).Encode(manifest); err != nil {
		return 0, err
	}
	return len(manifest.Messages), nil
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
// second has nothing left to say.
func (s *Service) settleExport(ctx, runCtx context.Context, r *exportRun, key string, messages int, size int64, buildErr error) error {
	if buildErr != nil {
		_ = s.exports.DeleteStored(context.WithoutCancel(ctx), key)
		if ctx.Err() != nil || runCtx.Err() != nil {
			return nil
		}
		s.logger.Warn().Err(buildErr).Str("export", r.id.String()).Msg("mail export: building failed")
		tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET state = 'failed', state_reason = $2, lease_until = NULL
			WHERE id = $1 AND state = 'running'`, r.id, SentenceExportFailed)
		if err == nil && tag.RowsAffected() > 0 {
			s.exportProgressed(r, ExportFailed, 0, 0)
			s.notifyExport(ctx, r, "Your mail could not be put together", SentenceExportFailed)
		}
		return err
	}
	now := s.Now()
	tag, err := s.db.Exec(ctx, `UPDATE mail_exports SET state = 'ready', object_key = $2, size = $3, messages = $4, ready_at = $5, expires_at = $6,
			lease_until = NULL, state_reason = NULL
		WHERE id = $1 AND state = 'running'`, r.id, key, size, messages, now, now.Add(ExportRetention))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// Deleted while it was being built: the file has no row to belong to.
		return s.exports.DeleteStored(ctx, key)
	}
	s.exportProgressed(r, ExportReady, messages, size)
	s.notifyExport(ctx, r, "Your mail download is ready", fmt.Sprintf("%d messages are ready to download for 7 days.", messages))
	return nil
}

func (s *Service) exportProgressed(r *exportRun, state string, messages int, size int64) {
	if s.hub == nil {
		return
	}
	s.hub.BroadcastToUser(r.requester.String(), protocol.NewMessage(EventExport, ExportPayload{ID: r.id, State: state, Messages: messages, Size: size}))
}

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
