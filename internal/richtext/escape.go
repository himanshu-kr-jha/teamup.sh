package richtext

import (
	"regexp"
	"strings"
)

// Task descriptions are Markdown, but some of what goes into one is plain
// text written elsewhere: a mail's subject, its sender and its words, when a
// task is made from a mail. EscapeMarkdown writes such text so Markdown shows
// it as it is. It follows escapeMarkdown in web/src/shared/richText/format.ts,
// which fills the task form the same way.

var (
	// The characters that mark something up inside a line.
	inlineMark = regexp.MustCompile("[\\\\*_~`\\[\\]|]")
	// Runs of white space, kept as they are between the words.
	spaces = regexp.MustCompile(`\s+`)
	// A word that is an address as it stands, such as example.com/a_b.
	addressLike = regexp.MustCompile(`(?i)^(?:https?://)?((?:[\p{L}\p{N}-]+\.)+[\p{L}]{2,})(?::\d+)?(?:[/?#]\S*)?$`)
	// A numbered item: up to four digits and a full stop or a bracket.
	numberedStart = regexp.MustCompile(`^(\s*\d{1,4})([.)])`)
)

// linkLike says whether a word is a web address, a domain or an email
// address, which is left alone so it still links.
func linkLike(word string) bool {
	lower := strings.ToLower(word)
	return strings.Contains(word, "@") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || addressLike.MatchString(word)
}

// EscapeMarkdown is plain text written so Markdown shows it as it is: every
// mark escaped with a backslash, and a line that would start a heading, a
// quote, a list, a rule, a table's dividing line or a numbered item made an
// ordinary line. Addresses are left as they are. A line starting with "•"
// stays a list item, as Markdown has no escape for it.
func EscapeMarkdown(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = escapeLineStart(escapeWords(line))
	}
	return strings.Join(lines, "\n")
}

// escapeWords escapes the marks in each word of a line that is not an address.
func escapeWords(line string) string {
	var b strings.Builder
	at := 0
	write := func(word string) {
		if word == "" || linkLike(word) {
			b.WriteString(word)
			return
		}
		b.WriteString(inlineMark.ReplaceAllString(word, `\${0}`))
	}
	for _, gap := range spaces.FindAllStringIndex(line, -1) {
		write(line[at:gap[0]])
		b.WriteString(line[gap[0]:gap[1]])
		at = gap[1]
	}
	write(line[at:])
	return b.String()
}

// escapeLineStart escapes what would make the line a heading, a quote, a list
// item, a rule or a table's dividing line, or a numbered item.
func escapeLineStart(line string) string {
	rest := strings.TrimLeft(line, " \t")
	lead := line[:len(line)-len(rest)]
	switch {
	case strings.HasPrefix(rest, "#"), strings.HasPrefix(rest, ">"), strings.HasPrefix(rest, "-"),
		rest == "+", strings.HasPrefix(rest, "+ "), strings.HasPrefix(rest, "+\t"),
		strings.HasPrefix(rest, ":-"):
		return lead + `\` + rest
	}
	if m := numberedStart.FindStringSubmatchIndex(line); m != nil {
		return line[:m[3]] + `\` + line[m[4]:]
	}
	return line
}
