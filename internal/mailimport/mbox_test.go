package mailimport

import (
	"bytes"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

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
