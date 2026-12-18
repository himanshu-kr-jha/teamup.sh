package drive

// Drive stage 2: the rules for a name, as pure functions. Written before the
// build, from .scratch/drive/spec.md section 2 "Rules"; the names the spec
// does not fix are in .scratch/drive/stage-2-test-contract.md.

import (
	"strings"
	"testing"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// MF-7: a name is 1 to 255 characters after trimming spaces, without "/" or a
// control character, and is not "." or "..".
func TestMF7ANameIsTrimmedAndChecked(t *testing.T) {
	good := map[string]string{
		"Plans":                               "Plans",
		"  Q4 plan.pdf  ":                     "Q4 plan.pdf",
		"a":                                   "a",
		"...":                                 "...",
		".env":                                ".env",
		"Résumé 2026 (final).docx":            "Résumé 2026 (final).docx",
		strings.Repeat("x", 255):              strings.Repeat("x", 255),
		strings.Repeat("é", 255):              strings.Repeat("é", 255),
		"  " + strings.Repeat("y", 255) + " ": strings.Repeat("y", 255),
	}
	for in, want := range good {
		got, err := ValidateName(in)
		if err != nil {
			t.Errorf("ValidateName(%q): unexpected error %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ValidateName(%q) = %q, want %q", in, got, want)
		}
	}

	bad := map[string]string{
		"":                       "Enter a name.",
		"   ":                    "Enter a name.",
		"a/b":                    "A name cannot contain /.",
		"/":                      "A name cannot contain /.",
		"tab\there":              "A name cannot contain control characters.",
		"line\nbreak":            "A name cannot contain control characters.",
		"nul\x00":                "A name cannot contain control characters.",
		"del\x7f":                "A name cannot contain control characters.",
		".":                      `"." and ".." cannot be used as names.`,
		"..":                     `"." and ".." cannot be used as names.`,
		" .. ":                   `"." and ".." cannot be used as names.`,
		strings.Repeat("x", 256): "A name can be at most 255 characters.",
		strings.Repeat("é", 256): "A name can be at most 255 characters.",
	}
	for in, msg := range bad {
		_, err := ValidateName(in)
		if err == nil {
			t.Errorf("ValidateName(%q): want an error", in)
			continue
		}
		if code := apperrors.GetCode(err); code != apperrors.CodeValidation {
			t.Errorf("ValidateName(%q): code %q, want %q", in, code, apperrors.CodeValidation)
		}
		if got := apperrors.GetMessage(err); got != msg {
			t.Errorf("ValidateName(%q): message %q, want %q", in, got, msg)
		}
	}
}

// MF-6 and MF-18: a clashing name keeps both, the newer one numbered before
// its extension.
func TestMF6ANumberedNameGoesBeforeTheExtension(t *testing.T) {
	cases := []struct {
		name string
		n    int
		want string
	}{
		{"a.pdf", 2, "a (2).pdf"},
		{"a.pdf", 3, "a (3).pdf"},
		{"Plans", 2, "Plans (2)"},
		{"Q4 plan.final.xlsx", 2, "Q4 plan.final (2).xlsx"},
		{"archive.tar.gz", 2, "archive.tar (2).gz"},
		// A name that is all extension, as a dotfile is, is numbered at its end.
		{".env", 2, ".env (2)"},
		{"report.PDF", 12, "report (12).PDF"},
	}
	for _, c := range cases {
		if got := NumberedName(c.name, c.n); got != c.want {
			t.Errorf("NumberedName(%q, %d) = %q, want %q", c.name, c.n, got, c.want)
		}
	}
	// A numbered name that would pass 255 characters is shortened before the
	// number, keeping the extension, so it is still a valid name.
	long := strings.Repeat("n", 251) + ".pdf"
	got := NumberedName(long, 2)
	if _, err := ValidateName(got); err != nil {
		t.Fatalf("NumberedName of a 255-character name gives an invalid name %q: %v", got, err)
	}
	if !strings.HasSuffix(got, " (2).pdf") {
		t.Errorf("the number and the extension stay: %q", got)
	}
}

// The numbers the spec fixes.
func TestStageTwoConstants(t *testing.T) {
	if TrashDays != 30 {
		t.Errorf("TrashDays = %d, want 30", TrashDays)
	}
	if MaxDepth != 20 {
		t.Errorf("MaxDepth = %d, want 20", MaxDepth)
	}
	if LinkExpiry.Hours() != 1 {
		t.Errorf("LinkExpiry = %v, want 1h", LinkExpiry)
	}
}
