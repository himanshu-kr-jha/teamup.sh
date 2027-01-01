package tasks

// A task made from a mail (TeamUp Mail, .scratch/mail/spec.md section 6)
// remembers where it came from in task_mail_sources, which mail writes. The
// task page shows "From mail: <subject>", opening the message, to whoever may
// open that mailbox, and "From a mail you cannot open" to anybody else; who
// may open a mailbox is mail's question, so tasks asks it through
// MailSources and knows nothing of mailboxes.

import (
	"context"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
)

// MailSource is where a task made from a mail came from, as one viewer may
// see it. Only somebody who may open the mailbox is told its subject and
// where it is; for anybody else CanOpen is false and nothing else is said.
type MailSource struct {
	CanOpen bool   `json:"canOpen"`
	Subject string `json:"subject,omitempty"`
	From    string `json:"from,omitempty"`
	// BoxID, Folder (a role such as "inbox") and ThreadID are where the task
	// page's link opens the message: /mail/<mailboxId>/<folder>/<thread>. Folder and
	// ThreadID are empty when the message is no longer found there, or the
	// mail engine could not be asked; the link then opens the mailbox.
	BoxID    *uuid.UUID `json:"mailboxId,omitempty"`
	Folder   string     `json:"folder,omitempty"`
	ThreadID string     `json:"threadId,omitempty"`
}

// MailSources answers where a task came from for a viewer, nil for a task
// not made from a mail. *webmail.Service satisfies it.
type MailSources interface {
	MailSource(ctx context.Context, orgID, viewerID, taskID uuid.UUID) (*MailSource, error)
}

// SetMailSources wires mail. Without it no task says it came from a mail.
func (s *Service) SetMailSources(m MailSources) { s.mailSources = m }

// attachMailSource tells a task, read by one viewer on its page, where it
// came from. A failure to ask leaves the line off rather than the page.
//
// A request made with an API key is told nothing of mail: keys reach tasks
// and projects only (.scratch/api-keys/design.md), and the line names a
// mailbox, a subject and a sender, which are mail's.
func (s *Service) attachMailSource(ctx context.Context, orgID, viewerID uuid.UUID, t *Task) {
	if s.mailSources == nil || auth.APIKeyFrom(ctx) != nil {
		return
	}
	src, err := s.mailSources.MailSource(ctx, orgID, viewerID, t.ID)
	if err != nil {
		s.logger.Warn().Err(err).Str("task", t.ID.String()).Msg("could not say which mail a task came from")
		return
	}
	t.MailSource = src
}
