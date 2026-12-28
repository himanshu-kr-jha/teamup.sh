package webmail

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
)

// Sender pictures (.scratch/mail/spec.md, "Sender pictures and BIMI"): the
// screens show a colleague with their TeamUp picture and the organization's
// own addresses with its logo. The server decides, from TeamUp's own tables
// (mailbox.Senders), so the screens need no directory of addresses, and
// only for a sender the engine vouches for (senderVerified): a From line
// alone could be anybody's, and a forged one must not borrow a colleague's
// face. Nothing is ever fetched from outside.

// senderLookup says who addresses are in an organization;
// *mailbox.Service satisfies it.
type senderLookup interface {
	Senders(ctx context.Context, orgID uuid.UUID, addresses []string) (map[string]mailbox.Sender, error)
}

// withSenders fills in the picture or the organization's mark of every
// vouched-for person in people, as orgID knows them. With confirm, a person
// the engine does not vouch for whose address TeamUp knows (a colleague's,
// the organization's) is marked Unconfirmed, which the conversation says.
// When the lookup fails, everybody keeps their initials and the screens
// still open.
func (s *Service) withSenders(ctx context.Context, orgID uuid.UUID, people []*Person, confirm bool) {
	if s.senders == nil {
		return
	}
	var addresses []string
	for _, p := range people {
		if p != nil && (p.vouched || confirm) {
			addresses = append(addresses, p.Address)
		}
	}
	if len(addresses) == 0 {
		return
	}
	known, err := s.senders.Senders(ctx, orgID, addresses)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: who the senders are could not be read, so they show their initials")
		return
	}
	for _, p := range people {
		if p == nil {
			continue
		}
		who, ok := known[strings.ToLower(strings.TrimSpace(p.Address))]
		switch {
		case !ok:
		case p.vouched:
			p.Picture, p.Organization = who.Picture, who.Organization
		case confirm:
			p.Unconfirmed = true
		}
	}
}

// rowSenders is the first sender of each row of a page: the one whose
// picture the row shows.
func rowSenders(rows []ThreadRow) []*Person {
	var out []*Person
	for i := range rows {
		if len(rows[i].From) > 0 {
			out = append(out, &rows[i].From[0])
		}
	}
	return out
}

// messageSenders is the sender of every message.
func messageSenders(messages []Message) []*Person {
	out := make([]*Person, 0, len(messages))
	for i := range messages {
		out = append(out, &messages[i].From)
	}
	return out
}
