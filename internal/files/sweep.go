package files

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
)

// The sweep of objects no row holds (.scratch/mail/spec.md, section 11,
// "Files: what is recorded is a checked copy", "Found"). Every other sweep
// starts from a row; an object with no row is never listed by them. Two kinds
// arise: an upload that was never recorded (the page closed, or a 503 nobody
// retried), and a staging key put again under its old URL after its file was
// recorded, since what is recorded is a checked copy under a key of its own.
// Neither is reachable by anybody (the download guard), so they are only
// wasted space; this sweep lists the upload prefixes and removes what no row
// holds and is older than UnheldKept.

// UnheldKept is how old an object nobody holds must be before it is removed:
// the 24 hours every upload's sweep keeps it, so an upload on its way to
// being recorded is never touched.
const UnheldKept = 24 * time.Hour

// sweptCategories are the upload prefixes the sweep lists: the ones a
// browser puts bytes under and whose holders are all rows. Recordings are
// the calls service's, avatars can be named by a user's old avatar_url,
// mail imports are kept 7 days and swept by their own rows, and exports are
// written by the server; none of them is listed.
var sweptCategories = []string{"chat", "tasks", MeetingFilesCategory, DriveCategory}

// defaultSweepBatch is how many keys are checked and removed at a time.
const defaultSweepBatch = 500

// SweepUnheldObjects removes, in every organization, the objects under the
// upload prefixes older than olderThan that no row holds, and answers how
// many.
func (s *Service) SweepUnheldObjects(ctx context.Context, olderThan time.Duration) (int, error) {
	if s.db == nil || s.internal == nil {
		return 0, nil
	}
	rows, err := s.db.Query(ctx, `SELECT id FROM organizations`)
	if err != nil {
		return 0, fmt.Errorf("sweep unheld objects: %w", err)
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, fmt.Errorf("sweep unheld objects: %w", err)
	}
	before := time.Now().Add(-olderThan)
	total := 0
	var errs []error
	for _, org := range orgs {
		n, err := s.sweepUnheldIn(ctx, org, before)
		total += n
		if err != nil {
			if ctx.Err() != nil {
				return total, err
			}
			errs = append(errs, err)
		}
	}
	return total, errors.Join(errs...)
}

// sweepUnheldIn removes the organization's unheld objects last written
// before before.
func (s *Service) sweepUnheldIn(ctx context.Context, orgID uuid.UUID, before time.Time) (int, error) {
	size := s.sweepBatch
	if size <= 0 {
		size = defaultSweepBatch
	}
	removed := 0
	for _, category := range sweptCategories {
		prefix := fmt.Sprintf("org-%s/%s/", orgID, category)
		var batch []string
		flush := func() error {
			n, err := s.removeUnheld(ctx, batch)
			removed += n
			batch = batch[:0]
			return err
		}
		for obj := range s.internal.ListObjects(ctx, s.bucketName, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
			if obj.Err != nil {
				return removed, fmt.Errorf("list %s: %w", prefix, obj.Err)
			}
			if !obj.LastModified.Before(before) {
				continue
			}
			batch = append(batch, obj.Key)
			if len(batch) >= size {
				if err := flush(); err != nil {
					return removed, err
				}
			}
		}
		if len(batch) > 0 {
			if err := flush(); err != nil {
				return removed, err
			}
		}
	}
	return removed, nil
}

// removeUnheld removes those of keys no row holds, and answers how many.
func (s *Service) removeUnheld(ctx context.Context, keys []string) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	// Every row that names an object in the bucket. The prefixes swept are
	// only ever held by the first five; the rest are named too, so a key a
	// row holds is never removed whatever moved it.
	rows, err := s.db.Query(ctx, `
		SELECT k FROM unnest($1::text[]) AS k
		WHERE NOT EXISTS (SELECT 1 FROM attachments WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM attachments WHERE thumbnail_key = k)
		  AND NOT EXISTS (SELECT 1 FROM drive_items WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM drive_uploads WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM call_message_files WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM multipart_uploads WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM mail_imports WHERE upload_key = k)
		  AND NOT EXISTS (SELECT 1 FROM mail_exports WHERE object_key = k)
		  AND NOT EXISTS (SELECT 1 FROM call_recordings WHERE object_key = k)`, keys)
	if err != nil {
		return 0, fmt.Errorf("find unheld objects: %w", err)
	}
	unheld, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("find unheld objects: %w", err)
	}
	n := 0
	for _, key := range unheld {
		if err := s.store.RemoveObject(ctx, s.bucketName, key, minio.RemoveObjectOptions{}); err != nil {
			if ctx.Err() != nil {
				return n, err
			}
			s.logger.Warn().Err(err).Str("object", key).Msg("could not remove an object nobody holds")
			continue
		}
		n++
	}
	return n, nil
}
