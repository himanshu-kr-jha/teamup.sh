package calendar

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type toldGuests struct {
	mu   sync.Mutex
	told []string
}

func (g *toldGuests) GuestsMeetingChanged(_ context.Context, _, callID uuid.UUID, cancelled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	kind := "moved"
	if cancelled {
		kind = "cancelled"
	}
	g.told = append(g.told, callID.String()+" "+kind)
}

func (g *toldGuests) GuestsSeriesChanged(_ context.Context, _, seriesID uuid.UUID, cancelled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	kind := "series changed"
	if cancelled {
		kind = "series cancelled"
	}
	g.told = append(g.told, seriesID.String()+" "+kind)
}

func (g *toldGuests) GuestsSeriesSplit(_ context.Context, _, from, to uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.told = append(g.told, from.String()+" split to "+to.String())
}

func (g *toldGuests) GuestListMadePrivate(_ context.Context, _, callID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.told = append(g.told, callID.String()+" made private")
}

// hidden is whether a meeting's guest list, or its series', is hidden.
func (e *env) hidden(t *testing.T, table string, id uuid.UUID) bool {
	t.Helper()
	var h bool
	if err := e.pool.QueryRow(context.Background(), `SELECT hide_guest_list FROM `+table+` WHERE id = $1`, id).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

// Hide guest list saved with the rest of an edit is in force before the
// guests are told of the edit: they hear of the change once, and of the
// list alone only when nothing else about the meeting changed.
func TestHideGuestListIsSavedWithTheEditBeforeGuestsAreTold(t *testing.T) {
	e := newEnv(t)
	org := e.person(t, "Olga Organizer", "member")
	svc := NewService(e.pool)
	guests := &toldGuests{}
	svc.SetGuestNotifier(guests)
	ctx := context.Background()
	on, off := true, false
	start := time.Now().Add(24 * time.Hour).Truncate(time.Minute)
	m, _, err := svc.ScheduleMeeting(ctx, e.org.ID, org, "Pitch", start, start.Add(30*time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{HideGuestList: &on}); err != nil {
		t.Fatal(err)
	}
	if !e.hidden(t, "calls", m.ID) {
		t.Error("the list is hidden")
	}
	// Already hidden, and moved: told of the move only.
	later := start.Add(time.Hour)
	end := later.Add(30 * time.Minute)
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{StartsAt: &later, EndsAt: &end, HideGuestList: &on}); err != nil {
		t.Fatal(err)
	}
	// Shown again: nobody is told.
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{HideGuestList: &off}); err != nil {
		t.Fatal(err)
	}
	if e.hidden(t, "calls", m.ID) {
		t.Error("the list is shown again")
	}
	// Hidden and renamed in one Save: told of the change only.
	renamed := "Pitch, round two"
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{Title: &renamed, HideGuestList: &on}); err != nil {
		t.Fatal(err)
	}
	want := []string{m.ID.String() + " made private", m.ID.String() + " moved", m.ID.String() + " moved"}
	if got := guests.list(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("told %v, want %v", got, want)
	}

	// A series: hidden for all of it from one occurrence, with its change.
	iso := int(start.Weekday())
	if iso == 0 {
		iso = 7
	}
	weekly := Repeat{Freq: "weekly", Weekdays: []int{iso}}
	s, _, err := svc.ScheduleSeries(ctx, e.org.ID, org, "Design sync", start, start.Add(30*time.Minute), nil, weekly, "UTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, s.ID, org, false, MeetingPatch{Title: &renamed, Scope: ScopeAll, HideGuestList: &on}); err != nil {
		t.Fatal(err)
	}
	if !e.hidden(t, "meeting_series", *s.SeriesID) {
		t.Error("the series' list is hidden")
	}
	if got := guests.list(); got[len(got)-1] != s.SeriesID.String()+" series changed" {
		t.Errorf("the series' guests are told of the change only: %v", got)
	}
	// One occurrence's Edit hides the series' list too.
	t2, _, err := svc.ScheduleSeries(ctx, e.org.ID, org, "Stand-up", start, start.Add(15*time.Minute), nil, weekly, "UTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, t2.ID, org, false, MeetingPatch{HideGuestList: &on, Scope: ScopeOne}); err != nil {
		t.Fatal(err)
	}
	if !e.hidden(t, "meeting_series", *t2.SeriesID) {
		t.Error("an occurrence's Edit hides its series' list")
	}
	if got := guests.list(); got[len(got)-1] != t2.ID.String()+" made private" {
		t.Errorf("the occurrence's guests are told the list is private: %v", got)
	}
}

func (g *toldGuests) list() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string{}, g.told...)
}

// People invited from outside hear when the meeting moves, is renamed (their
// calendar has it under its name) or is cancelled, and not when only its
// members change.
func TestGuestsFromOutsideAreToldWhenAMeetingMovesOrIsCancelled(t *testing.T) {
	e := newEnv(t)
	org := e.person(t, "Olga Organizer", "member")
	svc := NewService(e.pool)
	guests := &toldGuests{}
	svc.SetGuestNotifier(guests)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour).Truncate(time.Minute)
	m, _, err := svc.ScheduleMeeting(ctx, e.org.ID, org, "Pitch", start, start.Add(30*time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	other := e.person(t, "Mo Member", "member")
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{InviteeIDs: &[]uuid.UUID{other}}); err != nil {
		t.Fatal(err)
	}
	renamed := "Pitch, round two"
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{Title: &renamed}); err != nil {
		t.Fatal(err)
	}
	later := start.Add(time.Hour)
	end := later.Add(30 * time.Minute)
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, m.ID, org, false, MeetingPatch{StartsAt: &later, EndsAt: &end}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelMeeting(ctx, e.org.ID, m.ID, org, false, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{m.ID.String() + " moved", m.ID.String() + " moved", m.ID.String() + " cancelled"}
	if len(guests.told) != 3 || guests.told[0] != want[0] || guests.told[1] != want[1] || guests.told[2] != want[2] {
		t.Errorf("told %v, want %v", guests.told, want)
	}
}
