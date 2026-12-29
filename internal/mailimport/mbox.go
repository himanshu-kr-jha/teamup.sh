package mailimport

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// The mbox writer of the export (spec section 10, "Export"). A message is
// written unchanged after a "From " line, with mboxrd's quoting (RFC 4155
// prescribes none and implementations differ, E-21): a body line that begins
// with any number of ">" and then "From " gets one more ">". Reading undoes
// exactly that, so the message comes back byte for byte.

// fromLine is the separator before a message: the time it was received, in
// UTC, as the C library's asctime writes it.
func fromLine(receivedAt time.Time) string {
	return "From MAILER-DAEMON " + receivedAt.UTC().Format(time.ANSIC) + "\n"
}

// writeMboxMessage writes one message: its separator, its bytes quoted, and
// the blank line that ends it.
func writeMboxMessage(dst io.Writer, receivedAt time.Time, src io.Reader) error {
	if _, err := io.WriteString(dst, fromLine(receivedAt)); err != nil {
		return err
	}
	if err := quoteMboxrd(dst, src); err != nil {
		return err
	}
	_, err := io.WriteString(dst, "\n")
	return err
}

// quoteMboxrd copies src to dst with mboxrd's quoting, whatever the sizes of
// the pieces src comes in, and makes sure the last line ends with a newline,
// which a message in an mbox must.
func quoteMboxrd(dst io.Writer, src io.Reader) error {
	q := &quoter{}
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if out := q.feed(buf[:n]); len(out) > 0 {
				if _, werr := dst.Write(out); werr != nil {
					return werr
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if out := q.finish(); len(out) > 0 {
		if _, err := dst.Write(out); err != nil {
			return err
		}
	}
	return nil
}

const fromWord = "From "

// quoter holds what it has seen of a line's start, which it cannot decide
// until it knows the line is not ">>>From ".
type quoter struct {
	atStart bool // the next byte starts a line (set once the first byte arrives)
	begun   bool
	gt      int // ">" seen at the start of this line
	match   int // bytes of "From " seen after them
	last    byte
	wrote   bool
}

func (q *quoter) feed(p []byte) []byte {
	if !q.begun {
		q.begun, q.atStart = true, true
	}
	out := make([]byte, 0, len(p)+8)
	for _, b := range p {
		if q.atStart {
			switch {
			case q.match == 0 && b == '>':
				q.gt++
				continue
			case b == fromWord[q.match]:
				q.match++
				if q.match == len(fromWord) {
					out = append(out, '>')
					out = append(out, bytes.Repeat([]byte{'>'}, q.gt)...)
					out = append(out, fromWord...)
					q.atStart, q.gt, q.match = false, 0, 0
					q.wrote, q.last = true, ' '
				}
				continue
			}
			// Not a separator after all: what was held goes out as it was.
			out = q.release(out)
			q.atStart = false
		}
		out = append(out, b)
		q.wrote, q.last = true, b
		if b == '\n' {
			q.atStart = true
		}
	}
	return out
}

func (q *quoter) release(out []byte) []byte {
	out = append(out, bytes.Repeat([]byte{'>'}, q.gt)...)
	out = append(out, fromWord[:q.match]...)
	if q.gt+q.match > 0 {
		q.wrote = true
		q.last = '>'
		if q.match > 0 {
			q.last = fromWord[q.match-1]
		}
	}
	q.gt, q.match = 0, 0
	return out
}

func (q *quoter) finish() []byte {
	var out []byte
	if q.atStart {
		out = q.release(out)
	}
	if q.wrote && q.last != '\n' {
		out = append(out, '\n')
	}
	return out
}

// countWriter counts the bytes written through it, which are the offsets
// the manifest names.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// entryName is the zip entry of a folder's mbox: its path, with the
// characters that are not safe in a file name replaced, nesting kept
// ("Archive/2024" is "Archive/2024.mbox").
func entryName(folderPath string) string {
	parts := strings.Split(folderPath, "/")
	for i, p := range parts {
		parts[i] = safeComponent(p)
	}
	return strings.Join(parts, "/") + ".mbox"
}

func safeComponent(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= 100 {
			break
		}
		n++
		switch {
		case r < 0x20 || r == 0x7f || r == utf8.RuneError, strings.ContainsRune(`\/:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	// Windows cannot make a name that ends in a dot, nor the old device
	// names, with or without an extension.
	if strings.HasSuffix(out, ".") {
		out = strings.TrimRight(out, ".") + strings.Repeat("_", len(out)-len(strings.TrimRight(out, ".")))
	}
	if reservedName(out) {
		out = "_" + out
	}
	return out
}

// reservedName says whether name is one of the names Windows keeps for
// devices (CON, PRN, AUX, NUL, COM1-9, LPT1-9), whatever its case.
func reservedName(name string) bool {
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9'
}

// uniqueEntryName is entryName, told apart from the names already used when
// two folders are made alike by it.
func uniqueEntryName(folderPath string, used map[string]bool) string {
	name := entryName(folderPath)
	for n := 2; used[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s (%d).mbox", strings.TrimSuffix(entryName(folderPath), ".mbox"), n)
	}
	used[strings.ToLower(name)] = true
	return name
}
