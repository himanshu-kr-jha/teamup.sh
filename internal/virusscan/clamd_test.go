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
	"net"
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
	t.Run("size limit", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.LimitAt(300 << 10)
		expectUnavailable(t, virusscan.NewClamd(f.Addr(), virusscan.Options{}))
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
	t.Run("cancelled", func(t *testing.T) {
		f := virusscantest.NewFakeClamd(t)
		f.Stall(5 * time.Second)
		c := virusscan.NewClamd(f.Addr(), virusscan.Options{})
		cx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		v, err := c.Scan(cx, bytes.NewReader(data), int64(len(data)))
		if !errors.Is(err, virusscan.ErrUnavailable) || v.Clean {
			t.Errorf("a cancelled scan is ErrUnavailable, not clean: %+v %v", v, err)
		}
	})
}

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
