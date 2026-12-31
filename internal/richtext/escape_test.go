package richtext

import "testing"

func TestEscapeMarkdownShowsPlainTextAsItIs(t *testing.T) {
	cases := map[string]string{
		// Marks inside a line.
		"**bold** _it_ ~~gone~~ `code`": `\*\*bold\*\* \_it\_ \~\~gone\~\~ \` + "`code\\`",
		"[the plan](https://x.com/p)":   `\[the plan\](https://x.com/p)`,
		"a | b":                         `a \| b`,
		"snake_case":                    `snake\_case`,
		`a\b`:                           `a\\b`,
		"```":                           "\\`\\`\\`",
		// What a line starts with.
		"# Not a heading":  `\# Not a heading`,
		"> not a quote":    `\> not a quote`,
		"- not a list":     `\- not a list`,
		"* nor this":       `\* nor this`,
		"+ nor this":       `\+ nor this`,
		"1. not numbered":  `1\. not numbered`,
		"2) nor this":      `2\) nor this`,
		"  3. indented":    `  3\. indented`,
		"---":              `\---`,
		"--|--":            `\--\|--`,
		":--":              `\:--`,
		"+5 points":        "+5 points",
		"From mail: plain": "From mail: plain",
		// Addresses still link.
		"see https://example.com/a_b and a_b@x.com and example.com/x_y": "see https://example.com/a_b and a_b@x.com and example.com/x_y",
		// Lines are escaped one by one, and white space is kept.
		"# one\r\n- two\n\tthree  four": "\\# one\n\\- two\n\tthree  four",
	}
	for in, want := range cases {
		if got := EscapeMarkdown(in); got != want {
			t.Errorf("EscapeMarkdown(%q) = %q, want %q", in, got, want)
		}
	}
}
