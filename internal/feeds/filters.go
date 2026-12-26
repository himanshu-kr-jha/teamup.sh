package feeds

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Filters narrow what a feed posts beyond its events: every filter that is
// set must pass, and inside a list any entry may match. A card that does not
// carry the field a filter asks about does not pass it.
type Filters struct {
	// FailuresOnly passes failures and alerts (which include rollbacks).
	FailuresOnly bool `json:"failuresOnly"`
	// Environments are equal ignoring case.
	Environments []string `json:"environments"`
	// Branches are globs, case-sensitive: * is any run of characters, ? one.
	// A card passes when its branch, or its pull request's source or target
	// branch, matches.
	Branches []string `json:"branches"`
	// Projects are equal ignoring case.
	Projects []string `json:"projects"`
}

// Filter limits.
const (
	maxFilterEntries = 20
	maxFilterEntry   = 120
)

// Empty says whether the filters pass everything.
func (f Filters) Empty() bool {
	return !f.FailuresOnly && len(f.Environments) == 0 && len(f.Branches) == 0 && len(f.Projects) == 0
}

// Allows says whether a card passes every filter that is set.
func (f Filters) Allows(c Card) bool {
	if f.FailuresOnly && c.Status != StatusFailure && !c.Alert {
		return false
	}
	if len(f.Environments) > 0 && !anyFold(f.Environments, c.Environment) {
		return false
	}
	if len(f.Projects) > 0 && !anyFold(f.Projects, c.Project) {
		return false
	}
	if len(f.Branches) > 0 && !anyGlob(f.Branches, cardBranches(c)) {
		return false
	}
	return true
}

// cardBranches are the branches a card is about: its own, and for a pull
// request (and its checks, which name the branch it comes from, or a ref of
// the merge request's own) the branches it goes from and into.
func cardBranches(c Card) []string {
	out := []string{c.Branch}
	if c.Code != nil {
		out = append(out, c.Code.Head, c.Code.Base)
	}
	return out
}

func anyGlob(patterns, branches []string) bool {
	for _, b := range branches {
		if b == "" {
			continue
		}
		for _, p := range patterns {
			if globMatch(p, b) {
				return true
			}
		}
	}
	return false
}

func anyFold(list []string, s string) bool {
	if s == "" {
		return false
	}
	for _, e := range list {
		if strings.EqualFold(e, s) {
			return true
		}
	}
	return false
}

// globMatch reports whether s matches pattern, where * is any run of
// characters (slashes included) and ? is one character.
func globMatch(pattern, s string) bool {
	p, t := []rune(pattern), []rune(s)
	pi, ti := 0, 0
	star, mark := -1, 0
	for ti < len(t) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]):
			pi++
			ti++
		case star >= 0:
			pi = star + 1
			mark++
			ti = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// cleanFilters trims each entry, drops empty ones and repeats, and holds the
// lists to their limits. Lists come back non-nil so the JSON never says null.
func cleanFilters(in Filters) (Filters, string) {
	const msg = "Each filter is up to 20 entries of one line and up to 120 characters."
	out := Filters{FailuresOnly: in.FailuresOnly}
	var bad bool
	list := func(src []string, fold bool) []string {
		res := []string{}
		seen := map[string]bool{}
		for _, e := range src {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if utf8.RuneCountInString(e) > maxFilterEntry || strings.IndexFunc(e, unicode.IsControl) >= 0 {
				bad = true
				continue
			}
			key := e
			if fold {
				key = strings.ToLower(e)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			res = append(res, e)
		}
		if len(res) > maxFilterEntries {
			bad = true
		}
		return res
	}
	out.Environments = list(in.Environments, true)
	out.Branches = list(in.Branches, false)
	out.Projects = list(in.Projects, true)
	if bad {
		return Filters{}, msg
	}
	return out, ""
}
