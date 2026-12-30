package imaptest

// A fake Gmail for the stage 10 tests. go-imap's server cannot answer
// X-GM-LABELS (it refuses a FETCH item it does not know), so this is a small
// IMAP server of its own over TLS that speaks only what the importer says to
// Gmail: LOGIN, LIST, SELECT and EXAMINE, UID FETCH and LOGOUT. It lists
// Gmail's folders as Gmail does, with RFC 6154 attributes under a \Noselect
// "[Gmail]" (or a translated "[Google Mail]"), holds every message but Spam
// and Trash in All Mail with X-GM-LABELS, and records what it was asked.

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"crypto/x509"
)

// GmailUser is the address the fake Gmail accepts.
const GmailUser = "old@gmail.test"

// GmailPassword is the app password it accepts until a test changes it.
const GmailPassword = "abcdefghijklmnop"

// GmailHost is the name its certificate is for, which the importer checks
// whatever address it dials.
const GmailHost = "imap.gmail.com"

// Gmail is a running fake.
type Gmail struct {
	// Host and Port are where it listens.
	Host string
	Port int
	// RootCAs trusts its certificate.
	RootCAs *x509.CertPool

	translated bool

	mu         sync.Mutex
	password   string
	validity   uint32
	nextUID    uint32
	all        []gmail
	spam       []gmail
	trash      []gmail
	selected   []string
	bodyBytes  int64
	cutoffAt   int64
	logins     int
	loginFails int
	// The organization's connection (slice 10d): tokens it takes for an
	// address, tokens revoked since, and every SASL string it was given.
	tokens  map[string]string
	revoked map[string]bool
	sasl    []string
	// refuseLogin, when set, is the text of a NO every LOGIN gets.
	refuseLogin string
	// understate reports every RFC822.SIZE as 1.
	understate bool
	// withheld are UIDs whose body fetch answers OK with no message.
	withheld map[uint32]bool
	// noUIDNext leaves UIDNEXT out of SELECT and EXAMINE.
	noUIDNext bool
}

type gmail struct {
	uid    uint32
	raw    []byte
	at     time.Time
	flags  []string
	labels []string
}

// GmailOptions shape a fake.
type GmailOptions struct {
	// Translated names the system folders as a German account sees them,
	// under "[Google Mail]".
	Translated bool
}

// StartGmail runs a fake Gmail until the test ends.
func StartGmail(t testing.TB, o GmailOptions) *Gmail {
	t.Helper()
	g := &Gmail{Host: "127.0.0.1", translated: o.Translated, password: GmailPassword, validity: 1001, nextUID: 1}
	cert, pool := certificate(t, []string{GmailHost, "127.0.0.1"})
	g.RootCAs = pool
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	g.Port = ln.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(c, done)
		}
	}()
	t.Cleanup(func() { close(done); _ = ln.Close() })
	return g
}

// Addr is host:port.
func (g *Gmail) Addr() string { return net.JoinHostPort(g.Host, strconv.Itoa(g.Port)) }

// SetPassword changes the app password the fake takes.
func (g *Gmail) SetPassword(p string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.password = p
}

// Add puts a message in All Mail with its Gmail labels (system labels as
// "\Inbox", user labels as their names), its date and IMAP flags.
func (g *Gmail) Add(t testing.TB, labels []string, raw []byte, at time.Time, flags ...string) {
	t.Helper()
	g.add(&g.all, labels, raw, at, flags)
}

// AddSpam puts a message in Spam, which is not in All Mail.
func (g *Gmail) AddSpam(t testing.TB, raw []byte, at time.Time) {
	t.Helper()
	g.add(&g.spam, []string{`\Spam`}, raw, at, nil)
}

// AddTrash puts a message in Trash, which is not in All Mail.
func (g *Gmail) AddTrash(t testing.TB, raw []byte, at time.Time, flags ...string) {
	t.Helper()
	g.add(&g.trash, []string{`\Trash`}, raw, at, flags)
}

func (g *Gmail) add(into *[]gmail, labels []string, raw []byte, at time.Time, flags []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	uid := uint32(len(*into)) + 1
	if g.nextUID > uid {
		uid = g.nextUID
	}
	g.nextUID = uid
	*into = append(*into, gmail{uid: uid, raw: raw, at: at, flags: flags, labels: labels})
	g.nextUID++
}

// Selected is every folder the importer opened, in order.
func (g *Gmail) Selected() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.selected...)
}

// ResetSelected forgets the folders opened so far, so a test can look at one
// run alone.
func (g *Gmail) ResetSelected() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.selected = nil
}

// BodyBytes is how many bytes of message bodies it sent.
func (g *Gmail) BodyBytes() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.bodyBytes
}

// BandwidthAfter makes it answer Gmail's "bandwidth exceeded" to every body
// fetch once n body bytes have been sent; a negative n turns it off.
func (g *Gmail) BandwidthAfter(n int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if n < 0 {
		g.cutoffAt = 0
		return
	}
	g.cutoffAt = n + 1
}

// RefuseLogin makes every LOGIN answer "NO <text>", as Gmail does for its
// limits ("[ALERT] Account exceeded command or bandwidth limits. (Failure)")
// or for too many connections; an empty text turns it off.
func (g *Gmail) RefuseLogin(text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuseLogin = text
}

// UnderstateSizes makes it report every RFC822.SIZE as 1 byte, so the
// importer meets a body far larger than it was told.
func (g *Gmail) UnderstateSizes(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.understate = on
}

// Withhold makes a body fetch of uid answer OK with no message, as a message
// Gmail cannot serve does; withheld false serves it again.
func (g *Gmail) Withhold(uid uint32, withheld bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.withheld == nil {
		g.withheld = map[uint32]bool{}
	}
	g.withheld[uid] = withheld
}

// OmitUIDNext leaves UIDNEXT out of what opening a folder answers.
func (g *Gmail) OmitUIDNext(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.noUIDNext = on
}

// LoginAttempts is how many LOGIN commands it was sent, refused or not.
func (g *Gmail) LoginAttempts() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.logins + g.loginFails
}

// Logins is how many sign-ins it took.
func (g *Gmail) Logins() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.logins
}

// System folder names, as Gmail shows them.
func (g *Gmail) parent() string {
	if g.translated {
		return "[Google Mail]"
	}
	return "[Gmail]"
}

func (g *Gmail) allName() string {
	if g.translated {
		return g.parent() + "/Alle Nachrichten"
	}
	return g.parent() + "/All Mail"
}

func (g *Gmail) spamName() string {
	if g.translated {
		return g.parent() + "/Spam"
	}
	return g.parent() + "/Spam"
}

func (g *Gmail) trashName() string {
	if g.translated {
		return g.parent() + "/Papierkorb"
	}
	return g.parent() + "/Trash"
}

// serve answers one connection.
func (g *Gmail) serve(c net.Conn, done <-chan struct{}) {
	defer func() { _ = c.Close() }()
	go func() { <-done; _ = c.Close() }()
	br := bufio.NewReader(c)
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(c, format+"\r\n", a...) }
	say("* OK Gimap ready for requests")
	var cur *[]gmail
	authed := false
	token := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		if token != "" && g.isRevoked(token) {
			say("* BYE The access token expired.")
			return
		}
		parts := splitArgs(strings.TrimRight(line, "\r\n"))
		if len(parts) < 2 {
			continue
		}
		tag, cmd, args := parts[0], strings.ToUpper(parts[1]), parts[2:]
		switch {
		case cmd == "CAPABILITY":
			say("* CAPABILITY IMAP4rev1 UNSELECT IDLE NAMESPACE QUOTA ID XLIST CHILDREN X-GM-EXT-1 UIDPLUS COMPRESS=DEFLATE ENABLE MOVE CONDSTORE ESEARCH UTF8=ACCEPT LIST-EXTENDED LIST-STATUS LITERAL- SPECIAL-USE APPENDLIMIT=35651584")
			say("%s OK Success", tag)
		case cmd == "LOGIN" && len(args) == 2:
			g.mu.Lock()
			ok := unquote(args[0]) == GmailUser && unquote(args[1]) == g.password
			refuse := g.refuseLogin
			if ok && refuse == "" {
				g.logins++
			} else {
				g.loginFails++
			}
			g.mu.Unlock()
			if refuse != "" {
				say("%s NO %s", tag, refuse)
				continue
			}
			if !ok {
				say("%s NO [AUTHENTICATIONFAILED] Invalid credentials (Failure)", tag)
				continue
			}
			authed = true
			say("%s OK %s authenticated (Success)", tag, GmailUser)
		case cmd == "AUTHENTICATE" && len(args) == 2 && strings.EqualFold(args[0], "XOAUTH2"):
			tok, ok := g.xoauth2(args[1])
			if !ok {
				say("+ %s", base64.StdEncoding.EncodeToString([]byte(`{"status":"400","schemes":"Bearer","scope":"https://mail.google.com/"}`)))
				if _, err := br.ReadString('\n'); err != nil {
					return
				}
				say("%s NO [AUTHENTICATIONFAILED] Invalid credentials (Failure)", tag)
				continue
			}
			authed, token = true, tok
			say("%s OK authenticated (Success)", tag)
		case !authed:
			say("%s BAD Command received in Invalid state.", tag)
		case cmd == "LIST":
			g.list(say)
			say("%s OK Success", tag)
		case cmd == "SELECT" || cmd == "EXAMINE":
			if len(args) < 1 {
				say("%s BAD Could not parse command", tag)
				continue
			}
			name := unquote(args[0])
			g.mu.Lock()
			g.selected = append(g.selected, name)
			switch name {
			case g.allName():
				cur = &g.all
			case g.spamName():
				cur = &g.spam
			case g.trashName():
				cur = &g.trash
			default:
				cur = &[]gmail{}
			}
			n, next, v, omit := len(*cur), g.nextUID, g.validity, g.noUIDNext
			g.mu.Unlock()
			say(`* FLAGS (\Answered \Flagged \Draft \Deleted \Seen $Phishing $NotPhishing)`)
			say("* %d EXISTS", n)
			say("* OK [UIDVALIDITY %d] UIDs valid.", v)
			if !omit {
				say("* OK [UIDNEXT %d] Predicted next UID.", next)
			}
			say("%s OK [READ-ONLY] %s selected. (Success)", tag, name)
		case cmd == "UID" && len(args) >= 3 && strings.EqualFold(args[0], "FETCH"):
			if cur == nil {
				say("%s BAD No mailbox selected", tag)
				continue
			}
			g.fetch(c, tag, args[1], args[2], *cur)
		case cmd == "LOGOUT":
			say("* BYE Logging out")
			say("%s OK Success", tag)
			return
		default:
			say("%s BAD Unknown command", tag)
		}
	}
}

func (g *Gmail) list(say func(string, ...any)) {
	attr := func(a string) string { return "(\\HasNoChildren " + a + ")" }
	say(`* LIST (\HasNoChildren) "/" "INBOX"`)
	say(`* LIST (\HasChildren \Noselect) "/" %q`, g.parent())
	say(`* LIST %s "/" %q`, attr(`\All`), g.allName())
	if g.translated {
		say(`* LIST %s "/" %q`, attr(`\Drafts`), g.parent()+"/Entw&APw-rfe")
		say(`* LIST %s "/" %q`, attr(`\Sent`), g.parent()+"/Gesendet")
		say(`* LIST %s "/" %q`, attr(`\Flagged`), g.parent()+"/Markiert")
	} else {
		say(`* LIST %s "/" %q`, attr(`\Drafts`), g.parent()+"/Drafts")
		say(`* LIST %s "/" %q`, attr(`\Sent`), g.parent()+"/Sent Mail")
		say(`* LIST %s "/" %q`, attr(`\Flagged`), g.parent()+"/Starred")
	}
	say(`* LIST %s "/" %q`, attr(`\Junk`), g.spamName())
	say(`* LIST %s "/" %q`, attr(`\Trash`), g.trashName())
	say(`* LIST %s "/" %q`, attr(`\Important`), g.parent()+"/Important")
	// The user's labels, as folders.
	g.mu.Lock()
	seen := map[string]bool{}
	for _, m := range g.all {
		for _, l := range m.labels {
			if !strings.HasPrefix(l, `\`) {
				seen[l] = true
			}
		}
	}
	g.mu.Unlock()
	var names []string
	for l := range seen {
		names = append(names, l)
	}
	sort.Strings(names)
	for _, l := range names {
		say(`* LIST (\HasNoChildren) "/" %q`, mutf7(l))
	}
}

// fetch answers UID FETCH set items for the folder's messages.
func (g *Gmail) fetch(c net.Conn, tag, set, items string, msgs []gmail) {
	g.mu.Lock()
	defer g.mu.Unlock()
	want := map[string]bool{}
	var header bool
	for _, it := range splitArgs(strings.Trim(strings.TrimSpace(items), "()")) {
		u := strings.ToUpper(it)
		switch {
		case strings.HasPrefix(u, "BODY.PEEK[HEADER.FIELDS"), strings.HasPrefix(u, "BODY[HEADER.FIELDS"):
			header = true
		case strings.HasPrefix(u, "BODY.PEEK[]"), strings.HasPrefix(u, "BODY[]"):
			want["BODY"] = true
		default:
			want[u] = true
		}
	}
	if (want["BODY"] || header) && g.cutoffAt > 0 && g.bodyBytes >= g.cutoffAt-1 {
		_, _ = fmt.Fprintf(c, "%s NO [ALERT] Account exceeded command or bandwidth limits. (Failure)\r\n", tag)
		return
	}
	maxUID := uint32(0)
	for _, m := range msgs {
		maxUID = max(maxUID, m.uid)
	}
	for i, m := range msgs {
		if !inSet(set, m.uid, maxUID) {
			continue
		}
		if want["BODY"] && g.withheld[m.uid] {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "* %d FETCH (UID %d", i+1, m.uid)
		if want["FLAGS"] {
			fmt.Fprintf(&b, " FLAGS (%s)", strings.Join(m.flags, " "))
		}
		if want["INTERNALDATE"] {
			fmt.Fprintf(&b, ` INTERNALDATE "%s"`, m.at.Format("02-Jan-2006 15:04:05 -0700"))
		}
		if want["RFC822.SIZE"] {
			size := len(m.raw)
			if g.understate {
				size = 1
			}
			fmt.Fprintf(&b, " RFC822.SIZE %d", size)
		}
		if want["X-GM-LABELS"] {
			var ls []string
			for _, l := range m.labels {
				if strings.HasPrefix(l, `\`) {
					ls = append(ls, l)
				} else {
					ls = append(ls, strconv.Quote(mutf7(l)))
				}
			}
			fmt.Fprintf(&b, " X-GM-LABELS (%s)", strings.Join(ls, " "))
		}
		if want["X-GM-MSGID"] {
			fmt.Fprintf(&b, " X-GM-MSGID %d", 1000000+m.uid)
		}
		if header {
			h := subjectHeader(m.raw)
			fmt.Fprintf(&b, " BODY[HEADER.FIELDS (SUBJECT)] {%d}\r\n%s", len(h), h)
		}
		if want["BODY"] {
			g.bodyBytes += int64(len(m.raw))
			fmt.Fprintf(&b, " BODY[] {%d}\r\n", len(m.raw))
			_, _ = c.Write([]byte(b.String()))
			_, _ = c.Write(m.raw)
			_, _ = c.Write([]byte(")\r\n"))
			continue
		}
		b.WriteString(")\r\n")
		_, _ = c.Write([]byte(b.String()))
	}
	_, _ = fmt.Fprintf(c, "%s OK Success\r\n", tag)
}

// subjectHeader is the Subject line of a message, with the blank line that
// ends a header.
func subjectHeader(raw []byte) string {
	for _, l := range strings.Split(string(raw), "\r\n") {
		if l == "" {
			break
		}
		if strings.HasPrefix(strings.ToLower(l), "subject:") {
			return l + "\r\n\r\n"
		}
	}
	return "\r\n"
}

// inSet is whether uid is in a UID set such as "1:200", "5:*", "7" or
// "1,3:5".
func inSet(set string, uid, maxUID uint32) bool {
	for _, part := range strings.Split(set, ",") {
		lo, hi, isRange := strings.Cut(part, ":")
		a := parseUID(lo, maxUID)
		b := a
		if isRange {
			b = parseUID(hi, maxUID)
		}
		if a > b {
			a, b = b, a
		}
		if uid >= a && uid <= b {
			return true
		}
	}
	return false
}

func parseUID(s string, maxUID uint32) uint32 {
	if s == "*" {
		return maxUID
	}
	n, _ := strconv.ParseUint(s, 10, 32)
	return uint32(n)
}

// splitArgs splits a command line at spaces outside quotes, parentheses and
// brackets.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quoted:
			cur.WriteByte(ch)
			if ch == '\\' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else if ch == '"' {
				quoted = false
			}
		case ch == '"':
			quoted = true
			cur.WriteByte(ch)
		case ch == '(' || ch == '[':
			depth++
			cur.WriteByte(ch)
		case ch == ')' || ch == ']':
			depth--
			cur.WriteByte(ch)
		case ch == ' ' && depth == 0:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	return s
}

// mutf7 encodes a name in IMAP's modified UTF-7, as Gmail sends its labels.
func mutf7(s string) string {
	var out strings.Builder
	var pending []rune
	flush := func() {
		if len(pending) == 0 {
			return
		}
		u := utf16.Encode(pending)
		b := make([]byte, 0, len(u)*2)
		for _, x := range u {
			b = append(b, byte(x>>8), byte(x))
		}
		out.WriteByte('&')
		out.WriteString(strings.ReplaceAll(strings.TrimRight(base64.StdEncoding.EncodeToString(b), "="), "/", ","))
		out.WriteByte('-')
		pending = nil
	}
	for _, r := range s {
		switch {
		case r >= 0x20 && r <= 0x7e:
			flush()
			if r == '&' {
				out.WriteString("&-")
			} else {
				out.WriteRune(r)
			}
		default:
			pending = append(pending, r)
		}
	}
	flush()
	return out.String()
}

// AllMail, SpamFolder and TrashFolder are the folder names a test expects
// the importer to open, or never to open.
func (g *Gmail) AllMail() string { return g.allName() }

// SpamFolder is Spam's name.
func (g *Gmail) SpamFolder() string { return g.spamName() }

// TrashFolder is Trash's name.
func (g *Gmail) TrashFolder() string { return g.trashName() }
