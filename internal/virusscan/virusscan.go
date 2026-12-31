// Package virusscan asks ClamAV's clamd whether a stream carries a virus
// (.scratch/mail/spec.md, section 11, "internal/virusscan"). It depends on
// nothing else in TeamUp.
//
// Every caller treats an error the same way: the stream was not scanned, so
// it is refused or retried, never taken as clean. Which error says why:
//
//   - the caller's own cancellation or deadline: errors.Is(err,
//     context.Canceled) or context.DeadlineExceeded, beside ErrUnavailable;
//     not the scanner down, so check it first;
//   - ErrUnreadable: the stream could not be read whole (the caller's
//     source failed, or held other than its size); not the scanner's fault;
//   - ErrTooLarge: more than clamd takes (StreamMaxLength), or than Spool's
//     cap; not the scanner down either;
//   - ErrUnavailable otherwise: the scanner could not be reached, took too
//     long, or answered something this package does not understand.
//
// Off is a server without a scanner, whose verdict says NotScanned.
package virusscan

import (
	"context"
	"errors"
	"io"
	"time"
)

// Scanner scans streams, and says whether it answers and with what
// signatures.
type Scanner interface {
	// Scan reads r to its end and says what clamd found in it. size is how
	// many bytes r holds, or -1 when that is not known; a stream that ends
	// before size is an error.
	Scan(ctx context.Context, r io.Reader, size int64) (Verdict, error)
	// Ping says whether the scanner answers.
	Ping(ctx context.Context) error
	// Version is the scanner's engine and signature versions.
	Version(ctx context.Context) (Version, error)
}

// Verdict is what a scan found.
type Verdict struct {
	// Clean: the scanner looked and found nothing.
	Clean bool
	// Signature names what it found, such as "Win.Test.EICAR_HDB-1"; empty
	// unless infected.
	Signature string
	// NotScanned: the server has no scanner (Off), so nothing was looked at.
	NotScanned bool
}

// Infected says the scanner found a virus.
func (v Verdict) Infected() bool { return v.Signature != "" }

// The marks a stored file carries in its scan column (migration 0096). A
// file the caller did not send to the scanner, for its size, is
// MarkTooLarge; NULL is a file from before stage 11.
const (
	MarkClean    = "clean"
	MarkTooLarge = "too_large"
	MarkOff      = "off"
)

// Mark is the scan column for a file stored after this verdict: clean, or
// off when nothing was scanned; empty for an infected file, which is never
// stored.
func (v Verdict) Mark() string {
	switch {
	case v.NotScanned:
		return MarkOff
	case v.Clean:
		return MarkClean
	}
	return ""
}

// Version is what clamd's VERSION says. Database and Published are empty
// when clamd has no official database loaded, as in the tests.
type Version struct {
	Engine    string    // such as "1.4.7"
	Database  string    // the daily database's version, such as "28210"
	Published time.Time // when that database was built
}

// ErrUnavailable is a scan, PING or VERSION the scanner did not answer: it
// could not be reached, took too long, refused the stream (INSTREAM size
// limit exceeded) or answered something this package does not understand.
var ErrUnavailable = errors.New("virusscan: the virus scanner is not answering")

// ErrUnreadable is a stream that could not be read whole: its source failed,
// or ended before or after the size the caller gave. Nothing was scanned.
var ErrUnreadable = errors.New("virusscan: the file could not be read")

// ErrTooLarge is a stream past clamd's StreamMaxLength ("INSTREAM size limit
// exceeded"), or past the cap given to Spool. Nothing was scanned.
var ErrTooLarge = errors.New("virusscan: the file is too large to scan")

// ErrOff is the answer of Off to PING and VERSION.
var ErrOff = errors.New("virusscan: virus scanning is off on this server")

// New is the scanner at addr (TEAMUP_CLAMD_ADDR, such as clamav:3310), with
// the default options, or Off when addr is empty.
func New(addr string) Scanner {
	if addr == "" {
		return Off
	}
	return NewClamd(addr, Options{})
}

// Enabled says s is a scanner, not Off.
func Enabled(s Scanner) bool {
	_, off := s.(off)
	return s != nil && !off
}

// Off is the scanner of a server without one: every scan answers NotScanned
// without reading anything, which is how a server ran before stage 11.
var Off Scanner = off{}

type off struct{}

func (off) Scan(context.Context, io.Reader, int64) (Verdict, error) {
	return Verdict{NotScanned: true}, nil
}

func (off) Ping(context.Context) error { return ErrOff }

func (off) Version(context.Context) (Version, error) { return Version{}, ErrOff }
