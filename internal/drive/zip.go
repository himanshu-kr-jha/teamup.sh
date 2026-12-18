package drive

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

const (
	// MaxZipFiles is the most files one zip holds.
	MaxZipFiles = 2000
	// MaxZipBytes is the most bytes one zip holds, 4 GB as files.HumanBytes
	// counts it; a zip of exactly this many is allowed.
	MaxZipBytes int64 = 4 << 30
	// MaxZipsAtOnce is how many zips one server builds at the same time: a
	// zip streams from the bucket to the browser, and two of them already
	// fill the 2-core server's line.
	MaxZipsAtOnce = 2

	// selectionZipName is what a zip of several chosen items is called.
	selectionZipName = "Drive.zip"
)

var (
	errZipTooMuch = apperrors.New(apperrors.CodeBadRequest,
		"That is too much to download at once. Download the folders inside it one at a time.")
	errZipBusy = apperrors.New(apperrors.CodeRateLimited, "Another download is being prepared. Try again in a minute.")
)

// TakeZipSlot takes one of the MaxZipsAtOnce slots without waiting; ok is
// false when all are taken. release gives the slot back, once however often
// it is called. Every zip holds a slot for as long as it streams.
func (s *Service) TakeZipSlot() (release func(), ok bool) {
	select {
	case s.zipSlots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-s.zipSlots }) }, true
	default:
		return func() {}, false
	}
}

// Zip is a zip ready to stream: its file name and what goes in it, in order.
// Everything in it was checked against the caller's access and the limits
// when it was planned; streaming it reads the bucket only.
type Zip struct {
	Filename string
	entries  []zipEntry
}

// zipEntry is one entry: a folder, whose name ends in "/", or a file with the
// key of its bytes.
type zipEntry struct {
	name     string
	key      string
	size     int64
	modified time.Time
}

// ZipFolder plans the zip of one folder the caller may see: every file under
// it at its path inside the folder, and every folder under it, so empty ones
// keep their place. What is in the trash is left out.
func (s *Service) ZipFolder(ctx context.Context, orgID, userID, id uuid.UUID) (*Zip, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	if !it.isFolder() {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Only a folder downloads as a zip; a file downloads as itself.")
	}
	if err := s.zipFits(ctx, []*row{it}); err != nil {
		return nil, err
	}
	under, err := s.under(ctx, it.ID, "")
	if err != nil {
		return nil, err
	}
	return &Zip{Filename: it.Name + ".zip", entries: under}, nil
}

// ZipSelection plans the zip of items the caller chose, all of which they may
// see: each file at its name, each folder as "<name>/" with what is under it.
// A name already at the top of the zip takes the next numbered name, in the
// order the items were chosen.
func (s *Service) ZipSelection(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) (*Zip, error) {
	ids = unique(ids)
	if len(ids) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose something to download.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	items := make([]*row, 0, len(ids))
	for _, id := range ids {
		it, err := visible(ctx, s.db, orgID, userID, id, false)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := s.zipFits(ctx, items); err != nil {
		return nil, err
	}
	z := &Zip{Filename: selectionZipName}
	var tops []string
	for _, it := range items {
		name := it.Name
		for n := 2; has(tops, strings.ToLower(name)); n++ {
			name = NumberedName(it.Name, n)
		}
		tops = append(tops, strings.ToLower(name))
		if !it.isFolder() {
			z.entries = append(z.entries, zipEntry{name: name, key: deref(it.ObjectKey), size: it.SizeBytes, modified: it.UpdatedAt})
			continue
		}
		z.entries = append(z.entries, zipEntry{name: name + "/", modified: it.UpdatedAt})
		under, err := s.under(ctx, it.ID, name+"/")
		if err != nil {
			return nil, err
		}
		z.entries = append(z.entries, under...)
	}
	return z, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// zipFits refuses a zip of items that holds more than MaxZipFiles files or
// MaxZipBytes bytes, counting what is under each folder and leaving out what
// is in the trash, before anything is read.
func (s *Service) zipFits(ctx context.Context, items []*row) error {
	var files, bytes int64
	var folders []uuid.UUID
	for _, it := range items {
		if it.isFolder() {
			folders = append(folders, it.ID)
		} else {
			files++
			bytes += it.SizeBytes
		}
	}
	if len(folders) > 0 {
		var n, b int64
		if err := s.db.QueryRow(ctx, `
			WITH RECURSIVE down AS (
				SELECT id, kind, size_bytes, 0 AS lvl FROM drive_items WHERE id = ANY($1)
				UNION ALL
				SELECT d.id, d.kind, d.size_bytes, down.lvl + 1 FROM drive_items d JOIN down ON d.parent_id = down.id
				WHERE d.trashed_at IS NULL AND down.kind = 'folder' AND down.lvl < 1000
			)
			SELECT COUNT(*) FILTER (WHERE kind = 'file'), COALESCE(SUM(size_bytes) FILTER (WHERE kind = 'file'), 0)::bigint
			FROM down WHERE lvl > 0`, folders).Scan(&n, &b); err != nil {
			return fmt.Errorf("drive: count a zip: %w", err)
		}
		files += n
		bytes += b
	}
	if files > MaxZipFiles || bytes > MaxZipBytes {
		return errZipTooMuch
	}
	return nil
}

// under is everything under a folder and not in the trash, at its path inside
// the folder after prefix: a folder as "<path>/", a file at its path. A folder
// comes before what is in it.
func (s *Service) under(ctx context.Context, folderID uuid.UUID, prefix string) ([]zipEntry, error) {
	rows, err := s.db.Query(ctx, `
		WITH RECURSIVE down AS (
			SELECT id, kind, object_key, size_bytes, updated_at, ''::text AS path, 0 AS lvl FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.kind, d.object_key, d.size_bytes, d.updated_at,
			       CASE WHEN down.path = '' THEN d.name::text ELSE down.path || '/' || d.name::text END, down.lvl + 1
			FROM drive_items d JOIN down ON d.parent_id = down.id
			WHERE d.trashed_at IS NULL AND down.kind = 'folder' AND down.lvl < 1000
		)
		SELECT kind, path, COALESCE(object_key, ''), size_bytes, updated_at FROM down WHERE lvl > 0`, folderID)
	if err != nil {
		return nil, fmt.Errorf("drive: list a zip: %w", err)
	}
	defer rows.Close()
	var out []zipEntry
	for rows.Next() {
		var kind, path string
		var e zipEntry
		if err := rows.Scan(&kind, &path, &e.key, &e.size, &e.modified); err != nil {
			return nil, fmt.Errorf("drive: list a zip: %w", err)
		}
		e.name = prefix + path
		if kind == "folder" {
			e.name += "/"
			e.key = ""
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: list a zip: %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// WriteZip streams a planned zip to w: every file stored as it is, without
// compression, read from the bucket one at a time, so the server holds no
// more than a copy buffer of it and spends no CPU squeezing it.
func (s *Service) WriteZip(ctx context.Context, w io.Writer, z *Zip) error {
	zw := zip.NewWriter(w)
	for _, e := range z.entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Store, Modified: e.modified}
		if strings.HasSuffix(e.name, "/") {
			if _, err := zw.CreateHeader(h); err != nil {
				return fmt.Errorf("drive: zip %s: %w", e.name, err)
			}
			continue
		}
		dst, err := zw.CreateHeader(h)
		if err != nil {
			return fmt.Errorf("drive: zip %s: %w", e.name, err)
		}
		src, err := s.store.OpenStored(ctx, e.key)
		if err != nil {
			return fmt.Errorf("drive: zip %s: %w", e.name, err)
		}
		n, err := io.Copy(dst, src)
		_ = src.Close()
		if err != nil {
			return fmt.Errorf("drive: zip %s: %w", e.name, err)
		}
		if n != e.size {
			return fmt.Errorf("drive: zip %s: read %d bytes of %d", e.name, n, e.size)
		}
	}
	return zw.Close()
}
