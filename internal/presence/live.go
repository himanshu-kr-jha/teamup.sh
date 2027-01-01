package presence

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamup/teamup/internal/leave"
	"github.com/teamup/teamup/pkg/protocol"
)

// connectScript marks somebody connected and says whether that is news.
//
// Atomic, because several sockets of one person open at once (a browser
// restoring its tabs) and each asks "were they connected already?".
//
// KEYS[1] presence hash; ARGV[1] now (unix seconds); ARGV[2] expiry in ms;
// ARGV[3] "1" when this is their only socket anywhere.
//
// Somebody already connected stays as they are, in a call included: a second
// tab must not end the call for everybody watching. Their only socket resets
// them to plain online, since a call belonged to a socket that has gone; the
// call itself says so again when it resumes. Returns 1 when what the others
// see changed.
var connectScript = redis.NewScript(`
local s = redis.call('HGET', KEYS[1], 'status')
local connected = s and s ~= '' and s ~= 'offline'
if connected and (ARGV[3] ~= '1' or (s == 'online' and redis.call('HEXISTS', KEYS[1], 'in_call') == 0)) then
  redis.call('PEXPIRE', KEYS[1], ARGV[2])
  return 0
end
redis.call('HSET', KEYS[1], 'status', 'online', 'last_activity', ARGV[1])
redis.call('HDEL', KEYS[1], 'in_call')
redis.call('PEXPIRE', KEYS[1], ARGV[2])
return 1
`)

// Connect marks somebody connected, and reports whether that changed what
// their colleagues see. A second tab, or a reconnect while they were still
// shown as here, changes nothing.
func (s *Service) Connect(userID, orgID string, first bool) (bool, error) {
	flag := "0"
	if first {
		flag = "1"
	}
	changed, err := connectScript.Run(context.Background(), s.redis,
		[]string{presenceKey(orgID, userID)},
		strconv.FormatInt(time.Now().Unix(), 10),
		strconv.FormatInt(s.expiry().Milliseconds(), 10),
		flag,
	).Int()
	if err != nil {
		return false, fmt.Errorf("connect presence: %w", err)
	}
	return changed == 1, nil
}

// DescribePresence is what the availability list says about one person right
// now, as an announcement. Leave is judged on the server's date, which the
// payload names, so a client on another date asks again.
func (s *Service) DescribePresence(ctx context.Context, orgID, userID string) (*protocol.PresenceChangedPayload, error) {
	org, err := uuid.Parse(orgID)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(userID)
	if err != nil {
		return nil, err
	}
	today := leave.Today("", time.Now())
	people, err := s.availability(ctx, org, today, []uuid.UUID{user})
	if err != nil {
		return nil, err
	}
	if len(people) == 0 {
		// Not somebody the list shows: deactivated, or not a person of this
		// organization. Nothing to announce beyond what the socket says.
		return nil, nil
	}
	p := people[0]
	return &protocol.PresenceChangedPayload{
		UserID: userID,
		Status: p.Status,
		Note:   p.Note,
		Until:  p.Until,
		Today:  today,
	}, nil
}
