package virusscan_test

// AV-5: the clamd client (.scratch/mail/spec.md, section 11,
// "internal/virusscan"; .scratch/mail/stage-11-test-contract.md). The real
// clamd of the test services answers clean and found; FakeClamd, an
// in-process clamd, gives the answers the real one cannot be made to give on
// demand.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	"github.com/teamup/teamup/internal/virusscan"
)

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return c
}

func scan(t *testing.T, s virusscan.Scanner, data []byte) (virusscan.Verdict, error) {
	t.Helper()
	return s.Scan(ctx(t), bytes.NewReader(data), int64(len(data)))
}

// The real clamd, with only the test signature: a clean stream is clean, and
// EICAR, alone, in a .zip and behind a PNG header, is found by its name.
func TestClamdCleanAndFound(t *testing.T) {
	c := virusscantest.Clamd(t)
	v, err := scan(t, c, []byte("Nothing to see here.\n"))
	if err != nil || !v.Clean || v.Signature != "" || v.Infected() {
		t.Fatalf("a clean stream is clean: %+v %v", v, err)
	}
	if v.Mark() != virusscan.MarkClean {
		t.Errorf("and is marked %q, got %q", virusscan.MarkClean, v.Mark())
	}
	for name, data := range map[string][]byte{
		"eicar.txt": virusscantest.EICAR(),
		"eicar.zip": virusscantest.EICARZip(),
		"eicar.png": virusscantest.EICARPNG(),
	} {
		v, err := scan(t, c, data)
		if err != nil {
			t.Errorf("%s scans: %v", name, err)
			continue
		}
		if v.Clean || !v.Infected() || v.Signature != virusscantest.Signature {
			t.Errorf("%s is found as %s: %+v", name, virusscantest.Signature, v)
		}
	}
}

// INSTREAM sends 256 KiB chunks, each led by its length as 4 bytes in network
// byte order, and ends with a zero-length chunk; clamd gets every byte.
func TestClamdChunks(t *testing.T) {
	f := virusscantest.NewFakeClamd(t)
	c := virusscan.NewClamd(f.Addr(), virusscan.Options{})
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MiB
	v, err := scan(t, c, data)
	if err != nil || !v.Clean {
		t.Fatalf("the fake answers clean: %+v %v", v, err)
	}
	streams := f.Streams()
	if len(streams) != 1 {
		t.Fatalf("one stream, got %d", len(streams))
	}
	s := streams[0]
	if s.Command != "zINSTREAM" {
		t.Errorf("the command is zINSTREAM, got %q", s.Command)
	}
	want := []int{256 << 10, 256 << 10, 256 << 10, 256 << 10, 0}
	if !equalInts(s.Chunks, want) {
		t.Errorf("chunks of %v, got %v", want, s.Chunks)
	}
	if !bytes.Equal(s.Data, data) {
		t.Errorf("clamd got %d bytes of %d, or other bytes", len(s.Data), len(data))
	}

	// A stream shorter than its stated size was not all read: it is an
	// error, and never clean.
	v, err = c.Scan(ctx(t), bytes.NewReader(data[:100]), 200)
	if err == nil || v.Clean {
		t.Errorf("a short stream is an error, not clean: %+v %v", v, err)
	}
}

// Whatever keeps clamd from answering is ErrUnavailable, and never clean: a
// closed port, a stall past the timeout, a stream past clamd's limit, and an
// answer the client does not understand. PING and VERSION the same.
func TestClamdUnavailable(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 1<<20)
	short := virusscan.Options{Timeout: 200 * time.Millisecond, ConnectTimeout: 200 * time.Millisecond}
	expectUnavailable := func(t *testing.T, c *virusscan.Clamd) {
		t.Helper()
		v, err := scan(t, c, data)
		if !errors.Is(err, virusscan.ErrUnavailable) {
			t.Errorf("Scan answers ErrUnavailable, got %v", err)
		}
		if v.Clean || v.Infected() {
			t.Errorf("and no verdict: %+v", v)
		}
	}

	t.Run("closed port", func(t *testing.T) {
		c := virusscan.NewClamd(closedAddr(t), short)
		expectUnavailable(t, c)
		if err := c.Ping(ctx(t)); !errors.Is(err, virusscan.ErrUnavailable) {
			t.Errorf("Ping answers ErrUnavailable, got %v", err)
		}
		if _, err := c.Version(ctx(t)); !errors.Is(err, virusscan.ErrUnavailable) {
			t.Errorf("Version answers ErrUnavailable, got %v", err)
		}
	})
	t.Run("stall", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.Stall(5 * time.Second)
		c := virusscan.NewClamd(f.Addr(), short)
		start := time.Now()
		expectUnavailable(t, c)
		if err := c.Ping(ctx(t)); !errors.Is(err, virusscan.ErrUnavailable) {
			t.Errorf("a slow PONG is ErrUnavailable, got %v", err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("the timeout ends the wait: %s", took)
		}
	})
	t.Run("hold past the timeout", func(t *testing.T) {
		// The whole stream is in, and clamd takes too long to answer.
		f := virusscantest.NewFakeClamd(t)
		f.Hold(5 * time.Second)
		start := time.Now()
		expectUnavailable(t, virusscan.NewClamd(f.Addr(), short))
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("the timeout ends the wait: %s", took)
		}
	})
	t.Run("garbled answer", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		for _, answer := range []string{"hello", "stream: FOUND", "stream: Something ERROR", ""} {
			f.Answer(answer)
			expectUnavailable(t, virusscan.NewClamd(f.Addr(), virusscan.Options{}))
		}
		f.Pong("PANG")
		if err := virusscan.NewClamd(f.Addr(), virusscan.Options{}).Ping(ctx(t)); !errors.Is(err, virusscan.ErrUnavailable) {
			t.Errorf("an answer to PING other than PONG is ErrUnavailable, got %v", err)
		}
	})
	// The caller's own deadline or cancellation says so, beside
	// ErrUnavailable, so a caller does not count it as the scanner down.
	t.Run("caller's deadline", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.Stall(5 * time.Second)
		c := virusscan.NewClamd(f.Addr(), virusscan.Options{})
		cx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		v, err := c.Scan(cx, bytes.NewReader(data), int64(len(data)))
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, virusscan.ErrUnavailable) || v.Clean {
			t.Errorf("a scan past the caller's deadline says so, and is not clean: %+v %v", v, err)
		}
	})
	t.Run("caller cancels", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.Hold(5 * time.Second)
		c := virusscan.NewClamd(f.Addr(), virusscan.Options{MaxConcurrent: 1})
		cx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()
		// One scan holds the only turn; the second waits for it.
		first := make(chan error, 1)
		go func() {
			_, err := c.Scan(cx, strings.NewReader("first"), -1)
			first <- err
		}()
		time.Sleep(50 * time.Millisecond)
		v, err := c.Scan(cx, strings.NewReader("second"), -1)
		if !errors.Is(err, context.Canceled) || v.Clean {
			t.Errorf("a scan cancelled while waiting for its turn says so: %+v %v", v, err)
		}
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Errorf("a scan cancelled while clamd works on it says so: %v", err)
		}
	})
	t.Run("an outage is not the caller's", func(t *testing.T) {
		_, err := scan(t, virusscan.NewClamd(closedAddr(t), short), data)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a closed port is not the caller's cancellation: %v", err)
		}
	})
}

// A stream clamd will not take whole (its StreamMaxLength) is ErrTooLarge,
// not the scanner down; a stream that cannot be read whole is ErrUnreadable,
// even when its size was not known: a prefix is never scanned as the file.
func TestClamdRefusesWhatItCannotReadWhole(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 1<<20)
	t.Run("clamd's size limit", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.LimitAt(300 << 10)
		v, err := scan(t, virusscan.NewClamd(f.Addr(), virusscan.Options{}), data)
		if !errors.Is(err, virusscan.ErrTooLarge) || errors.Is(err, virusscan.ErrUnavailable) || v.Clean {
			t.Errorf("clamd's size limit is ErrTooLarge, not unavailable, not clean: %+v %v", v, err)
		}
	})
	f := virusscantest.NewFakeClamd(t)
	c := virusscan.NewClamd(f.Addr(), virusscan.Options{})
	for name, tc := range map[string]struct {
		r    io.Reader
		size int64
	}{
		"truncated, size unknown": {io.MultiReader(bytes.NewReader(data[:100]), failing{io.ErrUnexpectedEOF}), -1},
		"broken, size unknown":    {io.MultiReader(bytes.NewReader(data[:100]), failing{errors.New("connection reset")}), -1},
		"shorter than its size":   {bytes.NewReader(data[:100]), 200},
		"longer than its size":    {bytes.NewReader(data[:300]), 200},
	} {
		v, err := c.Scan(ctx(t), tc.r, tc.size)
		if !errors.Is(err, virusscan.ErrUnreadable) || errors.Is(err, virusscan.ErrUnavailable) || v.Clean {
			t.Errorf("%s: ErrUnreadable, not unavailable, not clean: %+v %v", name, v, err)
		}
	}
	for _, s := range f.Streams() {
		if n := len(s.Chunks); n > 0 && s.Chunks[n-1] == 0 {
			t.Errorf("an unreadable stream was ended as if whole: %v", s.Chunks)
		}
	}
	// Exactly its size, or read to io.EOF, is scanned.
	if v, err := c.Scan(ctx(t), bytes.NewReader(data[:200]), 200); err != nil || !v.Clean {
		t.Errorf("a stream of exactly its size is scanned: %+v %v", v, err)
	}
	if v, err := c.Scan(ctx(t), bytes.NewReader(data[:200]), -1); err != nil || !v.Clean {
		t.Errorf("a stream read to its end is scanned: %+v %v", v, err)
	}
}

// Spool copies a slow source to a local file before a scan takes its turn,
// up to a cap.
func TestSpool(t *testing.T) {
	data := bytes.Repeat([]byte("spooled "), 1000)
	sp, err := virusscan.Spool(t.TempDir(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if sp.Size() != int64(len(data)) {
		t.Errorf("the spool holds %d bytes, want %d", sp.Size(), len(data))
	}
	got, err := io.ReadAll(sp)
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("it reads back from its start: %d bytes, %v", len(got), err)
	}
	if _, err := sp.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	f := &virusscantest.Fake{}
	if v, err := f.Scan(ctx(t), sp, sp.Size()); err != nil || !v.Clean {
		t.Errorf("and scans: %+v %v", v, err)
	}
	name := sp.Name()
	if err := sp.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Close removes the file: %v", err)
	}

	dir := t.TempDir()
	if _, err := virusscan.Spool(dir, bytes.NewReader(data), int64(len(data))-1); !errors.Is(err, virusscan.ErrTooLarge) {
		t.Errorf("past the cap is ErrTooLarge, got %v", err)
	}
	if _, err := virusscan.Spool(dir, io.MultiReader(bytes.NewReader(data), failing{io.ErrUnexpectedEOF}), 1<<20); !errors.Is(err, virusscan.ErrUnreadable) {
		t.Errorf("a source that breaks is ErrUnreadable, got %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a spool that failed leaves nothing behind: %v", left)
	}
}

// failing is a reader that fails with err.
type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// One process sends clamd at most four scans at once, matching its MaxThreads.
func TestClamdAtMostFourAtOnce(t *testing.T) {
	f := virusscantest.NewFakeClamd(t)
	f.Hold(300 * time.Millisecond)
	c := virusscan.NewClamd(f.Addr(), virusscan.Options{})
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := c.Scan(ctx(t), strings.NewReader("clean enough"), -1)
			if err == nil && !v.Clean {
				err = errors.New("not clean")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("every scan finishes: %v", err)
		}
	}
	if got := len(f.Streams()); got != 10 {
		t.Errorf("ten streams reached clamd, got %d", got)
	}
	if most := f.MostAtOnce(); most > 4 || most < 2 {
		t.Errorf("at most four at once, and more than one: %d", most)
	}
}

// VERSION reads "ClamAV <engine>/<database>/<date>", the date as clamd
// prints it (C's ctime, in the container's UTC); with no official database
// loaded, as in the tests, clamd answers the engine alone.
func TestParseVersion(t *testing.T) {
	for _, c := range []struct {
		in       string
		engine   string
		database string
		date     time.Time
	}{
		{"ClamAV 1.4.7/28210/Sun Dec 13 06:26:32 2026", "1.4.7", "28210", time.Date(2026, 12, 13, 6, 26, 32, 0, time.UTC)},
		{"ClamAV 1.5.5/28226/Tue Dec 29 09:24:02 2026\x00", "1.5.5", "28226", time.Date(2026, 12, 29, 9, 24, 2, 0, time.UTC)},
		{"ClamAV 1.4.7/27500/Thu Jan  1 04:05:06 2026\n", "1.4.7", "27500", time.Date(2026, 1, 1, 4, 5, 6, 0, time.UTC)},
		{"ClamAV 1.4.7", "1.4.7", "", time.Time{}},
	} {
		v, err := virusscan.ParseVersion(c.in)
		if err != nil {
			t.Errorf("%q parses: %v", c.in, err)
			continue
		}
		if v.Engine != c.engine || v.Database != c.database || !v.Published.Equal(c.date) {
			t.Errorf("%q reads as %+v, want %s %s %s", c.in, v, c.engine, c.database, c.date)
		}
	}
	for _, bad := range []string{"", "PONG", "ClamAV", "ClamAV x.y", "clamav 1.4.7", "ClamAV 1.4.7/28210", "ClamAV 1.4.7/abc/Sun Dec 13 06:26:32 2026",
		"ClamAV 1.4.7/28210/yesterday", "INSTREAM size limit exceeded. ERROR"} {
		if v, err := virusscan.ParseVersion(bad); err == nil {
			t.Errorf("%q is an error, read as %+v", bad, v)
		}
	}
}

// With no scanner configured nothing is scanned, which is neither clean nor
// infected: the file is marked off. PING says it is off, not down.
func TestOffScansNothing(t *testing.T) {
	s := virusscan.New("")
	read := &countingReader{r: bytes.NewReader(virusscantest.EICAR())}
	v, err := s.Scan(ctx(t), read, 68)
	if err != nil {
		t.Fatalf("an unscanned file is not an error: %v", err)
	}
	if v.Clean || v.Infected() || !v.NotScanned || v.Mark() != virusscan.MarkOff {
		t.Errorf("not scanned, marked off: %+v %q", v, v.Mark())
	}
	if read.n != 0 {
		t.Errorf("and nothing was read: %d bytes", read.n)
	}
	if err := s.Ping(ctx(t)); !errors.Is(err, virusscan.ErrOff) || errors.Is(err, virusscan.ErrUnavailable) {
		t.Errorf("Ping says off, not unavailable: %v", err)
	}
	if virusscan.Enabled(s) {
		t.Errorf("Off is not enabled")
	}
	if c := virusscan.New("127.0.0.1:3310"); !virusscan.Enabled(c) {
		t.Errorf("an address makes a clamd client: %T", c)
	}
}

// Fake, which the other packages' tests use, answers as the real clamd does:
// the same name for EICAR alone, in a stored .zip, behind a PNG header and as
// a base64 attachment of a message; ErrUnavailable while down; and it counts
// what it was given.
func TestFakeAnswersAsClamd(t *testing.T) {
	f := &virusscantest.Fake{}
	msg := virusscantest.EICARMessage("eicar.zip", virusscantest.EICARZip())
	for name, data := range map[string][]byte{
		"txt": virusscantest.EICAR(), "zip": virusscantest.EICARZip(), "png": virusscantest.EICARPNG(),
		"message": msg, "plain message": virusscantest.EICARMessage("eicar.txt", virusscantest.EICAR()),
	} {
		v, err := scan(t, f, data)
		if err != nil || v.Signature != virusscantest.Signature {
			t.Errorf("%s is found: %+v %v", name, v, err)
		}
	}
	if v, err := scan(t, f, []byte("clean")); err != nil || !v.Clean {
		t.Errorf("clean is clean: %+v %v", v, err)
	}
	if f.Streams() != 6 {
		t.Errorf("six streams, got %d", f.Streams())
	}
	f.Down(true)
	if v, err := scan(t, f, []byte("clean")); !errors.Is(err, virusscan.ErrUnavailable) || v.Clean {
		t.Errorf("down is ErrUnavailable: %+v %v", v, err)
	}
	if err := f.Ping(ctx(t)); !errors.Is(err, virusscan.ErrUnavailable) {
		t.Errorf("and Ping too: %v", err)
	}
	f.Down(false)
	if err := f.Ping(ctx(t)); err != nil {
		t.Errorf("back up: %v", err)
	}

	// The real clamd agrees on the message, so a test using Fake for it
	// stands for the real thing.
	if v, err := scan(t, virusscantest.Clamd(t), msg); err != nil || v.Signature != virusscantest.Signature {
		t.Errorf("the real clamd finds the message's attachment: %+v %v", v, err)
	}
}

type countingReader struct {
	r interface{ Read([]byte) (int, error) }
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// closedAddr is an address on this machine nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}
