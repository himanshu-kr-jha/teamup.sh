package virusscan

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// Spooled is a slow source copied to a local file, positioned at its start,
// for Scan and then for whatever the caller does with the bytes. Close
// removes the file.
type Spooled struct {
	*os.File
	size int64
}

// Size is how many bytes the spool holds.
func (s *Spooled) Size() int64 { return s.size }

// Close closes and removes the file.
func (s *Spooled) Close() error {
	err := s.File.Close()
	if rerr := os.Remove(s.Name()); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && err == nil {
		err = rerr
	}
	return err
}

// Spool copies r, which may be slow (a browser's upload, a request body), to
// a new file in dir (os.TempDir() when empty), so Scan reads a local file
// and holds its turn only as long as clamd needs. More than limit bytes is
// ErrTooLarge; a source that fails is ErrUnreadable. Nothing is left in dir
// when it fails.
//
// In production the app's /tmp is a tmpfs, so a spool there is memory: give
// a dir on disk for large files.
func Spool(dir string, r io.Reader, limit int64) (*Spooled, error) {
	f, err := os.CreateTemp(dir, "teamup-scan-*")
	if err != nil {
		return nil, fmt.Errorf("virusscan: a spool file: %w", err)
	}
	fail := func(err error) (*Spooled, error) {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) && pe.Path == f.Name() {
			return fail(fmt.Errorf("virusscan: writing the spool: %w", err))
		}
		return fail(errSource{err})
	}
	if n > limit {
		return fail(fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit))
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fail(fmt.Errorf("virusscan: rewinding the spool: %w", err))
	}
	return &Spooled{File: f, size: n}, nil
}
