package mailimport

import (
	"slices"
	"strings"
)

// Gmail's labels, mapped once for both of Gmail's sources (the spec's
// "Folders and labels"): IMAP's X-GM-LABELS (slice 10b) and a Takeout
// file's X-Gmail-Labels header (slice 10c) name Gmail's own labels
// differently, so each source sorts its labels into gmailLabel, and
// placeLabels says where a message with them goes.

// GmailFolder is the folder Gmail's user labels go under, from either
// source.
const GmailFolder = "Imported from Gmail"

// The kinds of Gmail's own labels; a user label has no kind.
const (
	labelInbox   = "inbox"
	labelSent    = "sent"
	labelDrafts  = "drafts"
	labelStarred = "starred"
	labelUnread  = "unread"
	labelSpam    = "spam"
	labelTrash   = "trash"
	// labelDropped is one of Gmail's own that makes no folder and no
	// keyword (Important, a category, Takeout's Opened and Archived).
	labelDropped = "dropped"
)

// gmailLabel is one of a message's labels: one of Gmail's own by its kind,
// or the person's by its name.
type gmailLabel struct {
	kind string
	name string
}

// imapLabel sorts a label as X-GM-LABELS gives it: Gmail's own begin with
// a backslash.
func imapLabel(l string) gmailLabel {
	if !strings.HasPrefix(l, `\`) {
		return gmailLabel{name: l}
	}
	switch strings.ToLower(l) {
	case `\inbox`:
		return gmailLabel{kind: labelInbox}
	case `\sent`:
		return gmailLabel{kind: labelSent}
	case `\draft`, `\drafts`:
		return gmailLabel{kind: labelDrafts}
	case `\starred`:
		return gmailLabel{kind: labelStarred}
	case `\spam`, `\junk`:
		return gmailLabel{kind: labelSpam}
	case `\trash`:
		return gmailLabel{kind: labelTrash}
	}
	return gmailLabel{kind: labelDropped}
}

// takeoutLabel sorts a label as Takeout's X-Gmail-Labels writes it: Gmail's
// own by their English names.
func takeoutLabel(l string) gmailLabel {
	switch low := strings.ToLower(strings.TrimSpace(l)); low {
	case "inbox":
		return gmailLabel{kind: labelInbox}
	case "sent":
		return gmailLabel{kind: labelSent}
	case "drafts", "draft":
		return gmailLabel{kind: labelDrafts}
	case "starred":
		return gmailLabel{kind: labelStarred}
	case "unread":
		return gmailLabel{kind: labelUnread}
	case "spam":
		return gmailLabel{kind: labelSpam}
	case "trash":
		return gmailLabel{kind: labelTrash}
	case "opened", "archived", "important", "chat", "priority inbox":
		return gmailLabel{kind: labelDropped}
	}
	return gmailLabel{name: l}
}

// placement is where a Gmail message goes: the roles it is in, the user
// labels it carries (each once, by the folder it makes), and whether it is
// starred.
type placement struct {
	roles   []string
	user    []string
	flagged bool
}

// placeLabels maps a message's labels to folders: Inbox to Inbox, Sent to
// Sent, Drafts to Drafts, and Archive for a message with none of those,
// which is how Gmail's archived mail looks. Starred is a flag; Important,
// the categories and "[Imap]/" labels make no folder; every other user
// label is a folder of its own under GmailFolder. Spam, Trash and Unread
// are each source's to act on.
func placeLabels(labels []gmailLabel) placement {
	var p placement
	has := map[string]bool{}
	paths := map[string]bool{}
	for _, l := range labels {
		switch l.kind {
		case labelInbox, labelSent, labelDrafts:
			has[l.kind] = true
		case labelStarred:
			p.flagged = true
		case "":
			low := strings.ToLower(strings.TrimSpace(l.name))
			if strings.HasPrefix(low, "category ") || strings.HasPrefix(low, "[imap]") {
				continue
			}
			path := gmailLabelPath(l.name)
			key := strings.Join(path, "/")
			if len(path) < 2 || paths[key] {
				continue
			}
			paths[key] = true
			p.user = append(p.user, l.name)
		}
	}
	for _, role := range []string{labelInbox, labelSent, labelDrafts} {
		if has[role] {
			p.roles = append(p.roles, role)
		}
	}
	if len(p.roles) == 0 {
		p.roles = []string{"archive"}
	}
	return p
}

// gmailPlace is placeLabels for X-GM-LABELS.
func gmailPlace(labels []string) placement {
	sorted := make([]gmailLabel, len(labels))
	for i, l := range labels {
		sorted[i] = imapLabel(l)
	}
	return placeLabels(sorted)
}

// gmailLabelPath is the folder a user label makes: under GmailFolder,
// nested by "/".
func gmailLabelPath(label string) []string {
	return append([]string{GmailFolder}, segments(label, '/')...)
}

// folders are the placement's folders in order: its roles, then its user
// labels.
func (p placement) folders() []sourceFolder {
	out := make([]sourceFolder, 0, len(p.roles)+len(p.user))
	for _, r := range p.roles {
		out = append(out, sourceFolder{role: r})
	}
	for _, l := range p.user {
		out = append(out, sourceFolder{path: gmailLabelPath(l)})
	}
	return out
}

// hasKind says whether one of the labels is of that kind.
func hasKind(labels []gmailLabel, kind string) bool {
	return slices.ContainsFunc(labels, func(l gmailLabel) bool { return l.kind == kind })
}
