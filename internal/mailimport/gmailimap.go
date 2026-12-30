package mailimport

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/teamup/teamup/internal/safedial"
)

// A small IMAP client for Gmail. The IMAP library the other sources use
// refuses a FETCH answer carrying an item it does not know, and X-GM-LABELS
// is one, so the one Gmail source speaks the few commands it needs itself:
// LOGIN, LIST, EXAMINE, UID FETCH and LOGOUT, over TLS to imap.gmail.com.

// GmailHost and GmailPort are where Gmail's IMAP is.
const (
	GmailHost = "imap.gmail.com"
	GmailPort = 993
)

// gmConn is a signed-in connection to Gmail.
type gmConn struct {
	conn net.Conn
	br   *bufio.Reader
	n    int
	stop func()
	// answerContinue answers a server's "+" with an empty line, as a
	// refused XOAUTH2 sign-in needs before its NO.
	answerContinue bool
	closed         bool
	// maxLiteral is the largest literal kept (gmMaxLiteral when zero); a
	// larger one is read past and known by its size alone.
	maxLiteral int64
}

// Bounds on what Gmail's answers may hold, so a broken answer cannot make
// the parser grow without end.
const (
	// gmMaxToken bounds a line, an atom and a quoted string.
	gmMaxToken = 64 * 1024
	// gmMaxDepth bounds how deeply lists nest.
	gmMaxDepth = 16
	// gmMaxLiteral is the largest literal kept: a message the writer takes,
	// with room for Gmail's size to differ a little from what it sends.
	gmMaxLiteral = MaxMessageBytes + 1<<20
)

var errGmailAnswer = errors.New("mailimport: Gmail sent an answer too large to read")

// gmValue is one IMAP value: an atom or a quoted string (s), a literal (b,
// or over, its size, when it was too large to keep), or a list.
type gmValue struct {
	s      string
	b      []byte
	over   int64
	list   []gmValue
	isList bool
}

// text is the value as a string, whichever way it came.
func (v gmValue) text() string {
	if v.b != nil {
		return string(v.b)
	}
	return v.s
}

// bytes is the value's bytes, whichever way it came.
func (v gmValue) bytes() []byte {
	if v.b != nil {
		return v.b
	}
	if v.s == "" || strings.EqualFold(v.s, "NIL") {
		return nil
	}
	return []byte(v.s)
}

// gmNo is a tagged NO or BAD answer.
type gmNo struct {
	status string
	text   string
}

func (e *gmNo) Error() string { return "Gmail answered " + e.status + " " + e.text }

// limitAnswer is whether Gmail refused for its bandwidth limits, which it
// answers to LOGIN as well as to FETCH.
func (e *gmNo) limitAnswer() bool {
	t := strings.ToLower(e.text)
	return strings.Contains(t, "bandwidth") || strings.Contains(t, "exceeded")
}

// credentials is whether Gmail refused the app password itself: a wrong or
// revoked one, or an account that needs one made. Anything else at LOGIN
// (too many connections, a server busy) is Gmail's to settle, tried again.
func (e *gmNo) credentials() bool {
	t := strings.ToLower(e.text)
	for _, s := range []string{"[authenticationfailed]", "[authorizationfailed]", "invalid credentials",
		"application-specific password", "web browser"} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

// dialGmail connects and signs in with the app password.
func (s *Service) dialGmail(ctx context.Context, user, password string) (*gmConn, error) {
	return s.dialGmailWith(ctx, "LOGIN "+gmQuote(user)+" "+gmQuote(password), &sourceError{state: StateNeedsYou, sentence: SentenceGmailRefused})
}

// xoauth2 is the XOAUTH2 initial response for user and an access token.
func xoauth2(user, token string) string {
	return base64.StdEncoding.EncodeToString([]byte("user=" + user + "\x01auth=Bearer " + token + "\x01\x01"))
}

// dialGmailWith connects and signs in with the command signIn; refused is
// what a NO to it means.
func (s *Service) dialGmailWith(ctx context.Context, signIn string, refused *sourceError) (*gmConn, error) {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	addr := net.JoinHostPort(GmailHost, strconv.Itoa(GmailPort))
	if s.Endpoints.GmailAddr != "" {
		addr = s.Endpoints.GmailAddr
	}
	raw, err := (&safedial.Dialer{Timeout: dialTimeout}).DialContext(dctx, "tcp", addr)
	if err != nil {
		if errors.Is(err, safedial.ErrBlocked) {
			return nil, &sourceError{state: StateFailed, sentence: SentenceBlocked(GmailHost)}
		}
		return nil, &dialError{sentence: SentenceUnreachable(GmailHost, GmailPort), err: err}
	}
	cfg := &tls.Config{ServerName: GmailHost, MinVersion: tls.VersionTLS12, RootCAs: s.Endpoints.RootCAs}
	conn := tls.Client(raw, cfg)
	if err := conn.HandshakeContext(dctx); err != nil {
		_ = raw.Close()
		return nil, tlsRefusal(GmailHost, err)
	}
	c := &gmConn{conn: conn, br: bufio.NewReaderSize(conn, 64*1024), maxLiteral: s.maxLiteral}
	// A cancelled run closes the connection under whatever it is reading.
	done := make(chan struct{})
	c.stop = func() { close(done) }
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	if _, err := c.line(); err != nil {
		c.close()
		return nil, &dialError{sentence: SentenceUnreachable(GmailHost, GmailPort), err: err}
	}
	c.answerContinue = true
	_, err = c.cmd(signIn, nil)
	c.answerContinue = false
	if err != nil {
		c.close()
		var no *gmNo
		if errors.As(err, &no) {
			switch {
			case no.limitAnswer():
				// Google's daily limit, used up perhaps by the person's own
				// devices: the caller pauses for it.
				return nil, no
			case no.credentials():
				return nil, refused
			default:
				return nil, &dialError{sentence: SentenceGmailBusy, err: no}
			}
		}
		return nil, &dialError{sentence: SentenceUnreachable(GmailHost, GmailPort), err: err}
	}
	_ = conn.SetDeadline(time.Time{})
	return c, nil
}

func (c *gmConn) close() {
	if c.closed {
		return
	}
	c.closed = true
	if c.stop != nil {
		defer c.stop()
	}
	_ = c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.cmd("LOGOUT", nil)
	_ = c.conn.Close()
}

// gmPlain is whether s is printable ASCII, the only text a quoted string
// on the LOGIN line may carry.
func gmPlain(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// gmQuote is s as an IMAP quoted string.
func gmQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// commandDeadline bounds one command, which may carry a large message.
const commandDeadline = 10 * time.Minute

// cmd sends one command and reads its answer; each untagged line that is not
// a status answer goes to on. A NO or BAD answer is a *gmNo.
func (c *gmConn) cmd(line string, on func(v []gmValue) error) (map[string]string, error) {
	c.n++
	tag := "G" + strconv.Itoa(c.n)
	_ = c.conn.SetDeadline(time.Now().Add(commandDeadline))
	if _, err := io.WriteString(c.conn, tag+" "+line+"\r\n"); err != nil {
		return nil, err
	}
	codes := map[string]string{}
	for {
		first, err := c.token()
		if err != nil {
			return nil, err
		}
		if first == "+" {
			if _, err := c.line(); err != nil {
				return nil, err
			}
			if c.answerContinue {
				if _, err := io.WriteString(c.conn, "\r\n"); err != nil {
					return nil, err
				}
			}
			continue
		}
		if first != "*" {
			status, err := c.token()
			if err != nil {
				return nil, err
			}
			rest, err := c.line()
			if err != nil {
				return nil, err
			}
			rest = strings.TrimSpace(rest)
			if first != tag {
				continue
			}
			if !strings.EqualFold(status, "OK") {
				return codes, &gmNo{status: strings.ToUpper(status), text: rest}
			}
			return codes, nil
		}
		second, err := c.token()
		if err != nil {
			return nil, err
		}
		switch strings.ToUpper(second) {
		case "OK", "NO", "BAD", "BYE", "PREAUTH":
			rest, err := c.line()
			if err != nil {
				return nil, err
			}
			if i, j := strings.Index(rest, "["), strings.Index(rest, "]"); i >= 0 && j > i {
				name, val, _ := strings.Cut(rest[i+1:j], " ")
				codes[strings.ToUpper(name)] = val
			}
			continue
		}
		vals := []gmValue{{s: second}}
		for {
			b, err := c.br.Peek(1)
			if err != nil {
				return nil, err
			}
			if b[0] == ' ' {
				_, _ = c.br.ReadByte()
				continue
			}
			if b[0] == '\r' || b[0] == '\n' {
				if b[0] == '\r' {
					_, _ = c.br.ReadByte()
				}
				_, _ = c.br.ReadByte()
				break
			}
			v, err := c.value(0)
			if err != nil {
				return nil, err
			}
			vals = append(vals, v)
		}
		if on != nil {
			if err := on(vals); err != nil {
				return nil, err
			}
		}
	}
}

// line reads the rest of a line, up to gmMaxToken bytes.
func (c *gmConn) line() (string, error) {
	var b []byte
	for {
		part, err := c.br.ReadSlice('\n')
		if len(b)+len(part) > gmMaxToken {
			return "", errGmailAnswer
		}
		b = append(b, part...)
		switch {
		case err == nil:
			return string(b), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return "", err
		}
	}
}

// token reads up to the next space or line end.
func (c *gmConn) token() (string, error) {
	var b strings.Builder
	for {
		if b.Len() > gmMaxToken {
			return "", errGmailAnswer
		}
		ch, err := c.br.ReadByte()
		if err != nil {
			return "", err
		}
		if ch == ' ' {
			if b.Len() == 0 {
				continue
			}
			return b.String(), nil
		}
		if ch == '\r' || ch == '\n' {
			_ = c.br.UnreadByte()
			return b.String(), nil
		}
		b.WriteByte(ch)
	}
}

// value reads one value: a list, a quoted string, a literal or an atom (an
// atom may carry a bracketed section, such as BODY[HEADER.FIELDS (SUBJECT)]).
// depth is how deeply the value sits in lists.
func (c *gmConn) value(depth int) (gmValue, error) {
	if depth > gmMaxDepth {
		return gmValue{}, errGmailAnswer
	}
	ch, err := c.br.ReadByte()
	if err != nil {
		return gmValue{}, err
	}
	switch ch {
	case '(':
		out := gmValue{isList: true}
		for {
			b, err := c.br.Peek(1)
			if err != nil {
				return gmValue{}, err
			}
			switch b[0] {
			case ' ':
				_, _ = c.br.ReadByte()
				continue
			case ')':
				_, _ = c.br.ReadByte()
				return out, nil
			}
			v, err := c.value(depth + 1)
			if err != nil {
				return gmValue{}, err
			}
			out.list = append(out.list, v)
		}
	case '"':
		var b strings.Builder
		for {
			if b.Len() > gmMaxToken {
				return gmValue{}, errGmailAnswer
			}
			ch, err := c.br.ReadByte()
			if err != nil {
				return gmValue{}, err
			}
			switch ch {
			case '\\':
				if ch, err = c.br.ReadByte(); err != nil {
					return gmValue{}, err
				}
			case '"':
				return gmValue{s: b.String()}, nil
			}
			b.WriteByte(ch)
		}
	case '{':
		var num []byte
		for len(num) <= 20 {
			d, err := c.br.ReadByte()
			if err != nil {
				return gmValue{}, err
			}
			if d == '}' {
				break
			}
			num = append(num, d)
		}
		n, err := strconv.ParseInt(string(num), 10, 64)
		if err != nil || n < 0 {
			return gmValue{}, fmt.Errorf("mailimport: Gmail sent a bad literal size %q", num)
		}
		if _, err := c.br.Discard(2); err != nil { // CRLF
			return gmValue{}, err
		}
		limit := c.maxLiteral
		if limit <= 0 {
			limit = gmMaxLiteral
		}
		if n > limit {
			// Too large to keep: read past it, keeping its size.
			if _, err := io.CopyN(io.Discard, c.br, n); err != nil {
				return gmValue{}, err
			}
			return gmValue{over: n}, nil
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c.br, buf); err != nil {
			return gmValue{}, err
		}
		return gmValue{b: buf}, nil
	}
	var b strings.Builder
	b.WriteByte(ch)
	brackets := 0
	if ch == '[' {
		brackets = 1
	}
	for {
		if b.Len() > gmMaxToken {
			return gmValue{}, errGmailAnswer
		}
		p, err := c.br.Peek(1)
		if err != nil {
			return gmValue{}, err
		}
		ch := p[0]
		if brackets == 0 && (ch == ' ' || ch == '(' || ch == ')' || ch == '\r' || ch == '\n') {
			return gmValue{s: b.String()}, nil
		}
		if brackets > 0 && (ch == '\r' || ch == '\n') {
			return gmValue{}, errGmailAnswer
		}
		_, _ = c.br.ReadByte()
		switch ch {
		case '[':
			brackets++
		case ']':
			brackets--
		}
		b.WriteByte(ch)
	}
}

// gmFolder is a folder Gmail lists.
type gmFolder struct {
	raw   string
	name  string
	attrs []string
}

func (f gmFolder) has(attr string) bool {
	for _, a := range f.attrs {
		if strings.EqualFold(a, attr) {
			return true
		}
	}
	return false
}

// list is Gmail's folders, with their RFC 6154 attributes.
func (c *gmConn) list() ([]gmFolder, error) {
	var out []gmFolder
	_, err := c.cmd(`LIST "" "*"`, func(v []gmValue) error {
		if len(v) < 4 || !strings.EqualFold(v[0].s, "LIST") || !v[1].isList {
			return nil
		}
		f := gmFolder{raw: v[3].text(), name: decodeMUTF7(v[3].text())}
		for _, a := range v[1].list {
			f.attrs = append(f.attrs, a.s)
		}
		out = append(out, f)
		return nil
	})
	return out, err
}

// gmSelected is what opening a folder answered.
type gmSelected struct {
	exists   int
	validity int64
	next     int64
}

// examine opens a folder read-only.
func (c *gmConn) examine(raw string) (gmSelected, error) {
	var sel gmSelected
	codes, err := c.cmd("EXAMINE "+gmQuote(raw), func(v []gmValue) error {
		if len(v) >= 2 && strings.EqualFold(v[1].s, "EXISTS") {
			sel.exists, _ = strconv.Atoi(v[0].s)
		}
		return nil
	})
	if err != nil {
		return sel, err
	}
	sel.validity, _ = strconv.ParseInt(codes["UIDVALIDITY"], 10, 64)
	sel.next, _ = strconv.ParseInt(codes["UIDNEXT"], 10, 64)
	return sel, nil
}

// gmMessage is one FETCH answer.
type gmMessage struct {
	uid    int64
	flags  []string
	date   time.Time
	size   int64
	labels []string
	body   []byte
	header []byte
	// over is the size of a body too large to keep, which was read past.
	over int64
}

// fetch runs UID FETCH set items and hands each answer to on.
func (c *gmConn) fetch(set, items string, on func(m gmMessage) error) error {
	_, err := c.cmd("UID FETCH "+set+" ("+items+")", func(v []gmValue) error {
		if len(v) < 3 || !strings.EqualFold(v[1].s, "FETCH") || !v[2].isList {
			return nil
		}
		var m gmMessage
		kv := v[2].list
		for i := 0; i+1 < len(kv); i += 2 {
			val := kv[i+1]
			switch key := strings.ToUpper(kv[i].s); {
			case key == "UID":
				m.uid, _ = strconv.ParseInt(val.s, 10, 64)
			case key == "FLAGS":
				for _, f := range val.list {
					m.flags = append(m.flags, f.s)
				}
			case key == "INTERNALDATE":
				if t, err := time.Parse("2-Jan-2006 15:04:05 -0700", strings.TrimSpace(val.s)); err == nil {
					m.date = t.UTC()
				}
			case key == "RFC822.SIZE":
				m.size, _ = strconv.ParseInt(val.s, 10, 64)
			case key == "X-GM-LABELS":
				for _, l := range val.list {
					if t := l.text(); strings.HasPrefix(t, `\`) {
						m.labels = append(m.labels, t)
					} else {
						m.labels = append(m.labels, decodeMUTF7(t))
					}
				}
			case key == "BODY[]":
				m.body, m.over = val.bytes(), val.over
			case strings.HasPrefix(key, "BODY[HEADER"):
				m.header = val.bytes()
			}
		}
		return on(m)
	})
	return err
}

// decodeMUTF7 decodes IMAP's modified UTF-7 (RFC 3501, section 5.1.3), in
// which Gmail names its folders and labels.
func decodeMUTF7(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '&' {
			out.WriteByte(s[i])
			continue
		}
		end := strings.IndexByte(s[i:], '-')
		if end < 0 {
			out.WriteString(s[i:])
			break
		}
		chunk := s[i+1 : i+end]
		i += end
		if chunk == "" {
			out.WriteByte('&')
			continue
		}
		b, err := base64.RawStdEncoding.DecodeString(strings.ReplaceAll(chunk, ",", "/"))
		if err != nil || len(b)%2 != 0 {
			out.WriteString("&" + chunk + "-")
			continue
		}
		u := make([]uint16, len(b)/2)
		for j := range u {
			u[j] = uint16(b[2*j])<<8 | uint16(b[2*j+1])
		}
		out.WriteString(string(utf16.Decode(u)))
	}
	return out.String()
}
