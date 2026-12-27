package webmail

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// Sender pictures (.scratch/mail/spec.md, "Sender pictures and BIMI"): the
// screens show a colleague with their TeamUp picture and the organization's
// own addresses with its logo. The server decides, from TeamUp's own tables
// (mailbox.Senders), so the screens need no directory of addresses, and
// only for a sender the engine vouches for (senderVerified): a From line
// alone could be anybody's, and a forged one must not borrow a colleague's
// face. Nothing is ever fetched from outside.

// withSenders fills in the picture or the organization's mark of every
// vouched-for person in people, as orgID knows them.
func (s *Service) withSenders(ctx context.Context, orgID uuid.UUID, people []*Person) error {
	var addresses []string
	for _, p := range people {
		if p != nil && p.vouched {
			addresses = append(addresses, p.Address)
		}
	}
	if len(addresses) == 0 {
		return nil
	}
	known, err := s.boxes.Senders(ctx, orgID, addresses)
	if err != nil {
		return err
	}
	for _, p := range people {
		if p == nil || !p.vouched {
			continue
		}
		if who, ok := known[strings.ToLower(strings.TrimSpace(p.Address))]; ok {
			p.Picture, p.Organization = who.Picture, who.Organization
		}
	}
	return nil
}

// rowSenders is every sender of a page's rows.
func rowSenders(rows []ThreadRow) []*Person {
	var out []*Person
	for i := range rows {
		for j := range rows[i].From {
			out = append(out, &rows[i].From[j])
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
