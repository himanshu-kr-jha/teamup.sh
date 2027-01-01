package webmail

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/pkg/protocol"
)

// Live updates and notifications (spec, "Notifications"): when the engine
// says it took a message for a mailbox, the people who read that mailbox get
// the WebSocket frame mail.changed with the Inbox's new unread count, and,
// unless the message is spam, a desktop and phone notification as their
// level says: all mail, mail from the organization's own domains, or none.
// A notification never goes into the bell's list, and one conversation
// notifies at most once in 5 minutes.

// EventChanged is the WebSocket frame new mail sends.
const EventChanged = "mail.changed"

// KindNew is the notification of new mail.
const KindNew = "mail.new"

// notifyQuiet is how long a conversation stays quiet after it notified.
const notifyQuiet = 5 * time.Minute

// ChangedPayload is the mail.changed frame's payload.
type ChangedPayload struct {
	BoxID  uuid.UUID `json:"boxId"`
	Unread int       `json:"unread"`
}

// arrival is one message the engine took.
type arrival struct {
	to        []string
	messageID string
	spam      bool
}

// HandleEvents is the engine's events, as mail setup hands them on. The
// engine waits for the answer, so the work is done beside it.
func (s *Service) HandleEvents(_ context.Context, events []mailhost.Event) {
	if s.engine == nil {
		return
	}
	var arrivals []arrival
	for _, e := range events {
		if !strings.HasPrefix(e.Type, "message-ingest.") {
			continue
		}
		f := e.Fields()
		arrivals = append(arrivals, arrival{to: f.Recipients(), messageID: f.MessageID, spam: e.Type == "message-ingest.spam"})
	}
	if len(arrivals) == 0 {
		return
	}
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		// Each message has its own time, so a burst is never cut short.
		for _, a := range arrivals {
			s.arriveSafely(a)
		}
	}()
}

// arriveSafely handles one arrival with its own deadline; a panic in it
// (a message nobody foresaw) is logged and the rest go on, rather than
// taking the server down.
func (s *Service) arriveSafely(a arrival) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error().Interface("panic", r).Str("message_id", a.messageID).Msg("mail: handling new mail panicked")
		}
	}()
	s.arrived(ctx, a)
}

// settle waits for the event batches being handled; for tests.
func (s *Service) settle() { s.pending.Wait() }

func (s *Service) arrived(ctx context.Context, a arrival) {
	boxes, err := s.boxes.DeliveredTo(ctx, a.to)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not find the mailbox new mail went to")
		return
	}
	for _, d := range boxes {
		// Everybody who reads the mailbox sees new mail arrive; only its
		// watchers are notified (a shared inbox's, who switched it on).
		if len(d.Readers) == 0 {
			continue
		}
		unread, err := s.inboxUnread(ctx, d.EngineID)
		if err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not count a mailbox's unread mail")
			continue
		}
		if s.broadcaster != nil {
			msg := protocol.NewMessage(EventChanged, ChangedPayload{BoxID: d.ID, Unread: unread})
			for _, r := range d.Readers {
				s.broadcaster.BroadcastToUser(r.String(), msg)
			}
		}
		if !a.spam {
			s.invitationArrived(ctx, d, a.messageID)
		}
		if a.spam || s.notifier == nil || len(d.Watchers) == 0 {
			continue
		}
		s.notify(ctx, d, a.messageID)
	}
}

// notify tells the mailbox's readers about the message, as each one's level
// says.
func (s *Service) notify(ctx context.Context, d *mailbox.Delivered, messageID string) {
	e, err := s.findArrival(ctx, d.EngineID, messageID)
	if err != nil || e == nil {
		if err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not read new mail to notify about it")
		}
		return
	}
	folders, err := s.engine.Folders(ctx, d.EngineID)
	if err != nil {
		return
	}
	for _, f := range folders {
		if (f.Role == "junk" || f.Role == "trash") && e.MailboxIDs[f.ID] {
			return
		}
	}
	if len(e.From) == 0 {
		return
	}
	from := e.From[0]
	// The From header alone could be anybody's: inside only when the engine
	// vouches for the sender too.
	inside, err := s.fromInside(ctx, d.OrgID, from.Email)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not read the organization's domains")
		return
	}
	inside = inside && senderVerified(e, s.mailHost)
	name := strings.TrimSpace(from.Name)
	if name == "" {
		name = from.Email
	}
	subject := strings.TrimSpace(e.Subject)
	if subject == "" {
		subject = "(no subject)"
	}
	var to []uuid.UUID
	for _, r := range d.Watchers {
		level, err := s.level(ctx, r)
		if err != nil {
			continue
		}
		if level == LevelNone || (level == LevelInside && !inside) {
			continue
		}
		if !s.quietPassed(r, d.ID, e.ThreadID) {
			continue
		}
		to = append(to, r)
	}
	if len(to) == 0 {
		return
	}
	s.notifier.PushToUsers(ctx, to, protocol.Push{
		Title: "Mail from " + name,
		Body:  subject,
		// One notification per conversation, replaced as it goes on.
		Tag:      "mail-" + d.ID.String() + "-" + e.ThreadID,
		Renotify: true,
		Data: map[string]any{
			"kind":     KindNew,
			"boxId":    d.ID.String(),
			"threadId": e.ThreadID,
			"url":      "/mail/" + d.ID.String() + "/inbox/" + e.ThreadID,
		},
	})
}

// quietPassed says whether a conversation may notify a reader now, and if
// so starts its quiet time.
func (s *Service) quietPassed(reader, boxID uuid.UUID, threadID string) bool {
	now := s.Now()
	key := reader.String() + "/" + boxID.String() + "/" + threadID
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.notified[key]; ok && now.Sub(last) < notifyQuiet {
		return false
	}
	s.notified[key] = now
	if len(s.notified) > 10000 {
		for k, t := range s.notified {
			if now.Sub(t) >= notifyQuiet {
				delete(s.notified, k)
			}
		}
	}
	return true
}

// findArrival is the message the engine just took, by its Message-ID, among
// the newest messages of the account. The engine's Email/query does not
// filter on Message-ID, and it may index a message a moment after telling of
// it, so it is looked for a few times.
func (s *Service) findArrival(ctx context.Context, accountID, messageID string) (*mailhost.Email, error) {
	if strings.Trim(strings.TrimSpace(messageID), "<>") == "" {
		ids, err := s.engine.EmailIDs(ctx, accountID, nil, 1)
		if err != nil || len(ids) == 0 {
			return nil, err
		}
		return s.headWithAuth(ctx, accountID, ids[0])
	}
	for attempt := range 10 {
		id, err := s.engine.FindByMessageID(ctx, accountID, messageID, arrivalScan)
		if err != nil {
			return nil, err
		}
		if id != "" {
			return s.headWithAuth(ctx, accountID, id)
		}
		if attempt < 9 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	return nil, nil
}

// arrivalScan is how many of the newest messages are searched for one that
// just arrived: more than any burst the engine reports in one batch.
const arrivalScan = 500

func (s *Service) headWithAuth(ctx context.Context, accountID, id string) (*mailhost.Email, error) {
	heads, err := s.engine.EmailHeadsAuth(ctx, accountID, []string{id})
	if err != nil || len(heads) == 0 {
		return nil, err
	}
	return &heads[0], nil
}

// fromInside says whether an address is on one of the organization's
// verified mail domains.
func (s *Service) fromInside(ctx context.Context, orgID uuid.UUID, address string) (bool, error) {
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return false, nil
	}
	domain := strings.ToLower(strings.TrimSuffix(address[at+1:], "."))
	var inside bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_domains
		               WHERE org_id = $1 AND lower(name) = $2 AND verified_at IS NOT NULL AND removed_at IS NULL)`,
		orgID, domain).Scan(&inside)
	return inside, err
}
