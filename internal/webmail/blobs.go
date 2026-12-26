package webmail

import (
	"bufio"
	"context"
	"io"
	"mime"
	"path"
	"strings"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
)

// Attachments and whole messages, streamed from the engine.
//
// An attachment is shown in place only when it is a kind TeamUp shows in
// place (pictures, PDFs, audio, video) and its bytes really are what its name
// says (files.ContentMatches); anything else, a page (.html) included,
// downloads under its own name, so nothing a sender wrote runs on TeamUp's
// origin.

// File is bytes to send: Inline says whether they may be shown in place.
type File struct {
	Body   io.Reader
	closer io.Closer
	Name   string
	Type   string
	Size   int64
	Inline bool
}

// Close lets go of the engine's answer.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// findPart is a part of a message by its id: an attachment, or a picture or
// text part of its body.
func findPart(e *mailhost.Email, partID string) (mailhost.BodyPart, bool) {
	for _, list := range [][]mailhost.BodyPart{e.Attachments, e.HTMLBody, e.TextBody} {
		for _, p := range list {
			if p.PartID == partID && p.BlobID != "" {
				return p, true
			}
		}
	}
	return mailhost.BodyPart{}, false
}

// Attachment is one attachment of a message, with whether it may be shown
// in place.
func (s *Service) Attachment(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID, partID string) (*File, error) {
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	emails, err := s.engine.EmailBodies(ctx, o.EngineID, []string{messageID})
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	if len(emails) == 0 {
		return nil, errMessageNotFound
	}
	if err := s.hiddenFromAccess(ctx, o, &emails[0]); err != nil {
		return nil, err
	}
	p, ok := findPart(&emails[0], partID)
	if !ok {
		return nil, errMessageNotFound
	}
	name := attachmentName(p)
	if p.Cid == "" {
		// Recorded before a byte is sent; a picture the message shows in
		// place was recorded with the read.
		if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessDownloaded,
			map[string]any{"messageId": messageID, "attachment": name, "partId": partID}); err != nil {
			return nil, err
		}
	}
	blob, err := s.engine.Download(ctx, o.EngineID, p.BlobID, name, "application/octet-stream")
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	buf := bufio.NewReaderSize(blob.Body, files.SniffBytes)
	head, _ := buf.Peek(files.SniffBytes)
	f := &File{Body: buf, closer: blob.Body, Name: name, Size: p.Size, Type: "application/octet-stream"}
	if blob.Size >= 0 {
		f.Size = blob.Size
	}
	if _, shown := files.ContentKind(name); shown && files.ContentMatches(name, head) {
		f.Inline = true
		if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" {
			f.Type = t
		}
	}
	return f, nil
}

// hiddenFromAccess answers not found for a message in Spam during audited
// access, which never shows Spam.
func (s *Service) hiddenFromAccess(ctx context.Context, o *mailbox.Opened, e *mailhost.Email) error {
	if !o.ReadOnly() {
		return nil
	}
	byRole, err := s.foldersOf(ctx, o)
	if err != nil {
		return engineErr(err, errMessageNotFound)
	}
	if inJunk(e, byRole) {
		return errMessageNotFound
	}
	return nil
}

// Raw is the message exactly as it arrived, to download as a .eml file.
func (s *Service) Raw(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID string) (*File, error) {
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	heads, err := s.engine.EmailHeads(ctx, o.EngineID, []string{messageID})
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	if len(heads) == 0 {
		return nil, errMessageNotFound
	}
	if err := s.hiddenFromAccess(ctx, o, &heads[0]); err != nil {
		return nil, err
	}
	name := emlName(heads[0].Subject)
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessDownloaded,
		map[string]any{"messageId": messageID, "attachment": name}); err != nil {
		return nil, err
	}
	blob, err := s.engine.Download(ctx, o.EngineID, heads[0].BlobID, name, "message/rfc822")
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	size := heads[0].Size
	if blob.Size >= 0 {
		size = blob.Size
	}
	return &File{Body: blob.Body, closer: blob.Body, Name: name, Type: "message/rfc822", Size: size}, nil
}

// emlName is a file name for a message: its subject, made safe, and .eml.
func emlName(subject string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, strings.ContainsRune(`/\:*?"<>|`, r):
			return '-'
		}
		return r
	}, strings.TrimSpace(subject))
	name = strings.Trim(name, ". -")
	if r := []rune(name); len(r) > 100 {
		name = strings.TrimSpace(string(r[:100]))
	}
	if name == "" {
		name = "message"
	}
	return name + ".eml"
}
