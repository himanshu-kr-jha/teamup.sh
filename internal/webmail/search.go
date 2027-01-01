package webmail

import (
	"strings"
)

// SearchFilter turns what a person typed in "Search mail" into JMAP
// Email/query conditions: from:, to: and subject: take the word after them
// (or a "quoted phrase"), has:attachment keeps messages with a file, and
// every other word is searched for anywhere in the message. The engine's
// search store does the work.
func SearchFilter(q string) []map[string]any {
	var conds []map[string]any
	var words []string
	for _, tok := range tokens(q) {
		key, val, ok := strings.Cut(tok, ":")
		key = strings.ToLower(key)
		switch {
		case ok && key == "from" && val != "":
			conds = append(conds, map[string]any{"from": val})
		case ok && key == "to" && val != "":
			conds = append(conds, map[string]any{"to": val})
		case ok && key == "subject" && val != "":
			conds = append(conds, map[string]any{"subject": val})
		case ok && key == "has" && strings.EqualFold(val, "attachment"):
			conds = append(conds, map[string]any{"hasAttachment": true})
		default:
			words = append(words, tok)
		}
	}
	if len(words) > 0 {
		conds = append(conds, map[string]any{"text": strings.Join(words, " ")})
	}
	return conds
}

// tokens splits q on spaces, keeping a "quoted phrase" (also after key:)
// as one token without its quotes.
func tokens(q string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range q {
		switch {
		case r == '"':
			quoted = !quoted
		case !quoted && (r == ' ' || r == '\t' || r == '\n'):
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}
