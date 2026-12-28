// Package richtext reads the formatting marks people write in TeamUp, for
// the places that can only show text, such as a push notification.
package richtext

import (
	"regexp"
	"strings"
)

// Messages are written with the marks chat apps use: *bold*, _italic_,
// ~struck~, `code`, ```code blocks``` and [named links](https://…). Task
// descriptions and comments are written in Markdown, which adds # headings,
// --- rules and - [ ] task boxes. The web app shows them as formatting
// (web/src/shared/richText/format.ts); a push notification can only show
// text, so there they are taken off.

var (
	namedLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)
	fenceLine = regexp.MustCompile("(?m)^[ \t]*```[A-Za-z0-9+#-]*[ \t]*$\n?")
	codeSpan  = regexp.MustCompile("```([^`\n]+)```|`([^`\n]+)`")
	emphasis  []*regexp.Regexp

	heading = regexp.MustCompile(`(?m)^ {0,3}#{1,6}[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	rule    = regexp.MustCompile(`(?m)^ {0,3}([-*_])(?:[ \t]*[-*_]){2,}[ \t]*$\n?`)
	taskBox = regexp.MustCompile(`(?m)^(\s*[-*+][ \t]+)\[[ xX]\][ \t]+`)
	escape  = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")
)

func init() {
	for _, mark := range []string{"**", "__", "~~", "*", "_", "~"} {
		m := regexp.QuoteMeta(mark)
		// Only around words, and not inside one, so snake_case and 2*3*4 stay.
		emphasis = append(emphasis, regexp.MustCompile(
			`(^|[^\p{L}\p{N}])`+m+`([^\s`+m+`](?:[^\n]*?[^\s`+m+`])?)`+m+`($|[^\p{L}\p{N}])`))
	}
}

// Plain is a chat message's words without its formatting marks.
func Plain(content string) string {
	s := fenceLine.ReplaceAllString(content, "")
	s = namedLink.ReplaceAllString(s, "$1")
	s = codeSpan.ReplaceAllString(s, "$1$2")
	for _, re := range emphasis {
		// Neighbouring runs share the character between them, so once more
		// until nothing changes.
		for {
			next := re.ReplaceAllString(s, "$1$2$3")
			if next == s {
				break
			}
			s = next
		}
	}
	return strings.TrimSpace(s)
}

// PlainMarkdown is Markdown's words without its marks, as a task's comment
// or description is written.
func PlainMarkdown(content string) string {
	s := rule.ReplaceAllString(content, "")
	s = heading.ReplaceAllString(s, "$1")
	s = taskBox.ReplaceAllString(s, "$1")
	// \* is a * meant as itself: kept out of the marks' way, then put back.
	s = escape.ReplaceAllStringFunc(s, func(m string) string { return string(escapedBase + rune(m[1])) })
	s = Plain(s)
	return strings.Map(func(r rune) rune {
		if r >= escapedBase && r < escapedBase+128 {
			return r - escapedBase
		}
		return r
	}, s)
}

// Escaped marks stand in as these private-use characters while the rest is read.
const escapedBase rune = 0xF0000
