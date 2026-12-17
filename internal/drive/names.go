package drive

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// maxNameRunes is the longest name, in characters, as the column holds it.
const maxNameRunes = 255

// ValidateName trims the spaces around a name and says what is wrong with it,
// in the words the page shows too: a name is 1 to 255 characters, without a
// "/" or a control character, and is not "." or "..".
func ValidateName(name string) (string, error) {
	n := strings.TrimSpace(name)
	switch {
	case n == "":
		return "", apperrors.New(apperrors.CodeValidation, "Enter a name.")
	case strings.Contains(n, "/"):
		return "", apperrors.New(apperrors.CodeValidation, "A name cannot contain /.")
	case !utf8.ValidString(n) || strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return "", apperrors.New(apperrors.CodeValidation, "A name cannot contain control characters.")
	case n == "." || n == "..":
		return "", apperrors.New(apperrors.CodeValidation, `"." and ".." cannot be used as names.`)
	case utf8.RuneCountInString(n) > maxNameRunes:
		return "", apperrors.New(apperrors.CodeValidation, "A name can be at most 255 characters.")
	}
	return n, nil
}

// NumberedName is the name a second item of the same name gets, with " (n)"
// before its last extension: "a.pdf" and 2 make "a (2).pdf". A name that is
// all extension, as a dotfile is, is numbered at its end. A result that would
// pass 255 characters is shortened before the number, keeping the number and
// the extension.
func NumberedName(name string, n int) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base, ext = name, ""
	}
	suffix := fmt.Sprintf(" (%d)", n)
	tail := suffix + ext
	if utf8.RuneCountInString(tail) >= maxNameRunes {
		// An extension too long to keep: number the whole name instead.
		base, tail = name, suffix
	}
	room := maxNameRunes - utf8.RuneCountInString(tail)
	if r := []rune(base); len(r) > room {
		base = string(r[:room])
	}
	return base + tail
}
