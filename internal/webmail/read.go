package webmail

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
)

// Folders, conversations and messages, read live from the engine.

// The roles of the six folders every mailbox shows, in order, with the
// names the screens give them.
var folderRoles = []struct{ role, name string }{
	{"inbox", "Inbox"},
	{"sent", "Sent"},
	{"drafts", "Drafts"},
	{"archive", "Archive"},
	{"junk", "Spam"},
	{"trash", "Trash"},
}

// PageSize is how many conversations one page of a folder holds.
const PageSize = 50

// maxSnippet is the longest snippet a conversation's row shows.
const maxSnippet = 200

// Folder is one folder of a mailbox; unread and total count conversations.
type Folder struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Name   string `json:"name"`
	Unread int    `json:"unread"`
	Total  int    `json:"total"`
}

// Box is a mailbox the caller may open, with its folders. A shared inbox
// also says what the caller may do in it (Role, "read" or "reply") and
// whether they watch it; Unread is the Inbox's unread conversations.
type Box struct {
	ID       uuid.UUID `json:"id"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Role     string    `json:"role,omitempty"`
	Watching *bool     `json:"watching,omitempty"`
	// Until is when audited access to the mailbox ends, and SessionID the
	// opening, which End now ends (kind "access").
	Until     *time.Time `json:"until,omitempty"`
	SessionID *uuid.UUID `json:"sessionId,omitempty"`
	Unread    int        `json:"unread"`
	Folders   []Folder   `json:"folders"`
	// OtherFolders are the mailbox's folders besides the six, such as the
	// ones an import of old mail made, read and moved out of like Archive
	// but not made, renamed or deleted in TeamUp (stage 10, owner decision 3).
	OtherFolders []Folder `json:"otherFolders"`
}

// folders is an account's six folders by role. The engine makes every one
// but Archive with the account. Archive is the top-level folder named
// Archive a mail app may already have made without a role, given the role;
// or else one TeamUp makes. When neither works the mailbox is read without
// an Archive rather than not at all.
func (s *Service) folders(ctx context.Context, accountID string) (map[string]mailhost.Folder, error) {
	list, err := s.engine.Folders(ctx, accountID)
	if err != nil {
		return nil, err
	}
	byRole := byRoleOf(list)
	if _, ok := byRole["archive"]; ok {
		return byRole, nil
	}
	for _, f := range list {
		if f.Role == "" && f.ParentID == "" && strings.EqualFold(strings.TrimSpace(f.Name), "Archive") {
			if err := s.engine.SetFolderRole(ctx, accountID, f.ID, "archive"); err != nil {
				if errors.Is(err, mailhost.ErrUnavailable) {
					return nil, err
				}
				s.logger.Warn().Err(err).Msg("mail: could not make a mail app's Archive folder the Archive")
				return byRole, nil
			}
			f.Role = "archive"
			byRole["archive"] = f
			return byRole, nil
		}
	}
	id, err := s.engine.MakeFolder(ctx, accountID, "Archive", "archive")
	if err == nil {
		byRole["archive"] = mailhost.Folder{ID: id, Name: "Archive", Role: "archive"}
		return byRole, nil
	}
	if errors.Is(err, mailhost.ErrUnavailable) {
		return nil, err
	}
	// Made at the same moment by another request, perhaps: read it again.
	again, err2 := s.engine.Folders(ctx, accountID)
	if err2 != nil {
		return nil, err2
	}
	byRole = byRoleOf(again)
	if _, ok := byRole["archive"]; !ok {
		s.logger.Warn().Err(err).Msg("mail: the mailbox has no Archive and none could be made")
	}
	return byRole, nil
}

// foldersOf is the folders of an opened mailbox: as folders makes them for
// a mailbox the caller may change, and as the engine has them, making
// nothing, during audited access.
func (s *Service) foldersOf(ctx context.Context, o *mailbox.Opened) (map[string]mailhost.Folder, error) {
	if !o.ReadOnly() {
		return s.folders(ctx, o.EngineID)
	}
	list, err := s.engine.Folders(ctx, o.EngineID)
	if err != nil {
		return nil, err
	}
	return byRoleOf(list), nil
}

// inJunk says whether a message is in Spam, which audited access never shows.
func inJunk(e *mailhost.Email, byRole map[string]mailhost.Folder) bool {
	f, ok := byRole["junk"]
	return ok && e.MailboxIDs[f.ID]
}

// otherPrefix keys the folders that are not one of the six (stage 10's
// "Other folders", such as the ones an import made) in a byRole map, by id.
const otherPrefix = "folder:"

// byRoleOf is an account's folders by role, and every folder without a role
// under otherPrefix and its id, named by its whole path ("Imported from
// Gmail/Work").
func byRoleOf(list []mailhost.Folder) map[string]mailhost.Folder {
	byRole := map[string]mailhost.Folder{}
	byID := map[string]mailhost.Folder{}
	for _, f := range list {
		byID[f.ID] = f
	}
	for _, f := range list {
		if f.Role != "" {
			byRole[f.Role] = f
			continue
		}
		f.Name = folderPath(f, byID)
		byRole[otherPrefix+f.ID] = f
	}
	return byRole
}

// folderPath is a folder's name after its parents', joined by "/".
func folderPath(f mailhost.Folder, byID map[string]mailhost.Folder) string {
	name := f.Name
	seen := map[string]bool{f.ID: true}
	for p, ok := byID[f.ParentID]; ok && !seen[p.ID]; p, ok = byID[p.ParentID] {
		seen[p.ID] = true
		name = p.Name + "/" + name
	}
	return name
}

// otherFolders are the folders that are not one of the six, by path.
func otherFolders(byRole map[string]mailhost.Folder) []Folder {
	out := []Folder{}
	for k, f := range byRole {
		if strings.HasPrefix(k, otherPrefix) {
			out = append(out, Folder{ID: f.ID, Name: f.Name, Unread: f.UnreadThreads, Total: f.TotalThreads})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func box(o *mailbox.Opened, byRole map[string]mailhost.Folder) Box {
	b := Box{ID: o.ID, Kind: o.Kind, Name: o.Name, Address: o.Address, Folders: []Folder{}}
	switch o.Kind {
	case mailbox.KindShared:
		watching := o.Watching
		b.Role, b.Watching = o.Role, &watching
	case mailbox.KindLeft:
		b.Role = o.Role
	case mailbox.KindAccess:
		sid := o.SessionID
		b.Role, b.Until, b.SessionID = o.Role, o.Until, &sid
	}
	for _, r := range folderRoles {
		f, ok := byRole[r.role]
		if !ok || (o.ReadOnly() && r.role == "junk") {
			continue
		}
		if r.role == "inbox" {
			b.Unread = f.UnreadThreads
		}
		b.Folders = append(b.Folders, Folder{ID: f.ID, Role: r.role, Name: r.name, Unread: f.UnreadThreads, Total: f.TotalThreads})
	}
	b.OtherFolders = otherFolders(byRole)
	return b
}

// Boxes is every mailbox the caller may open, with its folders and counts.
func (s *Service) Boxes(ctx context.Context, orgID, userID uuid.UUID) ([]Box, error) {
	opened, err := s.boxes.Openable(ctx, orgID, userID, mailbox.PurposeRead)
	if err != nil {
		return nil, err
	}
	out := make([]Box, 0, len(opened))
	for _, o := range opened {
		byRole, err := s.foldersOf(ctx, o)
		if err != nil {
			if s.skipBroken(o, err) {
				continue
			}
			return nil, engineErr(err, errFolderNotFound)
		}
		out = append(out, box(o, byRole))
	}
	return out, nil
}

// skipBroken says whether a mailbox the engine could not read is left out of
// a list rather than failing it: a shared inbox, while the engine itself
// answers. One shared inbox whose account went wrong in the engine must not
// take its people's own mail, and every other shared inbox, down with it;
// the person's own mailbox, or an engine that does not answer at all, still
// fails the list.
func (s *Service) skipBroken(o *mailbox.Opened, err error) bool {
	if o.Kind == mailbox.KindPersonal || errors.Is(err, mailhost.ErrUnavailable) {
		return false
	}
	s.logger.Warn().Err(err).Str("mailbox", o.ID.String()).Msg("mail: a shared inbox could not be read, so it is left out of the list")
	return true
}

// Unread is the tab's badge: unread conversations in each mailbox's Inbox.
type Unread struct {
	Total int         `json:"total"`
	Boxes []BoxUnread `json:"boxes"`
}

// BoxUnread is one mailbox's unread conversations in its Inbox.
type BoxUnread struct {
	ID     uuid.UUID `json:"id"`
	Unread int       `json:"unread"`
}

// Unread counts unread conversations in the Inbox of every mailbox the
// caller may open; Spam never counts, nor a mailbox opened for audited
// access, which is not the caller's mail.
func (s *Service) Unread(ctx context.Context, orgID, userID uuid.UUID) (*Unread, error) {
	opened, err := s.boxes.Openable(ctx, orgID, userID, mailbox.PurposeRead)
	if err != nil {
		return nil, err
	}
	out := &Unread{Boxes: []BoxUnread{}}
	for _, o := range opened {
		if o.ReadOnly() {
			continue
		}
		n, err := s.inboxUnread(ctx, o.EngineID)
		if err != nil {
			if s.skipBroken(o, err) {
				continue
			}
			return nil, engineErr(err, errFolderNotFound)
		}
		out.Boxes = append(out.Boxes, BoxUnread{ID: o.ID, Unread: n})
		out.Total += n
	}
	return out, nil
}

func (s *Service) inboxUnread(ctx context.Context, accountID string) (int, error) {
	list, err := s.engine.Folders(ctx, accountID)
	if err != nil {
		return 0, err
	}
	for _, f := range list {
		if f.Role == "inbox" {
			return f.UnreadThreads, nil
		}
	}
	return 0, nil
}

// Person is a name and an address. A sender the engine vouches for also
// carries how the screens show them: their TeamUp picture when they are a
// member of the organization, or the organization's mark when the address is
// the organization's own (withSenders); anybody else is shown by initials.
type Person struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// Picture is the member's picture, this server's own address for it.
	Picture string `json:"picture,omitempty"`
	// Organization says the address is the organization's: noreply@, a
	// shared inbox, a team address, an alias to several people.
	Organization bool `json:"organization,omitempty"`
	// Unconfirmed says the message claims an address TeamUp knows (a
	// colleague's or the organization's) but the engine does not vouch for
	// it: the conversation says so beside it.
	Unconfirmed bool `json:"unconfirmed,omitempty"`
	// vouched says the engine vouches for this sender (senderVerified).
	vouched bool
}

func people(list []mailhost.MailAddress) []Person {
	out := make([]Person, 0, len(list))
	for _, a := range list {
		out = append(out, Person{Name: a.Name, Address: strings.ToLower(a.Email)})
	}
	return out
}

// ThreadRow is one conversation in a folder's list.
type ThreadRow struct {
	ID             string    `json:"id"`
	Subject        string    `json:"subject"`
	From           []Person  `json:"from"`
	Snippet        string    `json:"snippet"`
	ReceivedAt     time.Time `json:"receivedAt"`
	Unread         bool      `json:"unread"`
	HasAttachments bool      `json:"hasAttachments"`
	Count          int       `json:"count"`
	// MessageIDs is the conversation's messages counted here, oldest first,
	// for acting on the row without opening it.
	MessageIDs []string `json:"messageIds"`
	newestID   string
}

// ThreadPage is one page of a folder: pass Next back as ?before= for the
// page after it; null on the last page.
type ThreadPage struct {
	Threads []ThreadRow `json:"threads"`
	Next    *string     `json:"next"`
}

// resolveFolder finds a folder by its role or its id; "" is the Inbox.
func resolveFolder(byRole map[string]mailhost.Folder, folder string) (mailhost.Folder, bool) {
	if folder == "" {
		folder = "inbox"
	}
	if folder == "spam" {
		folder = "junk"
	}
	if f, ok := byRole[folder]; ok {
		return f, true
	}
	for _, f := range byRole {
		if f.ID == folder {
			return f, true
		}
	}
	return mailhost.Folder{}, false
}

// Threads is a page of a folder's conversations, newest first, matching q
// when it is given.
func (s *Service) Threads(ctx context.Context, orgID, userID, boxID uuid.UUID, folder, q, before string) (*ThreadPage, error) {
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	byRole, err := s.foldersOf(ctx, o)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	var conds []map[string]any
	inFolder := ""
	if folder == "" && strings.TrimSpace(q) != "" {
		// A search with no folder looks everywhere but Spam and Trash.
		conds = append(conds, map[string]any{"inMailboxOtherThan": []string{byRole["junk"].ID, byRole["trash"].ID}})
	} else {
		f, ok := resolveFolder(byRole, folder)
		if !ok || (o.ReadOnly() && f.Role == "junk") {
			return nil, errFolderNotFound
		}
		inFolder = f.Role
		if inFolder == "" {
			// One of the other folders pages by time as the six do.
			inFolder = otherPrefix + f.ID
		}
		conds = append(conds, map[string]any{"inMailbox": f.ID})
	}
	conds = append(conds, SearchFilter(q)...)
	// A folder pages by time: the next page is what arrived before the last
	// row, less the conversations already shown above it. A search pages
	// after the last row's message, and starts again if that is gone.
	var cursor time.Time
	shownAt := map[string]bool{}
	anchor := ""
	switch {
	case strings.HasPrefix(before, "t:"):
		// t:<time>~<conversations of that very second already shown>
		at, listed, _ := strings.Cut(before[2:], "~")
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			cursor = t
		}
		for _, id := range strings.Split(listed, ",") {
			if id != "" {
				shownAt[id] = true
			}
		}
	case before != "":
		anchor = strings.TrimPrefix(before, "a:")
	}
	byTime := inFolder != ""
	var folderID string
	if byTime {
		folderID = byRole[inFolder].ID
		anchor = ""
		if !cursor.IsZero() {
			// The engine counts whole seconds: up to and including the
			// cursor's second, less what was shown of it.
			conds = append(conds, map[string]any{"before": cursor.Add(time.Second).UTC().Format(time.RFC3339)})
		}
	}
	filter := map[string]any{"operator": "AND", "conditions": conds}
	out := &ThreadPage{Threads: make([]ThreadRow, 0, PageSize)}
	more := false
	position := 0
	for range 5 {
		page, err := s.engine.Conversations(ctx, o.EngineID, filter, anchor, position, PageSize)
		if errors.Is(err, mailhost.ErrAnchorGone) {
			return nil, errListChanged
		}
		if err != nil {
			return nil, engineErr(err, errFolderNotFound)
		}
		rows, err := s.rows(ctx, o.EngineID, byRole, inFolder, page.Newest)
		if err != nil {
			return nil, err
		}
		full := false
		for _, r := range rows {
			if byTime && !cursor.IsZero() && r.shownBefore(folderID, cursor, shownAt) {
				continue
			}
			if len(out.Threads) == PageSize {
				full = true
				break
			}
			out.Threads = append(out.Threads, r.ThreadRow)
		}
		more = full || page.More
		// A page short of conversations already shown above reads on, by
		// time only; a search page is one read.
		if !more || len(out.Threads) == PageSize || !byTime {
			break
		}
		position += len(page.Newest)
	}
	if more && len(out.Threads) > 0 {
		last := out.Threads[len(out.Threads)-1]
		next := "a:" + last.newestID
		if byTime {
			at := last.ReceivedAt.UTC().Truncate(time.Second)
			var same []string
			for _, r := range out.Threads {
				if r.ReceivedAt.UTC().Truncate(time.Second).Equal(at) {
					same = append(same, r.ID)
				}
			}
			// The ones of that second shown on earlier pages are still shown.
			if at.Equal(cursor.UTC().Truncate(time.Second)) {
				for id := range shownAt {
					same = append(same, id)
				}
			}
			next = "t:" + at.Format(time.RFC3339) + "~" + strings.Join(same, ",")
		}
		out.Next = &next
	}
	s.withSenders(ctx, orgID, rowSenders(out.Threads), false)
	if o.Recorded() {
		// Every page listed or searched in a recorded mailbox is in the
		// trail before it is shown: subjects, senders and snippets are read
		// as surely as a conversation, and what was looked for says as much.
		ids := make([]string, 0, len(out.Threads))
		subjects := make([]string, 0, len(out.Threads))
		for _, r := range out.Threads {
			ids, subjects = append(ids, r.ID), append(subjects, r.Subject)
		}
		v := map[string]any{"folder": folder, "cursor": before, "threadIds": ids, "subjects": subjects}
		action := mailbox.ActionAccessListed
		if strings.TrimSpace(q) != "" {
			action, v["query"] = mailbox.ActionAccessSearched, q
		}
		if v["folder"] == "" && action == mailbox.ActionAccessListed {
			v["folder"] = "inbox"
		}
		if err := s.boxes.RecordPage(ctx, o, userID, action, v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// listRow is a conversation's row with what paging needs to know of it.
type listRow struct {
	ThreadRow
	members []*mailhost.Email
}

// shownBefore says whether a page above, which ended at cursor, already
// listed the conversation: a message of it in the folder is newer than the
// cursor, or as new and the conversation was listed at that second.
func (r listRow) shownBefore(folderID string, cursor time.Time, shownAt map[string]bool) bool {
	at := cursor.UTC().Truncate(time.Second)
	for _, e := range r.members {
		if !e.MailboxIDs[folderID] {
			continue
		}
		got := e.ReceivedAt.UTC().Truncate(time.Second)
		if got.After(at) || (got.Equal(at) && shownAt[r.ID]) {
			return true
		}
	}
	return false
}

// rows builds the rows of conversations from their newest messages.
func (s *Service) rows(ctx context.Context, accountID string, byRole map[string]mailhost.Folder, inFolder string, newest []mailhost.Email) ([]listRow, error) {
	threadIDs := make([]string, 0, len(newest))
	for _, e := range newest {
		threadIDs = append(threadIDs, e.ThreadID)
	}
	members, err := s.engine.ThreadEmailIDs(ctx, accountID, threadIDs)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	var all []string
	for _, ids := range members {
		all = append(all, ids...)
	}
	heads, err := s.engine.EmailHeads(ctx, accountID, all)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	byID := map[string]*mailhost.Email{}
	for i := range heads {
		byID[heads[i].ID] = &heads[i]
	}
	out := make([]listRow, 0, len(newest))
	for i := range newest {
		n := &newest[i]
		var every, shown []*mailhost.Email
		for _, id := range members[n.ThreadID] {
			e, ok := byID[id]
			if !ok {
				continue
			}
			every = append(every, e)
			if visible(e, byRole, inFolder) {
				shown = append(shown, e)
			}
		}
		if len(shown) == 0 {
			shown = []*mailhost.Email{n}
		}
		r := listRow{ThreadRow: ThreadRow{
			ID: n.ThreadID, Subject: n.Subject, Snippet: snippet(n.Preview),
			ReceivedAt: n.ReceivedAt, Count: len(shown), From: []Person{}, newestID: n.ID,
		}, members: every}
		seen := map[string]bool{}
		r.MessageIDs = make([]string, 0, len(shown))
		for _, e := range shown {
			r.MessageIDs = append(r.MessageIDs, e.ID)
			if !e.Seen() {
				r.Unread = true
			}
			if e.HasAttachment {
				r.HasAttachments = true
			}
			for _, p := range people(e.From) {
				if !seen[p.Address] {
					seen[p.Address] = true
					r.From = append(r.From, p)
				}
			}
		}
		out = append(out, r)
	}
	s.vouchFirstSenders(ctx, accountID, out, byID)
	return out, nil
}

// vouchFirstSenders marks each row's first sender, the one whose picture the
// row shows, as vouched for when the engine vouches for every message of
// theirs in the row: one forged message among real ones does not borrow the
// real ones' picture. Only those messages' headers are read. When the engine
// cannot say, the rows keep their initials.
func (s *Service) vouchFirstSenders(ctx context.Context, accountID string, rows []listRow, byID map[string]*mailhost.Email) {
	var ask []string
	for i := range rows {
		if len(rows[i].From) == 0 {
			continue
		}
		first := rows[i].From[0].Address
		for _, id := range rows[i].MessageIDs {
			if e, ok := byID[id]; ok && sentBy(e, first) {
				ask = append(ask, id)
			}
		}
	}
	if len(ask) == 0 {
		return
	}
	heads, err := s.engine.EmailVouching(ctx, accountID, ask)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: whether the engine vouches for senders could not be read, so the list shows initials")
		return
	}
	vouched := map[string]bool{}
	for i := range heads {
		vouched[heads[i].ID] = senderVerified(&heads[i], s.mailHost)
	}
	for i := range rows {
		if len(rows[i].From) == 0 {
			continue
		}
		first, all, some := rows[i].From[0].Address, true, false
		for _, id := range rows[i].MessageIDs {
			if e, ok := byID[id]; ok && sentBy(e, first) {
				some = true
				all = all && vouched[id]
			}
		}
		rows[i].From[0].vouched = some && all
	}
}

// sentBy says whether address is among a message's From addresses.
func sentBy(e *mailhost.Email, address string) bool {
	for _, a := range e.From {
		if strings.EqualFold(strings.TrimSpace(a.Email), address) {
			return true
		}
	}
	return false
}

// visible says whether a message of a conversation shows where the person
// is looking: in Spam or Trash only what is there, elsewhere everything but
// what is in Spam or Trash.
func visible(e *mailhost.Email, byRole map[string]mailhost.Folder, inFolder string) bool {
	junk, trash := e.MailboxIDs[byRole["junk"].ID], e.MailboxIDs[byRole["trash"].ID]
	switch inFolder {
	case "junk":
		return junk
	case "trash":
		return trash
	}
	return !junk && !trash
}

func snippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxSnippet {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:maxSnippet-1])) + "…"
}

// Attachment is a file attached to a message. Id is the part's id in the
// attachment route.
type Attachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	// Inline says the server shows it in place: a kind shown in place whose
	// bytes are what its name says. Anything else downloads.
	Inline bool `json:"inline"`
	blob   string
}

// Message is one message of a conversation, its HTML already cleaned.
type Message struct {
	ID   string   `json:"id"`
	From Person   `json:"from"`
	To   []Person `json:"to"`
	Cc   []Person `json:"cc"`
	// Date is when the message arrived, as the list shows it; SentAt is the
	// date its sender's mail put on it.
	Date               time.Time    `json:"date"`
	SentAt             *time.Time   `json:"sentAt"`
	Subject            string       `json:"subject"`
	HTML               string       `json:"html"`
	Text               string       `json:"text"`
	Attachments        []Attachment `json:"attachments"`
	Unread             bool         `json:"unread"`
	HasOutsidePictures bool         `json:"hasOutsidePictures"`
	// SenderVerified says the engine vouches for the sender's address: the
	// only senders whose pictures can always show.
	SenderVerified bool   `json:"senderVerified"`
	Folder         string `json:"folder"`
	// Invite is the calendar invitation the message carries (stage 7).
	Invite *InviteCard `json:"invite,omitempty"`
}

// Conversation is a thread's messages, oldest first.
type Conversation struct {
	ID       string    `json:"id"`
	BoxID    uuid.UUID `json:"boxId"`
	Subject  string    `json:"subject"`
	Messages []Message `json:"messages"`
	// Handled is who last replied to or handled the conversation in a
	// shared inbox, nil when nobody has (and always in one's own mailbox).
	Handled *Handled `json:"handled"`
}

// ThreadOptions is how a conversation is opened.
type ThreadOptions struct {
	// Folder is where the person opened it from, by role or id; in Spam or
	// Trash only the messages there show.
	Folder string
	// Peek leaves the messages unread.
	Peek bool
	// Pictures shows pictures from outside.
	Pictures bool
}

// AttachmentPath is the route of an attachment of a message.
func AttachmentPath(boxID uuid.UUID, messageID, partID string) string {
	return fmt.Sprintf("/api/mail/boxes/%s/messages/%s/attachments/%s", boxID, messageID, partID)
}

// Thread is a conversation, marked read unless peeking.
func (s *Service) Thread(ctx context.Context, orgID, userID, boxID uuid.UUID, threadID string, o ThreadOptions) (*Conversation, error) {
	opened, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if opened.ReadOnly() {
		// Audited access never marks anything read.
		o.Peek = true
	}
	byRole, err := s.foldersOf(ctx, opened)
	if err != nil {
		return nil, engineErr(err, errThreadNotFound)
	}
	members, err := s.engine.ThreadEmailIDs(ctx, opened.EngineID, []string{threadID})
	if err != nil {
		return nil, engineErr(err, errThreadNotFound)
	}
	ids := members[threadID]
	if len(ids) == 0 {
		return nil, errThreadNotFound
	}
	emails, err := s.engine.EmailBodies(ctx, opened.EngineID, ids)
	if err != nil {
		return nil, engineErr(err, errThreadNotFound)
	}
	if opened.ReadOnly() {
		// Nor shows Spam.
		kept := emails[:0]
		for i := range emails {
			if !inJunk(&emails[i], byRole) {
				kept = append(kept, emails[i])
			}
		}
		if emails = kept; len(emails) == 0 {
			return nil, errThreadNotFound
		}
	}
	inFolder := ""
	if f, ok := resolveFolder(byRole, o.Folder); ok && o.Folder != "" {
		if opened.ReadOnly() && f.Role == "junk" {
			return nil, errThreadNotFound
		}
		inFolder = f.Role
	}
	var shown []*mailhost.Email
	for i := range emails {
		if visible(&emails[i], byRole, inFolder) {
			shown = append(shown, &emails[i])
		}
	}
	if len(shown) == 0 {
		for i := range emails {
			shown = append(shown, &emails[i])
		}
	}
	sort.SliceStable(shown, func(i, j int) bool { return shown[i].ReceivedAt.Before(shown[j].ReceivedAt) })
	trusted, err := s.trustedSenders(ctx, userID)
	if err != nil {
		return nil, err
	}
	if opened.ReadOnly() {
		// Pictures from outside never load during audited access: they
		// would tell the sender the mail was opened.
		o.Pictures, trusted = false, nil
	}
	out := &Conversation{ID: threadID, BoxID: boxID, Messages: make([]Message, 0, len(shown))}
	var unread []string
	for _, e := range shown {
		m := s.message(boxID, e, o.Pictures, trusted)
		m.Folder = folderOf(e, byRole, inFolder)
		if m.Unread {
			unread = append(unread, e.ID)
		}
		if err := s.judgeAttachments(ctx, opened.EngineID, m.Attachments); err != nil {
			return nil, engineErr(err, errThreadNotFound)
		}
		if m.Invite = s.inviteCard(ctx, opened, userID, e, byRole); m.Invite != nil {
			// The invitation shows as its card; its calendar part without a
			// name of its own is not listed again as a file.
			kept := m.Attachments[:0]
			for _, a := range m.Attachments {
				if !strings.EqualFold(a.Type, "text/calendar") || a.Name != "attachment" {
					kept = append(kept, a)
				}
			}
			m.Attachments = kept
		}
		out.Messages = append(out.Messages, m)
	}
	out.Subject = out.Messages[0].Subject
	s.withSenders(ctx, orgID, messageSenders(out.Messages), true)
	if opened.Recorded() {
		// Recorded before anything is shown, with the pictures the messages
		// carry (shown in place, not downloads).
		pictures := 0
		for _, e := range shown {
			for _, p := range e.Attachments {
				if p.Cid != "" {
					pictures++
				}
			}
		}
		if err := s.boxes.RecordRead(ctx, opened, userID, threadID,
			map[string]any{"subject": out.Subject, "pictures": pictures}); err != nil {
			return nil, err
		}
	}
	if opened.Kind == mailbox.KindShared {
		if out.Handled, err = s.lastHandled(ctx, userID, boxID, threadID); err != nil {
			return nil, err
		}
	}
	if !o.Peek && len(unread) > 0 {
		if err := s.engine.UpdateEmails(ctx, opened.EngineID, unread, map[string]any{"keywords/$seen": true}); err != nil {
			return nil, engineErr(err, errThreadNotFound)
		}
	}
	return out, nil
}

// message is one message as the screens show it.
func (s *Service) message(boxID uuid.UUID, e *mailhost.Email, pictures bool, trusted map[string]bool) Message {
	m := Message{
		ID: e.ID, To: people(e.To), Cc: people(e.Cc), Subject: e.Subject,
		Date: e.ReceivedAt, Unread: !e.Seen(), Attachments: []Attachment{},
		SenderVerified: senderVerified(e, s.mailHost),
	}
	if e.SentAt != nil && !e.SentAt.IsZero() {
		sent := *e.SentAt
		m.SentAt = &sent
	}
	if from := people(e.From); len(from) > 0 {
		m.From = from[0]
		m.From.vouched = m.SenderVerified
	}
	byCid := map[string]mailhost.BodyPart{}
	for _, p := range append(append([]mailhost.BodyPart{}, e.Attachments...), e.HTMLBody...) {
		if p.Cid != "" {
			byCid[strings.ToLower(p.Cid)] = p
		}
	}
	used := map[string]bool{}
	var html, text strings.Builder
	for _, p := range e.HTMLBody {
		if strings.EqualFold(p.Type, "text/html") {
			html.WriteString(e.BodyValues[p.PartID].Value)
		}
	}
	for _, p := range e.TextBody {
		if strings.EqualFold(p.Type, "text/plain") {
			if text.Len() > 0 {
				text.WriteString("\n")
			}
			text.WriteString(e.BodyValues[p.PartID].Value)
		}
	}
	m.Text = text.String()
	if html.Len() > 0 {
		m.HTML, m.HasOutsidePictures = Clean(html.String(), CleanOptions{
			Pictures: pictures || (m.SenderVerified && trusted[strings.ToLower(m.From.Address)]),
			Attached: func(cid string) (string, bool) {
				p, ok := byCid[strings.ToLower(cid)]
				if !ok {
					return "", false
				}
				used[p.PartID] = true
				return AttachmentPath(boxID, e.ID, p.PartID), true
			},
		})
	}
	for _, p := range e.Attachments {
		if used[p.PartID] {
			continue
		}
		m.Attachments = append(m.Attachments, Attachment{ID: p.PartID, Name: attachmentName(p), Type: p.Type, Size: p.Size, blob: p.BlobID})
	}
	return m
}

func attachmentName(p mailhost.BodyPart) string {
	if strings.TrimSpace(p.Name) != "" {
		return p.Name
	}
	return "attachment"
}

// judgeAttachments sets Inline on each attachment as the attachment route
// will serve it, reading only the first bytes of the kinds shown in place.
func (s *Service) judgeAttachments(ctx context.Context, accountID string, list []Attachment) error {
	for i := range list {
		if _, shown := files.ContentKind(list[i].Name); !shown || list[i].blob == "" {
			continue
		}
		head, err := s.engine.BlobHead(ctx, accountID, list[i].blob, files.SniffBytes)
		if errors.Is(err, mailhost.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		list[i].Inline = files.ContentMatches(list[i].Name, head)
	}
	return nil
}

// folderOrder is which folder a message in several is said to be in, after
// the one the person is looking at.
var folderOrder = []string{"inbox", "archive", "sent", "drafts", "junk", "trash"}

// folderOf is the role of the folder a message is said to be in.
func folderOf(e *mailhost.Email, byRole map[string]mailhost.Folder, viewing string) string {
	for _, r := range append([]string{viewing}, folderOrder...) {
		if f, ok := byRole[r]; ok && r != "" && e.MailboxIDs[f.ID] {
			return r
		}
	}
	return ""
}
