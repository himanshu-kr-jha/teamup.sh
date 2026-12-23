package mailtest

import (
	"bytes"
	"fmt"
	"strings"
)

// Files for upload tests, made in memory so no large fixture is committed.

// Attachment is a file a test uploads or attaches.
type Attachment struct {
	Name string
	Data []byte
}

// magic is what a real file of each kind starts with.
var magic = map[string][]byte{
	"pdf": []byte("%PDF-1.4\n"),
	"png": []byte("\x89PNG\r\n\x1a\n"),
}

// RealAttachment makes a file named name of exactly size bytes whose first
// bytes are the magic number of kind ("pdf" or "png"), so the server sniffs
// it as that type. It panics for another kind or a size too small to hold
// the magic number.
func RealAttachment(name, kind string, size int) Attachment {
	head, ok := magic[kind]
	if !ok {
		panic(fmt.Sprintf("mailtest: no magic bytes for %q", kind))
	}
	if size < len(head) {
		panic(fmt.Sprintf("mailtest: a %s needs at least %d bytes, not %d", kind, len(head), size))
	}
	data := make([]byte, 0, size)
	data = append(data, head...)
	data = append(data, bytes.Repeat([]byte("x"), size-len(head))...)
	return Attachment{Name: name, Data: data}
}

// FakeAttachment makes a file named name of exactly size bytes that is plain
// text, not the kind its name claims (such as "report.pdf" holding text).
func FakeAttachment(name string, size int) Attachment {
	const text = "This is plain text, not a file of the type its name says. "
	data := []byte(strings.Repeat(text, size/len(text)+1))[:size]
	return Attachment{Name: name, Data: data}
}
