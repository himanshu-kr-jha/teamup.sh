package richtext

import "testing"

func TestAPushShowsAMessageWithoutItsFormattingMarks(t *testing.T) {
	cases := map[string]string{
		"*Hello* _team_, ~not~ this":             "Hello team, not this",
		"**bold** and ~~gone~~":                  "bold and gone",
		"*one* *two*":                            "one two",
		"see [the plan](https://x.com/p)":        "see the plan",
		"run `make check` now":                   "run make check now",
		"```\nx := 1\n```":                       "x := 1",
		"snake_case_name and 2*3*4":              "snake_case_name and 2*3*4",
		"a * b * c":                              "a * b * c",
		"https://example.com/a_b_c/ stays as is": "https://example.com/a_b_c/ stays as is",
	}
	for in, want := range cases {
		if got := Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMarkdownWithoutItsMarks(t *testing.T) {
	cases := map[string]string{
		"**Wave 1** · Plan: `PLAN.md`": "Wave 1 · Plan: PLAN.md",
		"# Heading\n\nwords":           "Heading\n\nwords",
		"## Closed ##":                 "Closed",
		"***both*** and __bold__":      "both and bold",
		"above\n\n---\nbelow":          "above\n\nbelow",
		"- [x] done\n- [ ] not yet":    "- done\n- not yet",
		"5 * 3 and ** alone":           "5 * 3 and ** alone",
		"\\*not italic\\*":             "*not italic*",
		"#hashtag stays":               "#hashtag stays",
	}
	for in, want := range cases {
		if got := PlainMarkdown(in); got != want {
			t.Errorf("PlainMarkdown(%q) = %q, want %q", in, got, want)
		}
	}
}
