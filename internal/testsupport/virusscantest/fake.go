package virusscantest

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"sync"

	"github.com/teamup/teamup/internal/virusscan"
)

// Fake is a virusscan.Scanner for tests that need a verdict but not a
// container. It answers as the test clamd does: Signature for a stream
// holding the EICAR string as it is (a plain file, a stored .zip, behind a
// PNG header) or in base64 (a message's attachment), clean otherwise, and
// ErrUnavailable while Down. It counts the streams and bytes it was given,
// so a test can prove nothing was scanned. The zero value is ready; it is
// safe for concurrent use.
type Fake struct {
	mu      sync.Mutex
	down    bool
	streams int
	bytes   int64
	version virusscan.Version
}

var _ virusscan.Scanner = (*Fake)(nil)

// Down makes every call answer ErrUnavailable, or answer again.
func (f *Fake) Down(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

// SetVersion is what Version answers from now on.
func (f *Fake) SetVersion(v virusscan.Version) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = v
}

// Streams is how many scans reached the scanner while it answered.
func (f *Fake) Streams() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams
}

// Bytes is how many bytes those scans held.
func (f *Fake) Bytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bytes
}

func (f *Fake) isDown() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.down
}

// Scan reads r whole and looks for the EICAR string.
func (f *Fake) Scan(ctx context.Context, r io.Reader, size int64) (virusscan.Verdict, error) {
	if f.isDown() {
		return virusscan.Verdict{}, fmt.Errorf("%w: the fake is down", virusscan.ErrUnavailable)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return virusscan.Verdict{}, fmt.Errorf("%w: %w", virusscan.ErrUnreadable, err)
	}
	if err := ctx.Err(); err != nil {
		return virusscan.Verdict{}, fmt.Errorf("%w: %w", virusscan.ErrUnavailable, err)
	}
	if size >= 0 && int64(len(data)) != size {
		return virusscan.Verdict{}, fmt.Errorf("%w: read %d of %d bytes", virusscan.ErrUnreadable, len(data), size)
	}
	f.mu.Lock()
	f.streams++
	f.bytes += int64(len(data))
	f.mu.Unlock()
	if carriesEICAR(data) {
		return virusscan.Verdict{Signature: Signature}, nil
	}
	return virusscan.Verdict{Clean: true}, nil
}

// Ping answers unless the fake is down.
func (f *Fake) Ping(context.Context) error {
	if f.isDown() {
		return fmt.Errorf("%w: the fake is down", virusscan.ErrUnavailable)
	}
	return nil
}

// Version is what SetVersion set (the engine 1.4.7 alone by default, as the
// test clamd answers), unless the fake is down.
func (f *Fake) Version(context.Context) (virusscan.Version, error) {
	if f.isDown() {
		return virusscan.Version{}, fmt.Errorf("%w: the fake is down", virusscan.ErrUnavailable)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.version == (virusscan.Version{}) {
		return virusscan.Version{Engine: "1.4.7"}, nil
	}
	return f.version, nil
}

// carriesEICAR finds the string as it is, or inside any run of base64 lines,
// as a message's attachment holds it.
func carriesEICAR(data []byte) bool {
	eicar := EICAR()
	if bytes.Contains(data, eicar) {
		return true
	}
	var run bytes.Buffer
	check := func() bool {
		defer run.Reset()
		if run.Len() < 4 {
			return false
		}
		dec, err := base64.StdEncoding.DecodeString(run.String())
		return err == nil && bytes.Contains(dec, eicar)
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		if len(line) > 0 && isBase64(line) {
			run.Write(line)
			continue
		}
		if check() {
			return true
		}
	}
	return check()
}

func isBase64(line []byte) bool {
	for _, c := range line {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/', c == '=':
		default:
			return false
		}
	}
	return true
}
