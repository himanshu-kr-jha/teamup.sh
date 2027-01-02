package calls

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The weekly health check's stand-up attendance (Idea 16): only stand-ups
// that take attendance, present and field work over everybody expected.
func TestStandupRatesCountOnlyStandupsThatTakeAttendance(t *testing.T) {
	w := newScrumWorld(t)
	code, off := w.standingAttendanceSwitch(t, http.MethodPost, "/api/standing-meetings",
		`{"name":"Coffee","timeOfDay":"16:00","timeZone":"Asia/Kolkata","weekdays":[0,1,2,3,4,5,6],"takeAttendance":false}`)
	if code != http.StatusCreated {
		t.Fatalf("create a meeting without attendance: %d", code)
	}

	rates, err := w.svc.StandupRates(context.Background(), w.org.ID, w.org.OwnerID, w.start.Add(-time.Hour), w.start.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got *StandupRate
	for i := range rates {
		switch rates[i].ID.String() {
		case w.meeting.ID:
			got = &rates[i]
		case off.ID:
			t.Errorf("a stand-up that takes no attendance is counted: %+v", rates[i])
		}
	}
	if got == nil {
		t.Fatalf("the scrum is not in %+v", rates)
	}
	if got.Name != "Morning scrum" {
		t.Errorf("name = %q", got.Name)
	}
	// Abe never came, so fewer were present than expected; the ones who came count.
	if got.Present == 0 || got.Present >= got.Expected {
		t.Errorf("present %d of %d, want some present and Abe absent", got.Present, got.Expected)
	}

	// Another organization's administrator reads none of them.
	other, err := w.svc.StandupRates(context.Background(), uuid.New(), w.org.OwnerID, w.start.Add(-time.Hour), w.start.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Errorf("another organization sees %+v", other)
	}
}
