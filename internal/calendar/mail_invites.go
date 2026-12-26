package calendar

// Invitations that arrived by mail (TeamUp Mail, stage 7): internal/webmail
// keeps each one a person received in mail_calendar_invites, and the
// calendar shows it as an item with source "mail", in the words of its
// state: Invited, Accepted, Maybe or Declined. Only an accepted one takes
// the person's time: availability and conflicts leave the others out, as a
// person has not said yet, or said no.

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/teambition/rrule-go"
)

// Invitation state words, as the calendar and the invite card show them.
const (
	InviteInvited  = "Invited"
	InviteAccepted = "Accepted"
	InviteMaybe    = "Maybe"
	InviteDeclined = "Declined"
)

// InviteState is the word for a response: "" (none yet) is Invited.
func InviteState(response string) string {
	switch response {
	case "accepted":
		return InviteAccepted
	case "tentative":
		return InviteMaybe
	case "declined":
		return InviteDeclined
	}
	return InviteInvited
}

// webLink finds an http or https address in text.
var webLink = regexp.MustCompile(`https?://[^\s<>"]+`)

// firstLink is where an invitation's meeting opens: the first web address
// in its place, else in its description; "" when there is none.
func firstLink(texts ...string) string {
	for _, t := range texts {
		if m := webLink.FindString(t); m != "" {
			return strings.TrimRight(m, ".,;)")
		}
	}
	return ""
}

// maxOccurrences bounds how many occurrences of one repeating invitation a
// read expands, whatever its rule says.
const maxOccurrences = 200

func (s *Service) loadMailInvites(ctx context.Context, orgID uuid.UUID, people []uuid.UUID, from, to time.Time, out map[uuid.UUID][]Item) error {
	rows, err := s.db.Query(ctx, `
		SELECT id, user_id, title, location, description, organizer, organizer_name, starts_at, ends_at, all_day,
		       time_zone, rrule, exdates, COALESCE(response, '')
		FROM mail_calendar_invites
		WHERE org_id = $1 AND user_id = ANY($2) AND cancelled_at IS NULL
		  AND (starts_at < $4 AND ends_at > $3 OR (rrule <> '' AND starts_at < $4))`, orgID, people, from, to)
	if err != nil {
		return fmt.Errorf("load mail invitations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, user uuid.UUID
		var title, location, description, organizer, organizerName, zone, rule, response string
		var start, end time.Time
		var allDay bool
		var exdates []time.Time
		if err := rows.Scan(&id, &user, &title, &location, &description, &organizer, &organizerName, &start, &end, &allDay,
			&zone, &rule, &exdates, &response); err != nil {
			return fmt.Errorf("scan mail invitation: %w", err)
		}
		invite := id
		base := Item{
			ID: "mail:" + id.String(), Kind: "busy", Source: "mail", Title: title, Details: description,
			InviteID: &invite, InviteState: InviteState(response), Location: location,
			OrganizerName: organizerName, Organizer: organizer, AllDay: allDay, Link: firstLink(location, description),
			notBusy: response != "accepted",
		}
		for _, st := range occurrences(start, end, zone, rule, exdates, from, to) {
			it := base
			it.StartsAt, it.EndsAt = st, st.Add(end.Sub(start))
			if rule != "" {
				it.ID = base.ID + ":" + st.UTC().Format("20060102T150405Z")
			}
			out[user] = append(out[user], it)
		}
	}
	return rows.Err()
}

// occurrences is when an invitation happens between from and to: its one
// start, or what its rule gives (in its own zone, so daylight saving keeps
// the hour) less its EXDATEs. A rule that cannot be read shows the first
// occurrence alone.
func occurrences(start, end time.Time, zone, rule string, exdates []time.Time, from, to time.Time) []time.Time {
	length := end.Sub(start)
	if rule == "" {
		if start.Before(to) && end.After(from) {
			return []time.Time{start}
		}
		return nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	opt, err := rrule.StrToROptionInLocation(rule, loc)
	if err != nil {
		if start.Before(to) && end.After(from) {
			return []time.Time{start}
		}
		return nil
	}
	opt.Dtstart = start.In(loc)
	r, err := rrule.NewRRule(*opt)
	if err != nil {
		return nil
	}
	skip := map[int64]bool{}
	for _, x := range exdates {
		skip[x.Unix()] = true
	}
	var list []time.Time
	for _, t := range r.Between(from.Add(-length), to, true) {
		if len(list) == maxOccurrences {
			break
		}
		if skip[t.Unix()] || !t.Before(to) || !t.Add(length).After(from) {
			continue
		}
		list = append(list, t)
	}
	return list
}
