package feeds

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// One feed, several destinations, editable later
// (.scratch/feeds/design-destinations.md).

func channelDest(id uuid.UUID) DestinationInput {
	return DestinationInput{Type: DestinationChannel, ID: id.String()}
}

func personDest(id uuid.UUID) DestinationInput {
	return DestinationInput{Type: DestinationPerson, ID: id.String()}
}

func teamDest(id uuid.UUID) DestinationInput {
	return DestinationInput{Type: DestinationTeam, ID: id.String()}
}

// targets are a feed's destinations as "type:target", oldest first.
func targets(f *Feed) []string {
	out := []string{}
	for _, d := range f.Destinations {
		out = append(out, d.Type+":"+d.TargetID.String())
	}
	return out
}

func want(ds ...DestinationInput) []string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.Type+":"+d.ID)
	}
	return out
}

func equal(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

func TestAFeedWithOneDestinationListsItAsBefore(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{})
	if !equal(targets(f), want(channelDest(w.channel))) {
		t.Fatalf("destinations: %v", targets(f))
	}
	d := f.Destinations[0]
	if d.ID == uuid.Nil || d.Name == "" || d.Hidden || d.Gone != "" || !d.Filters.Empty() || d.CreatedBy == nil ||
		d.CreatedBy.ID != w.admin.UserID {
		t.Errorf("destination: %+v", d)
	}
	if f.Destination.Type != DestinationChannel || f.Destination.ID != w.channel || f.Destination.Name != d.Name {
		t.Errorf("the first destination is still the feed's destination: %+v", f.Destination)
	}
	if !f.CanManage {
		t.Error("its maker manages it")
	}
}

func TestAFeedIsMadeWithSeveralDestinations(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	failures := Filters{FailuresOnly: true}
	in := []DestinationInput{channelDest(w.channel), channelDest(other), teamDest(team)}
	in[1].Filters = &failures
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys", Destinations: in})
	if err != nil {
		t.Fatal(err)
	}
	if !equal(targets(f), want(in...)) || secrets.URL == "" {
		t.Fatalf("destinations: %v, url %q", targets(f), secrets.URL)
	}
	if !f.Destinations[1].Filters.FailuresOnly || !f.Destinations[0].Filters.Empty() {
		t.Errorf("each destination's own filters: %+v", f.Destinations)
	}
	if f.Personal {
		t.Error("a feed to several places is not personal")
	}

	bad := map[string]CreateInput{
		"both":      {Name: "X", Destination: channelDest(w.channel), Destinations: []DestinationInput{channelDest(other)}},
		"none":      {Name: "X", Destinations: []DestinationInput{}},
		"twice":     {Name: "X", Destinations: []DestinationInput{channelDest(w.channel), channelDest(w.channel)}},
		"not an id": {Name: "X", Destinations: []DestinationInput{{Type: DestinationChannel, ID: "nope"}}},
	}
	for name, in := range bad {
		if _, _, err := w.svc.Create(w.ctx, w.admin, in); apperrors.HTTPStatus(err) != http.StatusBadRequest ||
			apperrors.GetFields(err)["destination"] == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	tooMany := CreateInput{Name: "X"}
	for i := 0; i <= maxDestinations; i++ {
		tooMany.Destinations = append(tooMany.Destinations, channelDest(uuid.New()))
	}
	if _, _, err := w.svc.Create(w.ctx, w.admin, tooMany); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("more than %d: %v", maxDestinations, err)
	}
}

func TestOnlyWhatTheMakerCouldChooseMayBeADestination(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	theirs := testsupport.SeedChannel(t, w.pool, w.org, "theirs-"+uuid.NewString()[:6], w.org.OwnerID)

	// A channel's admin: their channel and themselves, together.
	f, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "Mine",
		Destinations: []DestinationInput{channelDest(w.channel), personDest(w.chanAdmin.UserID)}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Personal || !f.CanManage {
		t.Errorf("not personal, and theirs to manage: %+v", f)
	}
	for name, d := range map[string]DestinationInput{
		"a channel they do not administer": channelDest(theirs),
		"another person":                   personDest(w.member.UserID),
		"a team":                           teamDest(team),
	} {
		_, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "X",
			Destinations: []DestinationInput{channelDest(w.channel), d}})
		if s := apperrors.HTTPStatus(err); s != http.StatusForbidden && s != http.StatusNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestADestinationIsAddedLaterAndTheAddressStaysTheSame(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID)
	f, secrets := w.channelFeed(CreateInput{Name: "Deploys", Events: []string{EventAll}})
	var hashBefore []byte
	_ = w.pool.QueryRow(w.ctx, `SELECT token_hash FROM feeds WHERE id = $1`, f.ID).Scan(&hashBefore)

	failures := Filters{FailuresOnly: true, Environments: []string{"production"}}
	in := channelDest(other)
	in.Filters = &failures
	got, d, err := w.svc.AddDestination(w.ctx, w.admin, f.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if !equal(targets(got), want(channelDest(w.channel), in)) || d.TargetID != other || !d.Filters.FailuresOnly {
		t.Fatalf("added: %v %+v", targets(got), d)
	}
	var hashAfter []byte
	_ = w.pool.QueryRow(w.ctx, `SELECT token_hash FROM feeds WHERE id = $1`, f.ID).Scan(&hashAfter)
	if got.URLHint != f.URLHint || string(hashAfter) != string(hashBefore) {
		t.Errorf("the address is unchanged: %q %q", got.URLHint, f.URLHint)
	}

	// The same URL now reaches both, the new one through its filters.
	if _, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Body: []byte(
		`{"event":"deploy.failed","project":"billing-api","environment":"production","deliveryId":"a"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Body: []byte(
		`{"event":"deploy.done","project":"billing-api","environment":"production","deliveryId":"b"}`)}); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if w.botMessages(w.channel) != 2 || w.botMessages(other) != 1 {
		t.Errorf("#devteam everything, #oncall the failure: %d %d", w.botMessages(w.channel), w.botMessages(other))
	}

	if _, _, err := w.svc.AddDestination(w.ctx, w.admin, f.ID, channelDest(other)); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a destination is on a feed once: %v", err)
	}
	if _, _, err := w.svc.AddDestination(w.ctx, w.admin, f.ID, DestinationInput{Type: DestinationChannel, ID: uuid.NewString()}); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a channel that is not there: %v", err)
	}
}

func TestWhoMayAddADestination(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	mine := testsupport.SeedChannel(t, w.pool, w.org, "leads-"+uuid.NewString()[:6], w.chanAdmin.UserID)
	if _, err := w.pool.Exec(w.ctx, `UPDATE channel_members SET role = 'owner' WHERE channel_id = $1`, mine); err != nil {
		t.Fatal(err)
	}
	theirs := testsupport.SeedChannel(t, w.pool, w.org, "theirs-"+uuid.NewString()[:6], w.org.OwnerID)

	// The channel's admin manages the channel's feed: they add a channel of
	// theirs, and themselves, but nothing an organization admin alone may.
	f, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "Builds", Destination: channelDest(w.channel)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.svc.AddDestination(w.ctx, w.chanAdmin, f.ID, channelDest(mine)); err != nil {
		t.Errorf("a channel they administer: %v", err)
	}
	if _, _, err := w.svc.AddDestination(w.ctx, w.chanAdmin, f.ID, personDest(w.chanAdmin.UserID)); err != nil {
		t.Errorf("themselves: %v", err)
	}
	for name, d := range map[string]DestinationInput{
		"a channel they do not administer": channelDest(theirs),
		"another person":                   personDest(w.member.UserID),
		"a team":                           teamDest(team),
	} {
		if _, _, err := w.svc.AddDestination(w.ctx, w.chanAdmin, f.ID, d); err == nil {
			t.Errorf("%s was added", name)
		}
	}
	// A plain member manages nothing here.
	if _, _, err := w.svc.AddDestination(w.ctx, w.member, f.ID, personDest(w.member.UserID)); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a member: %v", err)
	}

	// An organization admin adds a team: it is theirs to manage from now on,
	// and the channel's admin keeps their own channel's buttons.
	got, _, err := w.svc.AddDestination(w.ctx, w.admin, f.ID, teamDest(team))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Destinations) != 4 {
		t.Fatalf("four destinations: %v", targets(got))
	}
	seen, err := w.svc.Get(w.ctx, w.chanAdmin, f.ID)
	if err != nil {
		t.Fatalf("the channel's admin still sees it: %v", err)
	}
	if seen.CanManage {
		t.Error("a feed with a team is an organization admin's to manage")
	}
	for _, d := range seen.Destinations {
		if d.CanRemove != (d.Type != DestinationTeam) {
			t.Errorf("%s: canRemove %v", d.Type, d.CanRemove)
		}
	}
	if _, _, err := w.svc.Update(w.ctx, w.chanAdmin, f.ID, UpdateInput{Name: strp("Mine now")}); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("the channel's admin no longer edits the feed: %v", err)
	}

	// A personal feed posts only to its person, whoever asks.
	p, err := w.selfFeed(w.member, "Own")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []Actor{w.member, w.admin} {
		if _, _, err := w.svc.AddDestination(w.ctx, a, p.ID, channelDest(w.channel)); apperrors.HTTPStatus(err) != http.StatusBadRequest {
			t.Errorf("a personal feed gets no other destination: %v", err)
		}
	}
}


func TestRemovingADestinationKeepsTheRestAndAtLeastOne(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID, w.member.UserID)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys", Events: []string{EventAll},
		Destinations: []DestinationInput{channelDest(w.channel), channelDest(other), teamDest(team), personDest(w.member.UserID)}})
	if err != nil {
		t.Fatal(err)
	}
	w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	inbox := w.inbox(f.ID, w.member.UserID)
	adminInbox := w.inbox(f.ID, w.chanAdmin.UserID)
	if inbox == uuid.Nil || adminInbox == uuid.Nil || w.botMessages(inbox) != 1 {
		t.Fatalf("one message for the person reached twice: %s %s", inbox, adminInbox)
	}

	// The channel's admin removes their own channel, though they do not manage the feed.
	if err := w.svc.RemoveDestination(w.ctx, w.chanAdmin, f.ID, f.Destinations[0].ID); err != nil {
		t.Fatalf("a channel's admin removes their channel: %v", err)
	}
	if _, err := w.svc.Get(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("and then no longer sees the feed: %v", err)
	}
	// The team goes: its member who is a destination of their own keeps the
	// conversation; the other's is archived.
	if err := w.svc.RemoveDestination(w.ctx, w.admin, f.ID, f.Destinations[2].ID); err != nil {
		t.Fatal(err)
	}
	if archived(w, inbox) || !archived(w, adminInbox) {
		t.Errorf("archived: the person's %v, the other member's %v", archived(w, inbox), archived(w, adminInbox))
	}
	// The person removes themselves.
	if err := w.svc.RemoveDestination(w.ctx, w.member, f.ID, f.Destinations[3].ID); err != nil {
		t.Fatalf("a person removes themselves: %v", err)
	}
	if !archived(w, inbox) {
		t.Error("their conversation is archived once nothing reaches them")
	}
	left, err := w.svc.Get(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !equal(targets(left), want(channelDest(other))) || left.URLHint != f.URLHint {
		t.Fatalf("left: %v", targets(left))
	}
	err = w.svc.RemoveDestination(w.ctx, w.admin, f.ID, left.Destinations[0].ID)
	if apperrors.HTTPStatus(err) != http.StatusBadRequest || !strings.Contains(apperrors.GetMessage(err), "add another destination first") {
		t.Errorf("the last destination stays: %v", err)
	}
	if err := w.svc.RemoveDestination(w.ctx, w.admin, f.ID, uuid.New()); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a destination that is not there: %v", err)
	}

	// The same address still reaches what is left.
	w.receive(secrets, "simple-rollback-done.json")
	w.deliver()
	if w.botMessages(other) != 2 || w.botMessages(w.channel) != 1 {
		t.Errorf("after removal: %d %d", w.botMessages(other), w.botMessages(w.channel))
	}

	actions := auditActions(w)
	for _, a := range []string{"feed.destination_removed"} {
		if count(actions, a) != 3 {
			t.Errorf("%s: %v", a, actions)
		}
	}
}

// secretLike is a token, header value or signing key; a URL's hint is "tuf_…Qx7a".
var secretLike = regexp.MustCompile(`tu[fsh]_[A-Za-z0-9_-]{8}`)

func archived(w *world, channel uuid.UUID) bool {
	w.t.Helper()
	var a bool
	if err := w.pool.QueryRow(w.ctx, `SELECT COALESCE(is_archived, false) FROM channels WHERE id = $1`, channel).Scan(&a); err != nil {
		w.t.Fatal(err)
	}
	return a
}

func auditActions(w *world) []string {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx, `SELECT action, COALESCE(old_value::text, '') || COALESCE(new_value::text, '')
		FROM audit_logs WHERE org_id = $1 ORDER BY created_at`, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var action, values string
		if err := rows.Scan(&action, &values); err != nil {
			w.t.Fatal(err)
		}
		if secretLike.MatchString(values) {
			w.t.Errorf("%s carries a secret: %s", action, values)
		}
		out = append(out, action)
	}
	return out
}

func count(list []string, s string) int {
	n := 0
	for _, e := range list {
		if e == s {
			n++
		}
	}
	return n
}

func TestADestinationsFiltersAreChangedAndAudited(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys",
		Destinations: []DestinationInput{channelDest(w.channel), channelDest(other)}})
	if err != nil {
		t.Fatal(err)
	}
	failures := Filters{FailuresOnly: true}
	got, d, err := w.svc.UpdateDestination(w.ctx, w.chanAdmin, f.ID, f.Destinations[0].ID, DestinationUpdate{Filters: &failures})
	if err != nil {
		t.Fatalf("a channel's admin filters their own channel: %v", err)
	}
	if !d.Filters.FailuresOnly || !got.Destinations[0].Filters.FailuresOnly || !got.Destinations[1].Filters.Empty() {
		t.Errorf("filters: %+v", got.Destinations)
	}
	if _, _, err := w.svc.UpdateDestination(w.ctx, w.chanAdmin, f.ID, f.Destinations[1].ID, DestinationUpdate{Filters: &failures}); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("but not another channel's: %v", err)
	}
	long := Filters{Environments: []string{strings.Repeat("x", 200)}}
	if _, _, err := w.svc.UpdateDestination(w.ctx, w.admin, f.ID, f.Destinations[1].ID, DestinationUpdate{Filters: &long}); apperrors.GetFields(err)["filters"] == "" {
		t.Errorf("filters are checked: %v", err)
	}
	if _, _, err := w.svc.AddDestination(w.ctx, w.admin, f.ID, personDest(w.member.UserID)); err != nil {
		t.Fatal(err)
	}
	actions := auditActions(w)
	if count(actions, "feed.destination_updated") != 1 || count(actions, "feed.destination_added") != 1 {
		t.Errorf("audit: %v", actions)
	}
}

func TestAChannelsFeedsTabListsFeedsThatAlsoPostElsewhereNamingOnlyWhatTheViewerMaySee(t *testing.T) {
	w := newWorld(t)
	public := testsupport.SeedChannel(t, w.pool, w.org, "general-"+uuid.NewString()[:6], w.org.OwnerID)
	if _, err := w.pool.Exec(w.ctx, `UPDATE channels SET type = 'public' WHERE id = $1`, public); err != nil {
		t.Fatal(err)
	}
	secret := testsupport.SeedChannel(t, w.pool, w.org, "secret-"+uuid.NewString()[:6], w.org.OwnerID)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys",
		Destinations: []DestinationInput{channelDest(secret), channelDest(w.channel), channelDest(public), teamDest(team)}})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := w.svc.List(w.ctx, w.chanAdmin, &w.channel)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != f.ID {
		t.Fatalf("the channel's feeds: %+v", listed)
	}
	got := listed[0]
	if got.CanManage || got.URLHint != "" {
		t.Errorf("a viewer who does not manage it sees no address: %+v", got)
	}
	ds := got.Destinations
	if !ds[0].Hidden || ds[0].Name != "" || ds[0].TargetID != uuid.Nil {
		t.Errorf("a private channel they are not in is not named: %+v", ds[0])
	}
	if ds[1].Hidden || ds[1].Name == "" || !ds[1].CanRemove {
		t.Errorf("their own channel: %+v", ds[1])
	}
	if ds[2].Hidden || ds[2].Name == "" || ds[2].CanRemove || ds[3].Hidden || ds[3].Name != "Platform" {
		t.Errorf("a public channel and a team are named: %+v %+v", ds[2], ds[3])
	}
	if got.Destination.Name != "" {
		t.Errorf("nor is it named as the first destination: %+v", got.Destination)
	}
	// The organization admin sees every name.
	all, err := w.svc.Get(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if all.Destinations[0].Hidden || all.Destinations[0].Name == "" || !all.CanManage || all.URLHint == "" {
		t.Errorf("the admin: %+v", all)
	}
	// Last events, a test and the rest stay with those who manage it.
	if _, err := w.svc.Events(w.ctx, w.chanAdmin, f.ID, 10); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("events: %v", err)
	}
	if _, err := w.svc.SendTest(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("test: %v", err)
	}
}

func TestMyFeedsListsAFeedThatReachesMeAmongOthers(t *testing.T) {
	w := newWorld(t)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys",
		Destinations: []DestinationInput{channelDest(w.channel), personDest(w.member.UserID)}})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := w.svc.ListMine(w.ctx, w.member)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].ID != f.ID || mine[0].CanManage || !mine[0].Destinations[1].CanRemove || mine[0].Destinations[0].CanRemove {
		t.Fatalf("mine: %+v", mine)
	}
}

func TestTheDestinationChoicesAreWhatTheAskerMayAdd(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	other := testsupport.SeedChannel(t, w.pool, w.org, "other-"+uuid.NewString()[:6], w.org.OwnerID)
	all, err := w.svc.DestinationChoices(w.ctx, w.admin)
	if err != nil {
		t.Fatal(err)
	}
	if !hasChoice(all.Channels, w.channel) || !hasChoice(all.Channels, other) || !hasChoice(all.Teams, team) ||
		!hasChoice(all.People, w.member.UserID) {
		t.Errorf("an admin may add anything: %+v", all)
	}
	lead, err := w.svc.DestinationChoices(w.ctx, w.chanAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if !hasChoice(lead.Channels, w.channel) || hasChoice(lead.Channels, other) || len(lead.Teams) != 0 ||
		len(lead.People) != 1 || lead.People[0].ID != w.chanAdmin.UserID {
		t.Errorf("a channel's admin: their channels and themselves: %+v", lead)
	}
}

func hasChoice(list []DestinationChoice, id uuid.UUID) bool {
	for _, c := range list {
		if c.ID == id {
			return true
		}
	}
	return false
}
