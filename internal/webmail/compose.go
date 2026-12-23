package webmail

import (
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html/atom"

	xhtml "golang.org/x/net/html"

	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The words of writing mail: the line above a quote, the headers a reply
// carries, who Reply all goes to, and what makes an address complete. Pure
// functions, so the screens' rules are tested without the engine.

// Sentences the composer and the tests share.
const (
	SentenceNoRecipient    = "Add at least one recipient."
	SentenceTooManyPeople  = "A message can go to at most 100 people."
	SentenceOutsideLinks   = "People outside your organization cannot open Drive links."
	SentenceDraftNotFound  = "That draft was not found."
	SentenceNotADraft      = "That message is not a draft."
	SentenceBadMode        = "Reply with reply, all or forward."
	SentenceSignatureLong  = "A signature can be at most 2000 characters."
	SentenceChooseFile     = "Choose a file to attach."
	SentenceTooManyAttach  = "A message can have at most 100 attachments."
	SentenceTooManyLinks   = "A message can have at most 20 Drive links."
	SentenceSubjectTooLong = "A subject can be at most 998 characters."
	SentenceAttachmentGone = "An attachment was not found. Attach it again."
)

// MaxRecipients is the most people one message goes to, To, Cc and Bcc
// together.
const MaxRecipients = 100

// maxSignature is the longest signature, in characters.
const maxSignature = 2000

// QuoteLine is the line above a quoted message: "On 19 Dec 2026, at 14:03,
// Ravi Kumar wrote:", in the reader's time zone, naming the sender by their
// name or else their address.
func QuoteLine(sender mailhost.MailAddress, at time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	who := strings.TrimSpace(sender.Name)
	if who == "" {
		who = sender.Email
	}
	return fmt.Sprintf("On %s, at %s, %s wrote:", at.In(loc).Format("2 Jan 2006"), at.In(loc).Format("15:04"), who)
}

// OneLine is text that goes into a header (a subject, a name) with nothing
// that could end the line or hide in it: control characters, and Unicode's
// line and paragraph separators, become spaces, runs of space one.
func OneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' || r == '\u0085' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// quotedName is a display name as an RFC 5322 quoted string, its quotes and
// backslashes escaped, its letters as they are (net/mail reads UTF-8 in it).
func quotedName(name string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(OneLine(name)) + `"`
}

// forwardHeaderName is the header a draft keeps the forwarded message's id
// in, so it opens again as a forward; it is never on what is sent.
const forwardHeaderName = mailhost.ForwardOfHeader

// maxReferences is the most Message-IDs a reply's References carries: the
// conversation's first and its newest, as RFC 5322 suggests trimming.
const maxReferences = 20

// ReferencesChain is the References of a reply to a message whose own
// References are refs and whose Message-ID is id: the chain so far with the
// message itself at the end, each once, at most maxReferences of them (the
// first and the newest).
func ReferencesChain(refs []string, id string) []string {
	out := referencesChain(refs, id)
	if len(out) > maxReferences {
		out = append([]string{out[0]}, out[len(out)-(maxReferences-1):]...)
	}
	return out
}

func referencesChain(refs []string, id string) []string {
	out := make([]string, 0, len(refs)+1)
	seen := map[string]bool{}
	for _, r := range append(append([]string{}, refs...), id) {
		r = strings.Trim(strings.TrimSpace(r), "<>")
		if r == "" || seen[strings.ToLower(r)] {
			continue
		}
		seen[strings.ToLower(r)] = true
		out = append(out, r)
	}
	return out
}

// ReplyAll is who Reply all goes to: the sender, or the Reply-To they asked
// for when there is one (or else the original's To, when the person is
// replying to their own message), with everybody else on To and Cc on Cc,
// leaving out the person's own addresses and anybody twice.
func ReplyAll(from, replyTo, to, cc []mailhost.MailAddress, own []string) (outTo, outCc []mailhost.MailAddress) {
	mine := map[string]bool{}
	for _, a := range own {
		mine[strings.ToLower(strings.TrimSpace(a))] = true
	}
	if len(from) > 0 && !mine[strings.ToLower(strings.TrimSpace(from[0].Email))] && len(replyTo) > 0 {
		from = replyTo
	}
	return replyAll(from, to, cc, own)
}

func replyAll(from, to, cc []mailhost.MailAddress, own []string) (outTo, outCc []mailhost.MailAddress) {
	mine := map[string]bool{}
	for _, a := range own {
		mine[strings.ToLower(strings.TrimSpace(a))] = true
	}
	seen := map[string]bool{}
	add := func(list *[]mailhost.MailAddress, a mailhost.MailAddress) {
		k := strings.ToLower(strings.TrimSpace(a.Email))
		if k == "" || mine[k] || seen[k] {
			return
		}
		seen[k] = true
		*list = append(*list, a)
	}
	fromMe := len(from) > 0 && mine[strings.ToLower(strings.TrimSpace(from[0].Email))]
	if fromMe {
		for _, a := range to {
			add(&outTo, a)
		}
	} else {
		for _, a := range from {
			add(&outTo, a)
		}
		for _, a := range to {
			add(&outCc, a)
		}
	}
	for _, a := range cc {
		add(&outCc, a)
	}
	return outTo, outCc
}

// tld is the last label of a complete address's domain: letters (or an
// IDN's punycode), at least two.
var tld = regexp.MustCompile(`^([a-zA-Z]{2,63}|xn--[a-zA-Z0-9-]{1,59})$`)

// ParseRecipient reads one recipient as typed, "ravi@example.com" or "Ravi
// Kumar <ravi@example.com>", and refuses anything that is not a complete
// address: "ravi@example is not a complete address."
func ParseRecipient(raw string) (mailhost.MailAddress, error) {
	raw = strings.TrimSpace(raw)
	bad := func() (mailhost.MailAddress, error) {
		shown := raw
		if a, err := mail.ParseAddress(raw); err == nil {
			shown = a.Address
		}
		return mailhost.MailAddress{}, apperrors.New(apperrors.CodeBadRequest, shown+" is not a complete address.")
	}
	if raw == "" {
		return bad()
	}
	a, err := mail.ParseAddress(raw)
	if err != nil {
		return bad()
	}
	at := strings.LastIndexByte(a.Address, '@')
	if at <= 0 || len(a.Address) > 320 {
		return bad()
	}
	domain := a.Address[at+1:]
	labels := strings.Split(domain, ".")
	if len(labels) < 2 || !tld.MatchString(labels[len(labels)-1]) {
		return bad()
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
			return bad()
		}
		for _, r := range l {
			if r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-') {
				return bad()
			}
		}
	}
	return mailhost.MailAddress{Name: strings.TrimSpace(a.Name), Email: a.Address[:at] + "@" + strings.ToLower(domain)}, nil
}

// CheckRecipients reads To, Cc and Bcc as the send checks them, in order: at
// least one recipient, every address complete, at most MaxRecipients.
func CheckRecipients(to, cc, bcc []string) (outTo, outCc, outBcc []mailhost.MailAddress, err error) {
	if len(nonEmpty(to))+len(nonEmpty(cc))+len(nonEmpty(bcc)) == 0 {
		return nil, nil, nil, apperrors.New(apperrors.CodeBadRequest, SentenceNoRecipient)
	}
	read := func(list []string) ([]mailhost.MailAddress, error) {
		out := make([]mailhost.MailAddress, 0, len(list))
		for _, raw := range nonEmpty(list) {
			a, err := ParseRecipient(raw)
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
		return out, nil
	}
	if outTo, err = read(to); err != nil {
		return nil, nil, nil, err
	}
	if outCc, err = read(cc); err != nil {
		return nil, nil, nil, err
	}
	if outBcc, err = read(bcc); err != nil {
		return nil, nil, nil, err
	}
	if len(outTo)+len(outCc)+len(outBcc) > MaxRecipients {
		return nil, nil, nil, apperrors.New(apperrors.CodeBadRequest, SentenceTooManyPeople)
	}
	return outTo, outCc, outBcc, nil
}

func nonEmpty(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// AttachmentsTooBig is the refusal of attachments over the limit, naming
// the largest: "Attachments can be 25 MB in all. Send report.mp4 as a Drive
// link instead."
func AttachmentsTooBig(limit int64, largest string) error {
	return &Refusal{
		Status:  http.StatusRequestEntityTooLarge,
		Message: fmt.Sprintf("Attachments can be %s in all. Send %s as a Drive link instead.", megabytes(limit), largest),
		Details: map[string]any{"attachment": largest},
	}
}

// Refusal is a refusal the screens show as it is, with a status of its own
// and details beside the words.
type Refusal struct {
	Status  int
	Message string
	Details map[string]any
}

func (r *Refusal) Error() string { return r.Message }

// megabytes says a limit in whole megabytes (of 1,048,576 bytes), or with
// one decimal when it is not whole.
func megabytes(n int64) string {
	if n%(1<<20) == 0 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// CapReached is the refusal of a send over the daily cap: "You have sent 500
// messages today, the most allowed. You can send again from 14:20.", the time
// in the sender's zone.
func CapReached(sent int, again time.Time, loc *time.Location) error {
	if loc == nil {
		loc = time.UTC
	}
	return &apperrors.AppError{
		Code: apperrors.CodeRateLimited,
		Message: fmt.Sprintf("You have sent %d messages today, the most allowed. You can send again from %s.",
			sent, again.In(loc).Format("15:04")),
	}
}

// replySubject is a reply's subject: "Re: " once in front.
func replySubject(s string) string {
	return prefixed("Re: ", s, "re:")
}

// forwardSubject is a forward's subject: "Fwd: " once in front.
func forwardSubject(s string) string {
	return prefixed("Fwd: ", s, "fwd:", "fw:")
}

func prefixed(prefix, s string, already ...string) string {
	t := strings.TrimSpace(s)
	for _, a := range already {
		if strings.HasPrefix(strings.ToLower(t), a) {
			return t
		}
	}
	return prefix + t
}

// SignatureHTML is a plain text signature as HTML, one line to a line; the
// composer puts the "-- " line above it.
func SignatureHTML(sig string) string {
	sig = strings.TrimSpace(sig)
	if sig == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(sig, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = html.EscapeString(l)
	}
	return `<div data-signature="">` + strings.Join(lines, "<br>") + `</div>`
}

// Quote is a message quoted below line, as HTML: its cleaned HTML when it
// has some, otherwise its text.
func Quote(line, htmlBody, text string) string {
	body := htmlBody
	if strings.TrimSpace(body) == "" {
		escaped := strings.Split(html.EscapeString(strings.ReplaceAll(text, "\r\n", "\n")), "\n")
		body = strings.Join(escaped, "<br>")
	}
	return "<p>" + html.EscapeString(line) + "</p><blockquote>" + body + "</blockquote>"
}

// TextOf is HTML as plain text, for the text part sent beside it: paragraphs
// and line breaks kept, a link's address after its words, a quote marked
// with "> ".
func TextOf(h string) string {
	doc, err := xhtml.Parse(strings.NewReader(h))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(n *xhtml.Node, quote int)
	newline := func(quote int) {
		b.WriteString("\n")
		if quote > 0 {
			b.WriteString(strings.Repeat("> ", quote))
		}
	}
	walk = func(n *xhtml.Node, quote int) {
		switch n.Type {
		case xhtml.TextNode:
			// Runs of white space are one space, kept at either end, so
			// "Hi <b>Carol</b>" stays two words.
			t := strings.Join(strings.Fields(n.Data), " ")
			lead := n.Data != "" && unicode.IsSpace(rune(n.Data[0]))
			trail := n.Data != "" && unicode.IsSpace(rune(n.Data[len(n.Data)-1]))
			switch {
			case t == "" && (lead || trail):
				t = " "
			case t != "":
				if lead {
					t = " " + t
				}
				if trail {
					t += " "
				}
			}
			if t == " " && (b.Len() == 0 || strings.HasSuffix(b.String(), " ") || strings.HasSuffix(b.String(), "\n")) {
				return
			}
			b.WriteString(t)
			return
		case xhtml.ElementNode:
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Head:
				return
			case atom.Br:
				newline(quote)
				return
			case atom.Blockquote:
				quote++
				newline(quote)
			case atom.P, atom.Div, atom.Ul, atom.Ol, atom.Table, atom.Tr, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
				newline(quote)
			case atom.Li:
				newline(quote)
				b.WriteString("- ")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, quote)
		}
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.A {
			for _, a := range n.Attr {
				if a.Key == "href" && strings.HasPrefix(a.Val, "http") {
					b.WriteString(" <" + a.Val + ">")
				}
			}
		}
	}
	walk(doc, 0)
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.TrimRight(l, " ")
		l = strings.TrimLeft(l, " ")
		if strings.Trim(l, "> ") == "" {
			blank++
			if blank > 1 {
				continue
			}
			l = strings.TrimRight(l, " ")
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
