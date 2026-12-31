package files

import (
	"context"
	"fmt"
	"strings"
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
// wasted space.
//
// What the sweep does with them is TEAMUP_SWEEP_UNHELD: off; log (the
// default), which names each and touches nothing; or move, which moves each
// to trash/<its key>, where it is deleted 30 days later. A database restored
// from a copy would make every file recorded after the copy look unheld, so
// nothing is ever deleted at once, and a run that would move more than
// UnheldMoveMax objects, or more than UnheldMoveShare of what it listed,
// stops and moves nothing.

// The sweep's modes (TEAMUP_SWEEP_UNHELD).
const (
	SweepUnheldOff  = "off"
	SweepUnheldLog  = "log"
	SweepUnheldMove = "move"
)

// UnheldKept is how old an object nobody holds must be before the sweep
// names it: the 24 hours every upload's sweep keeps it, so an upload on its
// way to being recorded is never touched.
const UnheldKept = 24 * time.Hour

// TrashPrefix is where the sweep moves what it takes; nothing that hands out
// a file reads under it (parseObjectKey wants org-<id>/ first).
const TrashPrefix = "trash/"

// TrashKept is how long a moved object stays in trash/ before it is deleted.
const TrashKept = 30 * 24 * time.Hour

// The cap on one run: more than this many objects to move, or more than this
// share of what it listed, and it moves nothing.
const (
	UnheldMoveMax   = 1000
	UnheldMoveShare = 0.10
)

// sweptCategories are the upload prefixes the sweep lists: the ones a
// browser puts bytes under and whose holders are all rows. Recordings are
// the calls service's, avatars can be named by a user's old avatar_url,
// mail imports are kept 7 days and swept by their own rows, and exports are
// written by the server; none of them is listed.
var sweptCategories = []string{"chat", "tasks", MeetingFilesCategory, DriveCategory}

// UnheldHolders is every column that names an object in the bucket: a key in
// any of them is held, and never swept. A new column holding object keys is
// added here (TestEveryObjectKeyColumnHoldsItsObjects reads the schema).
var UnheldHolders = []struct{ Table, Column string }{
	{"attachments", "object_key"},
	{"attachments", "thumbnail_key"},
	{"drive_items", "object_key"},
	{"drive_uploads", "object_key"},
	{"call_message_files", "object_key"},
	{"multipart_uploads", "object_key"},
	{"mail_imports", "upload_key"},
	{"mail_exports", "object_key"},
	{"call_recordings", "object_key"},
}

// unheldQuery answers those of $1 no holder names.
var unheldQuery = func() string {
	var b strings.Builder
	b.WriteString("SELECT k FROM unnest($1::text[]) AS k WHERE TRUE")
	for _, h := range UnheldHolders {
		fmt.Fprintf(&b, "\n  AND NOT EXISTS (SELECT 1 FROM %s WHERE %s = k)", h.Table, h.Column)
	}
	return b.String()
}()

// defaultSweepBatch is how many keys are checked against the holders at a time.
const defaultSweepBatch = 500

// SetUnheldSweep sets what the sweep does with unheld objects
// (TEAMUP_SWEEP_UNHELD); empty is log.
func (s *Service) SetUnheldSweep(mode string) { s.sweepMode = mode }

// SweepReport is what one run of the sweep found and did.
type SweepReport struct {
	Listed int // objects under the swept prefixes
	Unheld int // of them, old enough and held by no row
	Moved  int // moved to trash/ (move only)
	// Stopped says the run would have moved more than the cap allows, and
	// moved nothing.
	Stopped bool
	// TrashDeleted is how many objects 30 days in trash/ were deleted.
	TrashDeleted int
}

type unheldObject struct {
	key      string
	size     int64
	modified time.Time
}

// SweepUnheldObjects looks for objects nobody holds in every organization,
// older than olderThan, and does with them what TEAMUP_SWEEP_UNHELD says.
func (s *Service) SweepUnheldObjects(ctx context.Context, olderThan time.Duration) (SweepReport, error) {
	if s.db == nil || s.internal == nil || s.sweepMode == SweepUnheldOff {
		return SweepReport{}, nil
	}
	rows, err := s.db.Query(ctx, `SELECT id FROM organizations`)
	if err != nil {
		return SweepReport{}, fmt.Errorf("sweep unheld objects: %w", err)
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return SweepReport{}, fmt.Errorf("sweep unheld objects: %w", err)
	}
	now := time.Now()
	return s.sweepUnheld(ctx, orgs, now.Add(-olderThan), now.Add(-TrashKept))
}

// sweepUnheld sweeps the organizations' objects last written before
// before, and in move mode deletes what went to trash/ before trashBefore.
// Nothing moves until every organization was listed and checked: a failed
// list or holder query moves nothing.
func (s *Service) sweepUnheld(ctx context.Context, orgs []uuid.UUID, before, trashBefore time.Time) (SweepReport, error) {
	var rep SweepReport
	size := s.sweepBatch
	if size <= 0 {
		size = defaultSweepBatch
	}
	maxMove, share := s.sweepMax, s.sweepShare
	if maxMove <= 0 {
		maxMove = UnheldMoveMax
	}
	if share <= 0 {
		share = UnheldMoveShare
	}
	var unheld []unheldObject
	var batch []unheldObject
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		found, err := s.unheldOf(ctx, batch)
		batch = batch[:0]
		unheld = append(unheld, found...)
		return err
	}
	for _, org := range orgs {
		for _, category := range sweptCategories {
			prefix := fmt.Sprintf("org-%s/%s/", org, category)
			// Its own context, so leaving the listing early stops it.
			lctx, stop := context.WithCancel(ctx)
			for obj := range s.internal.ListObjects(lctx, s.bucketName, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
				if obj.Err != nil {
					stop()
					return rep, fmt.Errorf("list %s: %w", prefix, obj.Err)
				}
				rep.Listed++
				// An object storage did not date is not known to be old.
				if obj.LastModified.IsZero() || !obj.LastModified.Before(before) {
					continue
				}
				batch = append(batch, unheldObject{key: obj.Key, size: obj.Size, modified: obj.LastModified})
				if len(batch) >= size {
					if err := flush(); err != nil {
						stop()
						return rep, err
					}
				}
				if len(unheld) > maxMove {
					break
				}
			}
			stop()
			if err := flush(); err != nil {
				return rep, err
			}
		}
	}
	rep.Unheld = len(unheld)
	if s.sweepMode == SweepUnheldMove {
		if len(unheld) > maxMove || float64(len(unheld)) > share*float64(rep.Listed) {
			rep.Stopped = true
			s.logger.Warn().Int("unheld", len(unheld)).Int("listed", rep.Listed).Int("max", maxMove).Float64("share", share).
				Msg("the sweep of unheld objects found more than it may move at once, and moved nothing; check that the database is not an old copy")
		} else {
			for _, o := range unheld {
				if err := s.moveToTrash(ctx, o); err != nil {
					if ctx.Err() != nil {
						return rep, err
					}
					s.logger.Warn().Err(err).Str("object", o.key).Msg("could not move an object nobody holds to trash/")
					continue
				}
				rep.Moved++
			}
		}
		n, err := s.purgeTrash(ctx, trashBefore)
		rep.TrashDeleted = n
		if err != nil {
			return rep, err
		}
		return rep, nil
	}
	for _, o := range unheld {
		s.logger.Info().Str("object", o.key).Int64("size", o.size).Time("last_modified", o.modified).
			Msg("an object nobody holds (TEAMUP_SWEEP_UNHELD=log: left where it is)")
	}
	return rep, nil
}

// unheldOf is those of objects no row holds.
func (s *Service) unheldOf(ctx context.Context, objects []unheldObject) ([]unheldObject, error) {
	keys := make([]string, len(objects))
	for i, o := range objects {
		keys[i] = o.key
	}
	rows, err := s.db.Query(ctx, unheldQuery, keys)
	if err != nil {
		return nil, fmt.Errorf("find unheld objects: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("find unheld objects: %w", err)
	}
	set := make(map[string]bool, len(found))
	for _, k := range found {
		set[k] = true
	}
	var out []unheldObject
	for _, o := range objects {
		if set[o.key] {
			out = append(out, o)
		}
	}
	return out, nil
}

// moveToTrash copies o to trash/<its key> and removes it.
func (s *Service) moveToTrash(ctx context.Context, o unheldObject) error {
	dst := TrashPrefix + o.key
	if err := s.store.CopyStored(ctx, s.bucketName, o.key, dst); err != nil {
		return fmt.Errorf("copy to %s: %w", dst, err)
	}
	if err := s.store.RemoveObject(ctx, s.bucketName, o.key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove after copying to %s: %w", dst, err)
	}
	s.logger.Info().Str("object", o.key).Int64("size", o.size).Time("last_modified", o.modified).Str("moved_to", dst).
		Msg("moved an object nobody holds to trash/")
	return nil
}

// purgeTrash deletes what was moved to trash/ before before.
func (s *Service) purgeTrash(ctx context.Context, before time.Time) (int, error) {
	n := 0
	for obj := range s.internal.ListObjects(ctx, s.bucketName, minio.ListObjectsOptions{Prefix: TrashPrefix, Recursive: true}) {
		if obj.Err != nil {
			return n, fmt.Errorf("list %s: %w", TrashPrefix, obj.Err)
		}
		if obj.LastModified.IsZero() || !obj.LastModified.Before(before) {
			continue
		}
		if err := s.store.RemoveObject(ctx, s.bucketName, obj.Key, minio.RemoveObjectOptions{}); err != nil {
			if ctx.Err() != nil {
				return n, err
			}
			s.logger.Warn().Err(err).Str("object", obj.Key).Msg("could not delete an object 30 days in trash/")
			continue
		}
		n++
	}
	return n, nil
}
