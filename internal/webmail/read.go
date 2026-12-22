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

// Box is a mailbox the caller may open, with its folders.
type Box struct {
	ID      uuid.UUID `json:"id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
	Folders []Folder  `json:"folders"`
}

// folders is an account's six folders by role. The engine makes every one
// but Archive with the account; Archive is made the first time it is needed.
func (s *Service) folders(ctx context.Context, accountID string) (map[string]mailhost.Folder, error) {
	list, err := s.engine.Folders(ctx, accountID)
	if err != nil {
		return nil, err
	}
	byRole := map[string]mailhost.Folder{}
	for _, f := range list {
		if f.Role != "" {
			byRole[f.Role] = f
		}
	}
	if _, ok := byRole["archive"]; !ok {
		if id, err := s.engine.MakeFolder(ctx, accountID, "Archive", "archive"); err == nil {
			byRole["archive"] = mailhost.Folder{ID: id, Name: "Archive", Role: "archive"}
		} else if errors.Is(err, mailhost.ErrUnavailable) {
			return nil, err
		} else {
			// Made at the same moment by another request: read it again.
			list, err := s.engine.Folders(ctx, accountID)
			if err != nil {
				return nil, err
			}
			for _, f := range list {
				if f.Role == "archive" {
					byRole["archive"] = f
				}
			}
			if _, ok := byRole["archive"]; !ok {
				return nil, fmt.Errorf("webmail: the account has no Archive and none could be made")
			}
		}
	}
	return byRole, nil
}

func box(o *mailbox.Opened, byRole map[string]mailhost.Folder) Box {
	b := Box{ID: o.ID, Kind: o.Kind, Name: o.Name, Address: o.Address, Folders: []Folder{}}
	for _, r := range folderRoles {
		f, ok := byRole[r.role]
		if !ok {
			continue
		}
		b.Folders = append(b.Folders, Folder{ID: f.ID, Role: r.role, Name: r.name, Unread: f.UnreadThreads, Total: f.TotalThreads})
	}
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
		byRole, err := s.folders(ctx, o.EngineID)
		if err != nil {
			return nil, engineErr(err, errFolderNotFound)
		}
		out = append(out, box(o, byRole))
	}
	return out, nil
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
// caller may open; Spam never counts.
func (s *Service) Unread(ctx context.Context, orgID, userID uuid.UUID) (*Unread, error) {
	opened, err := s.boxes.Openable(ctx, orgID, userID, mailbox.PurposeRead)
	if err != nil {
		return nil, err
	}
	out := &Unread{Boxes: []BoxUnread{}}
	for _, o := range opened {
		n, err := s.inboxUnread(ctx, o.EngineID)
		if err != nil {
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

// Person is a name and an address.
type Person struct {
	Name    string `json:"name"`
	Address string `json:"address"`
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
	byRole, err := s.folders(ctx, o.EngineID)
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
		if !ok {
			return nil, errFolderNotFound
		}
		inFolder = f.Role
		conds = append(conds, map[string]any{"inMailbox": f.ID})
	}
	conds = append(conds, SearchFilter(q)...)
	page, err := s.engine.Conversations(ctx, o.EngineID, map[string]any{"operator": "AND", "conditions": conds}, before, PageSize)
	if errors.Is(err, mailhost.ErrAnchorGone) {
		return &ThreadPage{Threads: []ThreadRow{}}, nil
	}
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	threadIDs := make([]string, 0, len(page.Newest))
	for _, e := range page.Newest {
		threadIDs = append(threadIDs, e.ThreadID)
	}
	members, err := s.engine.ThreadEmailIDs(ctx, o.EngineID, threadIDs)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	var all []string
	for _, ids := range members {
		all = append(all, ids...)
	}
	heads, err := s.engine.EmailHeads(ctx, o.EngineID, all)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	byID := map[string]*mailhost.Email{}
	for i := range heads {
		byID[heads[i].ID] = &heads[i]
	}
	out := &ThreadPage{Threads: make([]ThreadRow, 0, len(page.Newest))}
	for _, newest := range page.Newest {
		var shown []*mailhost.Email
		for _, id := range members[newest.ThreadID] {
			if e, ok := byID[id]; ok && visible(e, byRole, inFolder) {
				shown = append(shown, e)
			}
		}
		if len(shown) == 0 {
			shown = []*mailhost.Email{&newest}
		}
		row := ThreadRow{
			ID: newest.ThreadID, Subject: newest.Subject, Snippet: snippet(newest.Preview),
			ReceivedAt: newest.ReceivedAt, Count: len(shown), From: []Person{},
		}
		seen := map[string]bool{}
		row.MessageIDs = make([]string, 0, len(shown))
		for _, e := range shown {
			row.MessageIDs = append(row.MessageIDs, e.ID)
			if !e.Seen() {
				row.Unread = true
			}
			if e.HasAttachment {
				row.HasAttachments = true
			}
			for _, p := range people(e.From) {
				if !seen[p.Address] {
					seen[p.Address] = true
					row.From = append(row.From, p)
				}
			}
		}
		out.Threads = append(out.Threads, row)
	}
	if page.More && len(page.Newest) > 0 {
		next := page.Newest[len(page.Newest)-1].ID
		out.Next = &next
	}
	return out, nil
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
	ID                 string       `json:"id"`
	From               Person       `json:"from"`
	To                 []Person     `json:"to"`
	Cc                 []Person     `json:"cc"`
	Date               time.Time    `json:"date"`
	Subject            string       `json:"subject"`
	HTML               string       `json:"html"`
	Text               string       `json:"text"`
	Attachments        []Attachment `json:"attachments"`
	Unread             bool         `json:"unread"`
	HasOutsidePictures bool         `json:"hasOutsidePictures"`
	Folder             string       `json:"folder"`
}

// Conversation is a thread's messages, oldest first.
type Conversation struct {
	ID       string    `json:"id"`
	BoxID    uuid.UUID `json:"boxId"`
	Subject  string    `json:"subject"`
	Messages []Message `json:"messages"`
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
	byRole, err := s.folders(ctx, opened.EngineID)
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
	inFolder := ""
	if f, ok := resolveFolder(byRole, o.Folder); ok && o.Folder != "" {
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
	roleOf := map[string]string{}
	for role, f := range byRole {
		roleOf[f.ID] = role
	}
	out := &Conversation{ID: threadID, BoxID: boxID, Messages: make([]Message, 0, len(shown))}
	var unread []string
	for _, e := range shown {
		m := s.message(boxID, e, o.Pictures, trusted)
		for id := range e.MailboxIDs {
			if r, ok := roleOf[id]; ok {
				m.Folder = r
			}
		}
		if m.Unread {
			unread = append(unread, e.ID)
		}
		if err := s.judgeAttachments(ctx, opened.EngineID, m.Attachments); err != nil {
			return nil, engineErr(err, errThreadNotFound)
		}
		out.Messages = append(out.Messages, m)
	}
	out.Subject = out.Messages[0].Subject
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
	}
	if e.SentAt != nil && !e.SentAt.IsZero() {
		m.Date = *e.SentAt
	}
	if from := people(e.From); len(from) > 0 {
		m.From = from[0]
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
			Pictures: pictures || trusted[strings.ToLower(m.From.Address)],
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
