package drive

import (
	"context"
	"fmt"
	"io"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Drive files in mail (.scratch/mail/spec.md, section 4): a link to a file in
// a message, and "Attach from Drive", which copies a file's bytes into the
// mail. Both go through the same check as opening the file (visible): the
// caller's own, a team folder's, the organization folder's, or one shared
// with them, as a viewer or more, and not in the trash. A link names the item
// only; whoever opens it is checked again by Drive, so a recipient opens it
// only if they may (Drive's rule 10: never outside the organization).

// MailFile is a Drive file somebody put in a message.
type MailFile struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
}

// mailable is a file the caller may view, for a message.
func (s *Service) mailable(ctx context.Context, orgID, userID, id uuid.UUID) (*row, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	if it.isFolder() || it.ObjectKey == nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("%s is a folder. Only files can go in a message.", it.Name))
	}
	return it, nil
}

// FileForMail is a file the caller may view, to link to in a message.
func (s *Service) FileForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*MailFile, error) {
	it, err := s.mailable(ctx, orgID, userID, id)
	if err != nil {
		return nil, err
	}
	return &MailFile{ID: it.ID, Name: it.Name, Size: it.SizeBytes, ContentType: it.ContentType}, nil
}

// OpenForMail is a file the caller may view, with its bytes, to copy into a
// message; the caller closes them.
func (s *Service) OpenForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*MailFile, io.ReadCloser, error) {
	it, err := s.mailable(ctx, orgID, userID, id)
	if err != nil {
		return nil, nil, err
	}
	body, err := s.store.OpenStored(ctx, *it.ObjectKey)
	if err != nil {
		return nil, nil, err
	}
	return &MailFile{ID: it.ID, Name: it.Name, Size: it.SizeBytes, ContentType: it.ContentType}, body, nil
}
