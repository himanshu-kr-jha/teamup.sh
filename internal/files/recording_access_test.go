package files

// D4: a recording's key follows the calls service's watch rule, not the
// organization. Written before the build from .scratch/call-recording-live/spec.md.

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// watchRule is the calls service's answer, scripted: who may watch which key.
type watchRule struct {
	allowed map[uuid.UUID]bool
	asked   []string
}

func (w *watchRule) MayWatchRecording(_ context.Context, _, userID uuid.UUID, objectKey string) (bool, error) {
	w.asked = append(w.asked, objectKey)
	return w.allowed[userID], nil
}

func TestARecordingKeyFollowsTheCallsWatchRuleNotTheOrg(t *testing.T) {
	ctx := context.Background()
	svc, pool := uploadService(t, browserFacingConfig())
	org := testsupport.SeedOrg(t, pool)
	stranger := testsupport.SeedUser(t, pool, org, "stranger@example.test", "member")
	watcher := testsupport.SeedUser(t, pool, org, "watcher@example.test", "member")
	callID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO calls (id, org_id, room_name, call_type, status, created_by)
		VALUES ($1, $2, $3, 'video', 'ended', $4)`, callID, org.ID, "room-"+callID.String(), org.OwnerID); err != nil {
		t.Fatalf("seed call: %v", err)
	}
	key := "org-" + org.ID.String() + "/recordings/" + callID.String() + "/" + callID.String() + "-1765620300000000000.mp4"

	// Nothing wired to answer: every recording key is refused, even to a member
	// of the organization (the hole at files.go:572 let any member through).
	if url, err := svc.GenerateDownloadURL(ctx, org.ID.String(), stranger.String(), key, "", false); err == nil || url != "" {
		t.Errorf("with nobody to ask, a recording is refused: url %q err %v", url, err)
	}

	rule := &watchRule{allowed: map[uuid.UUID]bool{watcher: true}}
	svc.SetRecordingAccess(rule)
	if url, err := svc.GenerateDownloadURL(ctx, org.ID.String(), stranger.String(), key, "", false); err == nil || url != "" {
		t.Errorf("an org member the calls service says no to gets no URL: url %q err %v", url, err)
	} else if !isForbidden(err) {
		t.Errorf("and the answer is 403: %v", err)
	}
	if url, err := svc.GenerateDownloadURL(ctx, org.ID.String(), watcher.String(), key, "", false); err != nil || url == "" {
		t.Errorf("somebody the calls service says may watch gets a URL: url %q err %v", url, err)
	}
	if len(rule.asked) == 0 || rule.asked[0] != key {
		t.Errorf("the calls service is asked about the key itself: %v", rule.asked)
	}
}

func isForbidden(err error) bool {
	return apperrors.HTTPStatus(err) == http.StatusForbidden
}
