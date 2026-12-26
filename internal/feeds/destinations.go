package feeds

// Where a feed posts: one or more destinations, each a channel, a person or
// a team with filters of its own, added and removed while the feed, its
// address and its token stay as they are (.scratch/feeds/design-destinations.md).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// maxDestinations is how many places one feed may post to.
const maxDestinations = 20

// FeedDestination is one place a feed posts, as the API shows it to the asker.
type FeedDestination struct {
	ID   uuid.UUID `json:"id"`
	Type string    `json:"type"`
	// TargetID is the channel, person or team; Nil when Hidden.
	TargetID uuid.UUID `json:"targetId"`
	// Name is '' when Hidden.
	Name string `json:"name"`
	// Hidden is a private channel the asker is not in: they are told only
	// that there is one.
	Hidden bool `json:"hidden"`
	// Filters apply after the feed's own; empty adds nothing.
	Filters Filters `json:"filters"`
	// Gone says why nothing is posted there now: "the channel was archived",
	// "the channel was deleted", "the person is no longer active" or "the
	// team was deleted". '' while it posts.
	Gone string `json:"gone"`
	// NoAccess is a person who can no longer see the code feed's repository.
	NoAccess bool `json:"noAccess"`
	// CanRemove says whether the asker may remove it and change its filters.
	CanRemove bool      `json:"canRemove"`
	CreatedBy *Person   `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`

	// channelType is the channel's type, for whether its name may be shown.
	channelType string
}

// DestinationUpdate is PATCH /api/feeds/:id/destinations/:destinationId.
type DestinationUpdate struct {
	Filters *Filters `json:"filters"`
}

// DestinationChoice is one place the asker may send a feed to.
type DestinationChoice struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email,omitempty"`
}

// DestinationChoices is GET /api/feed-destinations: what the asker may add.
type DestinationChoices struct {
	Channels []DestinationChoice `json:"channels"`
	People   []DestinationChoice `json:"people"`
	Teams    []DestinationChoice `json:"teams"`
}

// DeliveryRecord is what became of an event at one destination.
type DeliveryRecord struct {
	DestinationID uuid.UUID  `json:"destinationId"`
	Type          string     `json:"type"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	Attempts      int        `json:"attempts"`
	LastError     string     `json:"lastError"`
	DeliveredAt   *time.Time `json:"deliveredAt"`
}

// errLeftOut is why a destination's own filters skip an event there.
const errLeftOut = "This destination's filters leave it out."

var (
	errDestinationNotFound = apperrors.New(apperrors.CodeNotFound, "destination not found")
	errLastDestination     = apperrors.Field(apperrors.CodeValidation, "destination",
		"A feed posts somewhere: add another destination first, or delete the feed.")
	errPersonalDestination = apperrors.Field(apperrors.CodeValidation, "destination",
		"A personal feed posts only to you. Make another feed to post somewhere else.")
	errAlreadyThere = apperrors.Field(apperrors.CodeValidation, "destination", "This feed already posts there.")
	errTooMany      = apperrors.Field(apperrors.CodeValidation, "destination",
		fmt.Sprintf("A feed posts to at most %d places.", maxDestinations))
)

// destInput is a destination asked for, checked for shape.
type destInput struct {
	typ     string
	target  uuid.UUID
	filters Filters
}

// destinationInput checks one destination's shape and filters.
func destinationInput(d DestinationInput) (destInput, string) {
	id, err := uuid.Parse(strings.TrimSpace(d.ID))
	if (d.Type != DestinationChannel && d.Type != DestinationPerson && d.Type != DestinationTeam) || err != nil {
		return destInput{}, apperrors.GetMessage(errDestination)
	}
	out := destInput{typ: d.Type, target: id}
	if d.Filters != nil {
		f, msg := cleanFilters(*d.Filters)
		if msg != "" {
			return destInput{}, msg
		}
		out.filters = f
	} else {
		out.filters, _ = cleanFilters(Filters{})
	}
	return out, ""
}

// destinationsInput is where a new feed is to post: its one destination, or
// its list, each once and at most maxDestinations.
func destinationsInput(in CreateInput) ([]destInput, string) {
	one := in.Destination.Type != "" || in.Destination.ID != ""
	list := in.Destinations
	switch {
	case one && len(list) > 0:
		return nil, "Send destination or destinations, not both."
	case one:
		list = []DestinationInput{in.Destination}
	case len(list) == 0:
		return nil, apperrors.GetMessage(errDestination)
	case len(list) > maxDestinations:
		return nil, apperrors.GetMessage(errTooMany)
	}
	out := make([]destInput, 0, len(list))
	seen := map[string]bool{}
	for _, d := range list {
		di, msg := destinationInput(d)
		if msg != "" {
			return nil, msg
		}
		key := di.typ + ":" + di.target.String()
		if seen[key] {
			return nil, "Choose each destination once."
		}
		seen[key] = true
		out = append(out, di)
	}
	return out, ""
}

// mayChoose is the rule for sending a feed to a place: an organization admin
// anywhere; anybody else a channel they own or administer, or themselves.
func (s *Service) mayChoose(ctx context.Context, a Actor, typ string, target uuid.UUID) error {
	switch {
	case a.OrgAdmin:
		return nil
	case typ == DestinationPerson && target == a.UserID:
		return nil
	case typ == DestinationChannel:
		if !s.chat.IsChannelAdmin(ctx, target, a.UserID) {
			return apperrors.New(apperrors.CodeNotFound, "channel not found")
		}
		return nil
	}
	return apperrors.New(apperrors.CodeForbidden, "only organization admins can send a feed to a person or a team")
}

// insertDestination writes one destination of a feed; nil when it is on the
// feed already.
func (s *Service) insertDestination(ctx context.Context, tx pgx.Tx, a Actor, feedID uuid.UUID, d destInput) (*uuid.UUID, error) {
	filters, err := json.Marshal(d.filters)
	if err != nil {
		return nil, fmt.Errorf("encode filters: %w", err)
	}
	var channelID, userID, teamID *uuid.UUID
	switch d.typ {
	case DestinationChannel:
		channelID = &d.target
	case DestinationPerson:
		userID = &d.target
	case DestinationTeam:
		teamID = &d.target
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id, user_id, team_id, filters, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp())
		ON CONFLICT DO NOTHING
		RETURNING id
	`, a.OrgID, feedID, d.typ, channelID, userID, teamID, filters, nullable(a.UserID)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("insert destination: %w", err)
	}
	return &id, nil
}

// destinationColumns read a destination with its target's name, why it no
// longer posts if it does not, and, for a person of a GitHub or Bitbucket
// feed, whether they have lost sight of its repository: they hold no role
// that administers the organization (as Actor.OrgAdmin reads it), and the
// repository is private without a live grant to its project, or the feed
// reads every repository. Read with the feed, so delivery checks it at no
// extra query.
var destinationColumns = `
	d.id, d.feed_id, d.type, COALESCE(d.channel_id, d.user_id, d.team_id), COALESCE(c.name, u.name, t.name, ''),
	COALESCE(c.type, ''), d.filters, d.created_by, cu.name, d.created_at,
	CASE d.type
		WHEN 'channel' THEN CASE
			WHEN c.id IS NULL OR (c.deleted_at IS NOT NULL AND NOT COALESCE(c.is_archived, false)) THEN 'the channel was deleted'
			WHEN COALESCE(c.is_archived, false) THEN 'the channel was archived'
			ELSE '' END
		WHEN 'person' THEN CASE
			WHEN u.id IS NULL OR u.deleted_at IS NOT NULL OR NOT COALESCE(u.is_active, true) THEN 'the person is no longer active'
			ELSE '' END
		ELSE CASE WHEN t.id IS NULL OR t.deleted_at IS NOT NULL THEN 'the team was deleted' ELSE '' END
	END,
	(d.type = 'person' AND ` + lostSight("d.user_id") + `)`

// lostSight is whether the person in column who of a GitHub or Bitbucket
// feed f (with its repository cr) can no longer see what it reads: they hold
// no role that administers the organization (as Actor.OrgAdmin reads it),
// and the repository is private without a live grant to its project, or the
// feed reads every repository. A person destination and each member of a
// team destination are checked alike.
func lostSight(who string) string {
	return `(f.source IN ('github', 'bitbucket')
		AND NOT EXISTS (
			SELECT 1 FROM user_roles ur JOIN roles ro ON ro.id = ur.role_id
			WHERE ur.user_id = ` + who + ` AND (ro.permissions ? '*' OR ro.permissions ? 'channels.all'))
		AND NOT COALESCE(NOT cr.private OR EXISTS (
			SELECT 1 FROM project_access_grants g
			WHERE g.project_id = cr.project_id AND g.user_id = ` + who + ` AND g.revoked_at IS NULL), false))`
}

// legacy is a destination as the feed's own columns hold it.
type legacy struct {
	typ                 string
	channel, user, team *uuid.UUID
}

func legacyColumns(d destInput) legacy {
	out := legacy{typ: d.typ}
	t := d.target
	switch d.typ {
	case DestinationChannel:
		out.channel = &t
	case DestinationPerson:
		out.user = &t
	case DestinationTeam:
		out.team = &t
	}
	return out
}

// syncFirst copies a feed's first destination into its own destination
// columns, which a server still running the code before 0078 reads. They
// go in a later release, once no such server can be running.
func syncFirst(ctx context.Context, tx pgx.Tx, feedID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE feeds f SET destination_type = d.type, channel_id = d.channel_id, user_id = d.user_id, team_id = d.team_id
		FROM (SELECT type, channel_id, user_id, team_id FROM feed_destinations
		      WHERE feed_id = $1 ORDER BY created_at, id LIMIT 1) d
		WHERE f.id = $1`, feedID)
	if err != nil {
		return fmt.Errorf("record the first destination: %w", err)
	}
	return nil
}

const destinationFrom = `
	FROM feed_destinations d
	JOIN feeds f ON f.id = d.feed_id
	LEFT JOIN channels c ON c.id = d.channel_id
	LEFT JOIN users u ON u.id = d.user_id
	LEFT JOIN teams t ON t.id = d.team_id
	LEFT JOIN users cu ON cu.id = d.created_by
	LEFT JOIN code_repositories cr ON cr.id = f.repository_id`

// withDestinations reads the feeds' destinations, oldest first, and what
// follows from them: the first destination, and whether any person has lost
// sight of the repository.
func (s *Service) withDestinations(ctx context.Context, q querier, feeds []*Feed) error {
	if len(feeds) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(feeds))
	byID := make(map[uuid.UUID]*Feed, len(feeds))
	for i, f := range feeds {
		ids[i] = f.ID
		byID[f.ID] = f
		f.Destinations = []FeedDestination{}
		f.Destination = Destination{}
		f.NoAccess = false
	}
	rows, err := q.Query(ctx, `SELECT `+destinationColumns+destinationFrom+`
		WHERE d.feed_id = ANY($1) ORDER BY d.created_at, d.id`, ids)
	if err != nil {
		return fmt.Errorf("load destinations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			d         FeedDestination
			feedID    uuid.UUID
			filters   []byte
			createdBy uuid.NullUUID
			maker     *string
		)
		if err := rows.Scan(&d.ID, &feedID, &d.Type, &d.TargetID, &d.Name, &d.channelType, &filters,
			&createdBy, &maker, &d.CreatedAt, &d.Gone, &d.NoAccess); err != nil {
			return fmt.Errorf("scan destination: %w", err)
		}
		if err := json.Unmarshal(filters, &d.Filters); err != nil {
			return fmt.Errorf("read destination filters: %w", err)
		}
		if c, msg := cleanFilters(d.Filters); msg == "" {
			d.Filters = c
		}
		if createdBy.Valid {
			name := ""
			if maker != nil {
				name = *maker
			}
			d.CreatedBy = &Person{ID: createdBy.UUID, Name: name}
		}
		f := byID[feedID]
		f.Destinations = append(f.Destinations, d)
		f.NoAccess = f.NoAccess || d.NoAccess
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load destinations: %w", err)
	}
	for _, f := range feeds {
		f.setFirst()
	}
	return nil
}

// setFirst sets the feed's Destination to its first destination.
func (f *Feed) setFirst() {
	f.Destination = Destination{}
	if len(f.Destinations) > 0 {
		d := f.Destinations[0]
		f.Destination = Destination{Type: d.Type, ID: d.TargetID, Name: d.Name}
	}
}

func (f *Feed) destination(id uuid.UUID) *FeedDestination {
	for i := range f.Destinations {
		if f.Destinations[i].ID == id {
			return &f.Destinations[i]
		}
	}
	return nil
}

// presenter shows feeds to one asker, remembering which channels they
// administer and are in while it does.
type presenter struct {
	s       *Service
	a       Actor
	admin   map[uuid.UUID]bool
	members map[uuid.UUID]bool
}

func (s *Service) presenter(a Actor) *presenter {
	return &presenter{s: s, a: a, admin: map[uuid.UUID]bool{}}
}

// administers says whether the asker owns or administers a channel.
func (p *presenter) administers(ctx context.Context, channel uuid.UUID) bool {
	ok, known := p.admin[channel]
	if !known {
		ok = p.s.chat.IsChannelAdmin(ctx, channel, p.a.UserID)
		p.admin[channel] = ok
	}
	return ok
}

// mayManage is the permission rule: an organization admin, or somebody who
// could have made every one of the feed's destinations: each is them as a
// person, or a channel they own or administer. So the person a feed to a
// person is for manages it (whoever made it: an admin's feed to somebody is
// theirs as if they had made it), and a channel's admins its channel's feeds.
func (p *presenter) mayManage(ctx context.Context, f *Feed) bool {
	if f.OrgID != p.a.OrgID {
		return false
	}
	if p.a.OrgAdmin {
		return true
	}
	if len(f.Destinations) == 0 {
		return false
	}
	for _, d := range f.Destinations {
		switch {
		case d.Type == DestinationPerson && d.TargetID == p.a.UserID:
		case d.Type == DestinationChannel && p.administers(ctx, d.TargetID):
		default:
			return false
		}
	}
	return true
}

// mayRemove says whether the asker may remove a destination and change its
// filters: whoever manages the feed, the destination channel's admins, and
// the person of a person destination.
func (p *presenter) mayRemove(ctx context.Context, f *Feed, d *FeedDestination, manages bool) bool {
	if f.OrgID != p.a.OrgID {
		return false
	}
	return manages ||
		d.Type == DestinationChannel && p.administers(ctx, d.TargetID) ||
		d.Type == DestinationPerson && d.TargetID == p.a.UserID
}

// present fills in what the asker may do, and hides what they may not see:
// a private channel they are not in, and, unless they manage the feed, its
// address.
func (p *presenter) present(ctx context.Context, f *Feed) error {
	f.CanManage = p.mayManage(ctx, f)
	var private []uuid.UUID
	for i := range f.Destinations {
		d := &f.Destinations[i]
		d.CanRemove = p.mayRemove(ctx, f, d, f.CanManage)
		if !p.a.OrgAdmin && !d.CanRemove && d.Type == DestinationChannel && d.channelType == "group" {
			private = append(private, d.TargetID)
		}
	}
	if len(private) > 0 {
		if err := p.loadMembership(ctx, private); err != nil {
			return err
		}
		for i := range f.Destinations {
			d := &f.Destinations[i]
			if !p.a.OrgAdmin && !d.CanRemove && d.Type == DestinationChannel && d.channelType == "group" && !p.members[d.TargetID] {
				d.Hidden, d.Name, d.TargetID = true, "", uuid.Nil
			}
		}
	}
	f.setFirst()
	if !f.CanManage {
		f.URLHint = ""
	}
	return nil
}

func (p *presenter) loadMembership(ctx context.Context, channels []uuid.UUID) error {
	if p.members == nil {
		p.members = map[uuid.UUID]bool{}
	}
	rows, err := p.s.db.Query(ctx, `SELECT channel_id FROM channel_members WHERE user_id = $1 AND channel_id = ANY($2)`,
		p.a.UserID, channels)
	if err != nil {
		return fmt.Errorf("read membership: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("read membership: %w", err)
	}
	for _, id := range ids {
		p.members[id] = true
	}
	return nil
}

// managed reads a feed the actor may manage; any other is not found, so its
// existence is not told. It is returned as the database has it: callers
// present it before showing it.
func (s *Service) managed(ctx context.Context, a Actor, id uuid.UUID) (*Feed, error) {
	f, err := s.loadFeed(ctx, s.db, a.OrgID, id)
	if err != nil {
		return nil, err
	}
	if !s.presenter(a).mayManage(ctx, f) {
		return nil, errFeedNotFound
	}
	return f, nil
}

// seen reads a feed the actor may manage, or one with a destination they may
// remove, presented to them; any other is not found.
func (s *Service) seen(ctx context.Context, a Actor, id uuid.UUID) (*Feed, error) {
	f, err := s.loadFeed(ctx, s.db, a.OrgID, id)
	if err != nil {
		return nil, err
	}
	if err := s.presenter(a).present(ctx, f); err != nil {
		return nil, err
	}
	if !f.CanManage && !anyRemovable(f) {
		return nil, errFeedNotFound
	}
	return f, nil
}

func anyRemovable(f *Feed) bool {
	for _, d := range f.Destinations {
		if d.CanRemove {
			return true
		}
	}
	return false
}

// Destinations is everywhere a feed posts, as the asker is to see it.
func (s *Service) Destinations(ctx context.Context, a Actor, id uuid.UUID) ([]FeedDestination, error) {
	f, err := s.seen(ctx, a, id)
	if err != nil {
		return nil, err
	}
	return f.Destinations, nil
}

// lockFeed holds the feed's row until the transaction ends, so destinations
// added and removed at once are counted one after another.
func lockFeed(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var locked uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM feeds WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return errFeedNotFound
	}
	if err != nil {
		return fmt.Errorf("lock feed: %w", err)
	}
	return nil
}

// AddDestination makes a feed post somewhere else too. Its address, token
// and everything else stay as they are; it posts there from the next event.
func (s *Service) AddDestination(ctx context.Context, a Actor, feedID uuid.UUID, in DestinationInput) (*Feed, *FeedDestination, error) {
	f, err := s.managed(ctx, a, feedID)
	if err != nil {
		return nil, nil, err
	}
	if f.Personal {
		return nil, nil, errPersonalDestination
	}
	d, msg := destinationInput(in)
	if msg != "" {
		field := "destination"
		if in.Filters != nil {
			if _, fm := cleanFilters(*in.Filters); fm != "" {
				field = "filters"
			}
		}
		return nil, nil, apperrors.Field(apperrors.CodeValidation, field, msg)
	}
	if err := s.mayChoose(ctx, a, d.typ, d.target); err != nil {
		return nil, nil, err
	}
	if err := s.checkDestination(ctx, a.OrgID, d.typ, d.target); err != nil {
		return nil, nil, err
	}
	var out *Feed
	var added *FeedDestination
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx, feedID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM feed_destinations WHERE feed_id = $1`, feedID).Scan(&n); err != nil {
			return fmt.Errorf("count destinations: %w", err)
		}
		if n >= maxDestinations {
			return errTooMany
		}
		id, err := s.insertDestination(ctx, tx, a, feedID, d)
		if err != nil {
			return err
		}
		if id == nil {
			return errAlreadyThere
		}
		if out, err = s.loadFeed(ctx, tx, a.OrgID, feedID); err != nil {
			return err
		}
		added = out.destination(*id)
		return s.auditDestination(ctx, tx, a, "feed.destination_added", feedID, nil, added)
	})
	if err != nil {
		return nil, nil, err
	}
	if err := s.presenter(a).present(ctx, out); err != nil {
		return nil, nil, err
	}
	return out, out.destination(added.ID), nil
}

// touchable reads a feed and one of its destinations the actor may remove or
// filter; anything else is not found.
func (s *Service) touchable(ctx context.Context, a Actor, feedID, destID uuid.UUID) (*Feed, *FeedDestination, error) {
	f, err := s.loadFeed(ctx, s.db, a.OrgID, feedID)
	if err != nil {
		return nil, nil, err
	}
	p := s.presenter(a)
	manages := p.mayManage(ctx, f)
	d := f.destination(destID)
	if d == nil || !p.mayRemove(ctx, f, d, manages) {
		if !manages && !anyRemovableBy(ctx, p, f) {
			return nil, nil, errFeedNotFound
		}
		return nil, nil, errDestinationNotFound
	}
	return f, d, nil
}

func anyRemovableBy(ctx context.Context, p *presenter, f *Feed) bool {
	for i := range f.Destinations {
		if p.mayRemove(ctx, f, &f.Destinations[i], false) {
			return true
		}
	}
	return false
}

// UpdateDestination changes the filters a destination has of its own.
func (s *Service) UpdateDestination(ctx context.Context, a Actor, feedID, destID uuid.UUID, in DestinationUpdate) (*Feed, *FeedDestination, error) {
	_, old, err := s.touchable(ctx, a, feedID, destID)
	if err != nil {
		return nil, nil, err
	}
	if in.Filters == nil {
		return nil, nil, apperrors.Field(apperrors.CodeValidation, "filters", "Send the destination's filters.")
	}
	filters, msg := cleanFilters(*in.Filters)
	if msg != "" {
		return nil, nil, apperrors.Field(apperrors.CodeValidation, "filters", msg)
	}
	raw, err := json.Marshal(filters)
	if err != nil {
		return nil, nil, fmt.Errorf("encode filters: %w", err)
	}
	before := *old
	var out *Feed
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE feed_destinations SET filters = $3 WHERE id = $1 AND feed_id = $2`, destID, feedID, raw)
		if err != nil {
			return fmt.Errorf("update destination: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return errDestinationNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE feeds SET updated_at = NOW() WHERE id = $1`, feedID); err != nil {
			return fmt.Errorf("update feed: %w", err)
		}
		if out, err = s.loadFeed(ctx, tx, a.OrgID, feedID); err != nil {
			return err
		}
		return s.auditDestination(ctx, tx, a, "feed.destination_updated", feedID, &before, out.destination(destID))
	})
	if err != nil {
		return nil, nil, err
	}
	if err := s.presenter(a).present(ctx, out); err != nil {
		return nil, nil, err
	}
	return out, out.destination(destID), nil
}

// RemoveDestination stops a feed posting somewhere; a feed keeps at least
// one destination. Events waiting only on it are settled, and the people the
// feed no longer reaches have their conversation with it archived.
func (s *Service) RemoveDestination(ctx context.Context, a Actor, feedID, destID uuid.UUID) error {
	_, old, err := s.touchable(ctx, a, feedID, destID)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx, feedID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM feed_destinations WHERE feed_id = $1`, feedID).Scan(&n); err != nil {
			return fmt.Errorf("count destinations: %w", err)
		}
		if n <= 1 {
			return errLastDestination
		}
		rows, err := tx.Query(ctx, `SELECT event_id FROM feed_deliveries WHERE destination_id = $1 AND state = 'pending'`, destID)
		if err != nil {
			return fmt.Errorf("find waiting events: %w", err)
		}
		waiting, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return fmt.Errorf("find waiting events: %w", err)
		}
		tag, err := tx.Exec(ctx, `DELETE FROM feed_destinations WHERE id = $1 AND feed_id = $2`, destID, feedID)
		if err != nil {
			return fmt.Errorf("remove destination: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return errDestinationNotFound
		}
		for _, e := range waiting {
			if _, err := settle(ctx, tx, e); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE feeds SET updated_at = NOW() WHERE id = $1`, feedID); err != nil {
			return fmt.Errorf("update feed: %w", err)
		}
		if err := syncFirst(ctx, tx, feedID); err != nil {
			return err
		}
		if err := s.becomePersonal(ctx, tx, feedID); err != nil {
			return err
		}
		return s.auditDestination(ctx, tx, a, "feed.destination_removed", feedID, old, nil)
	})
	if err != nil {
		return err
	}
	if old.Type != DestinationChannel {
		if err := s.archiveUnreached(ctx, feedID); err != nil {
			s.logger.Error().Err(err).Str("feed", feedID.String()).Msg("archiving feed conversations failed")
		}
	}
	return nil
}

// becomePersonal makes a feed left posting only to its maker a personal
// feed, as one made that way is, so it counts towards their cap; past the
// cap the removal is refused.
func (s *Service) becomePersonal(ctx context.Context, tx pgx.Tx, feedID uuid.UUID) error {
	var orgID, maker uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT f.org_id, f.created_by FROM feeds f
		WHERE f.id = $1 AND NOT f.personal AND f.created_by IS NOT NULL
		  AND (SELECT count(*) FROM feed_destinations d WHERE d.feed_id = f.id) = 1
		  AND EXISTS (SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id AND d.user_id = f.created_by)`,
		feedID).Scan(&orgID, &maker)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check for a personal feed: %w", err)
	}
	if err := s.checkPersonalCap(ctx, tx, orgID, maker); err != nil {
		return apperrors.Field(apperrors.CodeValidation, "destination", fmt.Sprintf(
			"That would leave a feed only to its maker, a personal feed, and they have %d already. "+
				"Delete one of those first, or delete this feed.", maxPersonalFeeds))
	}
	if _, err := tx.Exec(ctx, `UPDATE feeds SET personal = TRUE WHERE id = $1`, feedID); err != nil {
		return fmt.Errorf("make the feed personal: %w", err)
	}
	return nil
}

// archiveUnreached archives the conversations of people the feed no longer
// reaches as a person or as a member of one of its teams.
func (s *Service) archiveUnreached(ctx context.Context, feedID uuid.UUID) error {
	rows, err := s.db.Query(ctx, `
		SELECT i.user_id FROM feed_inboxes i
		WHERE i.feed_id = $1 AND NOT EXISTS (
			SELECT 1 FROM feed_destinations d
			WHERE d.feed_id = $1 AND (d.user_id = i.user_id OR EXISTS (
				SELECT 1 FROM team_members tm WHERE tm.team_id = d.team_id AND tm.user_id = i.user_id)))
	`, feedID)
	if err != nil {
		return fmt.Errorf("find unreached people: %w", err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("find unreached people: %w", err)
	}
	return s.chat.ArchiveFeedInboxesOf(ctx, feedID, users)
}

// auditDestination records a destination added, changed or removed, in the
// change's own transaction. A destination carries no secret.
func (s *Service) auditDestination(ctx context.Context, tx pgx.Tx, a Actor, action string, feedID uuid.UUID, old, new *FeedDestination) error {
	e := audit.Entry{OrgID: a.OrgID, ActorID: a.UserID, Action: action, ResourceType: "feed", ResourceID: &feedID}
	if old != nil {
		e.Old = old
	}
	if new != nil {
		e.New = new
	}
	if err := audit.Write(ctx, tx, e); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

// DestinationChoices is what the asker may add to a feed: for an
// organization admin every channel a feed may post to, every active person
// and every team; for anybody else the channels they own or administer, and
// themselves.
func (s *Service) DestinationChoices(ctx context.Context, a Actor) (DestinationChoices, error) {
	out := DestinationChoices{Channels: []DestinationChoice{}, People: []DestinationChoice{}, Teams: []DestinationChoice{}}
	collect := func(sql string, args ...any) ([]DestinationChoice, error) {
		rows, err := s.db.Query(ctx, sql, args...)
		if err != nil {
			return nil, fmt.Errorf("list destinations: %w", err)
		}
		defer rows.Close()
		list := []DestinationChoice{}
		for rows.Next() {
			var c DestinationChoice
			if err := rows.Scan(&c.ID, &c.Name, &c.Email); err != nil {
				return nil, fmt.Errorf("scan destination: %w", err)
			}
			list = append(list, c)
		}
		return list, rows.Err()
	}
	var err error
	if out.Channels, err = collect(`
		SELECT c.id, COALESCE(c.name, ''), '' FROM channels c
		WHERE c.org_id = $1 AND c.deleted_at IS NULL AND NOT COALESCE(c.is_archived, false)
		  AND c.type IN ('public', 'group', 'announcement')
		  AND ($2 OR EXISTS (SELECT 1 FROM channel_members cm
		                     WHERE cm.channel_id = c.id AND cm.user_id = $3 AND cm.role IN ('owner', 'admin')))
		ORDER BY LOWER(c.name), c.id`, a.OrgID, a.OrgAdmin, a.UserID); err != nil {
		return out, err
	}
	if out.People, err = collect(`
		SELECT u.id, u.name, COALESCE(u.email, '') FROM users u
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true) AND ($2 OR u.id = $3)
		ORDER BY LOWER(u.name), u.id`, a.OrgID, a.OrgAdmin, a.UserID); err != nil {
		return out, err
	}
	if a.OrgAdmin {
		if out.Teams, err = collect(`
			SELECT t.id, t.name, '' FROM teams t WHERE t.org_id = $1 AND t.deleted_at IS NULL
			ORDER BY LOWER(t.name), t.id`, a.OrgID); err != nil {
			return out, err
		}
	}
	return out, nil
}

// destinationLabel is how a destination is named in an event's errors:
// "#devteam", "Asha", "Team Platform".
func destinationLabel(typ, name string) string {
	switch typ {
	case DestinationChannel:
		return "#" + name
	case DestinationTeam:
		return "Team " + name
	}
	return name
}

// withDeliveries reads what became of each event at each destination.
func (s *Service) withDeliveries(ctx context.Context, events []EventRecord) error {
	if len(events) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(events))
	at := make(map[uuid.UUID]int, len(events))
	for i := range events {
		ids[i] = events[i].ID
		at[events[i].ID] = i
		events[i].Deliveries = []DeliveryRecord{}
	}
	rows, err := s.db.Query(ctx, `
		SELECT dl.event_id, dl.destination_id, d.type, COALESCE(c.name, u.name, t.name, ''),
		       dl.state, dl.attempts, dl.last_error, dl.delivered_at
		FROM feed_deliveries dl
		JOIN feed_destinations d ON d.id = dl.destination_id
		LEFT JOIN channels c ON c.id = d.channel_id
		LEFT JOIN users u ON u.id = d.user_id
		LEFT JOIN teams t ON t.id = d.team_id
		WHERE dl.event_id = ANY($1)
		ORDER BY d.created_at, d.id`, ids)
	if err != nil {
		return fmt.Errorf("list deliveries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var eventID uuid.UUID
		var d DeliveryRecord
		if err := rows.Scan(&eventID, &d.DestinationID, &d.Type, &d.Name, &d.State, &d.Attempts, &d.LastError, &d.DeliveredAt); err != nil {
			return fmt.Errorf("scan delivery: %w", err)
		}
		e := &events[at[eventID]]
		e.Deliveries = append(e.Deliveries, d)
	}
	return rows.Err()
}

// settle sums an event's deliveries up on the event, so the hook's answer,
// Last events and the failed count read as they did with one destination:
// pending while any is pending, else failed when any failed, else delivered
// when any was, else skipped. The event's row is locked first, so two
// workers finishing two destinations at once do not race.
func settle(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (string, error) {
	var current string
	if err := tx.QueryRow(ctx, `SELECT state FROM feed_events WHERE id = $1 FOR UPDATE`, eventID).Scan(&current); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil // it went with its feed
		}
		return "", fmt.Errorf("lock event: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT d.type, COALESCE(c.name, u.name, t.name, ''), dl.state, dl.attempts, dl.last_error, dl.next_attempt_at
		FROM feed_deliveries dl
		JOIN feed_destinations d ON d.id = dl.destination_id
		LEFT JOIN channels c ON c.id = d.channel_id
		LEFT JOIN users u ON u.id = d.user_id
		LEFT JOIN teams t ON t.id = d.team_id
		WHERE dl.event_id = $1
		ORDER BY d.created_at, d.id`, eventID)
	if err != nil {
		return "", fmt.Errorf("read deliveries: %w", err)
	}
	type delivery struct {
		label, state, lastError string
		attempts                int
		next                    time.Time
	}
	var all []delivery
	for rows.Next() {
		var d delivery
		var typ, name string
		if err := rows.Scan(&typ, &name, &d.state, &d.attempts, &d.lastError, &d.next); err != nil {
			rows.Close()
			return "", fmt.Errorf("scan delivery: %w", err)
		}
		d.label = destinationLabel(typ, name)
		all = append(all, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read deliveries: %w", err)
	}

	if len(all) == 0 {
		if current != StatePending {
			return current, nil
		}
		_, err := tx.Exec(ctx, `UPDATE feed_events SET state = 'skipped', last_error = $2 WHERE id = $1`,
			eventID, "Its destinations were removed before it was posted.")
		if err != nil {
			return "", fmt.Errorf("settle event: %w", err)
		}
		return StateSkipped, nil
	}
	has := map[string]bool{}
	attempts := 0
	var next *time.Time
	for _, d := range all {
		has[d.state] = true
		attempts = max(attempts, d.attempts)
		if d.state == StatePending && (next == nil || d.next.Before(*next)) {
			n := d.next
			next = &n
		}
	}
	state := StateSkipped
	switch {
	case has[StatePending]:
		state = StatePending
	case has[StateFailed]:
		state = StateFailed
	case has[StateDelivered]:
		state = StateDelivered
	}
	// The errors that say why: of the destinations still waiting, that
	// failed, or, when every one skipped it, theirs. One destination's
	// stands alone; several are each named.
	var reasons []string
	seen := map[string]bool{}
	for _, d := range all {
		if d.lastError == "" || (d.state != state && state != StateSkipped) {
			continue
		}
		r := d.lastError
		if len(all) > 1 {
			r = d.label + ": " + d.lastError
		}
		if !seen[r] {
			seen[r] = true
			reasons = append(reasons, r)
		}
	}
	if state == StateDelivered {
		reasons = nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE feed_events SET state = $2::text, attempts = $3, last_error = $4,
			next_attempt_at = COALESCE($5::timestamptz, next_attempt_at),
			delivered_at = CASE WHEN $2::text = 'delivered' THEN COALESCE(delivered_at, NOW()) ELSE delivered_at END
		WHERE id = $1`, eventID, state, attempts, cut(strings.Join(reasons, "; "), maxError), next); err != nil {
		return "", fmt.Errorf("settle event: %w", err)
	}
	return state, nil
}
