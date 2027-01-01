package calls

// Pictures and files shared in a meeting's chat.
//
// A file goes up before its message is sent: the page asks for somewhere to
// put it (prepare), puts the bytes straight into object storage, and then sends
// the message with the file's id. Sending is when the file is checked: it has
// to be in storage, no larger than the limit, the sender's own, and not sent
// before. A file never sent is thrown away by whoever added it, or swept.
//
// Who may add one is who may write in the chat: anybody in the meeting while it
// is on, guests included. Who may open one is who may read the chat: everybody
// in the meeting while it is on, and afterwards whoever may read the call's
// chat, which guests may not. A file is only ever reached through its own call
// in its own organization, and nobody is ever told where it is kept.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// MeetingFileStore is the object storage a meeting's files live in, as the
// calls service needs it. *files.Service satisfies it.
type MeetingFileStore interface {
	// MeetingFileLimit is the largest file a meeting's chat takes.
	MeetingFileLimit() int64
	// MeetingFileKey is where a new file of a call is kept.
	MeetingFileKey(orgID, callID uuid.UUID, filename string) string
	// PresignMeetingFileUpload is a link to put exactly size bytes at key.
	PresignMeetingFileUpload(ctx context.Context, key string, size int64, contentType string) (url string, headers map[string]string, expiresAt time.Time, err error)
	// StoredSize is how large what is at key really is; an error if nothing is.
	StoredSize(ctx context.Context, key string) (int64, error)
	// CheckStored checks a copy of the staging key under a key nobody was
	// given a URL for, and answers that key and its scan mark. A refused file
	// (files.Refused) is the caller's to throw away; while the scanner does
	// not answer the staging bytes stay for a retry.
	CheckStored(ctx context.Context, f files.Stored) (files.Checked, error)
	// PresignMeetingFileRead is a link to read key for expiry, shown in place
	// when inline and safe to, and otherwise downloaded under filename.
	PresignMeetingFileRead(ctx context.Context, key, filename string, inline bool, expiry time.Duration) (string, error)
	// RemoveStored deletes what is at key.
	RemoveStored(ctx context.Context, key string)
}

// SetMeetingFileStore wires the storage a meeting's files are kept in.
func (s *Service) SetMeetingFileStore(store MeetingFileStore) { s.meetingFiles = store }

const (
	// maxFilesPerChatMessage is the most files one message carries.
	maxFilesPerChatMessage = 10
	// maxUnsentChatFiles is the most files one person may have added to a
	// call's chat and not yet sent.
	maxUnsentChatFiles = 20
	// chatFileLinkFor is how long a link to open a file works. Short, because a
	// guest's access ends with the meeting and a link outlives the asking.
	chatFileLinkFor = 10 * time.Minute
	// maxChatFileName is the longest file name kept, in characters.
	maxChatFileName = 255
)

var (
	// ErrNoMeetingFiles is a server with nowhere to keep files.
	ErrNoMeetingFiles = apperrors.New(apperrors.CodeUnavailable, "Sharing files is not set up on this server.")
	// ErrNoChatFile is a file that is not there for whoever asks: the same
	// answer whether it never existed, is another call's, or is not sent yet.
	ErrNoChatFile = apperrors.New(apperrors.CodeNotFound, "file not found")
	// ErrTooManyUnsentFiles is somebody adding file after file and sending none.
	ErrTooManyUnsentFiles = apperrors.New(apperrors.CodeRateLimited, fmt.Sprintf(
		"you have %d files waiting to be sent; send or remove some first", maxUnsentChatFiles))
	// ErrTooManyChatFiles is a message with more files than one may carry.
	ErrTooManyChatFiles = apperrors.New(apperrors.CodeValidation, fmt.Sprintf(
		"a message can carry at most %d files", maxFilesPerChatMessage))
	// errUnknownChatFile is a file id a message names that is not the sender's
	// to send in this call now.
	errUnknownChatFile = apperrors.New(apperrors.CodeValidation, "one of those files is not there to send; attach it again")
)

// ChatFile is a file in a meeting's chat, as a page is told about it. Where it
// is kept is not part of it.
type ChatFile struct {
	ID          uuid.UUID `json:"id"`
	Filename    string    `json:"filename,omitempty"`
	ContentType string    `json:"contentType,omitempty"`
	SizeBytes   int64     `json:"sizeBytes,omitempty"`
	// Scan is what the virus scanner said of it: clean, too_large or off;
	// absent for a file from before stage 11.
	Scan *string `json:"scan,omitempty"`
	// Removed is a file its sender took away. It keeps its place in its
	// message as {id, removed: true}, with nothing else.
	Removed bool `json:"removed,omitempty"`
}

// PreparedChatFile is where a page puts a new file's bytes.
type PreparedChatFile struct {
	ID        uuid.UUID         `json:"id"`
	UploadURL string            `json:"uploadUrl"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expiresAt"`
	MaxBytes  int64             `json:"maxBytes"`
}

// NewChatFile is a file a page is about to send.
type NewChatFile struct {
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
}

// meetingFileLimit is the largest file the chat takes, or 0 when files cannot
// be shared here at all.
func (s *Service) meetingFileLimit() int64 {
	if s.meetingFiles == nil {
		return 0
	}
	return s.meetingFiles.MeetingFileLimit()
}

// cleanFileName is a file's name as it is kept and shown: a name, not a path.
func cleanFileName(name string) string {
	name = strings.ToValidUTF8(name, "")
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	if utf8.RuneCountInString(name) > maxChatFileName {
		ext := ""
		if i := strings.LastIndex(name, "."); i > 0 && utf8.RuneCountInString(name[i:]) <= 16 {
			ext = name[i:]
		}
		name = truncateRunes(strings.TrimSuffix(name, ext), maxChatFileName-utf8.RuneCountInString(ext)) + ext
	}
	return name
}

// PrepareChatFile is a member in a meeting about to share a file in its chat.
func (s *Service) PrepareChatFile(ctx context.Context, orgID, callID, userID uuid.UUID, file NewChatFile) (*PreparedChatFile, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	may, err := s.MayJoin(ctx, orgID, callID, userID)
	if err != nil {
		return nil, err
	}
	if !may {
		return nil, ErrNoChat
	}
	return s.prepareChatFile(ctx, call, chatSender{userID: &userID}, file)
}

// PrepareGuestChatFile is a guest in a meeting about to share a file in its chat.
func (s *Service) PrepareGuestChatFile(ctx context.Context, token, rejoinKey string, file NewChatFile) (*PreparedChatFile, error) {
	call, guestID, name, err := s.guestInMeeting(ctx, token, rejoinKey)
	if err != nil {
		return nil, err
	}
	return s.prepareChatFile(ctx, call, chatSender{guestID: &guestID, name: name}, file)
}

func (s *Service) prepareChatFile(ctx context.Context, call *CallModel, from chatSender, file NewChatFile) (*PreparedChatFile, error) {
	if call.Status != "active" {
		return nil, ErrCallOver
	}
	if err := s.requireInRoom(ctx, call, from); err != nil {
		return nil, err
	}
	if s.meetingFiles == nil {
		return nil, ErrNoMeetingFiles
	}
	name := cleanFileName(file.Filename)
	if name == "" {
		return nil, apperrors.New(apperrors.CodeValidation, "a file needs a name")
	}
	if file.Size <= 0 {
		return nil, apperrors.New(apperrors.CodeValidation, name+" is empty")
	}
	limit := s.meetingFiles.MeetingFileLimit()
	if file.Size > limit {
		return nil, tooLarge(name, file.Size, limit)
	}
	contentType := truncateRunes(strings.TrimSpace(file.ContentType), 128)
	// A member's file counts against them, a guest's against nobody but the
	// organization's total; refused here, before any bytes move. A member's
	// is checked again with its stored size when it is sent.
	if err := s.checkDeclared(ctx, call.OrgID, from, name, file.Size); err != nil {
		return nil, err
	}

	var waiting int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM call_message_files
		WHERE call_id = $1 AND message_id IS NULL
		  AND (uploaded_by_user = $2 OR uploaded_by_guest = $3)
	`, call.ID, from.userID, from.guestID).Scan(&waiting); err != nil {
		return nil, fmt.Errorf("count unsent files: %w", err)
	}
	if waiting >= maxUnsentChatFiles {
		return nil, ErrTooManyUnsentFiles
	}

	key := s.meetingFiles.MeetingFileKey(call.OrgID, call.ID, name)
	url, headers, expires, err := s.meetingFiles.PresignMeetingFileUpload(ctx, key, file.Size, contentType)
	if err != nil {
		return nil, err
	}
	p := &PreparedChatFile{UploadURL: url, Headers: headers, ExpiresAt: expires, MaxBytes: limit}
	if err := s.db.QueryRow(ctx, `
		INSERT INTO call_message_files (org_id, call_id, uploaded_by_user, uploaded_by_guest, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, call.OrgID, call.ID, from.userID, from.guestID, key, name, contentType, file.Size).Scan(&p.ID); err != nil {
		return nil, fmt.Errorf("keep a new meeting file: %w", err)
	}
	return p, nil
}

// tooLarge is a file over the limit, said in plain words.
func tooLarge(name string, size, limit int64) error {
	return apperrors.New(apperrors.CodeValidation, fmt.Sprintf(
		"%s is %s. Files in a meeting can be up to %s.", name, files.HumanBytes(size), files.HumanBytes(limit)))
}

// requireInRoom refuses somebody allowed in who is not in the room: the chat
// is for the people in it. Without a media server there is nobody to ask, and
// being allowed in stands.
func (s *Service) requireInRoom(ctx context.Context, call *CallModel, from chatSender) error {
	in, err := s.mediaOf().InRoom(ctx, call.RoomName, from.identity())
	switch {
	case errors.Is(err, errNoMedia):
		return nil
	case err != nil:
		return fmt.Errorf("ask the media server who is in the meeting: %w", err)
	case !in:
		return ErrNotInMeeting
	}
	return nil
}

// pendingFile is a file a message is about to carry.
type pendingFile struct {
	ChatFile
	key string
}

// claimChatFiles checks the files a message names: each the sender's own, in
// this call, not sent before, and in storage no larger than the limit. The
// sizes are what storage measured.
func (s *Service) claimChatFiles(ctx context.Context, call *CallModel, from chatSender, ids []string) ([]pendingFile, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > maxFilesPerChatMessage {
		return nil, ErrTooManyChatFiles
	}
	if s.meetingFiles == nil {
		return nil, ErrNoMeetingFiles
	}
	seen := map[uuid.UUID]bool{}
	want := make([]uuid.UUID, 0, len(ids))
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil || seen[id] {
			return nil, errUnknownChatFile
		}
		seen[id] = true
		want = append(want, id)
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, object_key, filename, content_type, scan FROM call_message_files
		WHERE id = ANY($1) AND call_id = $2 AND org_id = $3 AND message_id IS NULL
		  AND (uploaded_by_user = $4 OR uploaded_by_guest = $5)
	`, want, call.ID, call.OrgID, from.userID, from.guestID)
	if err != nil {
		return nil, fmt.Errorf("find files to send: %w", err)
	}
	found := map[uuid.UUID]pendingFile{}
	for rows.Next() {
		var f pendingFile
		if err := rows.Scan(&f.ID, &f.key, &f.Filename, &f.ContentType, &f.Scan); err != nil {
			rows.Close()
			return nil, fmt.Errorf("find files to send: %w", err)
		}
		found[f.ID] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find files to send: %w", err)
	}

	limit := s.meetingFiles.MeetingFileLimit()
	out := make([]pendingFile, 0, len(want))
	for _, id := range want {
		f, ok := found[id]
		if !ok {
			return nil, errUnknownChatFile
		}
		size, err := s.meetingFiles.StoredSize(ctx, f.key)
		if err != nil {
			s.logger.Debug().Err(err).Str("file", f.ID.String()).Msg("a meeting file was sent before it was in storage")
			return nil, apperrors.New(apperrors.CodeValidation, f.Filename+" has not finished uploading; try again in a moment")
		}
		if size > limit {
			// The signed length should have kept it out; if it is here, it does not stay.
			s.discardChatFile(ctx, f.ID, f.key)
			return nil, tooLarge(f.Filename, size, limit)
		}
		// Shown in place only if it really is what its name says, and never
		// carrying a virus; one refused is thrown away, since nobody may ever
		// open it. One the scanner could not look at waits for the next send.
		f.SizeBytes = size
		// Checked already, by a send that did not go through: its row holds
		// the checked copy, which no browser can write to.
		if f.Scan != nil {
			out = append(out, f)
			continue
		}
		checked, err := s.meetingFiles.CheckStored(ctx, files.Stored{
			OrgID: call.OrgID, Key: f.key, Name: f.Filename, Size: size, Outcome: "sent", Source: virusscan.SourceMeeting,
		})
		if err != nil {
			if files.Refused(err) {
				s.discardChatFile(ctx, f.ID, f.key)
			}
			return nil, err
		}
		// The row holds the checked copy from now on, and the staging bytes,
		// which the browser could still write to, go.
		if checked.Key != f.key {
			tag, err := s.db.Exec(ctx, `UPDATE call_message_files SET object_key = $2, scan = $3 WHERE id = $1 AND message_id IS NULL`,
				f.ID, checked.Key, checked.Mark)
			if err != nil {
				s.meetingFiles.RemoveStored(context.WithoutCancel(ctx), checked.Key)
				return nil, fmt.Errorf("keep a checked meeting file: %w", err)
			}
			if tag.RowsAffected() != 1 {
				// Sent from another tab meanwhile, or thrown away: this copy
				// is nobody's.
				s.meetingFiles.RemoveStored(context.WithoutCancel(ctx), checked.Key)
				return nil, errUnknownChatFile
			}
			s.meetingFiles.RemoveStored(context.WithoutCancel(ctx), f.key)
		}
		f.key = checked.Key
		f.Scan = checked.Mark
		out = append(out, f)
	}
	return out, nil
}

// attachChatFiles binds the files to their message, in the order given.
// check, when not nil, is asked about each file before it is bound, inside
// the same transaction, so what was bound before it already counts.
func attachChatFiles(ctx context.Context, tx pgx.Tx, messageID uuid.UUID, fs []pendingFile, check func(pendingFile) error) error {
	for i, f := range fs {
		if check != nil {
			if err := check(f); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `
			UPDATE call_message_files SET message_id = $2, position = $3, size_bytes = $4, scan = $5
			WHERE id = $1 AND message_id IS NULL
		`, f.ID, messageID, i, f.SizeBytes, f.Scan)
		if err != nil {
			return fmt.Errorf("attach a file to its message: %w", err)
		}
		if tag.RowsAffected() != 1 {
			// Sent from another tab at the same moment, or thrown away.
			return errUnknownChatFile
		}
	}
	return nil
}

func (s *Service) discardChatFile(ctx context.Context, id uuid.UUID, key string) {
	if _, err := s.db.Exec(ctx, `DELETE FROM call_message_files WHERE id = $1 AND message_id IS NULL`, id); err != nil {
		s.logger.Warn().Err(err).Str("file", id.String()).Msg("could not forget a meeting file")
		return
	}
	s.meetingFiles.RemoveStored(ctx, key)
}

// filesOf is the files of a call's messages, by message, in the order sent.
func (s *Service) filesOf(ctx context.Context, callID uuid.UUID) (map[uuid.UUID][]ChatFile, error) {
	rows, err := s.db.Query(ctx, `
		SELECT message_id, id, filename, content_type, size_bytes, scan, removed_at IS NOT NULL FROM call_message_files
		WHERE call_id = $1 AND message_id IS NOT NULL
		ORDER BY message_id, position
	`, callID)
	if err != nil {
		return nil, fmt.Errorf("read meeting files: %w", err)
	}
	defer rows.Close()
	out := map[uuid.UUID][]ChatFile{}
	for rows.Next() {
		var msg uuid.UUID
		var f ChatFile
		if err := rows.Scan(&msg, &f.ID, &f.Filename, &f.ContentType, &f.SizeBytes, &f.Scan, &f.Removed); err != nil {
			return nil, fmt.Errorf("read meeting files: %w", err)
		}
		if f.Removed {
			f = ChatFile{ID: f.ID, Removed: true}
		}
		out[msg] = append(out[msg], f)
	}
	return out, rows.Err()
}

// ChatFileLink is a short-lived link to a file in a meeting's chat, for a
// member who may read the chat: the same rule, during the meeting and after.
func (s *Service) ChatFileLink(ctx context.Context, orgID, callID, userID, fileID uuid.UUID, isOrgAdmin, inline bool) (string, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return "", err
	}
	may, err := s.mayReadChat(ctx, orgID, call, userID, isOrgAdmin)
	if err != nil {
		return "", err
	}
	if !may {
		return "", ErrNoChat
	}
	return s.chatFileLink(ctx, call, fileID, inline)
}

// GuestChatFileLink is a link to a file in the chat of the meeting behind a
// guest's link, while they may be in it.
func (s *Service) GuestChatFileLink(ctx context.Context, token, rejoinKey string, fileID uuid.UUID, inline bool) (string, error) {
	call, _, _, err := s.guestInMeeting(ctx, token, rejoinKey)
	if err != nil {
		return "", err
	}
	return s.chatFileLink(ctx, call, fileID, inline)
}

func (s *Service) chatFileLink(ctx context.Context, call *CallModel, fileID uuid.UUID, inline bool) (string, error) {
	if s.meetingFiles == nil {
		return "", ErrNoMeetingFiles
	}
	var key, name string
	var removed bool
	err := s.db.QueryRow(ctx, `
		SELECT object_key, filename, removed_at IS NOT NULL FROM call_message_files
		WHERE id = $1 AND call_id = $2 AND org_id = $3 AND message_id IS NOT NULL
	`, fileID, call.ID, call.OrgID).Scan(&key, &name, &removed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoChatFile
	}
	if err != nil {
		return "", fmt.Errorf("find meeting file: %w", err)
	}
	if removed {
		return "", files.ErrFileRemoved
	}
	return s.meetingFiles.PresignMeetingFileRead(ctx, key, name, inline, chatFileLinkFor)
}

// DiscardChatFile is a member throwing away a file they added and did not send.
func (s *Service) DiscardChatFile(ctx context.Context, orgID, callID, userID, fileID uuid.UUID) error {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return err
	}
	return s.discardOwnChatFile(ctx, call, chatSender{userID: &userID}, fileID)
}

// DiscardGuestChatFile is a guest throwing away a file they added and did not send.
func (s *Service) DiscardGuestChatFile(ctx context.Context, token, rejoinKey string, fileID uuid.UUID) error {
	call, guestID, _, err := s.guestInMeeting(ctx, token, rejoinKey)
	if err != nil {
		return err
	}
	return s.discardOwnChatFile(ctx, call, chatSender{guestID: &guestID}, fileID)
}

func (s *Service) discardOwnChatFile(ctx context.Context, call *CallModel, from chatSender, fileID uuid.UUID) error {
	var key string
	err := s.db.QueryRow(ctx, `
		DELETE FROM call_message_files
		WHERE id = $1 AND call_id = $2 AND org_id = $3 AND message_id IS NULL
		  AND (uploaded_by_user = $4 OR uploaded_by_guest = $5)
		RETURNING object_key
	`, fileID, call.ID, call.OrgID, from.userID, from.guestID).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoChatFile
	}
	if err != nil {
		return fmt.Errorf("discard meeting file: %w", err)
	}
	if s.meetingFiles != nil {
		s.meetingFiles.RemoveStored(ctx, key)
	}
	return nil
}

// SweepUnsentMeetingFiles throws away files added to a meeting's chat longer
// ago than olderThan and never sent, bytes and all. It says how many went.
func (s *Service) SweepUnsentMeetingFiles(ctx context.Context, olderThan time.Duration) (int, error) {
	rows, err := s.db.Query(ctx, `
		DELETE FROM call_message_files
		WHERE message_id IS NULL AND created_at < $1
		RETURNING object_key
	`, s.clock().Add(-olderThan))
	if err != nil {
		return 0, fmt.Errorf("sweep unsent meeting files: %w", err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("sweep unsent meeting files: %w", err)
	}
	if s.meetingFiles != nil {
		for _, key := range keys {
			s.meetingFiles.RemoveStored(ctx, key)
		}
	}
	// Files their senders removed whose bytes storage refused to delete then.
	retried, err := s.sweepRemovedChatFiles(ctx)
	return len(keys) + retried, err
}

// ── Routes ────────────────────────────────────────────────────────────────

func bindNewChatFile(c *gin.Context) (NewChatFile, bool) {
	var req NewChatFile
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return req, false
	}
	return req, true
}

func (h *Handler) prepareChatFile(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	req, ok := bindNewChatFile(c)
	if !ok {
		return
	}
	p, err := h.service.PrepareChatFile(c.Request.Context(), orgID, id, userID, req)
	if err != nil {
		httpx.Error(c, err, "failed to add the file")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, p)
}

func (h *Handler) chatFileLink(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	fileID, ok := pathID(c, "fileId")
	if !ok {
		return
	}
	url, err := h.service.ChatFileLink(c.Request.Context(), orgID, id, userID, fileID, isAdmin(c), wantsInline(c))
	if err != nil {
		httpx.Error(c, err, "failed to open the file")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"url": url})
}

func (h *Handler) discardChatFile(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	fileID, ok := pathID(c, "fileId")
	if !ok {
		return
	}
	if err := h.service.DiscardChatFile(c.Request.Context(), orgID, id, userID, fileID); err != nil {
		httpx.Error(c, err, "failed to remove the file")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) removeChatFile(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	fileID, ok := pathID(c, "fileId")
	if !ok {
		return
	}
	if err := h.service.RemoveChatFile(c.Request.Context(), orgID, id, userID, fileID); err != nil {
		httpx.Error(c, err, "failed to remove the file")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "removed"})
}

func (h *Handler) prepareGuestChatFile(c *gin.Context) {
	req, ok := bindNewChatFile(c)
	if !ok {
		return
	}
	p, err := h.service.PrepareGuestChatFile(c.Request.Context(), c.Param("token"), c.GetHeader(GuestKeyHeader), req)
	if err != nil {
		httpx.Error(c, err, "failed to add the file")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, p)
}

func (h *Handler) guestChatFileLink(c *gin.Context) {
	fileID, ok := pathID(c, "fileId")
	if !ok {
		return
	}
	url, err := h.service.GuestChatFileLink(c.Request.Context(), c.Param("token"), c.GetHeader(GuestKeyHeader), fileID, wantsInline(c))
	if err != nil {
		httpx.Error(c, err, "failed to open the file")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"url": url})
}

func (h *Handler) discardGuestChatFile(c *gin.Context) {
	fileID, ok := pathID(c, "fileId")
	if !ok {
		return
	}
	if err := h.service.DiscardGuestChatFile(c.Request.Context(), c.Param("token"), c.GetHeader(GuestKeyHeader), fileID); err != nil {
		httpx.Error(c, err, "failed to remove the file")
		return
	}
	c.Status(http.StatusNoContent)
}

// wantsInline is whether a file is asked for to be shown in place rather than
// downloaded.
func wantsInline(c *gin.Context) bool {
	v := c.Query("inline")
	return v == "1" || v == "true"
}
