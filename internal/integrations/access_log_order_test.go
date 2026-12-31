package integrations

import (
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// The access record is read newest first, in the order things happened. It
// was ordered by when the database's clock said each entry was written, and
// nothing else: two entries the clock gave the same instant came back in
// either order, and one written after the clock stepped back (a virtual
// machine's clock is corrected in steps) came back before what went before
// it. The tests that read the whole record in order failed now and then.
func TestTheAccessRecordKeepsTheOrderThingsHappenedIn(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice@acme.example", "member")
	ctx := context.Background()
	taskService := tasks.NewService(pool)
	s := NewService(pool, Config{BaseURL: "https://teamup.example", Secret: "a-server-secret-long-enough"}, taskService)
	s.SetLogger(zerolog.New(zerolog.NewTestWriter(t)))
	project, err := taskService.CreateProject(ctx, org.ID, org.OwnerID, "Photon", "PHO", "")
	if err != nil {
		t.Fatal(err)
	}

	var want []string
	for round := 0; round < 3; round++ {
		req, err := s.RequestAccess(ctx, org.ID, project.ID, alice, "read", "")
		if err != nil {
			t.Fatal(err)
		}
		// What is written next, the database's clock reads no later than
		// what was just written: the same instant, or a clock stepped back.
		if _, err := pool.Exec(ctx, `UPDATE project_access_log SET created_at = NOW() + interval '1 hour' WHERE org_id = $1 AND action = 'requested'
			AND created_at = (SELECT max(created_at) FROM project_access_log WHERE org_id = $1)`, org.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.CancelRequest(ctx, org.ID, req.ID, alice); err != nil {
			t.Fatal(err)
		}
		want = append(want, "requested", "cancelled")
	}

	entries, err := s.AccessLog(ctx, org.ID, &project.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := len(entries) - 1; i >= 0; i-- {
		got = append(got, entries[i].Action)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the record, oldest first:\n got %v\nwant %v", got, want)
	}
	for i := 1; i < len(entries); i++ {
		if !entries[i-1].At.After(entries[i].At) {
			t.Errorf("entry %d is not later than the one before it: %v then %v", i, entries[i].At, entries[i-1].At)
		}
	}
}
