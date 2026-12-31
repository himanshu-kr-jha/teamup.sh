package virusscan

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"
)

// Options are a Clamd's limits; a zero field takes its default.
type Options struct {
	// ConnectTimeout bounds reaching clamd (5 s).
	ConnectTimeout time.Duration
	// Timeout bounds a whole command once connected (3 minutes): with
	// ConcurrentDatabaseReload no, clamd holds new scans while it loads new
	// signatures, as long as its own ReadTimeout.
	Timeout time.Duration
	// MaxConcurrent is how many scans one process sends at once (4, clamd's
	// MaxThreads); more wait their turn.
	MaxConcurrent int
	// ChunkSize is the size of each INSTREAM chunk (256 KiB).
	ChunkSize int
}

// DefaultOptions are the limits a Clamd has unless told otherwise, written
// for scripts/clamav/clamd.conf.
func DefaultOptions() Options {
	return Options{ConnectTimeout: 5 * time.Second, Timeout: 3 * time.Minute, MaxConcurrent: 4, ChunkSize: 256 << 10}
}

// Clamd is the real scanner: a client of clamd's TCP socket speaking
// zINSTREAM, zPING and zVERSION, one connection per command.
type Clamd struct {
	addr  string
	o     Options
	slots chan struct{}
}

// NewClamd is a client of the clamd at addr (host:port).
func NewClamd(addr string, o Options) *Clamd {
	d := DefaultOptions()
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = d.ConnectTimeout
	}
	if o.Timeout <= 0 {
		o.Timeout = d.Timeout
	}
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = d.MaxConcurrent
	}
	if o.ChunkSize <= 0 {
		o.ChunkSize = d.ChunkSize
	}
	return &Clamd{addr: addr, o: o, slots: make(chan struct{}, o.MaxConcurrent)}
}

// Addr is the clamd this client talks to.
func (c *Clamd) Addr() string { return c.addr }

// errSource is a stream that could not be read whole: the scanner is not to
// blame, and the stream was still not scanned. It is ErrUnreadable.
type errSource struct{ err error }

func (e errSource) Error() string { return "virusscan: reading the stream: " + e.err.Error() }
func (e errSource) Unwrap() error { return e.err }

// Is makes it ErrUnreadable.
func (e errSource) Is(target error) bool { return target == ErrUnreadable }

// Scan streams r to clamd with INSTREAM and reads its verdict.
//
// r must be local and fast, a file or memory: the scan holds one of the
// MaxConcurrent turns, and clamd one of its threads, for as long as r takes.
// A caller with a slow source (a browser's upload, the composer's) spools it
// first (Spool) and scans the spool.
func (c *Clamd) Scan(ctx context.Context, r io.Reader, size int64) (Verdict, error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return Verdict{}, fmt.Errorf("%w: waiting for a turn: %w", ErrUnavailable, ctx.Err())
	}
	defer func() { <-c.slots }()

	reply, err := c.command(ctx, "INSTREAM", func(w io.Writer) error { return c.stream(w, r, size) })
	if err != nil {
		return Verdict{}, err
	}
	return parseScan(reply)
}

// stream writes r as INSTREAM chunks, each led by its length as 4 bytes in
// network byte order, then the zero-length chunk that ends it. Only a read
// that ends in io.EOF itself, at exactly size bytes when size is known, ends
// the stream; any other error leaves it unfinished, so clamd never answers
// for a part of the file as if it were the whole.
func (c *Clamd) stream(w io.Writer, r io.Reader, size int64) error {
	if size >= 0 {
		// One byte more than size, to see a source longer than it said.
		r = io.LimitReader(r, size+1)
	}
	buf := make([]byte, 4+c.o.ChunkSize)
	var sent int64
	for {
		n, err := fill(r, buf[4:])
		if n > 0 {
			binary.BigEndian.PutUint32(buf[:4], uint32(n)) //nolint:gosec // n is at most ChunkSize
			if _, werr := w.Write(buf[:4+n]); werr != nil {
				return werr
			}
			sent += int64(n)
		}
		if err == io.EOF { //nolint:errorlint // only io.EOF itself ends a stream whole
			break
		}
		if err != nil {
			return errSource{err}
		}
	}
	if size >= 0 && sent != size {
		return errSource{fmt.Errorf("read %d bytes of a stream of %d", sent, size)}
	}
	_, err := w.Write([]byte{0, 0, 0, 0})
	return err
}

// fill reads into p until it is full or r fails. It answers nil with a full
// p, and otherwise what r answered, io.EOF only for r's own end.
func fill(r io.Reader, p []byte) (int, error) {
	n := 0
	for n < len(p) {
		m, err := r.Read(p[n:])
		n += m
		if err != nil {
			return n, err
		}
		if m == 0 {
			// A reader that answers nothing, again and again, is broken.
			m, err = r.Read(p[n:])
			n += m
			if err != nil {
				return n, err
			}
			if m == 0 {
				return n, io.ErrNoProgress
			}
		}
	}
	return n, nil
}

// Ping says whether clamd answers PONG.
func (c *Clamd) Ping(ctx context.Context) error {
	reply, err := c.command(ctx, "PING", nil)
	if err != nil {
		return err
	}
	if reply != "PONG" {
		return fmt.Errorf("%w: PING answered %q", ErrUnavailable, clip(reply))
	}
	return nil
}

// Version reads clamd's VERSION.
func (c *Clamd) Version(ctx context.Context) (Version, error) {
	reply, err := c.command(ctx, "VERSION", nil)
	if err != nil {
		return Version{}, err
	}
	v, err := ParseVersion(reply)
	if err != nil {
		return Version{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return v, nil
}

// maxReply bounds what is read of an answer; clamd's are a line.
const maxReply = 4 << 10

// command sends one null-terminated command (z<name>), then body, and reads
// the answer up to its terminating NUL. Anything that goes wrong on the way
// is ErrUnavailable, wrapping the caller's ctx.Err() when that is why, but
// for a stream body that could not be read (ErrUnreadable).
func (c *Clamd) command(ctx context.Context, name string, body func(io.Writer) error) (string, error) {
	dialer := net.Dialer{Timeout: c.o.ConnectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		if cerr := callerErr(ctx); cerr != nil {
			return "", fmt.Errorf("%w: reaching clamd: %w", ErrUnavailable, cerr)
		}
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = conn.Close() }()
	deadline := time.Now().Add(c.o.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	// A cancelled context ends the command at once.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	w := bufio.NewWriterSize(conn, 4+c.o.ChunkSize)
	_, werr := w.WriteString("z" + name + "\x00")
	if werr == nil && body != nil {
		werr = body(w)
	}
	if werr == nil {
		werr = w.Flush()
	}
	var src errSource
	if errors.As(werr, &src) {
		return "", src
	}
	// clamd that refuses a stream (its size limit) answers and closes while
	// the stream is still being written: its answer says why.
	reply, rerr := bufio.NewReaderSize(io.LimitReader(conn, maxReply), 512).ReadString(0)
	reply = strings.TrimSpace(strings.TrimRight(reply, "\x00"))
	cerr := callerErr(ctx)
	switch {
	case reply != "" && (rerr == nil || errors.Is(rerr, io.EOF)):
		if werr != nil && !strings.Contains(reply, "ERROR") {
			return "", fmt.Errorf("%w: sending %s: %v", ErrUnavailable, name, werr)
		}
		return reply, nil
	case cerr != nil:
		return "", fmt.Errorf("%w: %s: %w", ErrUnavailable, name, cerr)
	case werr != nil:
		return "", fmt.Errorf("%w: sending %s: %v", ErrUnavailable, name, werr)
	case rerr != nil && !errors.Is(rerr, io.EOF):
		return "", fmt.Errorf("%w: reading the answer to %s: %v", ErrUnavailable, name, rerr)
	}
	return "", fmt.Errorf("%w: %s answered nothing", ErrUnavailable, name)
}

// callerErr is the caller's cancellation or deadline, if that is what ended
// the command: the connection's deadline is the caller's when that comes
// first, and can fire a moment before the context says so.
func callerErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}

// parseScan reads INSTREAM's answer: "stream: OK" or "stream: <name> FOUND";
// "INSTREAM size limit exceeded. ERROR" is ErrTooLarge; anything else is
// ErrUnavailable.
func parseScan(reply string) (Verdict, error) {
	if reply == "stream: OK" {
		return Verdict{Clean: true}, nil
	}
	if strings.HasPrefix(reply, "INSTREAM size limit exceeded") {
		return Verdict{}, fmt.Errorf("%w: %s", ErrTooLarge, clip(reply))
	}
	if rest, ok := strings.CutPrefix(reply, "stream: "); ok {
		if name, ok := strings.CutSuffix(rest, " FOUND"); ok && name != "" && !strings.ContainsAny(name, " \t") {
			return Verdict{Signature: name}, nil
		}
	}
	return Verdict{}, fmt.Errorf("%w: INSTREAM answered %q", ErrUnavailable, clip(reply))
}

var (
	engineVersion   = regexp.MustCompile(`^\d+\.\d+(\.\d+)?$`)
	databaseVersion = regexp.MustCompile(`^\d+$`)
)

// ParseVersion reads clamd's answer to VERSION: "ClamAV 1.4.7/28210/Sun Dec
// 13 06:26:32 2026", the date in C's ctime form in clamd's time zone (UTC in
// the image), or "ClamAV 1.4.7" alone when no official database is loaded.
func ParseVersion(s string) (Version, error) {
	s = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), "\x00"))
	rest, ok := strings.CutPrefix(s, "ClamAV ")
	if !ok {
		return Version{}, fmt.Errorf("virusscan: not a clamd VERSION: %q", clip(s))
	}
	parts := strings.Split(rest, "/")
	if !engineVersion.MatchString(parts[0]) {
		return Version{}, fmt.Errorf("virusscan: no engine version in %q", clip(s))
	}
	switch len(parts) {
	case 1:
		return Version{Engine: parts[0]}, nil
	case 3:
		if !databaseVersion.MatchString(parts[1]) {
			return Version{}, fmt.Errorf("virusscan: no database version in %q", clip(s))
		}
		at, err := time.ParseInLocation(time.ANSIC, parts[2], time.UTC)
		if err != nil {
			return Version{}, fmt.Errorf("virusscan: no database date in %q", clip(s))
		}
		return Version{Engine: parts[0], Database: parts[1], Published: at}, nil
	}
	return Version{}, fmt.Errorf("virusscan: not a clamd VERSION: %q", clip(s))
}

// clip keeps an unexpected answer short enough for an error.
func clip(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}
