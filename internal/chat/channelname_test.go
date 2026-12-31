package chat

import (
	"strings"
	"testing"
)

// The browser (web/src/features/chat/channelName.ts) and migration 0085 hold
// the same rules; their tests use these same cases.
func TestValidChannelName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"team-design", true},
		{"proj-q4-launch", true},
		{"help-it", true},
		{"general", true},
		{"a", true},
		{"2026", true},
		{strings.Repeat("a", 80), true},
		{strings.Repeat("a", 81), false},
		{"", false},
		{"Team-design", false},
		{"team design", false},
		{"team_design", false},
		{"team--design", false},
		{"-team", false},
		{"team-", false},
		{"-", false},
		{"café", false},
		{"#general", false},
		{" general", false},
	}
	for _, tt := range tests {
		if got := ValidChannelName(tt.name); got != tt.want {
			t.Errorf("ValidChannelName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestChannelNameSlug(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"team-design", "team-design"},
		{"Team Design", "team-design"},
		{"  Team   Design  ", "team-design"},
		{"Proj: Q4 Launch!", "proj-q4-launch"},
		{"help_IT", "help-it"},
		{"a--b", "a-b"},
		{"--a--", "a"},
		{"#general", "general"},
		{"Café Crew", "caf-crew"},
		{"टीम", ""},
		{"🎉🎉", ""},
		{"---", ""},
		{"", ""},
		{strings.Repeat("abc ", 25), strings.TrimSuffix(strings.Repeat("abc-", 20), "-")}, // 80 cut lands on a hyphen, which goes
		{strings.Repeat("x", 100), strings.Repeat("x", 80)},
	}
	for _, tt := range tests {
		got := ChannelNameSlug(tt.in)
		if got != tt.want {
			t.Errorf("ChannelNameSlug(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if got != "" && !ValidChannelName(got) {
			t.Errorf("ChannelNameSlug(%q) = %q, which is not a valid name", tt.in, got)
		}
	}
}
