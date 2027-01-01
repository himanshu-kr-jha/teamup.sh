package mailbox

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// The address pattern (spec section 2, "Addresses"): an organization's rule
// that fills in a new person's local part from their name. Pure functions,
// so they are tested on their own.

// Patterns are the address patterns an organization may choose.
const (
	PatternFirstLast        = "first.last"
	PatternFirstInitialLast = "firstinitial.last"
	PatternFirst            = "first"
	PatternFirstLastJoined  = "firstlast"
)

// RoleNames are the local parts kept for the organization on every domain:
// they deliver to whoever manages mail, never to one person.
var RoleNames = []string{"postmaster", "abuse", "hostmaster", "webmaster", "admin", "noreply", "mailer-daemon"}

// IsRoleName says whether a local part is one of RoleNames.
func IsRoleName(local string) bool {
	for _, r := range RoleNames {
		if strings.EqualFold(local, r) {
			return true
		}
	}
	return false
}

// Fold turns a piece of a name into what an address may hold: lower case,
// accents removed, a to z, 0 to 9, "." and "-" kept, anything else dropped.
func Fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		case unicode.Is(unicode.Mn, r):
			// an accent, taken off the letter it was on
		default:
			// ß, ø, æ, ł and the like have no decomposition; spell them out.
			if out, ok := spelled[r]; ok {
				b.WriteString(out)
			}
		}
	}
	return b.String()
}

var spelled = map[rune]string{'ß': "ss", 'ø': "o", 'æ': "ae", 'œ': "oe", 'ł': "l", 'đ': "d", 'ð': "d", 'þ': "th", 'ı': "i"}

// nameParts is a name's words, each folded, the empty ones left out.
func nameParts(name string) []string {
	var out []string
	for _, w := range strings.Fields(name) {
		// Dots and hyphens join words of a name ("Jean-Luc"); a dot alone,
		// as in "J.", is dropped with the rest of what is left at the ends.
		if f := strings.Trim(Fold(w), ".-"); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// LocalPartFor is the local part a pattern gives a person's name: for
// "Asha Patel", first.last is asha.patel, firstinitial.last a.patel, first
// asha, and firstlast ashapatel. A name of one word gives that word. A name
// with nothing left after folding gives fallback, folded the same way.
func LocalPartFor(pattern, name, fallback string) string {
	parts := nameParts(name)
	if len(parts) == 0 {
		parts = nameParts(strings.ReplaceAll(fallback, ".", " "))
	}
	if len(parts) == 0 {
		return "member"
	}
	first, last := parts[0], parts[len(parts)-1]
	var out string
	switch {
	case len(parts) == 1, pattern == PatternFirst:
		out = first
	case pattern == PatternFirstInitialLast:
		out = first[:1] + "." + last
	case pattern == PatternFirstLastJoined:
		out = first + last
	default:
		out = first + "." + last
	}
	return tidy(out)
}

// tidy makes a folded local part valid: no dot or hyphen at either end, no
// two dots together, at most 64 characters.
func tidy(s string) string {
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	s = strings.Trim(s, ".-")
	if len(s) > 60 {
		// Room for a number added to settle a clash.
		s = strings.Trim(s[:60], ".-")
	}
	if s == "" {
		return "member"
	}
	return s
}

// Numbered is the first of local, local2, local3, ... that taken says is
// free.
func Numbered(local string, taken func(string) bool) string {
	if !taken(local) {
		return local
	}
	for n := 2; ; n++ {
		c := fmt.Sprintf("%s%d", local, n)
		if !taken(c) {
			return c
		}
	}
}

// CheckLocalPart is why a local part typed by an administrator cannot be an
// address, or "" when it can. It is checked after lower-casing.
func CheckLocalPart(local string) string {
	switch {
	case local == "":
		return "Type the part before the @."
	case len(local) > 64:
		return "The part before the @ can be at most 64 characters."
	case IsRoleName(local):
		return fmt.Sprintf("%s is kept for the organization's own use: it reaches whoever manages mail.", local)
	}
	for _, r := range local {
		if !isAlnum(r) && r != '.' && r != '-' {
			return "Use only letters a to z, digits, dots and hyphens."
		}
	}
	if !isAlnum(rune(local[0])) || !isAlnum(rune(local[len(local)-1])) {
		return "Start and end with a letter or a digit."
	}
	if strings.Contains(local, "..") {
		return "Two dots cannot come together."
	}
	return ""
}

func isAlnum(r rune) bool { return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' }
