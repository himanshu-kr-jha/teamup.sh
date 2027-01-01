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

	"github.com/teamup/teamup/internal/icalrule"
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
	// A day either side, for whole-day events placed on their person's own
	// clock; a repeating one only while its rule can still reach the window.
	rows, err := s.db.Query(ctx, `
		SELECT i.id, i.user_id, i.title, i.location, i.description, i.organizer, i.organizer_name, i.starts_at, i.ends_at, i.all_day,
		       i.time_zone, i.rrule, i.exdates, COALESCE(i.response, ''), COALESCE(u.timezone, '')
		FROM mail_calendar_invites i JOIN users u ON u.id = i.user_id
		WHERE i.org_id = $1 AND i.user_id = ANY($2) AND i.cancelled_at IS NULL
		  AND i.starts_at < $4::timestamptz + interval '1 day'
		  AND ((i.rrule = '' AND i.ends_at > $3::timestamptz - interval '1 day')
		    OR (i.rrule <> '' AND (i.repeat_until IS NULL OR i.repeat_until + (i.ends_at - i.starts_at) > $3::timestamptz - interval '1 day')))`,
		orgID, people, from, to)
	if err != nil {
		return fmt.Errorf("load mail invitations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, user uuid.UUID
		var title, location, description, organizer, organizerName, zone, rule, response, own string
		var start, end time.Time
		var allDay bool
		var exdates []time.Time
		if err := rows.Scan(&id, &user, &title, &location, &description, &organizer, &organizerName, &start, &end, &allDay,
			&zone, &rule, &exdates, &response, &own); err != nil {
			return fmt.Errorf("scan mail invitation: %w", err)
		}
		invite := id
		base := Item{
			ID: "mail:" + id.String(), Kind: "busy", Source: "mail", Title: title, Details: description,
			InviteID: &invite, InviteState: InviteState(response), Location: location,
			OrganizerName: organizerName, Organizer: organizer, AllDay: allDay, Link: firstLink(location, description),
			notBusy: response != "accepted",
		}
		for _, oc := range occurrences(start, end, zone, rule, exdates, allDay, own, from, to) {
			it := base
			it.StartsAt, it.EndsAt = oc[0], oc[1]
			if rule != "" {
				it.ID = base.ID + ":" + oc[0].UTC().Format("20060102T150405Z")
			}
			out[user] = append(out[user], it)
		}
	}
	return rows.Err()
}

// occurrences is when an invitation happens between from and to, as start
// and end: its one time, or what its rule gives (in its own zone, so
// daylight saving keeps the hour) less its EXDATEs. An event of whole days
// is kept as dates and placed from midnight on its person's own clock (own,
// their zone; UTC when they set none). A rule that cannot be read shows the
// first occurrence alone.
func occurrences(start, end time.Time, zone, rule string, exdates []time.Time, allDay bool, own string, from, to time.Time) [][2]time.Time {
	length := end.Sub(start)
	loc, err := time.LoadLocation(zone)
	if err != nil || allDay {
		loc = time.UTC
	}
	place := func(t time.Time) (time.Time, time.Time) { return t, t.Add(length) }
	if allDay {
		person, err := time.LoadLocation(own)
		if err != nil || own == "" {
			person = time.UTC
		}
		days := int(length.Hours()/24 + 0.5)
		if days < 1 {
			days = 1
		}
		place = func(t time.Time) (time.Time, time.Time) {
			u := t.UTC()
			s := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, person)
			return s, s.AddDate(0, 0, days)
		}
	}
	var starts []time.Time
	if rule == "" {
		starts = []time.Time{start}
	} else if r, err := icalrule.Parse(rule, loc); err == nil {
		starts = r.Between(start, loc, length, from.Add(-48*time.Hour), to.Add(48*time.Hour), maxOccurrences)
	} else {
		starts = []time.Time{start}
	}
	skip := map[string]bool{}
	for _, x := range exdates {
		skip[exKey(x, allDay)] = true
	}
	var list [][2]time.Time
	for _, t := range starts {
		if skip[exKey(t, allDay)] {
			continue
		}
		s, e := place(t)
		if s.Before(to) && e.After(from) {
			list = append(list, [2]time.Time{s, e})
		}
	}
	return list
}

// exKey is how an EXDATE matches an occurrence: by the instant, or for an
// event of whole days by its date.
func exKey(t time.Time, allDay bool) string {
	if allDay {
		return t.UTC().Format("2006-01-02")
	}
	return t.UTC().Format(time.RFC3339)
}
