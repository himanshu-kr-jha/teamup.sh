package feeds

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The feed's own destination columns, as the server before 0078 reads them.
func (w *world) legacyDestination(feedID uuid.UUID) (typ string, target uuid.UUID) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.ctx, `
		SELECT destination_type, COALESCE(channel_id, user_id, team_id) FROM feeds WHERE id = $1`, feedID).Scan(&typ, &target); err != nil {
		w.t.Fatal(err)
	}
	return typ, target
}

func (w *world) countRows(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestTheFeedsOwnColumnsHoldItsFirstDestinationForTheServerBeforeIt(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys",
		Destinations: []DestinationInput{channelDest(w.channel), teamDest(team)}})
	if err != nil {
		t.Fatal(err)
	}
	if typ, target := w.legacyDestination(f.ID); typ != DestinationChannel || target != w.channel {
		t.Errorf("made: %s %s", typ, target)
	}
	if err := w.svc.RemoveDestination(w.ctx, w.admin, f.ID, f.Destinations[0].ID); err != nil {
		t.Fatal(err)
	}
	if typ, target := w.legacyDestination(f.ID); typ != DestinationTeam || target != team {
		t.Errorf("after the first is removed, the next: %s %s", typ, target)
	}
}

func TestAFeedTheServerBeforeItMadeGetsItsDestination(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	// As the old server leaves it: the destination only in the feed's columns.
	if _, err := w.pool.Exec(w.ctx, `DELETE FROM feed_destinations WHERE feed_id = $1`, f.ID); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	got, err := w.svc.Get(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Destinations) != 1 || got.Destinations[0].TargetID != w.channel {
		t.Fatalf("its destination: %+v", got.Destinations)
	}
	w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	if w.botMessages(w.channel) != 1 {
		t.Error("it posts")
	}
	w.deliver()
	if n := w.countRows(`SELECT count(*) FROM feed_destinations WHERE feed_id = $1`, f.ID); n != 1 {
		t.Errorf("once: %d", n)
	}
}

func TestAnEventTheServerBeforeItTookIsDeliveredNotStranded(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	id := w.receive(secrets, "simple-deploy-done.json")
	// As the old server's Enqueue leaves it, committed after 0078's copy: no delivery.
	if _, err := w.pool.Exec(w.ctx, `DELETE FROM feed_deliveries WHERE event_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if w.eventRow(id).state != StateDelivered || w.botMessages(w.channel) != 1 {
		t.Errorf("delivered: %s, %d messages", w.eventRow(id).state, w.botMessages(w.channel))
	}
	w.deliver()
	if n := w.countRows(`SELECT count(*) FROM feed_deliveries WHERE event_id = $1`, id); n != 1 || w.botMessages(w.channel) != 1 {
		t.Errorf("once: %d deliveries, %d messages", n, w.botMessages(w.channel))
	}
}

func TestRemovingPlacesSoOnlyTheMakerIsLeftMakesItPersonalWithinTheCap(t *testing.T) {
	w := newWorld(t)
	mine := func(name string) (*Feed, error) {
		f, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: name,
			Destinations: []DestinationInput{personDest(w.chanAdmin.UserID), channelDest(w.channel)}})
		return f, err
	}
	f, err := mine("Mine and the channel's")
	if err != nil {
		t.Fatal(err)
	}
	if f.Personal {
		t.Fatal("a feed to the channel too is not personal")
	}
	if err := w.svc.RemoveDestination(w.ctx, w.chanAdmin, f.ID, f.Destinations[1].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := w.svc.Get(w.ctx, w.chanAdmin, f.ID); err != nil || !got.Personal {
		t.Fatalf("left posting only to its maker, it is personal: %v %v", got, err)
	}

	// Up to the cap, and then such a removal is refused.
	for i := 1; i < maxPersonalFeeds; i++ {
		if _, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "Own",
			Destination: personDest(w.chanAdmin.UserID)}); err != nil {
			t.Fatal(err)
		}
	}
	g, err := mine("One more")
	if err != nil {
		t.Fatal(err)
	}
	err = w.svc.RemoveDestination(w.ctx, w.chanAdmin, g.ID, g.Destinations[1].ID)
	if apperrors.HTTPStatus(err) != http.StatusBadRequest || !strings.Contains(apperrors.GetFields(err)["destination"], "personal") {
		t.Fatalf("past the cap: %v", err)
	}
	if got, _ := w.svc.Get(w.ctx, w.chanAdmin, g.ID); len(got.Destinations) != 2 || got.Personal {
		t.Errorf("nothing changed: %+v", got)
	}
	// Leaving the channel instead keeps it the channel's.
	if err := w.svc.RemoveDestination(w.ctx, w.chanAdmin, g.ID, g.Destinations[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.svc.Get(w.ctx, w.chanAdmin, g.ID); got.Personal {
		t.Error("a feed to a channel is not personal")
	}
}

func TestATeamOfACodeFeedPostsOnlyToMembersWhoCanSeeItsRepository(t *testing.T) {
	w := newWorld(t)
	_, repos := w.connect("github", "active", "acme/private-api")
	repo := repos["acme/private-api"]
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET private = true WHERE id = $1`, repo); err != nil {
		t.Fatal(err)
	}
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	w.grantProject(repo, w.chanAdmin.UserID)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "API", Source: SourceGitHub, RepositoryID: repo.String(),
		Events:       []string{EventAll},
		Destinations: []DestinationInput{personDest(w.member.UserID), teamDest(team)}})
	if err != nil {
		t.Fatal(err)
	}
	w.queue(f, Card{Event: "push.done", Commit: headSHA})
	w.deliver()
	if in := w.inbox(f.ID, w.member.UserID); in != uuid.Nil && w.botMessages(in) != 0 {
		t.Errorf("the member without access gets nothing, as a person or through the team: %d", w.botMessages(in))
	}
	if in := w.inbox(f.ID, w.chanAdmin.UserID); in == uuid.Nil || w.botMessages(in) != 1 {
		t.Error("the member with access gets it through the team")
	}
}
