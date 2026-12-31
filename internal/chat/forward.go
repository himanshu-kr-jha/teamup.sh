package chat

// Forwarding passes a message on to other conversations, files and all, marked
// as forwarded.
//
// A file in chat is readable by the members of the conversation it was sent
// in, and the storage path is what says which conversation that is. Forwarding
// one therefore copies it, inside the object store, into each conversation it
// goes to: the people there can open their copy, and nobody gains a way into
// the conversation it came from.

import (
	"context"
	"fmt"
	"path"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ObjectCopier copies a stored object to a new key without it leaving storage.
type ObjectCopier interface {
	CopyObject(ctx context.Context, srcKey, dstKey string) error
}

// MaxForwardTargets is how many conversations one forward can reach.
const MaxForwardTargets = 10

// MaxForwardMessages is how many messages can be passed on together.
const MaxForwardMessages = 50

// ForwardMessage copies a message into each of the targets as a new message
// from userID, marked forwarded. It needs the person to be able to read the
// original and to post in every target.
func (s *Service) ForwardMessage(ctx context.Context, orgID, messageID, userID uuid.UUID, targets []uuid.UUID, isOrgAdmin bool) ([]*Message, error) {
	return s.ForwardMessages(ctx, orgID, []uuid.UUID{messageID}, userID, targets, isOrgAdmin)
}

// forwardable is one message as forwarding needs it.
type forwardable struct {
	content   string
	createdAt time.Time
	files     []Attachment
}

// ForwardMessages passes several messages on to each of the targets, in the
// order they were first written, each marked forwarded and with its files.
//
// It is all or nothing before anything is sent: one message the person cannot
// read, one deleted or one that is not somebody's words, or one target they
// may not post in, and nothing goes anywhere.
func (s *Service) ForwardMessages(ctx context.Context, orgID uuid.UUID, messageIDs []uuid.UUID, userID uuid.UUID, targets []uuid.UUID, isOrgAdmin bool) ([]*Message, error) {
	messageIDs = distinct(messageIDs)
	targets = distinct(targets)
	if len(messageIDs) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "choose what to forward")
	}
	if len(messageIDs) > MaxForwardMessages {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("at most %d messages can be forwarded at once", MaxForwardMessages))
	}
	if len(targets) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "choose where to forward it")
	}
	if len(targets) > MaxForwardTargets {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("a message can be forwarded to at most %d conversations at once", MaxForwardTargets))
	}

	originals := make([]forwardable, 0, len(messageIDs))
	anyFiles := false
	for _, id := range messageIDs {
		m, err := s.loadForwardable(ctx, orgID, id, userID, len(messageIDs) > 1)
		if err != nil {
			return nil, err
		}
		anyFiles = anyFiles || len(m.files) > 0
		originals = append(originals, m)
	}
	if anyFiles && s.copier == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "file storage is not available, so files cannot be forwarded")
	}
	// In the order they were said, whatever order they were picked in.
	sort.SliceStable(originals, func(i, j int) bool { return originals[i].createdAt.Before(originals[j].createdAt) })

	// Every target is checked before anything is sent, so a refusal for one
	// does not leave the others half done.
	for _, target := range targets {
		if err := s.AuthorizePost(ctx, orgID, target, userID, isOrgAdmin); err != nil {
			return nil, err
		}
	}

	// Every copy counts against the forwarder, so all of them together have
	// to fit before the first is made. A forward with no files is never refused.
	if err := s.checkForwardFits(ctx, orgID, userID, originals, len(targets)); err != nil {
		return nil, err
	}

	sent := make([]*Message, 0, len(targets)*len(originals))
	for _, target := range targets {
		var last time.Time
		for _, orig := range originals {
			// A client keeps a message's time to the millisecond and breaks a
			// tie by id, which is random, so copies made back to back are
			// each given a millisecond of their own to keep their order.
			at := nextStamp(last)
			last = at
			msg, err := s.forwardOne(ctx, orgID, userID, target, orig, at)
			if err != nil {
				return sent, err
			}
			sent = append(sent, msg)
		}
	}
	return sent, nil
}

// loadForwardable reads one message to forward and refuses what may not be.
// With several picked, a refusal names which one, since "that message" would
// not say.
func (s *Service) loadForwardable(ctx context.Context, orgID, messageID, userID uuid.UUID, several bool) (forwardable, error) {
	var out forwardable
	var sourceChannel uuid.UUID
	var kind, channelType string
	var deleted bool
	err := s.db.QueryRow(ctx, `
		SELECT m.channel_id, m.content, m.created_at, COALESCE(m.kind, 'user'), m.deleted_at IS NOT NULL, c.type
		FROM messages m JOIN channels c ON c.id = m.channel_id
		WHERE m.id = $1 AND m.org_id = $2 AND c.deleted_at IS NULL
	`, messageID, orgID).Scan(&sourceChannel, &out.content, &out.createdAt, &kind, &deleted, &channelType)
	if err != nil {
		if err == pgx.ErrNoRows {
			return out, apperrors.ErrNotFound
		}
		return out, fmt.Errorf("load message to forward: %w", err)
	}
	// Not being able to read it looks exactly like it not existing.
	if !isOpenToOrg(channelType) && !s.isMember(ctx, sourceChannel, userID) {
		return out, apperrors.ErrNotFound
	}
	if deleted {
		if several {
			return out, apperrors.New(apperrors.CodeBadRequest, "one of those messages was deleted")
		}
		return out, apperrors.New(apperrors.CodeBadRequest, "that message was deleted")
	}
	// A feed's message goes on as what it says, its plain summary, from the
	// person forwarding it; the card stays with the original.
	if kind != "user" && kind != BotKind {
		return out, apperrors.New(apperrors.CodeBadRequest, "only messages somebody wrote can be forwarded")
	}
	out.files, err = s.messageFiles(ctx, messageID)
	return out, err
}

// nextStamp is now, or the first millisecond after last when that is not
// already later. The database keeps microseconds, so now is rounded the same
// way first, or two stamps could land on one stored millisecond.
func nextStamp(last time.Time) time.Time {
	at := time.Now().Round(time.Microsecond)
	if floor := last.Truncate(time.Millisecond).Add(time.Millisecond); !last.IsZero() && at.Before(floor) {
		return floor
	}
	return at
}

// forwardOne posts one original into one target, with copies of its files.
func (s *Service) forwardOne(ctx context.Context, orgID, userID, target uuid.UUID, orig forwardable, at time.Time) (*Message, error) {
	msg := &Message{
		ID:        uuid.New(),
		ChannelID: target,
		UserID:    userID,
		Content:   orig.content,
		Forwarded: true,
		Reactions: map[string][]string{},
		CreatedAt: at,
	}

	copies := make([]Attachment, 0, len(orig.files))
	for _, f := range orig.files {
		dst := fmt.Sprintf("org-%s/chat/%s/%s-%s", orgID, target, uuid.NewString()[:8], path.Base(f.ObjectKey))
		if err := s.copier.CopyObject(ctx, f.ObjectKey, dst); err != nil {
			return nil, fmt.Errorf("copy %s for forwarding: %w", f.Filename, err)
		}
		c := f
		c.ObjectKey = dst
		c.ThumbnailKey = nil
		copies = append(copies, c)
	}

	if err := s.createMessage(ctx, msg); err != nil {
		return nil, err
	}
	msg.Attachments = []Attachment{}
	for _, c := range copies {
		if err := s.db.QueryRow(ctx, `
			INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, message_id, scan)
			VALUES ($1, $2, 'chat', $3, $4, $5, $6, $7, $8, $9)
			RETURNING id
		`, orgID, userID, target.String(), c.ObjectKey, c.Filename, c.ContentType, c.SizeBytes, msg.ID, c.Scan).Scan(&c.ID); err != nil {
			return nil, fmt.Errorf("record forwarded file: %w", err)
		}
		msg.Attachments = append(msg.Attachments, c)
	}
	s.filesToDrive(ctx, orgID, target, userID, msg.Attachments)
	s.deliver(ctx, msg)
	return msg, nil
}

// checkForwardFits checks the total size of every copy a forward would make
// against the forwarder's storage.
func (s *Service) checkForwardFits(ctx context.Context, orgID, userID uuid.UUID, originals []forwardable, targets int) error {
	if s.quota == nil {
		return nil
	}
	var total int64
	var files []Attachment
	for _, o := range originals {
		for _, f := range o.files {
			total += f.SizeBytes
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil
	}
	name := "This forward"
	if len(files) == 1 && targets == 1 {
		name = files[0].Filename
	}
	return s.quota.Check(ctx, orgID, userID, name, total*int64(targets))
}

func (s *Service) messageFiles(ctx context.Context, messageID uuid.UUID) ([]Attachment, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, filename, content_type, size_bytes, object_key, thumbnail_key, scan
		FROM attachments WHERE message_id = $1 AND deleted_at IS NULL
		  -- A file its sender removed is not there to copy.
		  AND removed_at IS NULL
		ORDER BY created_at
	`, messageID)
	if err != nil {
		return nil, fmt.Errorf("load files to forward: %w", err)
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.ObjectKey, &a.ThumbnailKey, &a.Scan); err != nil {
			return nil, fmt.Errorf("scan file to forward: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func distinct(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
