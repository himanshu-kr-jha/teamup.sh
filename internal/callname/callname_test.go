package callname

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestNameRule(t *testing.T) {
	cases := []struct {
		name string
		f    Facts
		want string
	}{
		{"a typed title wins over everything", Facts{Title: "  Weekly sync ", Channel: "design", Others: []string{"Bob"}, OtherCount: 1, Creator: "Olivia"}, "Weekly sync"},
		{"a channel call", Facts{Channel: "design", Others: []string{"Bob"}, OtherCount: 1}, "#design call"},
		{"a channel already written with its hash", Facts{Channel: "#design"}, "#design call"},
		{"one other person", Facts{Others: []string{"Bob Builder"}, OtherCount: 1, Creator: "Olivia"}, "Call with Bob Builder"},
		{"two", Facts{Others: []string{"Alice", "Pat"}, OtherCount: 2}, "Call with Alice and Pat"},
		{"three are all named", Facts{Others: []string{"Alice", "Pat", "Sam"}, OtherCount: 3}, "Call with Alice, Pat and Sam"},
		{"four", Facts{Others: []string{"Alice", "Pat", "Sam"}, OtherCount: 4}, "Call with Alice, Pat and 2 others"},
		{"many", Facts{Others: []string{"Alice", "Pat", "Sam"}, OtherCount: 40}, "Call with Alice, Pat and 38 others"},
		{"nobody else yet", Facts{Creator: "Olivia Owner"}, "Olivia Owner's call"},
		{"white space is no title", Facts{Title: "   ", Creator: "Olivia"}, "Olivia's call"},
		{"nothing known at all", Facts{}, "Call"},
	}
	for _, c := range cases {
		if got := Name(c.f); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestListCountsTheOthers(t *testing.T) {
	cases := []struct {
		names []string
		total int
		want  string
	}{
		{nil, 0, ""},
		{[]string{"Ravi"}, 1, "Ravi"},
		{[]string{"Ravi", "Sam"}, 2, "Ravi and Sam"},
		{[]string{"Ravi", "Sam", "Tom"}, 3, "Ravi, Sam and Tom"},
		{[]string{"Ravi", "Sam", "Tom"}, 5, "Ravi, Sam and 3 others"},
		// Fewer names than people: the count still says how many.
		{[]string{"Ravi"}, 3, "Ravi and 2 others"},
		{[]string{"Ravi", "Sam"}, 3, "Ravi, Sam and 1 other"},
	}
	for _, c := range cases {
		if got := List(c.names, c.total); got != c.want {
			t.Errorf("List(%v, %d) = %q, want %q", c.names, c.total, got, c.want)
		}
	}
}

func TestCleanAndValidTitle(t *testing.T) {
	if got := CleanTitle("  Kick-off\n\twith   Acme \u0007 "); got != "Kick-off with Acme" {
		t.Errorf("clean: %q", got)
	}
	if got := CleanTitle("Café <b>review</b>"); got != "Café <b>review</b>" {
		t.Errorf("markup is kept as text, escaped where it is shown: %q", got)
	}
	if ValidTitle("") == "" {
		t.Error("an empty name is refused")
	}
	if ValidTitle(strings.Repeat("é", MaxTitle)) != "" {
		t.Error("120 characters is fine, however many bytes")
	}
	if ValidTitle(strings.Repeat("a", MaxTitle+1)) == "" {
		t.Error("121 is too long")
	}
}

// world is an organization with Olivia, Bob, Alice, Pat and Sam in it.
type world struct {
	db                           *pgxpool.Pool
	org                          *testsupport.Org
	olivia, bob, alice, pat, sam uuid.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	db := testsupport.DB(t)
	org := testsupport.SeedOrg(t, db)
	w := &world{db: db, org: org, olivia: org.OwnerID}
	named := func(id uuid.UUID, name string) uuid.UUID {
		if _, err := db.Exec(context.Background(), `UPDATE users SET name = $2 WHERE id = $1`, id, name); err != nil {
			t.Fatal(err)
		}
		return id
	}
	named(w.olivia, "Olivia Owner")
	w.bob = named(testsupport.SeedUser(t, db, org, "bob@example.test", "member"), "Bob Builder")
	w.alice = named(testsupport.SeedUser(t, db, org, "alice@example.test", "member"), "Alice Archer")
	w.pat = named(testsupport.SeedUser(t, db, org, "pat@example.test", "member"), "Pat Park")
	w.sam = named(testsupport.SeedUser(t, db, org, "sam@example.test", "member"), "Sam Stone")
	return w
}

func (w *world) dm(t *testing.T, a, b uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := w.db.Exec(context.Background(), `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private) VALUES ($1, $2, NULL, 'dm', $3, true);
	`, id, w.org.ID, a); err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{a, b} {
		if _, err := w.db.Exec(context.Background(),
			`INSERT INTO channel_members (channel_id, user_id, role) VALUES ($1, $2, 'owner')`, id, u); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// call starts a call by creator with these people in it, as CreateCall records one.
func (w *world) call(t *testing.T, title *string, channel *uuid.UUID, creator uuid.UUID, others ...uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	if _, err := w.db.Exec(ctx, `
		INSERT INTO calls (id, org_id, channel_id, room_name, title, call_type, status, started_at, created_by)
		VALUES ($1, $2, $3, $6, $4, 'audio', 'active', NOW(), $5)`,
		id, w.org.ID, channel, title, creator, "room-"+id.String()); err != nil {
		t.Fatal(err)
	}
	for i, u := range append([]uuid.UUID{creator}, others...) {
		role := "participant"
		if i == 0 {
			role = "host"
		}
		if _, err := w.db.Exec(ctx,
			`INSERT INTO call_participants (call_id, user_id, role) VALUES ($1, $2, $3)`, id, u, role); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (w *world) name(t *testing.T, viewer, call uuid.UUID) string {
	t.Helper()
	got, err := For(context.Background(), w.db, w.org.ID, viewer, call)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEachPersonSeesTheOthersInADirectMessageCall(t *testing.T) {
	w := newWorld(t)
	dm := w.dm(t, w.olivia, w.bob)
	call := w.call(t, nil, &dm, w.olivia, w.bob)

	if got := w.name(t, w.olivia, call); got != "Call with Bob Builder" {
		t.Errorf("the caller sees %q", got)
	}
	if got := w.name(t, w.bob, call); got != "Call with Olivia Owner" {
		t.Errorf("the person called sees %q, never their own name", got)
	}
	// Somebody who is in neither seat, an administrator, sees both.
	if got := w.name(t, w.alice, call); got != "Call with Olivia Owner and Bob Builder" {
		t.Errorf("anybody else sees %q", got)
	}
	if got := w.name(t, Nobody, call); got != "Call with Olivia Owner and Bob Builder" {
		t.Errorf("a guest sees %q", got)
	}
}

func TestAChannelCallIsNamedForItsChannel(t *testing.T) {
	w := newWorld(t)
	ch := testsupport.SeedChannel(t, w.db, w.org, "design", w.olivia, w.bob, w.alice)
	call := w.call(t, nil, &ch, w.olivia, w.bob, w.alice)
	for _, viewer := range []uuid.UUID{w.olivia, w.bob, Nobody} {
		if got := w.name(t, viewer, call); got != "#design call" {
			t.Errorf("%s sees %q", viewer, got)
		}
	}
}

func TestACallWithNoConversationIsNamedForItsPeople(t *testing.T) {
	w := newWorld(t)
	call := w.call(t, nil, nil, w.olivia, w.bob, w.alice, w.pat, w.sam)

	// Whoever started it first, then the others by name; never whoever is looking.
	if got := w.name(t, w.olivia, call); got != "Call with Alice Archer, Bob Builder and 2 others" {
		t.Errorf("Olivia sees %q", got)
	}
	if got := w.name(t, w.pat, call); got != "Call with Olivia Owner, Alice Archer and 2 others" {
		t.Errorf("Pat sees %q", got)
	}

	small := w.call(t, nil, nil, w.olivia, w.bob, w.alice)
	if got := w.name(t, w.bob, small); got != "Call with Olivia Owner and Alice Archer" {
		t.Errorf("Bob sees %q", got)
	}

	alone := w.call(t, nil, nil, w.olivia)
	if got := w.name(t, w.olivia, alone); got != "Olivia Owner's call" {
		t.Errorf("with nobody else yet: %q", got)
	}
	if got := w.name(t, Nobody, alone); got != "Call with Olivia Owner" {
		t.Errorf("a guest arriving at it sees %q", got)
	}
}

func TestSomebodyRungInWhoNeverCameIsNotInTheName(t *testing.T) {
	w := newWorld(t)
	dm := w.dm(t, w.olivia, w.bob)
	call := w.call(t, nil, &dm, w.olivia, w.bob)
	if _, err := w.db.Exec(context.Background(), `
		INSERT INTO call_participants (call_id, user_id, role, rung_by, rung_at) VALUES ($1, $2, 'participant', $3, NOW())`,
		call, w.alice, w.olivia); err != nil {
		t.Fatal(err)
	}
	if got := w.name(t, w.bob, call); got != "Call with Olivia Owner" {
		t.Errorf("while Alice is only being rung: %q", got)
	}
	if _, err := w.db.Exec(context.Background(),
		`UPDATE call_participants SET joined_at = NOW() WHERE call_id = $1 AND user_id = $2`, call, w.alice); err != nil {
		t.Fatal(err)
	}
	if got := w.name(t, w.bob, call); got != "Call with Olivia Owner and Alice Archer" {
		t.Errorf("once she came: %q", got)
	}
}

func TestATypedTitleAlwaysWins(t *testing.T) {
	w := newWorld(t)
	dm := w.dm(t, w.olivia, w.bob)
	title := "Contract review"
	call := w.call(t, &title, &dm, w.olivia, w.bob)
	for _, viewer := range []uuid.UUID{w.olivia, w.bob, Nobody} {
		if got := w.name(t, viewer, call); got != title {
			t.Errorf("%s sees %q", viewer, got)
		}
	}
}

func TestNamesAreReadOnlyInTheirOrganization(t *testing.T) {
	w := newWorld(t)
	call := w.call(t, nil, nil, w.olivia, w.bob)
	other := testsupport.SeedOrg(t, w.db)
	names, err := Names(context.Background(), w.db, other.ID, other.OwnerID, []uuid.UUID{call})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 0 {
		t.Errorf("another organization learns nothing: %v", names)
	}
}

func TestTypedTitleDropsTheConversationsOwnName(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	dm := w.dm(t, w.olivia, w.bob)
	ch := testsupport.SeedChannel(t, w.db, w.org, "design", w.olivia)
	s := func(v string) *string { return &v }
	cases := []struct {
		channel *uuid.UUID
		title   *string
		want    string
	}{
		{&dm, s("Bob Builder"), ""},
		{&dm, s(" Olivia Owner "), ""},
		{&dm, s("Planning"), "Planning"},
		{&ch, s("design"), ""},
		{&ch, s("Design review"), "Design review"},
		{nil, s("Bob Builder"), "Bob Builder"},
		{nil, s("  "), ""},
		{nil, nil, ""},
	}
	for _, c := range cases {
		got, err := TypedTitle(ctx, w.db, w.org.ID, c.channel, c.title)
		if err != nil {
			t.Fatal(err)
		}
		gotS := ""
		if got != nil {
			gotS = *got
		}
		if gotS != c.want {
			t.Errorf("TypedTitle(%v) = %q, want %q", c.title, gotS, c.want)
		}
	}
}
