package webmail

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// What the composer opens with, its contacts, and the person's signature.

// Reply modes.
const (
	ModeReply   = "reply"
	ModeAll     = "all"
	ModeForward = "forward"
)

// ComposeStart is a new message, reply or forward, ready to write.
type ComposeStart struct {
	From        string     `json:"from"`
	FromOptions []string   `json:"fromOptions"`
	To          []Person   `json:"to"`
	Cc          []Person   `json:"cc"`
	Subject     string     `json:"subject"`
	HTML        string     `json:"html"`
	InReplyTo   string     `json:"inReplyTo,omitempty"`
	ForwardOf   string     `json:"forwardOf,omitempty"`
	Attachments []Attached `json:"attachments"`
	Signature   string     `json:"signature"`
	OrgDomains  []string   `json:"orgDomains"`
	// MaxAttachmentBytes is the organization's limit on one message's
	// attachments together.
	MaxAttachmentBytes int64 `json:"maxAttachmentBytes"`
}

// Compose is what the composer opens with: a new message (messageID ""), or
// a reply, reply to all or forward of a message. The body is an empty line,
// the signature, and then the quote.
func (s *Service) Compose(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID, mode string) (*ComposeStart, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	out := &ComposeStart{
		From: w.mainAddr, FromOptions: w.addresses, To: []Person{}, Cc: []Person{},
		Attachments: []Attached{}, OrgDomains: w.domains, MaxAttachmentBytes: w.maxAttach,
	}
	if out.FromOptions == nil {
		out.FromOptions = []string{}
	}
	if out.OrgDomains == nil {
		out.OrgDomains = []string{}
	}
	if id, err := s.engine.IdentityFor(ctx, w.opened.EngineID, w.mainAddr); err == nil {
		out.Signature = id.TextSignature
	} else if !isNotFound(err) {
		return nil, engineErr(err, errMessageNotFound)
	}
	body := "<p><br></p>" + SignatureHTML(out.Signature)
	if messageID == "" {
		out.HTML = body
		return out, nil
	}
	if mode != ModeReply && mode != ModeAll && mode != ModeForward {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceBadMode)
	}
	list, err := s.engine.Drafts(ctx, w.opened.EngineID, []string{messageID})
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	if len(list) == 0 {
		return nil, errMessageNotFound
	}
	orig := &list[0]
	at := orig.ReceivedAt
	if orig.SentAt != nil && !orig.SentAt.IsZero() {
		at = *orig.SentAt
	}
	sender := mailhost.MailAddress{}
	if len(orig.From) > 0 {
		sender = orig.From[0]
	}
	quoted := s.quotable(orig)
	switch mode {
	case ModeReply, ModeAll:
		to, cc := ReplyAll(orig.From, orig.ReplyTo, orig.To, orig.Cc, w.addresses)
		if mode == ModeReply {
			cc = nil
			if len(to) > 1 {
				to = to[:1]
			}
		}
		out.To, out.Cc = people(to), people(cc)
		out.Subject = replySubject(orig.Subject)
		out.InReplyTo = orig.ID
		out.HTML = body + Quote(QuoteLine(sender, at, w.loc), quoted.html, quoted.text)
	case ModeForward:
		out.Subject = forwardSubject(orig.Subject)
		out.ForwardOf = orig.ID
		for _, p := range orig.Attachments {
			out.Attachments = append(out.Attachments, Attached{BlobID: p.BlobID, Name: attachmentName(p), Type: p.Type, Size: p.Size})
		}
		out.HTML = body + forwardHeader(orig, w) + "<blockquote>" + orBody(quoted) + "</blockquote>"
	}
	return out, nil
}

type quotedBody struct{ html, text string }

// quotable is a message's body to quote: its HTML cleaned, pictures it
// carries itself left out (they would not travel), or its text.
func (s *Service) quotable(e *mailhost.Draft) quotedBody {
	var h, t strings.Builder
	for _, p := range e.HTMLBody {
		if strings.EqualFold(p.Type, "text/html") {
			h.WriteString(e.BodyValues[p.PartID].Value)
		}
	}
	for _, p := range e.TextBody {
		if strings.EqualFold(p.Type, "text/plain") {
			t.WriteString(e.BodyValues[p.PartID].Value)
		}
	}
	out := quotedBody{text: t.String()}
	if h.Len() > 0 {
		out.html, _ = Clean(h.String(), CleanOptions{Pictures: true})
	}
	return out
}

func orBody(q quotedBody) string {
	if strings.TrimSpace(q.html) != "" {
		return q.html
	}
	return strings.Join(strings.Split(html.EscapeString(strings.ReplaceAll(q.text, "\r\n", "\n")), "\n"), "<br>")
}

// forwardHeader is the lines above a forwarded message.
func forwardHeader(e *mailhost.Draft, w *author) string {
	line := func(k, v string) string {
		if strings.TrimSpace(v) == "" {
			return ""
		}
		return html.EscapeString(k+": "+v) + "<br>"
	}
	addr := func(list []mailhost.MailAddress) string {
		return strings.Join(written(list), ", ")
	}
	when := ""
	if e.SentAt != nil && !e.SentAt.IsZero() {
		when = e.SentAt.In(w.loc).Format("2 Jan 2006, at 15:04")
	} else {
		when = e.ReceivedAt.In(w.loc).Format("2 Jan 2006, at 15:04")
	}
	return "<p>---------- Forwarded message ----------<br>" +
		line("From", addr(e.From)) + line("Date", when) + line("Subject", e.Subject) +
		line("To", addr(e.To)) + line("Cc", addr(e.Cc)) + "</p>"
}

// Contact is an address the To field offers.
type Contact struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// Member says it is a member of the organization's mailbox.
	Member bool `json:"member"`
}

// maxContacts is the most addresses the To field offers at once.
const maxContacts = 10

// Contacts offers addresses for the To field: members of the organization
// whose name or address starts with q, then addresses the person recently
// wrote to or heard from that contain it.
func (s *Service) Contacts(ctx context.Context, orgID, userID uuid.UUID, q string) ([]Contact, error) {
	q = strings.TrimSpace(q)
	out := []Contact{}
	if q == "" {
		return out, nil
	}
	if len([]rune(q)) > 100 {
		q = string([]rune(q)[:100])
	}
	all, err := s.boxes.Openable(ctx, orgID, userID, "read")
	if err != nil {
		return nil, err
	}
	// Somebody else's mailbox, opened for audited access or left to the
	// caller, is not theirs to take addresses from.
	boxes := ownOrShared(all)
	if len(boxes) == 0 {
		return nil, apperrors.New(apperrors.CodeNotFound, "You have no mailbox.")
	}
	like := escapeLike(strings.ToLower(q))
	rows, err := s.db.Query(ctx, `
		SELECT u.name, a.address
		FROM users u
		JOIN mailboxes mb ON mb.user_id = u.id AND mb.kind = 'personal' AND mb.state = 'active'
		JOIN mail_addresses a ON a.mailbox_id = mb.id AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL
		WHERE u.org_id = $1 AND u.id <> $2 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		  AND (lower(u.name) LIKE $3 || '%' OR lower(u.name) LIKE '% ' || $3 || '%' OR lower(a.address) LIKE $3 || '%')
		ORDER BY lower(u.name) LIKE $3 || '%' DESC, u.name
		LIMIT $4`, orgID, userID, like, maxContacts)
	if err != nil {
		return nil, fmt.Errorf("webmail: find members: %w", err)
	}
	seen := map[string]bool{}
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.Name, &c.Address); err != nil {
			rows.Close()
			return nil, err
		}
		c.Member = true
		seen[strings.ToLower(c.Address)] = true
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) >= maxContacts {
		return out, nil
	}
	// Every address of the person's own: main, old and aliases.
	own := map[string]bool{}
	ids := make([]uuid.UUID, 0, len(boxes))
	for _, b := range boxes {
		own[strings.ToLower(b.Address)] = true
		ids = append(ids, b.ID)
	}
	addrRows, err := s.db.Query(ctx, `SELECT lower(address) FROM mail_addresses WHERE mailbox_id = ANY($1) AND removed_at IS NULL`, ids)
	if err != nil {
		return nil, fmt.Errorf("webmail: read the person's addresses: %w", err)
	}
	mine, err := pgx.CollectRows(addrRows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("webmail: read the person's addresses: %w", err)
	}
	for _, a := range mine {
		own[a] = true
	}
	recent, err := s.engine.RecentAddresses(ctx, boxes[0].EngineID, 300)
	if err != nil {
		// The members are still worth offering while the engine is away.
		s.logger.Warn().Err(err).Msg("mail: could not read recent addresses for the To field")
		return out, nil
	}
	lq := strings.ToLower(q)
	var more []Contact
	for _, a := range recent {
		k := strings.ToLower(strings.TrimSpace(a.Email))
		if k == "" || seen[k] || own[k] {
			continue
		}
		if _, err := ParseRecipient(a.Email); err != nil {
			continue
		}
		if !strings.Contains(k, lq) && !strings.Contains(strings.ToLower(a.Name), lq) {
			continue
		}
		seen[k] = true
		more = append(more, Contact{Name: strings.TrimSpace(a.Name), Address: a.Email})
	}
	// Newest first as read; keep that order, but put names that start with
	// what was typed first.
	sort.SliceStable(more, func(i, j int) bool {
		return startsWord(more[i], lq) && !startsWord(more[j], lq)
	})
	for _, c := range more {
		if len(out) >= maxContacts {
			break
		}
		out = append(out, c)
	}
	return out, nil
}

func startsWord(c Contact, q string) bool {
	if strings.HasPrefix(strings.ToLower(c.Address), q) {
		return true
	}
	for _, f := range strings.FieldsFunc(strings.ToLower(c.Name), func(r rune) bool { return unicode.IsSpace(r) }) {
		if strings.HasPrefix(f, q) {
			return true
		}
	}
	return false
}

// escapeLike makes text safe inside a LIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Signature is the person's plain text signature.
type Signature struct {
	Signature string `json:"signature"`
}

// ownBox is the person's own mailbox.
func (s *Service) ownBox(ctx context.Context, orgID, userID uuid.UUID) (string, error) {
	boxes, err := s.boxes.Openable(ctx, orgID, userID, "read")
	if err != nil {
		return "", err
	}
	for _, b := range boxes {
		if b.Kind == "personal" {
			return b.EngineID, nil
		}
	}
	return "", apperrors.New(apperrors.CodeNotFound, "You have no mailbox.")
}

// GetSignature is the person's signature, kept on the identities of their
// mailbox in the engine (no table of TeamUp's own).
func (s *Service) GetSignature(ctx context.Context, orgID, userID uuid.UUID) (*Signature, error) {
	acc, err := s.ownBox(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	list, err := s.engine.Identities(ctx, acc)
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	out := &Signature{}
	for _, id := range list {
		if id.TextSignature != "" {
			out.Signature = id.TextSignature
			break
		}
	}
	return out, nil
}

// SetSignature sets the person's signature on every address of their
// mailbox, so whichever they send from carries it, and names each identity
// after them.
func (s *Service) SetSignature(ctx context.Context, orgID, userID uuid.UUID, sig string) (*Signature, error) {
	sig = strings.TrimSpace(strings.ReplaceAll(sig, "\r\n", "\n"))
	if len([]rune(sig)) > maxSignature {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceSignatureLong)
	}
	acc, err := s.ownBox(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	var name string
	if err := s.db.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, userID).Scan(&name); err != nil {
		return nil, err
	}
	list, err := s.engine.Identities(ctx, acc)
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	for _, id := range list {
		if err := s.engine.SetIdentity(ctx, acc, id.ID, map[string]any{"textSignature": sig, "name": name}); err != nil {
			return nil, engineErr(err, errMessageNotFound)
		}
	}
	return &Signature{Signature: sig}, nil
}
