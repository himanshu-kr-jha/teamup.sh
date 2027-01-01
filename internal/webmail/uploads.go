package webmail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Attachments of a message being written, streamed into the account's blobs
// through the engine's JMAP upload: from the person's device, or copied from
// Drive ("Attach from Drive"). A file over the organization's attachment
// limit is refused naming it, so the composer can offer a Drive link; a file
// whose first bytes are not what its name says is refused as chat refuses
// it. What is uploaded counts toward the mailbox only once it is in a
// message.

// errTooLarge stops a stream that went over the limit.
var errTooLarge = errors.New("webmail: over the attachment limit")

// capped reads at most limit bytes, and errTooLarge after them.
// over says it stopped for that, however its caller reported the error.
type capped struct {
	r    io.Reader
	left int64
	over bool
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left < 0 {
		c.over = true
		return 0, errTooLarge
	}
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		c.over = true
		return n, errTooLarge
	}
	return n, err
}

// typeOf is what an attachment is sent as: what its name says, or else
// what the device said.
func typeOf(name, said string) string {
	// The name decides, as it does when the mail is read (the attachment
	// route goes by the name): a device's type is only the fallback.
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" {
		if base, _, err := mime.ParseMediaType(t); err == nil {
			return base
		}
	}
	if t, _, err := mime.ParseMediaType(said); err == nil && t != "" {
		return t
	}
	return "application/octet-stream"
}

// uploadDeadline is the longest one attachment's upload may take.
const uploadDeadline = 30 * time.Minute

// cleanName is a file name as the person's device sent it, without
// any folder.
func cleanName(name string) string {
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(name, `\`, "/")))
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	if r := []rune(name); len(r) > 255 {
		name = string(r[:255])
	}
	return name
}

// Upload streams one attachment into the mailbox's account. size is what the
// request said it carries (-1 when unknown).
func (s *Service) Upload(ctx context.Context, orgID, userID, boxID uuid.UUID, name, said string, size int64, body io.Reader) (*Attached, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	name = cleanName(name)
	if size > w.maxAttach {
		return nil, AttachmentsTooBig(w.maxAttach, name)
	}
	buf := bufio.NewReaderSize(body, files.SniffBytes)
	head, err := buf.Peek(files.SniffBytes)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, apperrors.New(apperrors.CodeBadRequest, "The file did not arrive whole. Try again.")
	}
	if !files.ContentMatches(name, head) {
		return nil, files.MismatchError(name, len(head) == 0, "added")
	}
	typ := typeOf(name, said)
	var from io.Reader = buf
	if s.scanning() {
		// Kept on this server first, then scanned, and only a clean file
		// goes on to the engine (spec, section 11).
		sp, err := s.spool(ctx, buf, name, w.maxAttach)
		if err != nil {
			return nil, err
		}
		defer func() { _ = sp.Close() }()
		if err := s.scanSpooled(ctx, orgID, name, sp); err != nil {
			return nil, err
		}
		from = sp
	}
	stream := &capped{r: from, left: w.maxAttach}
	up, err := s.engine.Upload(ctx, w.opened.EngineID, stream, typ)
	if err != nil {
		if stream.over {
			return nil, AttachmentsTooBig(w.maxAttach, name)
		}
		return nil, engineErr(err, errMessageNotFound)
	}
	if up.Size > w.maxAttach {
		return nil, AttachmentsTooBig(w.maxAttach, name)
	}
	return &Attached{BlobID: up.BlobID, Name: name, Type: typ, Size: up.Size}, nil
}

// AttachFromDrive copies a Drive file the caller may view into the mailbox's
// account, as an attachment.
func (s *Service) AttachFromDrive(ctx context.Context, orgID, userID, boxID, itemID uuid.UUID) (*Attached, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if s.drive == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "Drive is not available on this server.")
	}
	f, err := s.drive.FileForMail(ctx, orgID, userID, itemID)
	if err != nil {
		return nil, err
	}
	if f.Size > w.maxAttach {
		return nil, AttachmentsTooBig(w.maxAttach, f.Name)
	}
	f, body, err := s.drive.OpenForMail(ctx, orgID, userID, itemID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	typ := typeOf(f.Name, f.ContentType)
	var from io.Reader = body
	if s.scanning() {
		// A Drive file stored before stage 11 was never scanned: it is
		// now, from a copy on this server, before the engine has it.
		sp, err := s.spool(ctx, body, f.Name, w.maxAttach)
		if err != nil {
			if apperrors.GetCode(err) == apperrors.CodeBadRequest {
				// The bucket broke off, not the person: a server error, and
				// deliberately not wrapped, so it is not answered as theirs.
				return nil, fmt.Errorf("webmail: copy a Drive file to scan it: %v", err)
			}
			return nil, err
		}
		defer func() { _ = sp.Close() }()
		if err := s.scanSpooled(ctx, orgID, f.Name, sp); err != nil {
			return nil, err
		}
		from = sp
	}
	stream := &capped{r: from, left: w.maxAttach}
	up, err := s.engine.Upload(ctx, w.opened.EngineID, stream, typ)
	if err != nil {
		if stream.over {
			return nil, AttachmentsTooBig(w.maxAttach, f.Name)
		}
		return nil, engineErr(err, errMessageNotFound)
	}
	return &Attached{BlobID: up.BlobID, Name: f.Name, Type: typ, Size: up.Size}, nil
}
