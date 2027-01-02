package saved

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

func listPins(t *testing.T, e *gin.Engine) []Pin {
	t.Helper()
	w := send(t, e, http.MethodGet, "/api/pins", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list pins: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Pins []Pin `json:"pins"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.Pins
}

func pin(t *testing.T, e *gin.Engine, kind string, id uuid.UUID) Pin {
	t.Helper()
	w := send(t, e, http.MethodPost, "/api/pins", `{"kind":"`+kind+`","itemId":"`+id.String()+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("pin %s: %d %s", kind, w.Code, w.Body.String())
	}
	var p Pin
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func seedProject(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, name, key string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO projects (id, org_id, name, key, created_at) VALUES ($1, $2, $3, $4, NOW())`, id, org.ID, name, key); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	return id
}

func seedView(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, userID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO task_views (id, org_id, user_id, name, config) VALUES ($1, $2, $3, $4, '{}')`, id, org.ID, userID, name); err != nil {
		t.Fatalf("seed view: %v", err)
	}
	return id
}

func seedDM(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, a, b uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO channels (id, org_id, type, created_by, created_at) VALUES ($1, $2, 'dm', $3, NOW())`, id, org.ID, a); err != nil {
		t.Fatal(err)
	}
	for _, m := range []uuid.UUID{a, b} {
		if _, err := pool.Exec(ctx, `INSERT INTO channel_members (channel_id, user_id) VALUES ($1, $2)`, id, m); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestPinnedKeepsItsOrderAndNamesEachThing(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann7@example.test", "member")
	if _, err := r.pool.Exec(context.Background(), `UPDATE users SET name = 'Mia Wong' WHERE id = $1`, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	ch := testsupport.SeedChannel(t, r.pool, org, "platform", org.OwnerID, ann)
	dm := seedDM(t, r.pool, org, ann, org.OwnerID)
	proj := seedProject(t, r.pool, org, "Photon", "PHO")
	view := seedView(t, r.pool, org, ann, "My overdue tasks")
	e := r.as(org.ID, ann)

	a := pin(t, e, "channel", ch)
	b := pin(t, e, "project", proj)
	c := pin(t, e, "view", view)
	d := pin(t, e, "conversation", dm)
	// Pinning again keeps the one.
	if w := send(t, e, http.MethodPost, "/api/pins", `{"kind":"channel","itemId":"`+ch.String()+`"}`); w.Code != http.StatusOK {
		t.Errorf("pinning again: %d %s", w.Code, w.Body.String())
	}

	got := listPins(t, e)
	if len(got) != 4 {
		t.Fatalf("pins %+v", got)
	}
	want := []struct {
		id    uuid.UUID
		label string
	}{{a.ID, "platform"}, {b.ID, "Photon"}, {c.ID, "My overdue tasks"}, {d.ID, "Mia Wong"}}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Label != w.label {
			t.Errorf("pin %d is %+v, want %s", i, got[i], w.label)
		}
	}

	if got[1].Key != "PHO" || got[0].ChannelType != "group" || got[3].ChannelType != "dm" {
		t.Errorf("a project carries its key and a conversation its type: %+v", got)
	}

	// Dragged into a new order.
	body := `{"ids":["` + c.ID.String() + `","` + a.ID.String() + `","` + d.ID.String() + `","` + b.ID.String() + `"]}`
	if w := send(t, e, http.MethodPut, "/api/pins/order", body); w.Code != http.StatusNoContent {
		t.Fatalf("reorder: %d %s", w.Code, w.Body.String())
	}
	got = listPins(t, e)
	if got[0].ID != c.ID || got[1].ID != a.ID || got[2].ID != d.ID || got[3].ID != b.ID {
		t.Errorf("after reorder %+v", got)
	}

	if w := send(t, e, http.MethodDelete, "/api/pins/"+a.ID.String(), ""); w.Code != http.StatusNoContent {
		t.Fatalf("unpin: %d %s", w.Code, w.Body.String())
	}
	if got := listPins(t, e); len(got) != 3 {
		t.Errorf("after unpin %+v", got)
	}
	// Every device of Ann's was told each time.
	changed := 0
	for _, typ := range r.hub.to(ann) {
		if typ == protocol.TypePinsChanged {
			changed++
		}
	}
	if changed < 6 {
		t.Errorf("Ann's devices were told of %d changes, want 6", changed)
	}
}

func TestNobodyPinsWhatTheyCannotOpenOrTouchesSomebodyElsesPins(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	other := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann8@example.test", "member")
	bob := testsupport.SeedUser(t, r.pool, org, "bob8@example.test", "member")
	secret := testsupport.SeedChannel(t, r.pool, org, "secret", org.OwnerID)
	bobsView := seedView(t, r.pool, org, bob, "Bob's board")
	foreign := seedProject(t, r.pool, other, "Elsewhere", "ELS")
	e := r.as(org.ID, ann)

	for name, body := range map[string]string{
		"a channel Ann is not in":            `{"kind":"channel","itemId":"` + secret.String() + `"}`,
		"somebody else's saved view":         `{"kind":"view","itemId":"` + bobsView.String() + `"}`,
		"another organization's project":     `{"kind":"project","itemId":"` + foreign.String() + `"}`,
		"a conversation that does not exist": `{"kind":"conversation","itemId":"` + uuid.New().String() + `"}`,
	} {
		if w := send(t, e, http.MethodPost, "/api/pins", body); w.Code != http.StatusNotFound {
			t.Errorf("pinning %s: %d, want 404", name, w.Code)
		}
	}
	if w := send(t, e, http.MethodPost, "/api/pins", `{"kind":"task","itemId":"`+uuid.New().String()+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("pinning a kind there is none of: %d, want 400", w.Code)
	}

	mine := pin(t, r.as(org.ID, bob), "view", bobsView)
	for name, as := range map[string]*gin.Engine{"a colleague": e, "another organization": r.as(other.ID, other.OwnerID)} {
		if got := listPins(t, as); len(got) != 0 {
			t.Errorf("%s lists Bob's pins: %+v", name, got)
		}
		if w := send(t, as, http.MethodDelete, "/api/pins/"+mine.ID.String(), ""); w.Code != http.StatusNotFound {
			t.Errorf("%s unpinned Bob's: %d, want 404", name, w.Code)
		}
		if w := send(t, as, http.MethodPut, "/api/pins/order", `{"ids":["`+mine.ID.String()+`"]}`); w.Code != http.StatusNotFound {
			t.Errorf("%s reordered Bob's: %d, want 404", name, w.Code)
		}
	}
	if got := listPins(t, r.as(org.ID, bob)); len(got) != 1 {
		t.Errorf("Bob's pins after the others tried: %+v", got)
	}
}

func TestAPinYouCanNoLongerOpenDropsOut(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann9@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "release", org.OwnerID, ann)
	proj := seedProject(t, r.pool, org, "Photon", "PHO")
	e := r.as(org.ID, ann)
	pin(t, e, "channel", ch)
	pin(t, e, "project", proj)
	ctx := context.Background()
	if _, err := r.pool.Exec(ctx, `DELETE FROM channel_members WHERE channel_id = $1 AND user_id = $2`, ch, ann); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, proj); err != nil {
		t.Fatal(err)
	}
	if got := listPins(t, e); len(got) != 0 {
		t.Errorf("pins %+v", got)
	}
}
