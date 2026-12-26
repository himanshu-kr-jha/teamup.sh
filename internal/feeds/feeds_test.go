package feeds

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

func TestWhoMayManageAChannelFeed(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{})
	other := testsupport.SeedOrg(t, w.pool)
	outsider := Actor{OrgID: other.ID, UserID: other.OwnerID, OrgAdmin: true}
	owner := Actor{OrgID: w.org.ID, UserID: w.chanAdmin.UserID}
	// The channel's owner is a channel admin too.
	if _, err := w.pool.Exec(w.ctx, `UPDATE channel_members SET role = 'owner' WHERE channel_id = $1 AND user_id = $2`,
		w.channel, w.chanAdmin.UserID); err != nil {
		t.Fatal(err)
	}

	for name, a := range map[string]Actor{"organization admin": w.admin, "channel owner": owner} {
		if _, err := w.svc.Get(w.ctx, a, f.ID); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if feeds, err := w.svc.List(w.ctx, a, &w.channel); err != nil || len(feeds) != 1 {
			t.Errorf("%s lists: %v %v", name, feeds, err)
		}
	}
	for name, a := range map[string]Actor{"plain member": w.member, "another organization": outsider} {
		if _, err := w.svc.Get(w.ctx, a, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
			t.Errorf("%s: want 404, got %v", name, err)
		}
		if err := w.svc.Delete(w.ctx, a, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
			t.Errorf("%s deletes: want 404, got %v", name, err)
		}
	}
	if _, err := w.svc.List(w.ctx, w.member, &w.channel); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a plain member lists nothing: %v", err)
	}
	if _, err := w.svc.List(w.ctx, w.chanAdmin, nil); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("every feed is for organization admins: %v", err)
	}
	if feeds, err := w.svc.List(w.ctx, outsider, nil); err != nil || len(feeds) != 0 {
		t.Errorf("another organization sees none of these: %v %v", feeds, err)
	}

	// A channel admin may make one for their channel.
	if _, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{
		Name: "Harbor", Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()},
	}); err != nil {
		t.Errorf("a channel admin creates: %v", err)
	}
	if _, _, err := w.svc.Create(w.ctx, w.member, CreateInput{
		Name: "Harbor", Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()},
	}); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a plain member cannot: %v", err)
	}
}

func TestFeedsForAPersonOrATeamAreForOrganizationAdmins(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", &w.chanAdmin.UserID, nil, w.member.UserID)
	for _, d := range []DestinationInput{
		{Type: DestinationPerson, ID: w.member.UserID.String()},
		{Type: DestinationTeam, ID: team.String()},
	} {
		if _, _, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "X", Destination: d}); apperrors.HTTPStatus(err) != http.StatusForbidden {
			t.Errorf("%s by a non-admin: %v", d.Type, err)
		}
		f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "X", Destination: d})
		if err != nil {
			t.Fatalf("%s: %v", d.Type, err)
		}
		if f.Destination.Type != d.Type || f.Destination.ID.String() != d.ID || f.Destination.Name == "" {
			t.Errorf("destination: %+v", f.Destination)
		}
		// Even the team's manager does not manage it.
		if _, err := w.svc.Get(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
			t.Errorf("%s feed seen by a non-admin: %v", d.Type, err)
		}
	}
}

func TestDestinationsThatAreNotOne(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedOrg(t, w.pool)
	elsewhere := testsupport.SeedChannel(t, w.pool, other, "theirs")
	archived := testsupport.SeedChannel(t, w.pool, w.org, "old-"+uuid.NewString()[:6])
	_, _ = w.pool.Exec(w.ctx, `UPDATE channels SET is_archived = true WHERE id = $1`, archived)
	dm := testsupport.SeedChannel(t, w.pool, w.org, "dm-"+uuid.NewString()[:6])
	_, _ = w.pool.Exec(w.ctx, `UPDATE channels SET type = 'dm' WHERE id = $1`, dm)
	inactive := testsupport.SeedUser(t, w.pool, w.org, "left-"+uuid.NewString()[:8]+"@example.test", "member")
	_, _ = w.pool.Exec(w.ctx, `UPDATE users SET is_active = false WHERE id = $1`, inactive)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Gone", nil, nil)
	_, _ = w.pool.Exec(w.ctx, `UPDATE teams SET deleted_at = NOW() WHERE id = $1`, team)
	inbox, err := w.chat.OpenFeedInbox(w.ctx, w.org.ID, mustFeed(t, w).ID, w.member.UserID, "Tekton")
	if err != nil {
		t.Fatal(err)
	}

	for name, d := range map[string]DestinationInput{
		"another organization's channel": {Type: DestinationChannel, ID: elsewhere.String()},
		"an archived channel":            {Type: DestinationChannel, ID: archived.String()},
		"a direct message":               {Type: DestinationChannel, ID: dm.String()},
		"a feed conversation":            {Type: DestinationChannel, ID: inbox.String()},
		"an inactive person":             {Type: DestinationPerson, ID: inactive.String()},
		"a deleted team":                 {Type: DestinationTeam, ID: team.String()},
		"not an id":                      {Type: DestinationTeam, ID: "nope"},
		"no such type":                   {Type: "room", ID: w.channel.String()},
	} {
		_, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "X", Destination: d})
		if apperrors.HTTPStatus(err) != http.StatusBadRequest || apperrors.GetFields(err)["destination"] == "" {
			t.Errorf("%s: want 400 on destination, got %v", name, err)
		}
	}
}

func mustFeed(t *testing.T, w *world) *Feed {
	t.Helper()
	f, _ := w.channelFeed(CreateInput{Name: "Inbox owner"})
	return f
}

func TestValidation(t *testing.T) {
	w := newWorld(t)
	dest := DestinationInput{Type: DestinationChannel, ID: w.channel.String()}
	long := strings.Repeat("n", 81)
	project := strings.Repeat("p", 121)
	bad := "Content-Type"
	ce := "ce-id"
	odd := "X Auth"
	cases := map[string]struct {
		in    CreateInput
		field string
	}{
		"no name":           {CreateInput{Name: "   ", Destination: dest}, "name"},
		"a long name":       {CreateInput{Name: long, Destination: dest}, "name"},
		"a long project":    {CreateInput{Name: "X", Destination: dest, Project: &project}, "project"},
		"no events":         {CreateInput{Name: "X", Destination: dest, Events: []string{}}, "events"},
		"an unknown event":  {CreateInput{Name: "X", Destination: dest, Events: []string{"db.migrated"}}, "events"},
		"an event twice":    {CreateInput{Name: "X", Destination: dest, Events: []string{"deploy.done", "deploy.done"}}, "events"},
		"star and more":     {CreateInput{Name: "X", Destination: dest, Events: []string{"*", "deploy.done"}}, "events"},
		"a mode":            {CreateInput{Name: "X", Destination: dest, Verify: &VerifyInput{Mode: "basic"}}, "verify"},
		"a refused header":  {CreateInput{Name: "X", Destination: dest, Verify: &VerifyInput{Mode: VerifyHeader, Header: &bad}}, "verify"},
		"a CloudEvents one": {CreateInput{Name: "X", Destination: dest, Verify: &VerifyInput{Mode: VerifyHeader, Header: &ce}}, "verify"},
		"a space":           {CreateInput{Name: "X", Destination: dest, Verify: &VerifyInput{Mode: VerifyHeader, Header: &odd}}, "verify"},
	}
	for name, tc := range cases {
		_, _, err := w.svc.Create(w.ctx, w.admin, tc.in)
		if apperrors.HTTPStatus(err) != http.StatusBadRequest || apperrors.GetFields(err)[tc.field] == "" {
			t.Errorf("%s: want 400 on %s, got %v (%v)", name, tc.field, err, apperrors.GetFields(err))
		}
	}

	f, secrets := w.channelFeed(CreateInput{Name: "  Tekton   CI  "})
	if f.Name != "Tekton CI" || f.Project != "" || f.Verify != (Verify{Mode: VerifyNone}) || secrets.Secret != "" {
		t.Errorf("defaults: %+v %+v", f, secrets)
	}
	if strings.Join(f.Events, ",") != strings.Join(DefaultEvents(), ",") {
		t.Errorf("default events: %v", f.Events)
	}
	h, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "H", Destination: dest, Verify: &VerifyInput{Mode: VerifyHeader}})
	if err != nil || h.Verify != (Verify{Mode: VerifyHeader, Header: "Authorization"}) {
		t.Errorf("the header defaults to Authorization: %+v %v", h, err)
	}

	if _, _, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Events: []string{"nope"}}); apperrors.GetFields(err)["events"] == "" {
		t.Errorf("update validates: %v", err)
	}
}

func TestSecretsAreShownOnceAndNeverAgain(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{Verify: &VerifyInput{Mode: VerifyHMAC}})
	if !strings.HasPrefix(secrets.URL, "https://teamup.example.com/api/hooks/tuf_") || len(secrets.Token) != 47 ||
		secrets.URL != "https://teamup.example.com/api/hooks/"+secrets.Token {
		t.Errorf("url: %q", secrets.URL)
	}
	if f.URLHint != "https://teamup.example.com/api/hooks/tuf_\u2026"+secrets.Token[43:] {
		t.Errorf("url hint: %q", f.URLHint)
	}
	var stored []byte
	var hint string
	_ = w.pool.QueryRow(w.ctx, `SELECT token_hash, token_hint FROM feeds WHERE id = $1`, f.ID).Scan(&stored, &hint)
	if string(stored) != string(HashToken(secrets.Token)) || hint != secrets.Token[43:] {
		t.Error("only the token's hash and hint are kept")
	}
	var sealed []byte
	_ = w.pool.QueryRow(w.ctx, `SELECT hmac_secret_sealed FROM feeds WHERE id = $1`, f.ID).Scan(&sealed)
	if len(sealed) == 0 || strings.Contains(string(sealed), secrets.Secret) {
		t.Error("the signing key is kept sealed")
	}

	got, _ := w.svc.Get(w.ctx, w.admin, f.ID)
	list, _ := w.svc.List(w.ctx, w.admin, nil)
	for _, v := range []any{got, list} {
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), secrets.Token) || strings.Contains(string(raw), secrets.Secret) ||
			strings.Contains(string(raw), "Hash") || strings.Contains(string(raw), "sealed") {
			t.Errorf("a secret is shown again: %s", raw)
		}
	}

	// Changing the mode makes a new secret; changing nothing about it makes none.
	_, s1, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Verify: &VerifyInput{Mode: VerifyHeader}})
	if err != nil || s1 == nil || !strings.HasPrefix(s1.Secret, "tuh_") {
		t.Fatalf("a new header value: %+v %v", s1, err)
	}
	same := "Authorization"
	_, s2, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Verify: &VerifyInput{Mode: VerifyHeader, Header: &same}})
	if err != nil || s2 != nil {
		t.Errorf("the same verification: %+v %v", s2, err)
	}
	other := "X-Token"
	_, s3, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Verify: &VerifyInput{Mode: VerifyHeader, Header: &other}})
	if err != nil || s3 == nil || s3.Secret == s1.Secret {
		t.Errorf("a new header's name makes a new value: %+v %v", s3, err)
	}
	none, s4, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Verify: &VerifyInput{Mode: VerifyNone}})
	if err != nil || s4 != nil || none.Verify != (Verify{Mode: VerifyNone}) {
		t.Errorf("none: %+v %+v %v", none.Verify, s4, err)
	}
}

func TestEveryChangeIsAuditedWithNoSecretInIt(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{Verify: &VerifyInput{Mode: VerifyHMAC}})
	name := "Tekton CI"
	if _, _, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	_, replaced, err := w.svc.ReplaceToken(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.Delete(w.ctx, w.admin, f.ID); err != nil {
		t.Fatal(err)
	}

	rows, err := w.pool.Query(w.ctx, `
		SELECT action, resource_type, resource_id, user_id, COALESCE(old_value::text, ''), COALESCE(new_value::text, '')
		FROM audit_logs WHERE org_id = $1 ORDER BY created_at`, w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action, typ, oldV, newV string
		var res, actor uuid.UUID
		if err := rows.Scan(&action, &typ, &res, &actor, &oldV, &newV); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, action)
		if typ != "feed" || res != f.ID || actor != w.admin.UserID {
			t.Errorf("%s: %s %s %s", action, typ, res, actor)
		}
		for _, secret := range []string{secrets.Token, secrets.Secret, replaced.Token} {
			if strings.Contains(oldV+newV, secret) {
				t.Errorf("%s carries a secret", action)
			}
		}
		if action == "feed.updated" && (!strings.Contains(oldV, `"Tekton"`) || !strings.Contains(newV, `"Tekton CI"`)) {
			t.Errorf("update old and new: %s / %s", oldV, newV)
		}
		if action == "feed.deleted" && (oldV == "" || newV != "") {
			t.Errorf("delete old and new: %q / %q", oldV, newV)
		}
	}
	if strings.Join(actions, ",") != "feed.created,feed.updated,feed.token_replaced,feed.deleted" {
		t.Errorf("actions: %v", actions)
	}
}

func TestRenamingAndDeletingAFeedFollowItsConversations(t *testing.T) {
	w := newWorld(t)
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "Deploys", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	inbox := w.inbox(f.ID, w.member.UserID)

	name := "Releases"
	if _, _, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	var channelName string
	var archived bool
	_ = w.pool.QueryRow(w.ctx, `SELECT name, is_archived FROM channels WHERE id = $1`, inbox).Scan(&channelName, &archived)
	if channelName != "Releases" || archived {
		t.Errorf("renamed: %q %v", channelName, archived)
	}

	if err := w.svc.Delete(w.ctx, w.admin, f.ID); err != nil {
		t.Fatal(err)
	}
	_ = w.pool.QueryRow(w.ctx, `SELECT is_archived FROM channels WHERE id = $1`, inbox).Scan(&archived)
	if !archived {
		t.Error("the person's conversation is archived")
	}
	var feedID *uuid.UUID
	var sender string
	if err := w.pool.QueryRow(w.ctx, `SELECT feed_id, sender_name FROM messages WHERE channel_id = $1`, inbox).Scan(&feedID, &sender); err != nil ||
		feedID != nil || sender != "Deploys" {
		t.Errorf("what it posted stays, from the name it had then: %v %q %v", feedID, sender, err)
	}
	var events int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_events WHERE feed_id = $1`, f.ID).Scan(&events)
	if events != 0 {
		t.Errorf("its events went with it: %d", events)
	}
	if _, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Body: []byte(`{"event":"deploy.done"}`)}); err != ErrUnknownToken {
		t.Errorf("its address is gone: %v", err)
	}
}

func TestATestEventIsQueuedAndAlwaysPosted(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{Project: ptr("billing-api"), Events: []string{"deploy.done"}})
	e, err := w.svc.SendTest(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.State != StatePending || !e.Test || e.Card.Event != "test" || e.Card.Source != "test" || e.Card.Kind != "plain" ||
		e.Card.Title != "Test event" || e.Card.Text != "If you can read this, Tekton reaches this conversation." ||
		e.Card.Project != "billing-api" || e.Card.Status != "info" {
		t.Errorf("event: %+v", e)
	}
	w.deliver()
	events, err := w.svc.Events(w.ctx, w.admin, f.ID, 0)
	if err != nil || len(events) != 1 || events[0].State != StateDelivered || events[0].DeliveredAt == nil {
		t.Errorf("events: %+v %v", events, err)
	}
	if w.botMessages(w.channel) != 1 {
		t.Error("posted")
	}
	if _, err := w.svc.SendTest(w.ctx, w.member, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a plain member: %v", err)
	}
}

func TestEventsAreNewestFirstAndCountedWhenTheyFail(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	first := w.receive(secrets, "simple-deploy-done.json")
	second := w.receive(secrets, "simple-rollback-done.json")
	_, _ = w.pool.Exec(w.ctx, `UPDATE feed_events SET received_at = received_at - interval '1 minute' WHERE id = $1`, first)
	_, _ = w.pool.Exec(w.ctx, `UPDATE feed_events SET state = 'failed' WHERE id = $1`, first)
	events, err := w.svc.Events(w.ctx, w.admin, f.ID, 1)
	if err != nil || len(events) != 1 || events[0].ID != second {
		t.Errorf("newest first, limited: %+v %v", events, err)
	}
	got, _ := w.svc.Get(w.ctx, w.admin, f.ID)
	if got.FailedCount != 1 || got.LastEventAt == nil {
		t.Errorf("failed count and last event: %d %v", got.FailedCount, got.LastEventAt)
	}
}

func ptr[T any](v T) *T { return &v }

// A feed an organization admin makes to another person is that person's to
// manage, exactly as if they had made it for themselves.
func TestAFeedAnAdminMakesToAPersonIsTheirsToManage(t *testing.T) {
	w := newWorld(t)
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "For Asha", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The person sees it in their own list and reads it.
	mine, err := w.svc.ListMine(w.ctx, w.member)
	if err != nil || len(mine) != 1 || mine[0].ID != f.ID {
		t.Fatalf("my feeds: %v %v", mine, err)
	}
	if _, err := w.svc.Get(w.ctx, w.member, f.ID); err != nil {
		t.Fatalf("get: %v", err)
	}
	// They edit it, change its filters, replace its token.
	updated, _, err := w.svc.Update(w.ctx, w.member, f.ID, UpdateInput{
		Name:    ptr("Mine now"),
		Events:  []string{"build.failed"},
		Filters: &Filters{FailuresOnly: true, Environments: []string{"production"}},
	})
	if err != nil || updated.Name != "Mine now" || !updated.Filters.FailuresOnly {
		t.Fatalf("update: %+v %v", updated, err)
	}
	if _, secrets, err := w.svc.ReplaceToken(w.ctx, w.member, f.ID); err != nil || secrets.Token == "" {
		t.Fatalf("replace token: %v", err)
	}
	// The admin who made it keeps their rights.
	if _, err := w.svc.Get(w.ctx, w.admin, f.ID); err != nil {
		t.Errorf("the admin lost it: %v", err)
	}

	// A third person sees nothing of it and can change nothing.
	third := Actor{OrgID: w.org.ID, UserID: w.chanAdmin.UserID}
	if got, err := w.svc.ListMine(w.ctx, third); err != nil || len(got) != 0 {
		t.Errorf("a third person lists: %v %v", got, err)
	}
	if _, err := w.svc.Get(w.ctx, third, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a third person reads: %v", err)
	}
	if _, _, err := w.svc.Update(w.ctx, third, f.ID, UpdateInput{Name: ptr("x")}); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a third person edits: %v", err)
	}
	if _, _, err := w.svc.ReplaceToken(w.ctx, third, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a third person replaces the token: %v", err)
	}
	if err := w.svc.Delete(w.ctx, third, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a third person deletes: %v", err)
	}

	if err := w.svc.Delete(w.ctx, w.member, f.ID); err != nil {
		t.Fatalf("the person deletes it: %v", err)
	}
}

// A feed made for you by an admin does not count toward your ten: you did not
// make it.
func TestAFeedMadeForYouDoesNotCountTowardYourTen(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < maxPersonalFeeds+2; i++ {
		if _, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{
			Name: "For Asha", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := w.svc.Create(w.ctx, w.member, CreateInput{
		Name: "Own", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
	}); err != nil {
		t.Errorf("their own feed was refused: %v", err)
	}
}
