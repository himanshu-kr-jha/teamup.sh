package mailimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/ratelimit"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Starting, listing and steering imports.

// StartRequest is POST /api/mail/imports.
type StartRequest struct {
	MailboxID uuid.UUID `json:"mailboxId"`
	Source    string    `json:"source"`
	// Address is the old address, and the user name on the old server.
	Address  string  `json:"address"`
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Password string  `json:"password"`
	Options  Options `json:"options"`
	// UploadID is a file's finished upload (source "file").
	UploadID uuid.UUID `json:"uploadId"`
	// DryRun signs in and counts, and queues nothing: the start screen's
	// estimate. The answer has no id.
	DryRun bool `json:"dryRun"`
}

// Import is an import as the screens see it; never its password.
type Import struct {
	ID            uuid.UUID  `json:"id"`
	MailboxID     uuid.UUID  `json:"mailboxId"`
	Source        string     `json:"source"`
	SourceAddress string     `json:"sourceAddress"`
	Host          string     `json:"host,omitempty"`
	Port          int        `json:"port,omitempty"`
	Options       Options    `json:"options"`
	State         string     `json:"state"`
	Sentence      string     `json:"sentence"`
	ResumeAt      *time.Time `json:"resumeAt,omitempty"`
	EstimateCount int        `json:"estimateCount"`
	EstimateBytes int64      `json:"estimateBytes"`
	Found         int        `json:"found"`
	Written       int        `json:"written"`
	Duplicates    int        `json:"duplicates"`
	TooLarge      int        `json:"tooLarge"`
	Unreadable    int        `json:"unreadable"`
	BytesWritten  int64      `json:"bytesWritten"`
	CreatedAt     time.Time  `json:"createdAt"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
	CatchUpUntil  *time.Time `json:"catchUpUntil,omitempty"`
	// Mine is whether it is the caller's own mailbox (who sees problems).
	Mine bool `json:"mine"`
	// FreeBytes, on a dry run, is how much more the mailbox may hold; absent
	// when it has no limit.
	FreeBytes *int64 `json:"freeBytes,omitempty"`
	// Folders are its source folders with their counts (GET one only).
	Folders []FolderReport `json:"folders,omitempty"`

	ownerID   uuid.UUID
	startedBy *uuid.UUID
	hasSecret bool
}

// FolderReport is one source folder of an import's report.
type FolderReport struct {
	Name    string `json:"name"`
	Found   int    `json:"found"`
	Written int    `json:"written"`
}

// Problem is a message an import did not write.
type Problem struct {
	Reason     string     `json:"reason"`
	Folder     string     `json:"folder"`
	ReceivedAt *time.Time `json:"receivedAt,omitempty"`
	Size       int64      `json:"size"`
	Subject    string     `json:"subject"`
}

var errImportNotFound = apperrors.New(apperrors.CodeNotFound, SentenceNotFound)

func bad(msg string) error { return apperrors.New(apperrors.CodeBadRequest, msg) }

// queued is an import ready to be written as a row: what its source gave.
type queued struct {
	source, address, host string
	port                  int
	sealed                []byte
	uploadKey             string
	count                 int
	size                  int64
}

// Start checks the old server (signing in and counting what it holds), or
// takes the uploaded file, and queues the import with that estimate. manage
// says the caller holds mail.manage.
func (s *Service) Start(ctx context.Context, orgID, callerID uuid.UUID, manage bool, req StartRequest) (*Import, error) {
	target, err := s.boxes.OpenForImport(ctx, orgID, callerID, req.MailboxID, manage)
	if err != nil {
		return nil, err
	}
	var q queued
	switch req.Source {
	case SourceFile:
		// The spec's Sources table: a file is the person's, for their own
		// mailbox; mail.manage does not plant one in somebody else's.
		if target.UserID != callerID {
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceFileOwnOnly)
		}
		if s.staging == nil {
			return nil, apperrors.New(apperrors.CodeUnavailable, SentenceFilesOff)
		}
		if req.UploadID == uuid.Nil {
			return nil, bad(SentenceNeedsUpload)
		}
		if req.DryRun {
			// A dry run counts an old server's mail; a file is counted as
			// it is read, so nothing is queued here.
			return nil, bad(SentenceSourceLater)
		}
	case SourceIMAP, SourceGmailPassword:
		req.Address = strings.TrimSpace(req.Address)
		// Every start signs in, so it is a password check: limited per person
		// and per old address, dry runs included.
		if s.limiter != nil {
			if ok, _ := s.limiter.Allow(ctx, "mail.import.start", callerID.String(), startLimit); !ok {
				return nil, apperrors.New(apperrors.CodeRateLimited, SentenceStartLimited)
			}
			if ok, _ := s.limiter.Allow(ctx, "mail.import.address", windowKey(req.Address), startLimit); !ok {
				return nil, apperrors.New(apperrors.CodeRateLimited, SentenceStartLimited)
			}
		}
		var count int
		var size int64
		if req.Source == SourceIMAP {
			count, size, err = s.startIMAP(ctx, &req)
		} else {
			count, size, err = s.startGmail(ctx, &req)
		}
		if err != nil {
			return nil, err
		}
		if req.DryRun {
			// Who signed in to which old address is kept, as a start is.
			if err := audit.Write(ctx, s.db, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_counted", ResourceType: "mail",
				New: map[string]any{"mailboxId": target.ID, "source": req.Source, "sourceAddress": req.Address, "host": req.Host}}); err != nil {
				return nil, err
			}
			im := &Import{MailboxID: target.ID, Source: req.Source, SourceAddress: req.Address, Host: req.Host, Port: req.Port,
				Options: req.Options, EstimateCount: count, EstimateBytes: size, CreatedAt: s.Now(), Mine: target.UserID == callerID}
			if im.FreeBytes, err = s.freeBytes(ctx, orgID, target.UserID); err != nil {
				return nil, err
			}
			return im, nil
		}
		sealed, err := s.secrets.Seal(secret{Password: req.Password})
		if err != nil {
			return nil, err
		}
		q = queued{source: req.Source, address: req.Address, host: req.Host, port: req.Port, sealed: sealed, count: count, size: size}
	default:
		return nil, bad(SentenceSourceLater)
	}
	opts, _ := json.Marshal(req.Options)
	var id uuid.UUID
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if req.Source == SourceFile {
		// Claimed in the transaction that makes the import: if the import is
		// never made, the upload row is still there for the sweep.
		if q, err = s.takeFile(ctx, tx, orgID, callerID, req); err != nil {
			return nil, err
		}
	}
	var estCount *int
	if q.source != SourceFile {
		estCount = &q.count
	}
	if err := tx.QueryRow(ctx, `INSERT INTO mail_imports (org_id, mailbox_id, started_by, source, source_address, imap_host, imap_port,
			secret, upload_key, options, estimate_count, estimate_bytes, created_at)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, 0), $8, NULLIF($9, ''), $10, $11, $12, $13) RETURNING id`,
		orgID, target.ID, callerID, q.source, q.address, q.host, q.port, q.sealed, q.uploadKey, opts, estCount, q.size, s.Now()).Scan(&id); err != nil {
		return nil, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_started", ResourceType: "mail",
		ResourceID: &id, New: map[string]any{"importId": id, "mailboxId": target.ID, "source": q.source, "sourceAddress": q.address}}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if target.UserID != callerID && s.notes != nil {
		who := s.ownerName(ctx, &run{ownerID: callerID})
		if err := s.notes.Notify(ctx, orgID, target.UserID, SentenceNotifyKind, "Your old mail is being copied into TeamUp",
			fmt.Sprintf("%s started copying the mail of %s into your mailbox.", who, q.address), map[string]any{"importId": id}); err != nil {
			s.logger.Warn().Err(err).Msg("mail import: could not tell the person")
		}
	}
	s.nudge()
	return s.get(ctx, orgID, callerID, manage, id, false)
}

// takeFile takes the person's finished upload for an import, in the
// import's transaction; the estimate is the file's own size.
func (s *Service) takeFile(ctx context.Context, tx files.RowQuerier, orgID, callerID uuid.UUID, req StartRequest) (queued, error) {
	f, err := s.staging.ClaimMailImportUpload(ctx, tx, orgID, callerID, req.UploadID)
	if err != nil {
		return queued{}, err
	}
	return queued{source: SourceFile, address: cut(f.Filename, 255), uploadKey: f.Key, size: f.Size}, nil
}

// dropStaged deletes an import's staged file and forgets its key. A file
// storage would not delete is left named, for the sweep to try again.
func (s *Service) dropStaged(ctx context.Context, id uuid.UUID) {
	if s.staging == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var key *string
	if err := s.db.QueryRow(ctx, `SELECT upload_key FROM mail_imports WHERE id = $1`, id).Scan(&key); err != nil || key == nil {
		return
	}
	if err := s.staging.DeleteStored(ctx, *key); err != nil {
		s.logger.Warn().Err(err).Str("import", id.String()).Msg("mail import: could not delete the staged file; the sweep will try again")
		return
	}
	if _, err := s.db.Exec(ctx, `UPDATE mail_imports SET upload_key = NULL WHERE id = $1`, id); err != nil {
		s.logger.Warn().Err(err).Msg("mail import: could not forget the staged file")
	}
}

// StartFileUpload starts the resumable upload of a file to bring in.
func (s *Service) StartFileUpload(ctx context.Context, orgID, callerID uuid.UUID, filename string, size int64) (*files.MultipartUpload, error) {
	if s.staging == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, SentenceFilesOff)
	}
	if strings.TrimSpace(filename) == "" || len(filename) > 255 {
		return nil, bad("Choose the file to bring in.")
	}
	return s.staging.StartMailImportUpload(ctx, orgID, callerID, filename, size)
}

// FinishFileUpload puts a file's parts together.
func (s *Service) FinishFileUpload(ctx context.Context, orgID, callerID, id uuid.UUID) (*files.MailImportFile, error) {
	if s.staging == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, SentenceFilesOff)
	}
	return s.staging.CompleteMailImportUpload(ctx, orgID, callerID, id)
}

// startLimit is how many sign-ins the start screen makes in an hour, per
// person and per old address.
var startLimit = ratelimit.Limit{N: 10, Per: time.Hour}

// freeBytes is how much more a person may store, nil for no limit.
func (s *Service) freeBytes(ctx context.Context, orgID, userID uuid.UUID) (*int64, error) {
	if s.room == nil {
		return nil, nil
	}
	me, err := s.room.Me(ctx, orgID, userID)
	if err != nil || me.QuotaBytes == nil {
		return nil, err
	}
	free := max(*me.QuotaBytes-me.UsedBytes, 0)
	return &free, nil
}

// refusal turns a connection's failure into the 400 the start screen shows.
func refusal(err error) error {
	var se *sourceError
	if errors.As(err, &se) {
		return bad(se.sentence)
	}
	var de *dialError
	if errors.As(err, &de) {
		return bad(de.sentence)
	}
	return err
}

const importColumns = `i.id, i.mailbox_id, i.source, COALESCE(i.source_address, ''), COALESCE(i.imap_host, ''), COALESCE(i.imap_port, 0),
	i.options, i.state, COALESCE(i.state_reason, ''), i.resume_at, COALESCE(i.estimate_count, 0), COALESCE(i.estimate_bytes, 0),
	i.found, i.written, i.duplicates, i.too_large, i.unreadable, i.bytes_written, i.created_at, i.started_at, i.finished_at,
	i.catch_up_until, mb.user_id, i.started_by, i.secret IS NOT NULL`

func scanImport(row pgx.Row, callerID uuid.UUID) (*Import, error) {
	var im Import
	var opts []byte
	var owner *uuid.UUID
	if err := row.Scan(&im.ID, &im.MailboxID, &im.Source, &im.SourceAddress, &im.Host, &im.Port, &opts, &im.State, &im.Sentence,
		&im.ResumeAt, &im.EstimateCount, &im.EstimateBytes, &im.Found, &im.Written, &im.Duplicates, &im.TooLarge, &im.Unreadable,
		&im.BytesWritten, &im.CreatedAt, &im.StartedAt, &im.FinishedAt, &im.CatchUpUntil, &owner, &im.startedBy, &im.hasSecret); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(opts, &im.Options)
	if owner != nil {
		im.ownerID = *owner
	}
	im.Mine = im.ownerID == callerID
	im.Sentence = sentenceOf(&im)
	return &im, nil
}

// sentenceOf is the state's sentence (the test contract's "Import states and
// their sentences").
func sentenceOf(im *Import) string {
	switch im.State {
	case StateQueued:
		return SentenceQueued
	case StateRunning:
		of := max(im.Found, im.EstimateCount)
		return fmt.Sprintf("Copying, %d of %d", im.Written, of)
	case StateDone:
		return doneSentence(im.TooLarge + im.Unreadable)
	case StateCancelled:
		return fmt.Sprintf("Cancelled, %d messages copied", im.Written)
	}
	return im.Sentence
}

// visible is the SQL condition for imports caller $2 may see in
// organization $1 ($3: they hold mail.manage).
const visible = `i.org_id = $1 AND ($3::bool OR mb.user_id = $2 OR i.started_by = $2)`

// get is one import the caller may see; withFolders adds its report.
func (s *Service) get(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID, withFolders bool) (*Import, error) {
	im, err := scanImport(s.db.QueryRow(ctx, `SELECT `+importColumns+` FROM mail_imports i JOIN mailboxes mb ON mb.id = i.mailbox_id
		WHERE `+visible+` AND i.id = $4`, orgID, callerID, manage, id), callerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errImportNotFound
	}
	if err != nil || !withFolders {
		return im, err
	}
	rows, err := s.db.Query(ctx, `SELECT source_name, found, written FROM mail_import_folders WHERE import_id = $1 ORDER BY source_name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	im.Folders = []FolderReport{}
	for rows.Next() {
		var f FolderReport
		if err := rows.Scan(&f.Name, &f.Found, &f.Written); err != nil {
			return nil, err
		}
		im.Folders = append(im.Folders, f)
	}
	return im, rows.Err()
}

// Get is one import with its folders.
func (s *Service) Get(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID) (*Import, error) {
	return s.get(ctx, orgID, callerID, manage, id, true)
}

// List is the imports the caller may see, newest first: into their own
// mailbox and those they started; with mail.manage, every one of the
// organization.
func (s *Service) List(ctx context.Context, orgID, callerID uuid.UUID, manage bool) ([]*Import, error) {
	rows, err := s.db.Query(ctx, `SELECT `+importColumns+` FROM mail_imports i JOIN mailboxes mb ON mb.id = i.mailbox_id
		WHERE `+visible+` ORDER BY i.created_at DESC LIMIT 200`, orgID, callerID, manage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Import{}
	for rows.Next() {
		im, err := scanImport(rows, callerID)
		if err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, rows.Err()
}

// Problems is the list of messages an import did not write, for the
// mailbox's own person only.
func (s *Service) Problems(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID) ([]Problem, error) {
	im, err := s.get(ctx, orgID, callerID, manage, id, false)
	if err != nil {
		return nil, err
	}
	if !im.Mine {
		return nil, errImportNotFound
	}
	rows, err := s.db.Query(ctx, `SELECT reason, folder, received_at, COALESCE(size, 0), COALESCE(subject, '')
		FROM mail_import_problems WHERE import_id = $1 ORDER BY created_at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Problem{}
	for rows.Next() {
		var p Problem
		if err := rows.Scan(&p.Reason, &p.Folder, &p.ReceivedAt, &p.Size, &p.Subject); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Cancel stops an import at its next message; what was written stays, and
// its password is deleted.
func (s *Service) Cancel(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID) (*Import, error) {
	im, err := s.get(ctx, orgID, callerID, manage, id, false)
	if err != nil {
		return nil, err
	}
	tag, err := s.db.Exec(ctx, `UPDATE mail_imports SET state = 'cancelled', secret = NULL, lease_until = NULL, resume_at = NULL,
		finished_at = $2, state_reason = NULL WHERE id = $1 AND state IN ('queued', 'running', 'paused', 'needs_you', 'failed')`, id, s.Now())
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, apperrors.New(apperrors.CodeConflict, "That import has already ended.")
	}
	if err := audit.Write(ctx, s.db, audit.Entry{OrgID: orgID, ActorID: callerID, Action: "mail.import_cancelled", ResourceType: "mail",
		ResourceID: &id, New: map[string]any{"importId": id}}); err != nil {
		return nil, err
	}
	s.dropStaged(ctx, id)
	s.progressed(&run{id: id, ownerID: im.ownerID, startedBy: im.startedBy}, true)
	return s.get(ctx, orgID, callerID, manage, id, false)
}

// Resume carries on an import that is paused, needs somebody or failed,
// with a new password when one is given.
func (s *Service) Resume(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID, password string) (*Import, error) {
	im, err := s.get(ctx, orgID, callerID, manage, id, false)
	if err != nil {
		return nil, err
	}
	var sealed []byte
	if im.Source == SourceGmailPassword {
		password = gmailPassword(password)
		if !gmPlain(password) {
			return nil, bad(SentenceBadCharacters)
		}
	}
	if password != "" {
		var err error
		if sealed, err = s.secrets.Seal(secret{Password: password}); err != nil {
			return nil, err
		}
	}
	tag, err := s.db.Exec(ctx, `UPDATE mail_imports SET state = 'queued', state_reason = NULL, resume_at = NULL, failures = 0,
		secret = COALESCE($2, secret) WHERE id = $1 AND state IN ('paused', 'needs_you', 'failed')`, id, sealed)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, apperrors.New(apperrors.CodeConflict, "That import is not waiting to be resumed.")
	}
	s.nudge()
	return s.get(ctx, orgID, callerID, manage, id, false)
}

// CatchUp reads a done import's source again from its cursors, for the mail
// that arrived at the old side since; offered for 30 days after it is done.
func (s *Service) CatchUp(ctx context.Context, orgID, callerID uuid.UUID, manage bool, id uuid.UUID) (*Import, error) {
	im, err := s.get(ctx, orgID, callerID, manage, id, false)
	if err != nil {
		return nil, err
	}
	if im.State != StateDone {
		return nil, apperrors.New(apperrors.CodeConflict, "Catch up is offered once the copy is done.")
	}
	if im.CatchUpUntil == nil || s.Now().After(*im.CatchUpUntil) || !im.hasSecret {
		return nil, apperrors.New(apperrors.CodeConflict, SentenceCatchUpClosed)
	}
	if _, err := s.db.Exec(ctx, `UPDATE mail_imports SET state = 'queued', state_reason = NULL, failures = 0 WHERE id = $1 AND state = 'done'`, id); err != nil {
		return nil, err
	}
	s.nudge()
	return s.get(ctx, orgID, callerID, manage, id, false)
}

// startIMAP checks the old IMAP server (signing in and counting what it
// holds) and answers its estimate.
func (s *Service) startIMAP(ctx context.Context, req *StartRequest) (int, int64, error) {
	req.Host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(req.Host), "."))
	if req.Port == 0 {
		req.Port = 993
	}
	switch {
	case req.Address == "" || len(req.Address) > 255:
		return 0, 0, bad("Type the old address.")
	case req.Host == "" || len(req.Host) > 255 || strings.ContainsAny(req.Host, " /:@"):
		return 0, 0, bad("Type the old mail server's name, such as imap.example.com.")
	case req.Port < 1 || req.Port > 65535:
		return 0, 0, bad("Type the old mail server's port, usually 993.")
	case req.Password == "":
		return 0, 0, bad("Type the password of the old address.")
	}
	c, err := s.dialIMAP(ctx, req.Host, req.Port, req.Address, req.Password)
	if err != nil {
		return 0, 0, refusal(err)
	}
	folders, err := c.plan(ctx, req.Options)
	if err != nil {
		c.close()
		return 0, 0, bad(SentenceUnreachable(req.Host, req.Port))
	}
	count, size, err := c.estimate(ctx, folders)
	c.close()
	if err != nil {
		return 0, 0, bad(SentenceUnreachable(req.Host, req.Port))
	}
	return count, size, nil
}

// startGmail checks the app password against Gmail and answers its estimate.
// Gmail is always imap.gmail.com, so the request's server and port are
// ignored.
func (s *Service) startGmail(ctx context.Context, req *StartRequest) (int, int64, error) {
	req.Host, req.Port = GmailHost, GmailPort
	req.Password = gmailPassword(req.Password)
	switch {
	case !strings.Contains(req.Address, "@") || len(req.Address) > 255:
		return 0, 0, bad("Type the old Gmail address, such as name@gmail.com.")
	case req.Password == "":
		return 0, 0, bad("Type the app password Google made for you.")
	case !gmPlain(req.Address) || !gmPlain(req.Password):
		// Both go into the LOGIN line itself.
		return 0, 0, bad(SentenceBadCharacters)
	}
	c, err := s.dialGmail(ctx, req.Address, req.Password)
	var no *gmNo
	if errors.As(err, &no) && no.limitAnswer() {
		return 0, 0, bad(SentenceGoogleLimitUsed)
	}
	if err != nil {
		return 0, 0, refusal(err)
	}
	defer c.close()
	src, err := c.plan(req.Options)
	if err != nil {
		return 0, 0, refusal(err)
	}
	count, size, err := c.estimate(src)
	if err != nil {
		return 0, 0, bad(SentenceUnreachable(GmailHost, GmailPort))
	}
	return count, size, nil
}

// gmailPassword is an app password without the spaces Google shows it with.
func gmailPassword(p string) string {
	return strings.Join(strings.Fields(p), "")
}
