package mailimport

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
)

// Mbox, mboxrd and Takeout's labels, as pure functions (mail stage 10, slice
// 10c; the spec's "Folders and labels" and "Untrusted input").

func mboxOf(parts ...string) []byte { return []byte(strings.Join(parts, "")) }

func readAll(t *testing.T, data []byte, base int64) []*mboxMessage {
	t.Helper()
	r := newMboxReader(bytes.NewReader(data), base)
	var out []*mboxMessage
	for {
		m, err := r.next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("read the mbox: %v", err)
		}
		out = append(out, m)
	}
}

func TestMboxSplitsAtFromLines(t *testing.T) {
	data := mboxOf(
		"From a@x.test Mon Mar  4 05:06:07 2019\nSubject: one\n\nbody one\n\n",
		"From - Tue Mar 05 06:07:08 2019\nSubject: two\n\nFrom: not a separator\nbody two\n\n",
		"From MAILER-DAEMON Wed Mar  6 07:08:09 2019\nSubject: three\n\nlast\n",
	)
	got := readAll(t, data, 0)
	if len(got) != 3 {
		t.Fatalf("3 messages, got %d", len(got))
	}
	if !strings.HasPrefix(string(got[1].raw), "Subject: two\r\n") || !strings.Contains(string(got[1].raw), "From: not a separator\r\n") {
		t.Errorf("a header-like body line stays in its message: %q", got[1].raw)
	}
	if string(got[2].raw) != "Subject: three\r\n\r\nlast\r\n" {
		t.Errorf("the last message: %q", got[2].raw)
	}
	if got[0].start != 0 || got[1].start != int64(strings.Index(string(data), "From - Tue")) || got[2].end != int64(len(data)) {
		t.Errorf("offsets: %d %d %d", got[0].start, got[1].start, got[2].end)
	}
	if got[0].end != got[1].start {
		t.Errorf("a message ends where the next begins: %d and %d", got[0].end, got[1].start)
	}
}

func TestMboxEndsWithoutTheSeparatorLine(t *testing.T) {
	got := readAll(t, mboxOf("From a Mon Mar  4 05:06:07 2019\nSubject: one\n\nbody\n\n"), 0)
	if len(got) != 1 || string(got[0].raw) != "Subject: one\r\n\r\nbody\r\n" {
		t.Errorf("the blank separator line is not part of the message: %q", got[0].raw)
	}
}

// IE-17 (TestMboxrdUnquoting): a line of ">"s and "From " loses exactly one
// ">", at every depth, and a plain "From " line in a body is not a separator
// once it is quoted.
func TestMboxrdUnquotingAtDepths(t *testing.T) {
	data := mboxOf("From a Mon Mar  4 05:06:07 2019\nSubject: q\n\n",
		">From one\n>>From two\n>>>From three\n> From not quoted from\n>From\nFrom: header-like\n\n")
	got := readAll(t, data, 0)
	want := "Subject: q\r\n\r\nFrom one\r\n>From two\r\n>>From three\r\n> From not quoted from\r\n>From\r\nFrom: header-like\r\n"
	if len(got) != 1 || string(got[0].raw) != want {
		t.Errorf("unquoted once:\n got %q\nwant %q", got[0].raw, want)
	}
}

func TestMboxKeepsCRLFAndMakesBareLFCRLF(t *testing.T) {
	data := mboxOf("From a Mon Mar  4 05:06:07 2019\r\nSubject: crlf\r\nX: y\n\r\nbody\r\n\r\n")
	got := readAll(t, data, 0)
	if string(got[0].raw) != "Subject: crlf\r\nX: y\r\n\r\nbody\r\n" {
		t.Errorf("line endings: %q", got[0].raw)
	}
}

func TestMboxFromLineDates(t *testing.T) {
	for line, want := range map[string]time.Time{
		"From a@x.test Mon Mar  4 05:06:07 2019":       time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC),
		"From 1@xxx Mon Mar 04 05:06:07 +0000 2019":    time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC),
		"From - Mon Mar 04 10:36:07 +0530 2019":        time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC),
		"From x@y.test Mon Mar 04 05:06:07 GMT 2019":   time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC),
		"From nobody Mon Mar 04 05:06:07 2019 garbage": {},
	} {
		got := readAll(t, mboxOf(line, "\nSubject: d\n\nx\n"), 0)
		if len(got) != 1 {
			t.Fatalf("%q: %d messages", line, len(got))
		}
		if !got[0].receivedAt.Equal(want) {
			t.Errorf("%q: received at %v, want %v", line, got[0].receivedAt, want)
		}
	}
}

// The cursor of a stopped import is the end of its last message, and reading
// from there gives the rest with offsets that still count from the file's
// start.
func TestMboxResumesAtAnOffset(t *testing.T) {
	data := mboxOf(
		"From a Mon Mar  4 05:06:07 2019\nSubject: one\n\nx\n\n",
		"From a Mon Mar  4 06:06:07 2019\nSubject: two\n\ny\n\n",
		"From a Mon Mar  4 07:06:07 2019\nSubject: three\n\nz\n",
	)
	all := readAll(t, data, 0)
	rest := readAll(t, data[all[0].end:], all[0].end)
	if len(rest) != 2 || rest[0].start != all[1].start || rest[1].end != int64(len(data)) {
		t.Fatalf("the rest from the first message's end: %+v", rest)
	}
	if !bytes.Equal(rest[0].raw, all[1].raw) {
		t.Errorf("same message after a resume")
	}
	if done := readAll(t, nil, int64(len(data))); len(done) != 0 {
		t.Errorf("nothing at the end")
	}
}

func TestMboxCountsAnOversizedMessageWithoutKeepingIt(t *testing.T) {
	big := strings.Repeat("0123456789abcdef\n", (MaxMessageBytes/17)+10)
	data := mboxOf("From a Mon Mar  4 05:06:07 2019\nSubject: huge one\n\n", big, "\nFrom a Mon Mar  4 06:06:07 2019\nSubject: small\n\nok\n")
	got := readAll(t, data, 0)
	if len(got) != 2 {
		t.Fatalf("2 messages, got %d", len(got))
	}
	if got[0].raw != nil || got[0].size <= MaxMessageBytes {
		t.Errorf("the huge message is counted, not kept: raw nil %v, size %d", got[0].raw == nil, got[0].size)
	}
	if got[0].subject != "huge one" {
		t.Errorf("its subject is kept for the list: %q", got[0].subject)
	}
	if string(got[1].raw) != "Subject: small\r\n\r\nok\r\n" {
		t.Errorf("the next message reads on: %q", got[1].raw)
	}
}

func TestNotAnMboxIsRefused(t *testing.T) {
	r := newMboxReader(bytes.NewReader([]byte("Subject: not an mbox\n\nbody\n")), 0)
	if _, err := r.next(); !errors.Is(err, errNotMbox) {
		t.Errorf("a file that does not start with a From line: %v", err)
	}
}

func TestStripTakeoutHeaders(t *testing.T) {
	in := "X-GM-THRID: 123\r\nX-Gmail-Labels: Inbox,Opened\r\nFrom: a@b.test\r\nSubject: s\r\n folded\r\n\r\nX-Gmail-Labels: in the body stays\r\n"
	out, labels := stripTakeoutHeaders([]byte(in))
	if labels != "Inbox,Opened" {
		t.Errorf("labels: %q", labels)
	}
	if string(out) != "From: a@b.test\r\nSubject: s\r\n folded\r\n\r\nX-Gmail-Labels: in the body stays\r\n" {
		t.Errorf("stripped: %q", out)
	}
}

func plan(p labelPlan) string {
	if p.skip {
		return "skip"
	}
	var parts []string
	for _, f := range p.targets {
		if f.role != "" {
			parts = append(parts, f.role)
		} else {
			parts = append(parts, strings.Join(f.path, "/"))
		}
	}
	k := slices.Clone(p.keywords)
	slices.Sort(k)
	return strings.Join(parts, "+") + " [" + strings.Join(k, " ") + "]"
}

// IE-17 / IE-7: Takeout's labels as Gmail's IMAP labels.
func TestTakeoutLabelsMap(t *testing.T) {
	for _, c := range []struct {
		labels string
		trash  bool
		want   string
	}{
		{"Inbox,Important,Category Promotions,Opened", false, "inbox [$seen]"},
		{"Sent,Opened", false, "sent [$seen]"},
		{"Inbox,Starred,Unread", false, "inbox [$flagged]"},
		{"Drafts,Opened", false, "drafts [$draft $seen]"},
		{"Archived,Opened", false, "archive [$seen]"},
		{"Opened", false, "archive [$seen]"},
		{"Work,Work/2024,Opened", false, "archive+Imported from Gmail/Work+Imported from Gmail/Work/2024 [$seen]"},
		{"Inbox,Clients,Unread", false, "inbox+Imported from Gmail/Clients []"},
		{`"Clients, Acme",Inbox,Opened`, false, "inbox+Imported from Gmail/Clients, Acme [$seen]"},
		{"Spam,Unread", false, "skip"},
		{"Spam,Inbox", true, "skip"},
		{"Trash,Opened", false, "skip"},
		{"Trash,Opened", true, "trash [$seen]"},
		{"Category Social,Category Updates", false, "archive [$seen]"},
	} {
		if got := plan(takeoutPlan(c.labels, Options{Trash: c.trash})); got != c.want {
			t.Errorf("%q (trash %v): %s, want %s", c.labels, c.trash, got, c.want)
		}
	}
}

// An unquoted mboxo body line that begins "From " is not a separator when it
// carries no date, in a file whose separators do; nor is one that does not
// follow a blank line.
func TestMboxBodyFromLineIsNotASeparator(t *testing.T) {
	data := mboxOf(
		"From a@x.test Mon Mar  4 05:06:07 2019\nSubject: one\n\nHello,\n\nFrom the team: hi\nFrom here on, thanks.\n\n",
		"From b@x.test Tue Mar  5 05:06:07 2019\nSubject: two\n\nx\n\n",
	)
	got := readAll(t, data, 0)
	if len(got) != 2 {
		t.Fatalf("2 messages, got %d", len(got))
	}
	if !strings.Contains(string(got[0].raw), "\r\nFrom the team: hi\r\nFrom here on, thanks.\r\n") {
		t.Errorf("the body lines stay in the first message: %q", got[0].raw)
	}
}

// IE-22, the mbox writer on its own: mboxrd's quoting (RFC 4155 prescribes
// none, E-21) and the separator line.

func TestMboxrdQuoting(t *testing.T) {
	in := "a\r\nFrom x\r\n>From y\r\n>>From z\r\nFromage\r\n From q\r\nfrom lower\r\n"
	want := "a\r\n>From x\r\n>>From y\r\n>>>From z\r\nFromage\r\n From q\r\nfrom lower\r\n"
	for name, src := range map[string]func() *strings.Reader{"whole": func() *strings.Reader { return strings.NewReader(in) }} {
		var out bytes.Buffer
		if err := quoteMboxrd(&out, src()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.String() != want {
			t.Errorf("%s: got %q want %q", name, out.String(), want)
		}
	}
	// A reader that gives one byte at a time cuts every line start anywhere.
	var out bytes.Buffer
	if err := quoteMboxrd(&out, iotest.OneByteReader(strings.NewReader(in))); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("one byte at a time: got %q want %q", out.String(), want)
	}
}

func TestMboxMessageEndsInNewline(t *testing.T) {
	var out bytes.Buffer
	if err := quoteMboxrd(&out, strings.NewReader("no final newline")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "no final newline\n" {
		t.Errorf("a message without a final newline gets one: %q", out.String())
	}
}

func TestMboxFromLine(t *testing.T) {
	got := fromLine(time.Date(2021, 6, 7, 8, 0, 0, 0, time.FixedZone("x", 3600)))
	if got != "From MAILER-DAEMON Mon Jun  7 07:00:00 2021\n" {
		t.Errorf("the separator is in UTC, asctime style: %q", got)
	}
}

func TestExportEntryNames(t *testing.T) {
	cases := map[string]string{
		"Inbox":                    "Inbox.mbox",
		"Archive/2024":             "Archive/2024.mbox",
		"Clients: a/b?":            "Clients_ a/b_.mbox",
		"../../etc/passwd":         "_/_/etc/passwd.mbox",
		"":                         "_.mbox",
		"Imported from Gmail/Work": "Imported from Gmail/Work.mbox",
	}
	for in, want := range cases {
		if got := entryName(in); got != want {
			t.Errorf("entryName(%q) = %q, want %q", in, got, want)
		}
	}
	used := map[string]bool{}
	a, b := uniqueEntryName("A?", used), uniqueEntryName("A*", used)
	if a == b {
		t.Errorf("two folders that sanitize alike get different files: %q %q", a, b)
	}
}

// Names that Windows will not make, or cannot tell from another.
func TestEntryNamesAreSafeOnEveryPlatform(t *testing.T) {
	for in, want := range map[string]string{
		"Archive./Old": "Archive_/Old.mbox",
		"Trips.":       "Trips_.mbox",
		"CON":          "_CON.mbox",
		"nul":          "_nul.mbox",
		"Lpt1":         "_Lpt1.mbox",
		"Work/AUX":     "Work/_AUX.mbox",
		"Console":      "Console.mbox",
		"Inbox":        "Inbox.mbox",
	} {
		if got := entryName(in); got != want {
			t.Errorf("entryName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A folder whose own name holds a slash must not become two folders when the
// zip is read back.
func TestExportFolderNameWithSlashStaysOneFolder(t *testing.T) {
	got := exportFolders([]mailhost.Folder{{ID: "1", Name: "2024/Q1"}, {ID: "2", Name: "Q2", ParentID: "1"}})
	var paths []string
	for _, f := range got {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "2024_Q1,2024_Q1/Q2" {
		t.Errorf("a slash in a name is replaced, nesting is kept: %v", paths)
	}
}
