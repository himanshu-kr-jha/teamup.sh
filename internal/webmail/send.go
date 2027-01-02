package webmail

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/health/tally"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Sending a draft (spec section 4). The checks run in the spec's order, each
// refusing in words, and nothing is submitted when one refuses: the From is
// one the mailbox may send as (403, since the engine would send any From a
// JMAP submission carries), at least one recipient, every address complete,
// at most 100 people, attachments within the organization's limit, and
// today's sends under its daily cap, counted in mail_sends over the rolling
// 24 hours.
//
// The draft is sent as a fresh copy dated now, so a draft saved yesterday
// does not go out with yesterday's date: the copy is submitted, moved from
// Drafts to Sent when the engine takes it, and the draft deleted.

// Sent is a message sent, as it is in Sent.
type Sent struct {
	ID       string    `json:"id"`
	ThreadID string    `json:"threadId"`
	SentAt   time.Time `json:"sentAt"`
}

func htmlAttr(s string) string { return html.EscapeString(s) }
func htmlText(s string) string { return html.EscapeString(s) }

// checkAttachments refuses attachments over the limit, naming the largest.
func checkAttachments(parts []mailhost.BodyPart, limit int64) error {
	var total int64
	largest := mailhost.BodyPart{Size: -1}
	for _, p := range parts {
		total += p.Size
		if p.Size > largest.Size {
			largest = p
		}
	}
	if total > limit {
		return AttachmentsTooBig(limit, attachmentName(largest))
	}
	return nil
}

// sendsSince is how many messages the mailbox sent in the 24 hours before
// now, and when it may send again once at the cap: when the oldest send
// that keeps it there turns 24 hours old.
func sendsSince(ctx context.Context, q pgx.Tx, mailboxID uuid.UUID, now time.Time, limit int) (int, time.Time, error) {
	rows, err := q.Query(ctx, `
		SELECT sent_at FROM mail_sends WHERE mailbox_id = $1 AND sent_at > $2 AND sent_at <= $3
		ORDER BY sent_at DESC`, mailboxID, now.Add(-24*time.Hour), now)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("webmail: count today's sends: %w", err)
	}
	times, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("webmail: count today's sends: %w", err)
	}
	if len(times) < limit || limit <= 0 {
		return len(times), time.Time{}, nil
	}
	// Newest first: the limit-th newest is the one whose turning 24 hours
	// old brings the count below the limit.
	return len(times), times[limit-1].Add(24 * time.Hour), nil
}

// SendDraft sends a draft and answers the message as it is in Sent.
func (s *Service) SendDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, id string) (*Sent, error) {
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
	asked := ""
	if len(d.From) > 0 {
		asked = d.From[0].Email
	}
	from, err := w.from(asked)
	if err != nil {
		return nil, err
	}
	to, cc, bcc, err := CheckRecipients(written(d.To), written(d.Cc), written(d.Bcc))
	if err != nil {
		return nil, err
	}
	if err := checkAttachments(d.Attachments, w.maxAttach); err != nil {
		return nil, err
	}
	identity, err := s.engine.IdentityFor(ctx, w.opened.EngineID, from)
	if err != nil {
		if errors.Is(err, mailhost.ErrNotFound) {
			return nil, apperrors.New(apperrors.CodeForbidden, "You cannot send from "+from+" just now. Try again in a minute.")
		}
		return nil, engineErr(err, errDraftNotFound)
	}

	// The place under the cap is taken before anything is submitted, with
	// the mailbox's row locked, so two sends at once cannot both take the
	// last place; it is given back only when the engine definitely refused.
	now := s.Now().UTC()
	place, err := s.takePlace(ctx, w, userID, now)
	if err != nil {
		return nil, err
	}
	// From here on the request's end does not stop the send halfway: a
	// person who closes the tab has still sent what the engine took.
	ctx = context.WithoutCancel(ctx)
	sent, err := s.submit(ctx, w, d, from, to, cc, bcc, identity.ID, now)
	if err != nil {
		// Counted for the weekly health check (internal/health).
		tally.Count(ctx, s.db, orgID, tally.Mail)
		var refused *refusedSend
		if errors.As(err, &refused) {
			if _, derr := s.db.Exec(ctx, `DELETE FROM mail_sends WHERE ctid = $1::tid AND mailbox_id = $2`, place, w.opened.ID); derr != nil {
				s.logger.Warn().Err(derr).Msg("mail: could not give back a place under the cap after a refused send")
			}
			return nil, refused.err
		}
		return nil, err
	}
	s.markOriginal(ctx, w, d)
	if w.opened.Kind == mailbox.KindShared && len(d.InReplyTo) > 0 && sent.ThreadID != "" {
		// A reply from a shared inbox says who replied, for everybody in it.
		if err := s.recordHandled(ctx, w.opened.ID, sent.ThreadID, StateReplied, userID); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not record who replied in a shared inbox")
		}
	}
	if err := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{d.ID}); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not delete a draft after sending it")
	}
	if err := s.boxes.RefreshUsage(ctx, []uuid.UUID{w.opened.ID}); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not measure a mailbox after a send")
	}
	return sent, nil
}

// submit makes the copy that goes, dated now, hands it to the engine, and
// moves it to Sent once taken; a copy the engine refused is deleted.
func (s *Service) submit(ctx context.Context, w *author, d *mailhost.Draft, from string, to, cc, bcc []mailhost.MailAddress,
	identityID string, now time.Time) (*Sent, error) {
	addrs := func(list []mailhost.MailAddress) []map[string]string {
		out := make([]map[string]string, 0, len(list))
		for _, a := range list {
			m := map[string]string{"email": a.Email}
			if a.Name != "" {
				m["name"] = OneLine(a.Name)
			}
			out = append(out, m)
		}
		return out
	}
	var htmlBody, textBody strings.Builder
	for _, p := range d.HTMLBody {
		if strings.EqualFold(p.Type, "text/html") {
			htmlBody.WriteString(d.BodyValues[p.PartID].Value)
		}
	}
	for _, p := range d.TextBody {
		if strings.EqualFold(p.Type, "text/plain") {
			textBody.WriteString(d.BodyValues[p.PartID].Value)
		}
	}
	text := textBody.String()
	if strings.TrimSpace(text) == "" {
		text = TextOf(htmlBody.String())
	}
	email := map[string]any{
		"mailboxIds": map[string]bool{w.byRole["drafts"].ID: true},
		"keywords":   map[string]bool{"$draft": true, "$seen": true},
		"messageId":  []string{messageID(from)},
		"sentAt":     now.Format(time.RFC3339),
		"from":       []map[string]string{{"name": w.name, "email": from}},
		"to":         addrs(to),
		"cc":         addrs(cc),
		"bcc":        addrs(bcc),
		"subject":    OneLine(d.Subject),
		"bodyValues": map[string]any{"t": map[string]any{"value": text}},
		"textBody":   []map[string]string{{"partId": "t", "type": "text/plain"}},
	}
	dropEmpty(email)
	if htmlBody.Len() > 0 {
		email["bodyValues"].(map[string]any)["h"] = map[string]any{"value": htmlBody.String()}
		email["htmlBody"] = []map[string]string{{"partId": "h", "type": "text/html"}}
	}
	if len(d.Attachments) > 0 {
		atts := make([]map[string]any, 0, len(d.Attachments))
		for _, p := range d.Attachments {
			typ := p.Type
			if typ == "" {
				typ = "application/octet-stream"
			}
			atts = append(atts, map[string]any{"blobId": p.BlobID, "name": attachmentName(p), "type": typ, "disposition": "attachment"})
		}
		email["attachments"] = atts
	}
	if len(d.InReplyTo) > 0 {
		email["header:In-Reply-To:asMessageIds"] = d.InReplyTo
	}
	if len(d.References) > 0 {
		email["header:References:asMessageIds"] = d.References
	}
	made, err := s.engine.CreateEmail(ctx, w.opened.EngineID, email)
	if err != nil {
		// Nothing was submitted.
		return nil, &refusedSend{engineErr(err, errDraftNotFound)}
	}
	drafts, sentBox := w.byRole["drafts"].ID, w.byRole["sent"].ID
	toSent := map[string]any{
		"mailboxIds/" + drafts:  nil,
		"mailboxIds/" + sentBox: true,
		"keywords/$draft":       nil,
	}
	submission, err := s.engine.Submit(ctx, w.opened.EngineID, identityID, made.ID, toSent)
	switch {
	case err == nil:
	case submission != nil:
		// The engine took the message; only moving it to Sent failed. It
		// is sent: move it again, and say so in the log if that fails too.
		s.logger.Warn().Err(err).Msg("mail: a sent message could not be moved to Sent; trying again")
		if _, err := s.engine.UpdateEach(ctx, w.opened.EngineID, map[string]map[string]any{made.ID: toSent}); err != nil {
			s.logger.Error().Err(err).Str("email", made.ID).Msg("mail: a sent message is still in Drafts")
		}
	default:
		if derr := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{made.ID}); derr != nil {
			s.logger.Warn().Err(derr).Msg("mail: could not delete a copy the engine did not send")
		}
		var me *mailhost.MethodError
		if errors.As(err, &me) || errors.Is(err, mailhost.ErrNotFound) {
			// A definite refusal: nothing went.
			if me != nil && me.Type == "forbiddenFrom" {
				return nil, &refusedSend{apperrors.New(apperrors.CodeForbidden, "You cannot send from "+from+".")}
			}
			// The virus scanner in front of the engine refused it, or did
			// not answer: the draft stays, with words (spec, section 11).
			if words := s.sendRefusal(ctx, w, d.Attachments, me); words != nil {
				return nil, &refusedSend{words}
			}
			return nil, &refusedSend{engineErr(err, errDraftNotFound)}
		}
		// The engine did not answer: whether it took the message is not
		// known, so the place under the cap stays taken.
		return nil, engineErr(err, errDraftNotFound)
	}
	return &Sent{ID: made.ID, ThreadID: made.ThreadID, SentAt: now}, nil
}

// refusedSend is a send the engine definitely did not make.
type refusedSend struct{ err error }

func (r *refusedSend) Error() string { return r.err.Error() }
func (r *refusedSend) Unwrap() error { return r.err }

// takePlace counts today's sends with the mailbox's row locked and, under
// the cap, records this one; it answers the row, to give back on a refusal.
func (s *Service) takePlace(ctx context.Context, w *author, userID uuid.UUID, now time.Time) (string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM mailboxes WHERE id = $1 FOR UPDATE`, w.opened.ID); err != nil {
		return "", fmt.Errorf("webmail: lock the mailbox: %w", err)
	}
	n, again, err := sendsSince(ctx, tx, w.opened.ID, now, w.dailyCap)
	if err != nil {
		return "", err
	}
	if n >= w.dailyCap {
		return "", CapReached(n, again, w.loc)
	}
	var place string
	if err := tx.QueryRow(ctx, `INSERT INTO mail_sends (mailbox_id, sent_by, sent_at) VALUES ($1, $2, $3) RETURNING ctid::text`,
		w.opened.ID, userID, now).Scan(&place); err != nil {
		return "", fmt.Errorf("webmail: count a send: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("webmail: count a send: %w", err)
	}
	return place, nil
}

// markOriginal marks the message a sent reply answers $answered, and the
// one a forward forwards $forwarded, as mail apps do.
func (s *Service) markOriginal(ctx context.Context, w *author, d *mailhost.Draft) {
	keyword, id := "", ""
	switch {
	case strings.TrimSpace(d.ForwardOf) != "":
		keyword, id = "$forwarded", strings.TrimSpace(d.ForwardOf)
	case len(d.InReplyTo) > 0:
		found, err := s.engine.FindByMessageID(ctx, w.opened.EngineID, d.InReplyTo[0], 500)
		if err != nil || found == "" {
			return
		}
		keyword, id = "$answered", found
	default:
		return
	}
	if _, err := s.engine.UpdateEach(ctx, w.opened.EngineID, map[string]map[string]any{id: {"keywords/" + keyword: true}}); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not mark the original of a reply or forward")
	}
}
