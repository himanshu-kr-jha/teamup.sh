package chat

// A mail shared into a conversation (TeamUp Mail, .scratch/mail/spec.md
// section 6): a card with the sender, the subject, the date and the start of
// the text, posted as a message of kind mail_card whose content is the card as
// JSON. The card never links into the mailbox, because the people in the
// conversation may not be able to open it; files go with it as copies, filed
// against the conversation and counted against whoever shared it, as a
// forward's files are.

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// KindMailCard is a message that is a shared mail's card.
const KindMailCard = "mail_card"

// MailCard is what a shared mail's card shows.
type MailCard struct {
	// From is the sender as "Name <address>", or the address alone.
	From    string `json:"from"`
	Subject string `json:"subject"`
	// Date is when the mail arrived, RFC 3339.
	Date string `json:"date"`
	// Excerpt is the start of the text, at most 300 characters and "...".
	Excerpt string `json:"excerpt"`
}

// SendMailCard posts a mail's card into a conversation as the caller, with
// attachments they already recorded against it (category chat, the channel
// as the reference), claimed as SendMessage claims them.
func (s *Service) SendMailCard(ctx context.Context, orgID, channelID, userID uuid.UUID, card MailCard, attachmentIDs []uuid.UUID, isOrgAdmin bool) (*Message, error) {
	if err := s.AuthorizePost(ctx, orgID, channelID, userID, isOrgAdmin); err != nil {
		return nil, err
	}
	if strings.TrimSpace(card.Subject) == "" && strings.TrimSpace(card.From) == "" {
		return nil, apperrors.New(apperrors.CodeBadRequest, "a shared mail needs its sender or its subject")
	}
	content, err := json.Marshal(card)
	if err != nil {
		return nil, err
	}
	msg := &Message{
		ID:        uuid.New(),
		ChannelID: channelID,
		UserID:    userID,
		Content:   string(content),
		Kind:      KindMailCard,
		Reactions: map[string][]string{},
		CreatedAt: time.Now(),
	}
	if err := s.createMessage(ctx, msg); err != nil {
		return nil, err
	}
	// The card goes with every one of its files or not at all: a file that
	// could not be claimed takes the card back before anybody is shown it,
	// and the files are left unclaimed for whoever recorded them to drop.
	want := len(distinct(attachmentIDs))
	if err := s.bindAttachments(ctx, msg, attachmentIDs); err != nil || len(msg.Attachments) != want {
		s.takeBackCard(ctx, msg.ID)
		if err != nil {
			return nil, err
		}
		return nil, apperrors.New(apperrors.CodeBadRequest, "a file of the shared mail could not go with it")
	}
	if msg.Attachments == nil {
		msg.Attachments = []Attachment{}
	}
	s.deliver(ctx, msg)
	return msg, nil
}

// takeBackCard removes a card nobody has been shown, leaving its files
// unclaimed rather than deleted with it.
func (s *Service) takeBackCard(ctx context.Context, id uuid.UUID) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.db.Exec(ctx, `UPDATE attachments SET message_id = NULL WHERE message_id = $1`, id); err != nil {
		s.logger.Warn().Err(err).Msg("could not let go of the files of a card that is being taken back")
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM messages WHERE id = $1`, id); err != nil {
		s.logger.Warn().Err(err).Msg("could not take back a card whose files did not go with it")
	}
}

// cardSummary is a mail card in the words of a notification.
func cardSummary(content string) string {
	var c MailCard
	if json.Unmarshal([]byte(content), &c) != nil || strings.TrimSpace(c.Subject) == "" {
		return "Mail"
	}
	return "Mail: " + strings.TrimSpace(c.Subject)
}
