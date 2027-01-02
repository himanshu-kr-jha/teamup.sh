package webmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Drafts (spec section 4): the composer saves what is being written into the
// mailbox's Drafts, where a mail app sees it too, every few seconds and on
// leaving. Mail in the engine never changes once made, so replacing a draft
// makes a new one and deletes the old: the draft's id changes with every
// save, and the answer says the new one.

// Attached is an attachment of a message being written: a blob of the
// account, from an upload, from Drive, or a forwarded original's.
type Attached struct {
	BlobID string `json:"blobId"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
}

// DraftBody is what the composer saves.
type DraftBody struct {
	From        string     `json:"from"`
	To          Recipients `json:"to"`
	Cc          Recipients `json:"cc"`
	Bcc         Recipients `json:"bcc"`
	Subject     string     `json:"subject"`
	HTML        string     `json:"html"`
	InReplyTo   string     `json:"inReplyTo"`
	ForwardOf   string     `json:"forwardOf"`
	Attachments []Attached `json:"attachments"`
	DriveLinks  []string   `json:"driveLinks"`
}

// Recipients is To, Cc or Bcc as the composer sends them: each an address
// as typed ("Ravi Kumar <ravi@example.com>"), or a person, {name, address}.
type Recipients []string

// UnmarshalJSON reads either.
func (r *Recipients) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(Recipients, 0, len(raw))
	for _, item := range raw {
		var s string
		if json.Unmarshal(item, &s) == nil {
			out = append(out, s)
			continue
		}
		var p Person
		if err := json.Unmarshal(item, &p); err != nil {
			return err
		}
		name := strings.TrimSpace(p.Name)
		switch {
		case name == "":
			out = append(out, p.Address)
		case strings.ContainsAny(name, `"<>,;:\@()[].`):
			out = append(out, quotedName(name)+" <"+strings.TrimSpace(p.Address)+">")
		default:
			out = append(out, name+" <"+strings.TrimSpace(p.Address)+">")
		}
	}
	*r = out
	return nil
}

// DriveLink is a Drive file linked from a message.
type DriveLink struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Draft is a draft as the composer reads it back.
type Draft struct {
	ID          string      `json:"id"`
	ThreadID    string      `json:"threadId"`
	From        string      `json:"from"`
	To          []string    `json:"to"`
	Cc          []string    `json:"cc"`
	Bcc         []string    `json:"bcc"`
	Subject     string      `json:"subject"`
	HTML        string      `json:"html"`
	InReplyTo   string      `json:"inReplyTo,omitempty"`
	ForwardOf   string      `json:"forwardOf,omitempty"`
	Attachments []Attached  `json:"attachments"`
	DriveLinks  []string    `json:"driveLinks"`
	Links       []DriveLink `json:"links"`
	SavedAt     time.Time   `json:"savedAt"`
	// OutsideRecipients says a Drive link is in the message and somebody it
	// goes to is outside the organization, who cannot open it.
	OutsideRecipients bool `json:"outsideRecipients"`
}

// Limits on one message being written.
const (
	maxAttachments = 100
	maxDriveLinks  = 20
	maxSubject     = 998
)

// driveLinksMark opens the block of Drive links TeamUp puts below the body.
const driveLinksMark = `<div data-drive-links="">`

// driveLinkHref finds the Drive item a link in that block names.
var driveLinkHref = regexp.MustCompile(`/drive/f/([0-9a-fA-F-]{36})`)

var (
	errDraftNotFound = apperrors.New(apperrors.CodeNotFound, SentenceDraftNotFound)
	errNotADraft     = apperrors.New(apperrors.CodeBadRequest, SentenceNotADraft)
	// An attachment that is not this mailbox's, or no longer anybody's.
	errAttachmentNotFound = apperrors.New(apperrors.CodeNotFound, SentenceAttachmentGone)
)

// author is who writes from a mailbox: their name, their time zone, the
// addresses the mailbox may send as (its main one first), and the
// organization's limits.
type author struct {
	name      string
	loc       *time.Location
	addresses []string
	domains   []string
	dailyCap  int
	maxAttach int64
	mainAddr  string
	opened    *mailbox.Opened
	byRole    map[string]mailhost.Folder
}

// writer opens a mailbox to write from, with what writing needs.
func (s *Service) writer(ctx context.Context, orgID, userID, boxID uuid.UUID) (*author, error) {
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeSend)
	if err != nil {
		return nil, err
	}
	w := &author{opened: o, mainAddr: o.Address, loc: time.UTC}
	var tz *string
	if err := s.db.QueryRow(ctx, `SELECT name, timezone FROM users WHERE id = $1`, userID).Scan(&w.name, &tz); err != nil {
		return nil, fmt.Errorf("webmail: read the writer: %w", err)
	}
	if tz != nil && *tz != "" {
		if loc, err := time.LoadLocation(*tz); err == nil {
			w.loc = loc
		}
	}
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE((SELECT daily_send_limit FROM org_mail_settings WHERE org_id = $1), 500),
		       COALESCE((SELECT max_attachment_bytes FROM org_mail_settings WHERE org_id = $1), 26214400)`, orgID).
		Scan(&w.dailyCap, &w.maxAttach); err != nil {
		return nil, fmt.Errorf("webmail: read the organization's mail limits: %w", err)
	}
	rows, err := s.db.Query(ctx, `
		SELECT address FROM mail_addresses
		WHERE mailbox_id = $1 AND kind IN ('main', 'old', 'alias') AND removed_at IS NULL AND released_at IS NULL
		ORDER BY kind = 'main' DESC, created_at`, o.ID)
	if err != nil {
		return nil, fmt.Errorf("webmail: read the mailbox's addresses: %w", err)
	}
	w.addresses, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("webmail: read the mailbox's addresses: %w", err)
	}
	// A shared inbox's mail goes out under the inbox's name ("Orders"),
	// whoever of its people writes it.
	if o.Kind == mailbox.KindShared {
		w.name = o.Name
	}
	// A name goes into a header: nothing in it may end the line.
	w.name = OneLine(w.name)
	if w.mainAddr == "" && len(w.addresses) > 0 {
		w.mainAddr = w.addresses[0]
	}
	if w.domains, err = s.orgDomains(ctx, orgID); err != nil {
		return nil, err
	}
	return w, nil
}

// orgDomains is the organization's verified mail domains.
func (s *Service) orgDomains(ctx context.Context, orgID uuid.UUID) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT name FROM mail_domains WHERE org_id = $1 AND verified_at IS NOT NULL AND removed_at IS NULL ORDER BY is_primary DESC, name`, orgID)
	if err != nil {
		return nil, fmt.Errorf("webmail: read the organization's domains: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("webmail: read the organization's domains: %w", err)
	}
	return out, nil
}

// folders reads the mailbox's folders once.
func (w *author) folders(ctx context.Context, s *Service) error {
	if w.byRole != nil {
		return nil
	}
	byRole, err := s.folders(ctx, w.opened.EngineID)
	if err != nil {
		return engineErr(err, errFolderNotFound)
	}
	if _, ok := byRole["drafts"]; !ok {
		return errFolderNotFound
	}
	if _, ok := byRole["sent"]; !ok {
		return errFolderNotFound
	}
	w.byRole = byRole
	return nil
}

// from is the address a message goes from: the one asked for when the
// mailbox may send as it, its main address when none is asked for, and a
// refusal (403) otherwise.
func (w *author) from(asked string) (string, error) {
	asked = strings.TrimSpace(asked)
	if asked == "" {
		if w.mainAddr == "" {
			return "", apperrors.New(apperrors.CodeForbidden, "This mailbox has no address to send from.")
		}
		return w.mainAddr, nil
	}
	if a, err := mail.ParseAddress(asked); err == nil {
		asked = a.Address
	}
	for _, a := range w.addresses {
		if strings.EqualFold(a, asked) {
			return a, nil
		}
	}
	return "", apperrors.New(apperrors.CodeForbidden, "You cannot send from "+asked+".")
}

// outside says whether an address is outside the organization's domains.
func (w *author) outside(address string) bool {
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return true
	}
	domain := strings.ToLower(address[at+1:])
	for _, d := range w.domains {
		if strings.EqualFold(d, domain) {
			return false
		}
	}
	return true
}

// loose reads addresses as a draft keeps them: complete or not, since a
// draft is still being written; a blank one is left out.
func loose(list []string) []map[string]string {
	out := make([]map[string]string, 0, len(list))
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if a, err := mail.ParseAddress(raw); err == nil {
			m := map[string]string{"email": a.Address}
			if a.Name != "" {
				m["name"] = OneLine(a.Name)
			}
			out = append(out, m)
			continue
		}
		out = append(out, map[string]string{"email": raw})
	}
	return out
}

// written is a JMAP address list as the composer shows it again.
func written(list []mailhost.MailAddress) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		name := OneLine(a.Name)
		switch {
		case name != "" && strings.ContainsAny(name, `"<>,;:\@()[].`):
			// Quoted as RFC 5322 writes it, but never encoded, so a name in
			// any script reads back as it was written.
			out = append(out, quotedName(name)+" <"+a.Email+">")
		case name != "":
			out = append(out, name+" <"+a.Email+">")
		default:
			out = append(out, a.Email)
		}
	}
	return out
}

// linkURL is the address of a Drive file in TeamUp.
func (s *Service) linkURL(id string) string {
	return strings.TrimSuffix(s.baseURL, "/") + "/drive/f/" + id
}

// links resolves the Drive files a message links to, each one the caller
// may view.
func (s *Service) links(ctx context.Context, orgID, userID uuid.UUID, ids []string) ([]DriveLink, error) {
	if len(ids) > maxDriveLinks {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceTooManyLinks)
	}
	out := make([]DriveLink, 0, len(ids))
	seen := map[uuid.UUID]bool{}
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, apperrors.New(apperrors.CodeNotFound, "That Drive file was not found.")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if s.drive == nil {
			return nil, apperrors.New(apperrors.CodeUnavailable, "Drive is not available on this server.")
		}
		f, err := s.drive.FileForMail(ctx, orgID, userID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, DriveLink{ID: f.ID.String(), Name: f.Name, URL: s.linkURL(f.ID.String())})
	}
	return out, nil
}

// linksHTML is the block of Drive links below the body.
func linksHTML(links []DriveLink) string {
	if len(links) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(driveLinksMark + "<ul>")
	for _, l := range links {
		fmt.Fprintf(&b, `<li><a href="%s">%s</a></li>`, htmlAttr(l.URL), htmlText(l.Name))
	}
	b.WriteString("</ul></div>")
	return b.String()
}

// splitLinks takes the block of Drive links off a draft's HTML, and answers
// the items it named.
func splitLinks(h string) (string, []string) {
	i := strings.Index(h, driveLinksMark)
	if i < 0 {
		return h, []string{}
	}
	ids := []string{}
	for _, m := range driveLinkHref.FindAllStringSubmatch(h[i:], -1) {
		ids = append(ids, strings.ToLower(m[1]))
	}
	return h[:i], ids
}

// built is a message ready for the engine, with what the answer reports.
type built struct {
	email   map[string]any
	links   []DriveLink
	from    string
	outside bool
}

// build makes the JMAP Email of a draft. Headers a reply carries come from
// the message replied to, or else from keep (the draft being replaced).
func (s *Service) build(ctx context.Context, orgID, userID uuid.UUID, w *author, b DraftBody, keep *mailhost.Draft) (*built, error) {
	from, err := w.from(b.From)
	if err != nil {
		return nil, err
	}
	if len([]rune(b.Subject)) > maxSubject {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceSubjectTooLong)
	}
	if len(b.Attachments) > maxAttachments {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceTooManyAttach)
	}
	links, err := s.links(ctx, orgID, userID, b.DriveLinks)
	if err != nil {
		return nil, err
	}
	body, _ := Clean(b.HTML, CleanOptions{Pictures: true})
	html := body + linksHTML(links)
	email := map[string]any{
		"mailboxIds": map[string]bool{w.byRole["drafts"].ID: true},
		"keywords":   map[string]bool{"$draft": true, "$seen": true},
		"from":       []map[string]string{{"name": w.name, "email": from}},
		"to":         loose(b.To),
		"cc":         loose(b.Cc),
		"bcc":        loose(b.Bcc),
		"subject":    OneLine(b.Subject),
		"bodyValues": map[string]any{
			"t": map[string]any{"value": TextOf(html)},
			"h": map[string]any{"value": html},
		},
		"textBody": []map[string]string{{"partId": "t", "type": "text/plain"}},
		"htmlBody": []map[string]string{{"partId": "h", "type": "text/html"}},
	}
	dropEmpty(email)
	atts := make([]map[string]any, 0, len(b.Attachments))
	for _, a := range b.Attachments {
		if strings.TrimSpace(a.BlobID) == "" {
			return nil, apperrors.New(apperrors.CodeBadRequest, SentenceChooseFile)
		}
		name := OneLine(a.Name)
		if name == "" {
			name = "attachment"
		}
		typ := strings.TrimSpace(a.Type)
		if typ == "" {
			typ = "application/octet-stream"
		}
		// Without a disposition the engine writes no Content-Disposition,
		// and mail apps may show the file in the body.
		atts = append(atts, map[string]any{"blobId": a.BlobID, "name": name, "type": typ, "disposition": "attachment"})
	}
	// Every attachment is this mailbox's own: uploaded into it, from Drive,
	// or a part of one of its messages (a forward's original).
	if len(b.Attachments) > 0 {
		ids := make([]string, 0, len(b.Attachments))
		for _, a := range b.Attachments {
			ids = append(ids, a.BlobID)
		}
		owned, err := s.engine.OwnedBlobs(ctx, w.opened.EngineID, ids)
		if err != nil {
			return nil, engineErr(err, errAttachmentNotFound)
		}
		for _, id := range ids {
			if !owned[id] {
				return nil, errAttachmentNotFound
			}
		}
	}
	// A forward's original must be a message of this mailbox; its
	// attachments go only as the composer lists them, so one the person took
	// off stays off. The id is kept on the draft, never on what is sent.
	if b.ForwardOf == "" && keep != nil {
		b.ForwardOf = strings.TrimSpace(keep.ForwardOf)
	}
	if b.ForwardOf != "" {
		orig, err := s.engine.EmailHeads(ctx, w.opened.EngineID, []string{b.ForwardOf})
		if err != nil {
			return nil, engineErr(err, errMessageNotFound)
		}
		if len(orig) == 0 {
			return nil, errMessageNotFound
		}
		email["header:"+forwardHeaderName+":asText"] = orig[0].ID
	}
	if len(atts) > 0 {
		email["attachments"] = atts
	}
	var inReplyTo, refs []string
	if b.InReplyTo != "" {
		orig, err := s.engine.Drafts(ctx, w.opened.EngineID, []string{b.InReplyTo})
		if err != nil {
			return nil, engineErr(err, errMessageNotFound)
		}
		if len(orig) == 0 {
			return nil, errMessageNotFound
		}
		if len(orig[0].MessageID) > 0 {
			inReplyTo = []string{orig[0].MessageID[0]}
			refs = ReferencesChain(orig[0].References, orig[0].MessageID[0])
		}
	} else if keep != nil {
		inReplyTo, refs = keep.InReplyTo, keep.References
	}
	if len(inReplyTo) > 0 {
		email["header:In-Reply-To:asMessageIds"] = inReplyTo
	}
	if len(refs) > 0 {
		email["header:References:asMessageIds"] = refs
	}
	out := &built{email: email, links: links, from: from}
	if len(links) > 0 {
		for _, list := range [][]map[string]string{loose(b.To), loose(b.Cc), loose(b.Bcc)} {
			for _, a := range list {
				if w.outside(a["email"]) {
					out.outside = true
				}
			}
		}
	}
	return out, nil
}

// draftOf is a draft as the engine has it, for the composer.
func (s *Service) draftOf(w *author, d *mailhost.Draft, links []DriveLink) *Draft {
	out := &Draft{
		ID: d.ID, ThreadID: d.ThreadID, To: written(d.To), Cc: written(d.Cc), Bcc: written(d.Bcc),
		Subject: d.Subject, SavedAt: d.ReceivedAt, Attachments: []Attached{}, Links: links, ForwardOf: strings.TrimSpace(d.ForwardOf),
	}
	if len(d.From) > 0 {
		out.From = d.From[0].Email
	}
	var html strings.Builder
	for _, p := range d.HTMLBody {
		if strings.EqualFold(p.Type, "text/html") {
			html.WriteString(d.BodyValues[p.PartID].Value)
		}
	}
	out.HTML, out.DriveLinks = splitLinks(html.String())
	for _, p := range d.Attachments {
		out.Attachments = append(out.Attachments, Attached{BlobID: p.BlobID, Name: attachmentName(p), Type: p.Type, Size: p.Size})
	}
	if out.Links == nil {
		out.Links = []DriveLink{}
		for _, id := range out.DriveLinks {
			out.Links = append(out.Links, DriveLink{ID: id, URL: s.linkURL(id)})
		}
	}
	if len(out.DriveLinks) > 0 {
		for _, list := range [][]mailhost.MailAddress{d.To, d.Cc, d.Bcc} {
			for _, a := range list {
				if w.outside(a.Email) {
					out.OutsideRecipients = true
				}
			}
		}
	}
	return out
}

// readDraft is a draft of the mailbox, or 404; a message that is not in
// Drafts is refused.
func (s *Service) readDraft(ctx context.Context, w *author, id string) (*mailhost.Draft, error) {
	list, err := s.engine.Drafts(ctx, w.opened.EngineID, []string{id})
	if err != nil {
		return nil, engineErr(err, errDraftNotFound)
	}
	if len(list) == 0 {
		return nil, errDraftNotFound
	}
	if !list[0].MailboxIDs[w.byRole["drafts"].ID] {
		return nil, errNotADraft
	}
	return &list[0], nil
}

// save makes a draft and answers it as the engine has it.
func (s *Service) save(ctx context.Context, orgID, userID uuid.UUID, w *author, b DraftBody, keep *mailhost.Draft) (*Draft, error) {
	bt, err := s.build(ctx, orgID, userID, w, b, keep)
	if err != nil {
		return nil, err
	}
	bt.email["messageId"] = []string{messageID(bt.from)}
	made, err := s.engine.CreateEmail(ctx, w.opened.EngineID, bt.email)
	if err != nil {
		return nil, engineErr(err, errDraftNotFound)
	}
	d, err := s.readDraft(ctx, w, made.ID)
	if err != nil {
		return nil, err
	}
	out := s.draftOf(w, d, bt.links)
	out.InReplyTo = b.InReplyTo
	return out, nil
}

// messageID is a fresh Message-ID on the sender's domain.
func messageID(from string) string {
	domain := "teamup.invalid"
	if at := strings.LastIndexByte(from, '@'); at >= 0 {
		domain = from[at+1:]
	}
	return uuid.NewString() + "@" + domain
}

// CreateDraft saves a new draft into the mailbox's Drafts.
func (s *Service) CreateDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, b DraftBody) (*Draft, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if err := w.folders(ctx, s); err != nil {
		return nil, err
	}
	return s.save(ctx, orgID, userID, w, b, nil)
}

// ReplaceDraft saves a draft again: a new message in Drafts, and the old one
// deleted. The answer carries the new id.
func (s *Service) ReplaceDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, id string, b DraftBody) (*Draft, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if err := w.folders(ctx, s); err != nil {
		return nil, err
	}
	old, err := s.readDraft(ctx, w, id)
	if err != nil {
		return nil, err
	}
	out, err := s.save(ctx, orgID, userID, w, b, old)
	if err != nil {
		return nil, err
	}
	if err := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{old.ID}); err != nil {
		// The new draft is saved; the old one is left for the next save or
		// the person to delete, rather than failing what was written.
		s.logger.Warn().Err(err).Msg("mail: could not delete a replaced draft")
	}
	s.followDraft(ctx, w.opened.ID, old.ID, out.ID, b)
	return out, nil
}

// GetDraft is a draft, to continue writing it.
func (s *Service) GetDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, id string) (*Draft, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if err := w.folders(ctx, s); err != nil {
		return nil, err
	}
	d, err := s.readDraft(ctx, w, id)
	if err != nil {
		return nil, err
	}
	out := s.draftOf(w, d, nil)
	// Name the linked files the caller may still view; a link to one they
	// no longer may stays, unnamed, for them to take out.
	for i, l := range out.Links {
		if u, err := uuid.Parse(l.ID); err == nil && s.drive != nil {
			if f, err := s.drive.FileForMail(ctx, orgID, userID, u); err == nil {
				out.Links[i].Name = f.Name
			}
		}
	}
	if len(d.InReplyTo) > 0 {
		if found, err := s.engine.FindByMessageID(ctx, w.opened.EngineID, d.InReplyTo[0], 500); err == nil {
			out.InReplyTo = found
		}
	}
	return out, nil
}

// DeleteDraft discards a draft.
func (s *Service) DeleteDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, id string) error {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return err
	}
	if err := w.folders(ctx, s); err != nil {
		return err
	}
	if _, err := s.readDraft(ctx, w, id); err != nil {
		return err
	}
	if err := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{id}); err != nil {
		return engineErr(err, errDraftNotFound)
	}
	s.forgetSchedule(ctx, w.opened.ID, id)
	return nil
}

// dropEmpty leaves out address lists with nobody on them, which the engine
// would otherwise write as empty headers ("Cc: ").
func dropEmpty(email map[string]any) {
	for _, k := range []string{"to", "cc", "bcc"} {
		if list, ok := email[k].([]map[string]string); ok && len(list) == 0 {
			delete(email, k)
		}
	}
}

// isNotFound says an error is a 404 of any kind.
func isNotFound(err error) bool {
	return apperrors.GetCode(err) == apperrors.CodeNotFound || errors.Is(err, mailhost.ErrNotFound)
}
