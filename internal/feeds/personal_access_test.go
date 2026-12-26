package feeds

import (
	"testing"

	"github.com/google/uuid"
)

// A personal code feed is checked on every delivery, not only when it was
// made: a member who can no longer see the repository gets nothing more.
type accessWorld struct {
	*world
	conn  uuid.UUID
	repos map[string]uuid.UUID
}

func newAccessWorld(t *testing.T) *accessWorld {
	w := newWorld(t)
	// connect makes the first, third, ... repository private.
	conn, repos := w.connect(SourceGitHub, "active", "acme/billing", "acme/site")
	return &accessWorld{world: w, conn: conn, repos: repos}
}

// ownCodeFeed is a person's own feed of one repository, taking every event.
func (w *accessWorld) ownCodeFeed(a Actor, repo string) *Feed {
	w.t.Helper()
	f, _, err := w.svc.Create(w.ctx, a, CreateInput{Name: "My " + repo, Source: SourceGitHub,
		RepositoryID: w.repos[repo].String(), Events: []string{EventAll},
		Destination: DestinationInput{Type: DestinationPerson, ID: a.UserID.String()}})
	if err != nil {
		w.t.Fatalf("create %s: %v", repo, err)
	}
	return f
}

// publish queues a failed check of a repository, as internal/integrations does.
func (w *accessWorld) publish(repo string) {
	w.t.Helper()
	c := codeCard("build.failed")
	c.Status = StatusFailure
	if err := w.svc.PublishCode(w.ctx, CodeEvent{OrgID: w.org.ID, ConnectionID: w.conn, RepositoryID: w.repos[repo],
		Source: SourceGitHub, DeliveryID: "github:" + uuid.NewString() + "#check", Card: c}); err != nil {
		w.t.Fatal(err)
	}
}

// last is a feed's newest event, as the person asking sees it.
func (w *accessWorld) last(a Actor, f *Feed) EventRecord {
	w.t.Helper()
	events, err := w.svc.Events(w.ctx, a, f.ID, 1)
	if err != nil || len(events) != 1 {
		w.t.Fatalf("events of %s: %v %v", f.Name, events, err)
	}
	return events[0]
}

func (w *accessWorld) noAccess(a Actor, f *Feed) bool {
	w.t.Helper()
	got, err := w.svc.Get(w.ctx, a, f.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	return got.NoAccess
}

func (w *accessWorld) inboxMessages(f *Feed, user uuid.UUID) int {
	w.t.Helper()
	inbox := w.inbox(f.ID, user)
	if inbox == uuid.Nil {
		return 0
	}
	return w.botMessages(inbox)
}

func TestAPersonalCodeFeedStopsWhenAccessIsTakenAwayBeforeDelivery(t *testing.T) {
	w := newAccessWorld(t)
	_, grant := w.grantProject(w.repos["acme/billing"], w.member.UserID)
	f := w.ownCodeFeed(w.member, "acme/billing")

	w.publish("acme/billing")
	if _, err := w.pool.Exec(w.ctx, `UPDATE project_access_grants SET revoked_at = NOW() WHERE id = $1`, grant); err != nil {
		t.Fatal(err)
	}
	w.deliver()

	e := w.last(w.member, f)
	if e.State != StateSkipped || e.LastError != errNoAccess {
		t.Errorf("an event queued before access was taken away is skipped, with why: %q %q", e.State, e.LastError)
	}
	if n := w.inboxMessages(f, w.member.UserID); n != 0 {
		t.Errorf("nothing is posted: %d messages", n)
	}
	if len(w.notifier.notices()) != 0 {
		t.Errorf("nobody is alerted: %+v", w.notifier.notices())
	}
	if !w.noAccess(w.member, f) {
		t.Error("the feed says access was lost")
	}

	// Access given back: the feed resumes by itself.
	if _, err := w.pool.Exec(w.ctx, `UPDATE project_access_grants SET revoked_at = NULL WHERE id = $1`, grant); err != nil {
		t.Fatal(err)
	}
	if w.noAccess(w.member, f) {
		t.Error("access is back, so is the feed")
	}
	w.publish("acme/billing")
	w.deliver()
	if e := w.last(w.member, f); e.State != StateDelivered {
		t.Errorf("delivered again: %q %q", e.State, e.LastError)
	}
	if n := w.inboxMessages(f, w.member.UserID); n != 1 {
		t.Errorf("posted once access is back: %d messages", n)
	}
	if len(w.notifier.notices()) != 1 {
		t.Errorf("and the failure alerts: %d", len(w.notifier.notices()))
	}
}

func TestAPersonalCodeFeedStopsWhenItsRepositoryBecomesPrivate(t *testing.T) {
	w := newAccessWorld(t)
	f := w.ownCodeFeed(w.member, "acme/site")
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET private = TRUE WHERE id = $1`, w.repos["acme/site"]); err != nil {
		t.Fatal(err)
	}
	w.publish("acme/site")
	w.deliver()
	if e := w.last(w.member, f); e.State != StateSkipped || e.LastError != errNoAccess {
		t.Errorf("a repository gone private without access: %q %q", e.State, e.LastError)
	}
	if !w.noAccess(w.member, f) {
		t.Error("the feed says access was lost")
	}
}

// A feed an admin made for a member is the member's to manage, so it is
// checked against the member's access too.
func TestAnAdminsCodeFeedForAMemberStopsWhenTheMemberLosesAccess(t *testing.T) {
	w := newAccessWorld(t)
	_, grant := w.grantProject(w.repos["acme/billing"], w.member.UserID)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "For Asha", Source: SourceGitHub,
		RepositoryID: w.repos["acme/billing"].String(), Events: []string{EventAll},
		Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()}})
	if err != nil || f.Personal {
		t.Fatalf("an admin's feed for the member: %+v %v", f, err)
	}

	w.publish("acme/billing")
	if _, err := w.pool.Exec(w.ctx, `UPDATE project_access_grants SET revoked_at = NOW() WHERE id = $1`, grant); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if e := w.last(w.member, f); e.State != StateSkipped || e.LastError != errNoAccess {
		t.Errorf("skipped on the member's access: %q %q", e.State, e.LastError)
	}
	if n := w.inboxMessages(f, w.member.UserID); n != 0 || len(w.notifier.notices()) != 0 {
		t.Errorf("nothing posted, nobody alerted: %d %d", n, len(w.notifier.notices()))
	}
	if !w.noAccess(w.member, f) {
		t.Error("the member's My feeds warns")
	}

	if _, err := w.pool.Exec(w.ctx, `UPDATE project_access_grants SET revoked_at = NULL WHERE id = $1`, grant); err != nil {
		t.Fatal(err)
	}
	w.publish("acme/billing")
	w.deliver()
	if e := w.last(w.member, f); e.State != StateDelivered {
		t.Errorf("delivered once access is back: %q %q", e.State, e.LastError)
	}
	if w.noAccess(w.member, f) || w.inboxMessages(f, w.member.UserID) != 1 {
		t.Error("the feed resumes")
	}
}

func TestAnAdminsOwnAndChannelCodeFeedsAreNotChecked(t *testing.T) {
	w := newAccessWorld(t)
	// An organization admin's own feed of a private repository nobody granted them.
	mine := w.ownCodeFeed(w.admin, "acme/billing")
	channel, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Billing", Source: SourceGitHub,
		RepositoryID: w.repos["acme/billing"].String(), Events: []string{EventAll},
		Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()}})
	if err != nil {
		t.Fatal(err)
	}

	w.publish("acme/billing")
	w.deliver()
	for _, f := range []*Feed{mine, channel} {
		if e := w.last(w.admin, f); e.State != StateDelivered {
			t.Errorf("%s delivers: %q %q", f.Name, e.State, e.LastError)
		}
		if w.noAccess(w.admin, f) {
			t.Errorf("%s warns of nothing", f.Name)
		}
	}
	if w.inboxMessages(mine, w.admin.UserID) != 1 || w.botMessages(w.channel) != 1 {
		t.Error("each posts its event")
	}
}
