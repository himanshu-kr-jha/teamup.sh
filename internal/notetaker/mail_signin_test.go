package notetaker

import (
	"context"
	"sort"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// MI-5 (.scratch/mail/spec.md, section 9): TeamUp's own messages about
// somebody's work go to their work mailbox when they have one, and to their
// email when they do not.
func TestMinutesGoToTheWorkMailbox(t *testing.T) {
	w := newWorld(t)
	srv := standIns(t)
	ctx := context.Background()
	if err := w.orgs.SetConfig(ctx, w.orgID, ConfigKey, Settings{Enabled: true, STTKey: "k", STTBaseURL: srv.URL, LLMKey: "k", LLMBaseURL: srv.URL}, true); err != nil {
		t.Fatal(err)
	}
	w.mayReadOwn(t, w.ada)
	w.mayReadOwn(t, w.bo)
	work := "ada.archer@w" + uuid.NewString()[:8] + ".test"
	testsupport.GiveWorkAddress(t, w.svc.db, w.orgID, w.ada, work)

	w.svc.PersonJoined(ctx, w.orgID, w.callID, "room-1")
	w.told(t, func(r *recorded) bool { return len(r.mailed) >= 2 })

	w.sent.mu.Lock()
	mailed := append([]string(nil), w.sent.mailed...)
	w.sent.mu.Unlock()
	sort.Strings(mailed)
	if len(mailed) != 2 || mailed[0] != work || mailed[1] != "bo@example.com" {
		t.Errorf("Ada's minutes go to her work address, Bo's to his email: %v", mailed)
	}
}
