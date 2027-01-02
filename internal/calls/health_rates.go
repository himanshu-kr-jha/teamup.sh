package calls

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// StandupRate is how well one stand-up that takes attendance was attended
// over a stretch of days, for the weekly health check.
type StandupRate struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Present counts a person on a day they came (field work counts); Expected
	// adds the days they were absent. Leave, holidays and days waiting for a
	// review count as neither.
	Present  int `json:"present"`
	Expected int `json:"expected"`
}

// StandupRates is every stand-up of the organization that takes attendance,
// with how it was attended from from to to, read as an administrator
// (callerID) reads it.
func (s *Service) StandupRates(ctx context.Context, orgID, callerID uuid.UUID, from, to time.Time) ([]StandupRate, error) {
	meetings, err := s.ListStandingMeetings(ctx, orgID, Actor{ID: callerID, Admin: true})
	if err != nil {
		return nil, err
	}
	out := []StandupRate{}
	for _, m := range meetings {
		if !m.TakeAttendance {
			continue
		}
		days, err := s.AttendanceForEverybody(ctx, orgID, m.ID, callerID, false, nil, from, to)
		if err != nil {
			return nil, err
		}
		r := StandupRate{ID: m.ID, Name: m.Name}
		for _, d := range days {
			for _, p := range d.People {
				switch p.Status {
				case "present", "field_work":
					r.Present++
					r.Expected++
				case "absent":
					r.Expected++
				}
			}
		}
		out = append(out, r)
	}
	return out, nil
}
