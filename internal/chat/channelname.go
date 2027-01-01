package chat

import (
	"regexp"
	"strings"
)

// MaxChannelNameLength is the longest a channel's name may be.
const MaxChannelNameLength = 80

// A channel's name is a slug, as in Slack: lowercase letters a-z, digits and
// single hyphens between them, like team-design. The same rules are in the
// browser (web/src/features/chat/channelName.ts), which converts what is typed,
// and in migration 0085, which converted the names made before the rule.
var channelNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ChannelNameFormatMessage is what a name that is not a slug is refused with;
// the browser shows the same words.
const ChannelNameFormatMessage = "Use lowercase letters, numbers and hyphens, like team-design."

// ConversationNameMessage is what renaming a direct message or a feed
// conversation is refused with: each is shown with somebody else's name.
const ConversationNameMessage = "A conversation with a person or a feed is named after them, and cannot be renamed."

// ValidChannelName reports whether name is a channel name the server accepts.
func ValidChannelName(name string) bool {
	return len(name) <= MaxChannelNameLength && channelNamePattern.MatchString(name)
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// ChannelNameSlug turns any text into the nearest channel name: capitals A-Z
// made lowercase, every run of anything else one hyphen, no hyphen at either
// end, at most MaxChannelNameLength characters. It is "" when nothing of the
// text is a letter a-z or a digit. The server never converts a name it is
// sent; this is the rule the browser and migration 0085 follow, kept here so
// the three can be tested against each other.
func ChannelNameSlug(s string) string {
	lower := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
	slug := strings.Trim(notSlug.ReplaceAllString(lower, "-"), "-")
	if len(slug) > MaxChannelNameLength {
		slug = strings.TrimRight(slug[:MaxChannelNameLength], "-")
	}
	return slug
}
