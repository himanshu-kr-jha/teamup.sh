package mailimport

import (
	"bytes"
	"crypto/sha256"
	"mime"
	"net/mail"
	"strings"
	"time"
)

// A message's key (the spec's "Duplicates"): SHA-256 of its Message-ID
// (trimmed, without angle brackets, lower case), a zero byte and its Date
// header as written, when it has a Message-ID; otherwise SHA-256 of the
// whole message with the X-Gmail-* and X-GM-* headers taken out. Only the
// hash is kept, never the Message-ID.

// Key is the key of a whole message.
func Key(raw []byte) []byte {
	head, _ := splitHeader(raw)
	fields := headerFields(head)
	if id := normalID(firstID(fields["message-id"])); id != "" {
		return keyOf(id, fields["date"])
	}
	sum := sha256.Sum256(withoutGmailHeaders(raw))
	return sum[:]
}

// KeyOfFields is the key the engine's fields of a message make: its
// Message-ID and its Date header as written. A message without a Message-ID
// has no key this way (nil).
func KeyOfFields(messageIDs []string, date *string) []byte {
	if len(messageIDs) == 0 {
		return nil
	}
	id := normalID(messageIDs[0])
	if id == "" {
		return nil
	}
	d := ""
	if date != nil {
		d = *date
	}
	return keyOf(id, d)
}

func keyOf(id, date string) []byte {
	h := sha256.New()
	h.Write([]byte(id))
	h.Write([]byte{0})
	h.Write([]byte(unfold(date)))
	return h.Sum(nil)
}

func normalID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	return strings.ToLower(strings.TrimSpace(id))
}

// firstID is the first <...> of a Message-ID header, or the whole value.
func firstID(v string) string {
	if i := strings.IndexByte(v, '<'); i >= 0 {
		if j := strings.IndexByte(v[i:], '>'); j > 0 {
			return v[i+1 : i+j]
		}
	}
	return v
}

// unfold is a header value as written, its folding taken out and its
// surrounding space trimmed, so the same header read from the message and
// from the engine is the same string.
func unfold(v string) string {
	v = strings.ReplaceAll(v, "\r\n", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

// splitHeader is the message's header block (without the blank line) and
// its body.
func splitHeader(raw []byte) ([]byte, []byte) {
	at, size := -1, 0
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		at, size = i, 4
	}
	if i := bytes.Index(raw, []byte("\n\n")); i >= 0 && (at < 0 || i < at) {
		at, size = i, 2
	}
	if at < 0 {
		return raw, nil
	}
	return raw[:at], raw[at+size:]
}

// headerFields is the first value of each header, by its lower-case name,
// as written (unfolded only by the caller).
func headerFields(head []byte) map[string]string {
	out := map[string]string{}
	var name string
	var val strings.Builder
	flush := func() {
		if name != "" {
			if _, ok := out[name]; !ok {
				out[name] = val.String()
			}
		}
		name = ""
		val.Reset()
	}
	for _, line := range strings.SplitAfter(string(head), "\n") {
		if line == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if name != "" {
				val.WriteString(line)
			}
			continue
		}
		flush()
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(k))
		val.WriteString(strings.TrimRight(v, "\r\n"))
	}
	flush()
	for k, v := range out {
		out[k] = strings.TrimRight(v, "\r\n")
	}
	return out
}

// withoutGmailHeaders is the message without its X-Gmail-* and X-GM-*
// headers, which Google's Takeout adds and IMAP does not.
func withoutGmailHeaders(raw []byte) []byte {
	head, body := splitHeader(raw)
	if len(head) == len(raw) {
		return raw
	}
	var out bytes.Buffer
	skipping := false
	for _, line := range bytes.SplitAfter(head, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !skipping {
				out.Write(line)
			}
			continue
		}
		lower := strings.ToLower(string(line))
		skipping = strings.HasPrefix(lower, "x-gmail-") || strings.HasPrefix(lower, "x-gm-")
		if !skipping {
			out.Write(line)
		}
	}
	out.WriteString("\n")
	out.Write(body)
	return out.Bytes()
}

// subjectOf is a message's subject, decoded, cut to what a problem keeps.
func subjectOf(raw []byte) string {
	head, _ := splitHeader(raw)
	v := unfold(headerFields(head)["subject"])
	if dec, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
		v = dec
	}
	return cut(v, subjectKept)
}

// dateOf is a message's Date header as a time, or zero.
func dateOf(raw []byte) time.Time {
	head, _ := splitHeader(raw)
	t, err := mail.ParseDate(unfold(headerFields(head)["date"]))
	if err != nil {
		return time.Time{}
	}
	return t
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
