package notifications

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/health/tally"
	"github.com/teamup/teamup/internal/testsupport"
)

// The weekly health check counts pushes that never arrived: refused by the
// push service, or the push service never reached. One accepted is not
// counted, and neither is an expired subscription, which is simply pruned.
func TestAFailedPushIsCountedForTheHealthCheck(t *testing.T) {
	pool := testsupport.DB(t)
	testsupport.Truncate(t, pool)
	org := testsupport.SeedOrg(t, pool)
	svc := NewService(pool, nil, Config{PushServiceHosts: []string{"127.0.0.1"}})
	keyed(t, svc)
	ctx := context.Background()

	status := http.StatusCreated
	push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	defer push.Close()
	if err := svc.SaveSubscription(ctx, org.OwnerID.String(), org.ID.String(), realSubscription(t, push.URL+"/device")); err != nil {
		t.Fatal(err)
	}
	send := func() {
		if err := svc.SendToUser(ctx, org.ID.String(), org.OwnerID.String(), PushPayload{Title: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		got, err := tally.Since(ctx, pool, org.ID, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return got[tally.Push]
	}

	send()
	if n := count(); n != 0 {
		t.Fatalf("accepted push counted: %d", n)
	}
	status = http.StatusTooManyRequests
	send()
	if n := count(); n != 1 {
		t.Fatalf("refused push counted %d times, want 1", n)
	}
	push.Close() // unreachable
	send()
	if n := count(); n != 2 {
		t.Errorf("unreachable push service counted %d in all, want 2", n)
	}
}
