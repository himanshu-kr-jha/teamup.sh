package chat

import (
	"context"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/pkg/protocol"
)

// The chat service is told when a sender removes a file they sent.
var _ files.RemovalListener = (*Service)(nil)

// SentFileRemoved tells everybody looking at the conversation that a file in
// it was removed by its sender, the way an edit travels: a partial
// chat.message with no author and no createdAt, carrying the message's words
// and its files, the removed one as {id, removed: true}. Nobody is left out,
// so the sender's other tabs change too.
func (s *Service) SentFileRemoved(ctx context.Context, f files.RemovedFile) {
	if f.Category != "chat" || f.MessageID == nil || s.broadcaster == nil {
		return
	}
	var (
		channelID uuid.UUID
		content   string
	)
	if err := s.db.QueryRow(ctx, `
		SELECT channel_id, content FROM messages WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL`,
		*f.MessageID, f.OrgID).Scan(&channelID, &content); err != nil {
		s.logger.Warn().Err(err).Str("message", f.MessageID.String()).Msg("could not tell the conversation a file was removed")
		return
	}
	withFiles, err := s.attachFiles(ctx, []Message{{ID: *f.MessageID, ChannelID: channelID}})
	if err != nil || len(withFiles) != 1 {
		s.logger.Warn().Err(err).Str("message", f.MessageID.String()).Msg("could not load a message's files after a removal")
		return
	}
	attachments := s.attachmentsToProtocol(withFiles[0].Attachments)
	s.broadcaster.BroadcastToChannel(channelID.String(), protocol.NewMessage(protocol.TypeChatMessage, protocol.ChatMessagePayload{
		Message: protocol.MessageData{
			ID:          f.MessageID.String(),
			ChannelID:   channelID.String(),
			Content:     content,
			Attachments: attachments,
		},
	}), "")
}
