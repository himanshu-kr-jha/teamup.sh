package tasks

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/pkg/protocol"
)

// The task service is told when a sender removes a file they sent.
var _ files.RemovalListener = (*Service)(nil)

// SentFileRemoved tells everybody involved in the task, the remover's other
// tabs included, that a comment changed, as a new comment does, so open task
// pages fetch the comments again and show "File removed by the sender".
func (s *Service) SentFileRemoved(ctx context.Context, f files.RemovedFile) {
	if f.Category != "tasks" || f.CommentID == nil || s.broadcaster == nil {
		return
	}
	taskID, err := uuid.Parse(f.RefID)
	if err != nil {
		return
	}
	people, err := s.involvedIn(ctx, f.OrgID, taskID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not work out who to tell about a removed file")
		return
	}
	if !slices.Contains(people, f.RemovedBy) {
		people = append(people, f.RemovedBy)
	}
	var name string
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(name, '') FROM users WHERE id = $1`, f.RemovedBy).Scan(&name)
	for _, userID := range people {
		s.broadcaster.BroadcastToUser(userID.String(), protocol.NewMessage("task.comment", map[string]any{
			"taskId":    taskID.String(),
			"commentId": f.CommentID.String(),
			"userName":  name,
		}))
	}
}
