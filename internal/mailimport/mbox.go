package mailimport

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"
	"unicode/utf8"
)

// Reading an mbox as a stream (mail stage 10, slice 10c), and Takeout's
// labels. A message starts at a line "From <address> <date>" and ends at the
// next one; a body line that began with any number of ">" and then "From "
// had one more ">" put in front of it by the writer (mboxrd, the spec's
// E-21), so reading takes exactly one off. Nothing more than one message is
// held in memory, and a message over MaxMessageBytes is counted, never kept.

// errNotMbox is a file whose first line is not a "From " line.
var errNotMbox = errors.New("mailimport: not an mbox")

// fromLineMax is how much of a "From " line is looked at.
const fromLineMax = 4096

// mboxMessage is one message of an mbox.
type mboxMessage struct {
	// raw is the message with CRLF line ends and the writer's quoting taken
	// off, without the blank separator line; nil when it is over
	// MaxMessageBytes, and then size says how large it is.
	raw  []byte
	size int64
	// receivedAt is the date of its "From " line, or zero.
	receivedAt time.Time
	// subject is kept only for a message that is not kept whole.
	subject string
	// start is the offset of its "From " line in the file; end is where the
	// next message's begins, or the end of the file.
	start, end int64
}

type mboxReader struct {
	br     *bufio.Reader
	pos    int64
	head   []byte
	headAt int64
	// dated says the file's first "From " line carries a date: from then on
	// a line is a separator only when it does too, so an unquoted mboxo
	// body line such as "From the team: hi" does not split a message.
	dated bool
}

// newMboxReader reads r, which begins at offset base of the file; the
// offsets it answers count from the file's start.
func newMboxReader(r io.Reader, base int64) *mboxReader {
	return &mboxReader{br: bufio.NewReaderSize(r, 256<<10), pos: base}
}

// next is the next message, or io.EOF after the last. The first line a
// reader sees must be a "From " line, or it answers errNotMbox.
func (m *mboxReader) next() (*mboxMessage, error) {
	if m.head == nil {
		if err := m.skipBlank(); err != nil {
			return nil, err
		}
		peek, err := m.br.Peek(fromLineMax)
		if len(peek) == 0 {
			if err == nil || errors.Is(err, io.EOF) {
				return nil, io.EOF
			}
			return nil, err
		}
		if !isFromLine(peek) {
			return nil, errNotMbox
		}
		if err := m.takeHead(); err != nil {
			return nil, err
		}
		m.dated = !parseFromDate(m.head).IsZero()
	}
	msg := &mboxMessage{start: m.headAt, receivedAt: parseFromDate(m.head)}
	m.head = nil
	var buf bytes.Buffer
	var size int64
	over := false
	var last byte
	// blank says the line before is empty, as a separator's always is.
	blank := false
	emit := func(p []byte) {
		if len(p) == 0 {
			return
		}
		size += int64(len(p))
		last = p[len(p)-1]
		if over {
			return
		}
		if size > MaxMessageBytes {
			over = true
			msg.subject = subjectOf(buf.Bytes())
			buf = bytes.Buffer{}
			return
		}
		buf.Write(p)
	}
	for {
		peek, err := m.br.Peek(fromLineMax)
		if len(peek) == 0 {
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			break
		}
		if blank && m.separator(peek) {
			if err := m.takeHead(); err != nil {
				return nil, err
			}
			break
		}
		blank = bytes.HasPrefix(peek, []byte("\n")) || bytes.HasPrefix(peek, []byte("\r\n"))
		quoted := leadingQuotes(peek)
		first := true
		for {
			piece, err := m.br.ReadSlice('\n')
			m.pos += int64(len(piece))
			data := piece
			if first && quoted > 0 {
				data = data[1:]
			}
			first = false
			if n := len(data); n > 0 && data[n-1] == '\n' {
				bare := (n == 1 && last != '\r') || (n >= 2 && data[n-2] != '\r')
				if bare {
					emit(data[:n-1])
					emit([]byte("\r\n"))
				} else {
					emit(data)
				}
			} else {
				emit(data)
			}
			if err == nil {
				break
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	if m.head != nil {
		msg.end = m.headAt
	} else {
		msg.end = m.pos
	}
	if over {
		msg.size = size
		return msg, nil
	}
	raw := buf.Bytes()
	if bytes.HasSuffix(raw, []byte("\r\n\r\n")) {
		raw = raw[:len(raw)-2]
	}
	msg.raw, msg.size = raw, int64(len(raw))
	return msg, nil
}

// skipBlank takes off blank lines before a message.
func (m *mboxReader) skipBlank() error {
	for {
		p, err := m.br.Peek(2)
		switch {
		case len(p) >= 1 && p[0] == '\n':
			if _, err := m.br.Discard(1); err != nil {
				return err
			}
			m.pos++
		case len(p) >= 2 && p[0] == '\r' && p[1] == '\n':
			if _, err := m.br.Discard(2); err != nil {
				return err
			}
			m.pos += 2
		default:
			if len(p) == 0 && err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			return nil
		}
	}
}

// separator says whether the line at p begins the next message.
func (m *mboxReader) separator(p []byte) bool {
	if !isFromLine(p) {
		return false
	}
	if !m.dated {
		return true
	}
	if i := bytes.IndexByte(p, '\n'); i >= 0 {
		p = p[:i]
	}
	return !parseFromDate(bytes.TrimRight(p, "\r")).IsZero()
}

// takeHead reads the "From " line the reader stands at as the next
// message's head.
func (m *mboxReader) takeHead() error {
	at := m.pos
	var line []byte
	for {
		piece, err := m.br.ReadSlice('\n')
		m.pos += int64(len(piece))
		if room := fromLineMax - len(line); room > 0 {
			line = append(line, piece[:min(room, len(piece))]...)
		}
		if err == nil || errors.Is(err, io.EOF) {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
	m.head, m.headAt = line, at
	return nil
}

// isFromLine says whether the start of a line is an mbox "From " line:
// "From ", an address or "-", and a date with a time in it. A body line that
// merely begins with "From " is told apart by that.
func isFromLine(p []byte) bool {
	if !bytes.HasPrefix(p, []byte("From ")) {
		return false
	}
	line := p
	if i := bytes.IndexByte(p, '\n'); i >= 0 {
		line = p[:i]
	}
	rest := string(line[5:])
	return len(strings.Fields(rest)) >= 2 && strings.Contains(rest, ":")
}

// leadingQuotes is how many ">" begin a line that goes on with "From ", or 0.
func leadingQuotes(p []byte) int {
	i := 0
	for i < len(p) && p[i] == '>' {
		i++
	}
	if i > 0 && bytes.HasPrefix(p[i:], []byte("From ")) {
		return i
	}
	return 0
}

// parseFromDate is the date of a "From " line, in the layouts mail programs
// write it, or zero.
func parseFromDate(line []byte) time.Time {
	rest := strings.TrimSpace(string(line[min(5, len(line)):]))
	_, date, ok := strings.Cut(rest, " ")
	if !ok {
		return time.Time{}
	}
	date = strings.TrimSpace(date)
	for _, layout := range []string{"Mon Jan _2 15:04:05 2006", "Mon Jan _2 15:04:05 -0700 2006", "Mon Jan _2 15:04:05 MST 2006"} {
		if t, err := time.Parse(layout, date); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// crlf is a message with every bare LF made CRLF.
func crlf(raw []byte) []byte {
	if bytes.IndexByte(raw, '\n') < 0 {
		return raw
	}
	var out bytes.Buffer
	out.Grow(len(raw) + len(raw)/40)
	for i, c := range raw {
		if c == '\n' && (i == 0 || raw[i-1] != '\r') {
			out.WriteByte('\r')
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

// stripTakeoutHeaders takes the X-Gmail-Labels and X-GM-THRID headers off a
// message, so it is what IMAP would have brought, and answers the labels'
// value and whether the header was there.
func stripTakeoutHeaders(raw []byte) ([]byte, string) {
	out, labels, _ := takeoutHeaders(raw)
	return out, labels
}

// takeoutHeaders is stripTakeoutHeaders, saying whether X-Gmail-Labels was
// there at all, which is what tells a Takeout mbox from any other.
func takeoutHeaders(raw []byte) ([]byte, string, bool) {
	labels, found := "", false
	var out bytes.Buffer
	skipping, inLabels, inHeader := false, false, true
	for _, line := range bytes.SplitAfter(raw, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if !inHeader {
			out.Write(line)
			continue
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			inHeader = false
			out.Write(line)
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if skipping {
				if inLabels {
					labels += " " + strings.TrimSpace(string(line))
				}
				continue
			}
			out.Write(line)
			continue
		}
		name, value, _ := strings.Cut(string(line), ":")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "x-gmail-labels":
			skipping, inLabels, found = true, true, true
			labels = strings.TrimSpace(value)
		case "x-gm-thrid":
			skipping, inLabels = true, false
		default:
			skipping, inLabels = false, false
			out.Write(line)
		}
	}
	return out.Bytes(), labels, found
}

// labelPlan is where a Takeout message goes and what it is marked.
type labelPlan struct {
	targets  []sourceFolder
	keywords []string
	skip     bool
}

// GmailFolder is the folder Gmail's labels go under.
const GmailFolder = "Imported from Gmail"

// takeoutPlan maps a Takeout message's X-Gmail-Labels as Gmail's IMAP labels
// are mapped (the spec's "Folders and labels"): Inbox, Sent and Drafts to
// their folders, anything else to Archive, Starred to $flagged, Unread (its
// absence is read) to $seen, Important, the categories and Chat dropped,
// Spam never, Trash only when asked, and every other label a folder under
// "Imported from Gmail".
func takeoutPlan(header string, opts Options) labelPlan {
	var inbox, sent, drafts, starred, unread, spam, trash bool
	var user [][]string
	seen := map[string]bool{}
	for _, l := range splitLabels(header) {
		switch low := strings.ToLower(l); {
		case low == "inbox":
			inbox = true
		case low == "sent":
			sent = true
		case low == "drafts" || low == "draft":
			drafts = true
		case low == "starred":
			starred = true
		case low == "unread":
			unread = true
		case low == "spam":
			spam = true
		case low == "trash":
			trash = true
		case low == "opened", low == "archived", low == "important", low == "chat", low == "priority inbox",
			strings.HasPrefix(low, "category "):
		default:
			path := []string{GmailFolder}
			for _, seg := range strings.Split(l, "/") {
				if seg = strings.TrimSpace(seg); seg != "" {
					path = append(path, seg)
				}
			}
			if k := strings.Join(path, "/"); len(path) > 1 && !seen[k] {
				seen[k] = true
				user = append(user, path)
			}
		}
	}
	if spam || (trash && !opts.Trash) {
		return labelPlan{skip: true}
	}
	var p labelPlan
	switch {
	case trash:
		p.targets = append(p.targets, sourceFolder{role: "trash"})
	default:
		if inbox {
			p.targets = append(p.targets, sourceFolder{role: "inbox"})
		}
		if sent {
			p.targets = append(p.targets, sourceFolder{role: "sent"})
		}
		if drafts {
			p.targets = append(p.targets, sourceFolder{role: "drafts"})
		}
		if !inbox && !sent && !drafts {
			p.targets = append(p.targets, sourceFolder{role: "archive"})
		}
		for _, path := range user {
			p.targets = append(p.targets, sourceFolder{path: path})
		}
	}
	if !unread {
		p.keywords = append(p.keywords, "$seen")
	}
	if starred {
		p.keywords = append(p.keywords, "$flagged")
	}
	if drafts {
		p.keywords = append(p.keywords, "$draft")
	}
	return p
}

// splitLabels is the comma-separated labels of X-Gmail-Labels; a label with
// a comma in it is quoted.
func splitLabels(header string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		l := strings.TrimSpace(cur.String())
		cur.Reset()
		if dec, err := new(mime.WordDecoder).DecodeHeader(l); err == nil {
			l = dec
		}
		if l != "" {
			out = append(out, l)
		}
	}
	for _, c := range header {
		switch {
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			flush()
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return out
}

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
