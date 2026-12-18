package org

// Deactivating somebody hands their Drive files over (Drive stage 7, spec
// section 7, HO-11 to HO-13, HO-15, and GET /users/:id/handover). Written
// before the build; the names the spec does not fix are in
// .scratch/drive/stage-7-test-contract.md.
//
// Drive is stood in for here, as in team_folder_handover_test.go, so these
// tests are about what the member routes promise: who receives by default
// (the nearest manager on the org chart, the first by name, else the person
// asking), that filesTo is checked before anything changes, that the
// hand-over runs inside the transaction that deactivates the person (a
// hand-over forced to fail leaves them active, HO-12), and that what Drive
// does afterwards waits for the commit. What Drive does with the files is
// tested in internal/drive.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// leaverCall is one call to HandOverLeaverFiles.
type leaverCall struct {
	org, actor, leaver, receiver uuid.UUID
}

// fakeLeaverFiles stands in for Drive. The embedded interface is nil, so a
// method the builder adds to LeaverFiles and these tests do not expect panics.
type fakeLeaverFiles struct {
	LeaverFiles
	pool *pgxpool.Pool

	fileCount int
	bytes     int64
	// fail, when set, makes the hand-over write in the transaction and then
	// fail, as a hand-over that breaks half way does.
	fail error

	mu    sync.Mutex
	calls []leaverCall
	// afters records, for each call of the function the hand-over answered,
	// whether the leaver was already deactivated for everybody (committed).
	afters []bool
}

func (f *fakeLeaverFiles) LeaverFilesContents(_ context.Context, _, _ uuid.UUID) (int, int64, error) {
	return f.fileCount, f.bytes, nil
}

func (f *fakeLeaverFiles) HandOverLeaverFiles(ctx context.Context, tx pgx.Tx, orgID, actorID, leaverID, receiverID uuid.UUID) (func(context.Context), error) {
	f.mu.Lock()
	f.calls = append(f.calls, leaverCall{org: orgID, actor: actorID, leaver: leaverID, receiver: receiverID})
	f.mu.Unlock()
	if f.fail != nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET job_title = 'touched by a hand-over' WHERE id = $1`, receiverID); err != nil {
			return nil, err
		}
		return nil, f.fail
	}
	return func(ctx context.Context) {
		var gone bool
		_ = f.pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL AND NOT is_active FROM users WHERE id = $1`, leaverID).Scan(&gone)
		f.mu.Lock()
		f.afters = append(f.afters, gone)
		f.mu.Unlock()
	}, nil
}

func (f *fakeLeaverFiles) callsMade() []leaverCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]leaverCall(nil), f.calls...)
}

func (f *fakeLeaverFiles) aftersRun() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.afters...)
}

type leaverWorld struct {
	t     *testing.T
	svc   *Service
	pool  *pgxpool.Pool
	org   *testsupport.Org
	files *fakeLeaverFiles
	// Asha is on Sales, which Mia runs; Rex is a member who will receive.
	asha, mia, rex uuid.UUID
	sales          uuid.UUID
}

func newLeaverWorld(t *testing.T, wired bool) *leaverWorld {
	t.Helper()
	svc, pool := newService(t)
	w := &leaverWorld{t: t, svc: svc, pool: pool, org: testsupport.SeedOrg(t, pool)}
	w.files = &fakeLeaverFiles{pool: pool, fileCount: 4, bytes: 750}
	if wired {
		svc.SetLeaverFiles(w.files)
	}
	w.exec(`UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, w.org.OwnerID)
	w.asha = w.person("Asha Patel")
	w.mia = w.person("Mia Moss")
	w.rex = w.person("Rex Reed")
	w.sales = testsupport.SeedTeam(t, pool, w.org, "Sales", &w.mia, nil, w.asha)
	return w
}

// person is a member with a name, and a live session to be ended.
func (w *leaverWorld) person(name string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", "member")
	w.exec(`UPDATE users SET name = $1 WHERE id = $2`, name, id)
	w.exec(`INSERT INTO refresh_tokens (user_id, session_id, token_hash, expires_at)
		VALUES ($1, $2, $3, NOW() + INTERVAL '1 day')`, id, uuid.NewString(), uuid.NewString())
	return id
}

func (w *leaverWorld) as(who uuid.UUID, role string) *gin.Engine {
	return asUser(w.t, w.svc, w.org.ID.String(), who.String(), role)
}

func (w *leaverWorld) owner() *gin.Engine { return w.as(w.org.OwnerID, "owner") }

func (w *leaverWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *leaverWorld) active(who uuid.UUID) bool {
	w.t.Helper()
	var active bool
	if err := w.pool.QueryRow(context.Background(),
		`SELECT COALESCE(is_active, true) AND deleted_at IS NULL FROM users WHERE id = $1`, who).Scan(&active); err != nil {
		w.t.Fatalf("read user: %v", err)
	}
	return active
}

type userHandoverAnswer struct {
	DefaultReceiverID uuid.UUID `json:"defaultReceiverId"`
	FileCount         int       `json:"fileCount"`
	Bytes             int64     `json:"bytes"`
	Receivers         []struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"receivers"`
}

func (w *leaverWorld) handover(r *gin.Engine, user uuid.UUID) (int, userHandoverAnswer) {
	w.t.Helper()
	rec := request(w.t, r, http.MethodGet, "/api/users/"+user.String()+"/handover")
	var out userHandoverAnswer
	if rec.Code == http.StatusOK {
		out = decodeAs[userHandoverAnswer](w.t, rec)
	}
	return rec.Code, out
}

func (w *leaverWorld) defaultFor(user uuid.UUID) uuid.UUID {
	w.t.Helper()
	code, got := w.handover(w.owner(), user)
	if code != http.StatusOK {
		w.t.Fatalf("GET /users/%s/handover: %d", user, code)
	}
	return got.DefaultReceiverID
}

func (w *leaverWorld) leave(r *gin.Engine, user uuid.UUID, filesTo string) (int, string) {
	w.t.Helper()
	path := "/api/users/" + user.String()
	if filesTo != "" {
		path += "?filesTo=" + filesTo
	}
	rec := request(w.t, r, http.MethodDelete, path)
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.Error
}

const badFilesTo = "Choose an active member of your organization, other than the person leaving, to receive their Drive files."

// GET /users/:id/handover answers the default receiver, what Drive says the
// person's files hold, and who may receive them; it is for whoever may
// deactivate members.
func TestTheUserHandoverNamesTheReceiversAndWhatTheFilesHold(t *testing.T) {
	w := newLeaverWorld(t, true)
	gone := w.person("Gus Gone")
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, gone)

	code, got := w.handover(w.owner(), w.asha)
	if code != http.StatusOK || got.DefaultReceiverID != w.mia || got.FileCount != 4 || got.Bytes != 750 {
		t.Errorf("Asha's manager, and what Drive says she has: %d %+v", code, got)
	}
	var names []string
	for _, r := range got.Receivers {
		names = append(names, r.Name)
		if r.ID == w.asha || r.ID == gone {
			t.Errorf("neither the person leaving nor somebody who left receives: %+v", r)
		}
	}
	if strings.Join(names, "|") != "Mia Moss|Olivia Owner|Rex Reed" {
		t.Errorf("every other active member, by name: %v", names)
	}

	// Somebody who may not deactivate members may not ask.
	if code, _ := w.handover(w.as(w.rex, "member"), w.asha); code != http.StatusForbidden {
		t.Errorf("a member without members.manage: want 403, got %d", code)
	}
	// Somebody who does not exist, has left, or is in another organization.
	other := testsupport.SeedOrg(t, w.pool)
	for _, who := range []uuid.UUID{uuid.New(), gone, other.OwnerID} {
		if code, _ := w.handover(w.owner(), who); code != http.StatusNotFound {
			t.Errorf("user %s: want 404, got %d", who, code)
		}
	}
	if n := len(w.files.callsMade()); n != 0 {
		t.Errorf("asking hands nothing over: %d calls", n)
	}
}

// The default receiver is the nearest manager up the org chart from the
// teams the person is on, as leave approvers are found: the first by name
// when several are as near, never the person themself, never somebody who
// has left, and with none the person asking.
func TestTheDefaultReceiverIsTheNearestManager(t *testing.T) {
	w := newLeaverWorld(t, true)

	// Two teams, both run by somebody one step up: the first by name.
	zed := w.person("Zed Zane")
	support := testsupport.SeedTeam(t, w.pool, w.org, "Support", &zed, nil, w.asha)
	if got := w.defaultFor(w.asha); got != w.mia {
		t.Errorf("Mia before Zed: %s", got)
	}

	// A team with no manager, under one whose manager is Pat: Pat.
	pat := w.person("Pat Parent")
	parent := testsupport.SeedTeam(t, w.pool, w.org, "Field", &pat, nil)
	bea := w.person("Bea Brown")
	testsupport.SeedTeam(t, w.pool, w.org, "Field North", nil, &parent, bea)
	if got := w.defaultFor(bea); got != pat {
		t.Errorf("a manager two steps up: %s", got)
	}
	// A nearer manager wins over a farther one.
	sam := w.person("Sam Sub")
	cal := w.person("Cal Cole")
	testsupport.SeedTeam(t, w.pool, w.org, "Field South", &sam, &parent, cal)
	if got := w.defaultFor(cal); got != sam {
		t.Errorf("the nearest manager: %s", got)
	}

	// Somebody who runs their own team is not their own receiver: the next one up.
	testsupport.SeedTeam(t, w.pool, w.org, "Field East", &sam, &parent, sam)
	if got := w.defaultFor(sam); got != pat {
		t.Errorf("Sam runs Field East and Field South, so Pat above them: %s", got)
	}

	// A manager who has left is passed over.
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, w.mia)
	if got := w.defaultFor(w.asha); got != zed {
		t.Errorf("Mia has left, so Zed: %s", got)
	}
	w.exec(`UPDATE teams SET manager_id = NULL WHERE id = $1`, support)
	// Nobody above: the person asking.
	if got := w.defaultFor(w.asha); got != w.org.OwnerID {
		t.Errorf("no manager left: the person asking: %s", got)
	}
	if got := w.defaultFor(w.rex); got != w.org.OwnerID {
		t.Errorf("on no team: the person asking: %s", got)
	}
}

// Without Drive wired, the route answers files holding nothing, and
// deactivating works as before.
func TestTheUserHandoverWithoutDriveHoldsNothing(t *testing.T) {
	w := newLeaverWorld(t, false)
	if code, got := w.handover(w.owner(), w.asha); code != http.StatusOK || got.DefaultReceiverID != w.mia || got.FileCount != 0 || got.Bytes != 0 {
		t.Errorf("no Drive: %d %+v", code, got)
	}
	if code, msg := w.leave(w.owner(), w.asha, ""); code != http.StatusOK || w.active(w.asha) {
		t.Errorf("no Drive: deactivating works as before: %d %s", code, msg)
	}
	if n := liveSessions(t, w.pool, w.asha); n != 0 {
		t.Errorf("and still ends her sessions: %d live", n)
	}
}

// DELETE /users/:id hands the files to the manager without filesTo, and to
// filesTo when given, inside the transaction that deactivates the person;
// what Drive does afterwards runs once the deactivation is committed.
func TestDeactivatingHandsTheFilesOverInTheSameTransaction(t *testing.T) {
	w := newLeaverWorld(t, true)
	var told []uuid.UUID
	w.svc.OnDeactivated(func(_ context.Context, _, userID uuid.UUID) { told = append(told, userID) })

	if code, msg := w.leave(w.owner(), w.asha, ""); code != http.StatusOK || w.active(w.asha) {
		t.Fatalf("deactivate Asha: %d %s", code, msg)
	}
	calls := w.files.callsMade()
	if len(calls) != 1 || calls[0] != (leaverCall{org: w.org.ID, actor: w.org.OwnerID, leaver: w.asha, receiver: w.mia}) {
		t.Errorf("one hand-over to Mia, by the owner: %+v", calls)
	}
	if afters := w.files.aftersRun(); len(afters) != 1 || !afters[0] {
		t.Errorf("what Drive does afterwards runs once, after the commit: %v", afters)
	}
	if n := liveSessions(t, w.pool, w.asha); n != 0 {
		t.Errorf("her sessions are ended: %d live", n)
	}
	if len(told) != 1 || told[0] != w.asha {
		t.Errorf("what holds her connections is told: %v", told)
	}

	// filesTo chooses the receiver; a member on no team is fine.
	ben := w.person("Ben Burr")
	testsupport.SeedTeam(t, w.pool, w.org, "Support", &w.mia, nil, ben)
	if code, msg := w.leave(w.owner(), ben, w.rex.String()); code != http.StatusOK {
		t.Fatalf("deactivate Ben to Rex: %d %s", code, msg)
	}
	if calls := w.files.callsMade(); len(calls) != 2 || calls[1].receiver != w.rex || calls[1].leaver != ben {
		t.Errorf("filesTo chooses the receiver: %+v", calls)
	}
	// The person deactivating may name themselves.
	cat := w.person("Cat Cross")
	if code, msg := w.leave(w.owner(), cat, w.org.OwnerID.String()); code != http.StatusOK {
		t.Errorf("filesTo the person deactivating: %d %s", code, msg)
	}
	if calls := w.files.callsMade(); len(calls) != 3 || calls[2].receiver != w.org.OwnerID {
		t.Errorf("HO-13: to the person deactivating: %+v", calls)
	}
}

// HO-13: somebody with no manager and no filesTo hands over to the person
// deactivating them.
func TestHO13NoManagerHandsOverToWhoDeactivates(t *testing.T) {
	w := newLeaverWorld(t, true)
	if code, msg := w.leave(w.owner(), w.rex, ""); code != http.StatusOK {
		t.Fatalf("deactivate Rex, on no team: %d %s", code, msg)
	}
	if calls := w.files.callsMade(); len(calls) != 1 || calls[0].receiver != w.org.OwnerID {
		t.Errorf("HO-13: the owner, who deactivated him, receives: %+v", calls)
	}
}

// HO-11: filesTo must be an active member of the organization other than the
// person leaving; otherwise 400 and nothing changes, Drive not even asked.
func TestHO11FilesToMustBeAnotherActiveMember(t *testing.T) {
	w := newLeaverWorld(t, true)
	gone := w.person("Gus Gone")
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, gone)
	other := testsupport.SeedOrg(t, w.pool)

	for _, bad := range []struct{ what, to string }{
		{"the person leaving", w.asha.String()},
		{"a deactivated member", gone.String()},
		{"a member of another organization", other.OwnerID.String()},
		{"nobody", uuid.NewString()},
		{"not an id", "rex"},
	} {
		code, msg := w.leave(w.owner(), w.asha, bad.to)
		if code != http.StatusBadRequest {
			t.Errorf("HO-11: filesTo %s: want 400, got %d: %s", bad.what, code, msg)
		}
		if msg != badFilesTo {
			t.Errorf("HO-11: filesTo %s: got %q, want %q", bad.what, msg, badFilesTo)
		}
		if !w.active(w.asha) {
			t.Fatalf("HO-11: filesTo %s: Asha is not deactivated", bad.what)
		}
	}
	if calls := w.files.callsMade(); len(calls) != 0 {
		t.Errorf("HO-11: Drive is not asked to hand anything over: %+v", calls)
	}
	if n := liveSessions(t, w.pool, w.asha); n != 1 {
		t.Errorf("HO-11: Asha's session is not ended: %d live", n)
	}
}

// HO-12: a hand-over forced to fail leaves the person active, their sessions
// live, and whatever the hand-over wrote rolled back.
func TestHO12AHandoverThatFailsLeavesThePersonActive(t *testing.T) {
	w := newLeaverWorld(t, true)
	w.files.fail = errors.New("forced: the hand-over broke half way")
	var told []uuid.UUID
	w.svc.OnDeactivated(func(_ context.Context, _, userID uuid.UUID) { told = append(told, userID) })

	code, msg := w.leave(w.owner(), w.asha, w.rex.String())
	if code < 500 {
		t.Errorf("HO-12: a failed hand-over is a server error: %d %s", code, msg)
	}
	if !w.active(w.asha) {
		t.Fatal("HO-12: Asha is not deactivated")
	}
	if n := liveSessions(t, w.pool, w.asha); n != 1 {
		t.Errorf("HO-12: her session is not ended: %d live", n)
	}
	var title string
	if err := w.pool.QueryRow(context.Background(), `SELECT COALESCE(job_title, '') FROM users WHERE id = $1`, w.rex).Scan(&title); err != nil {
		t.Fatalf("read Rex: %v", err)
	}
	if title == "touched by a hand-over" {
		t.Error("HO-12: what the hand-over wrote is rolled back with the deactivation")
	}
	if afters := w.files.aftersRun(); len(afters) != 0 {
		t.Errorf("HO-12: nothing of Drive's runs after a failed hand-over: %v", afters)
	}
	if len(told) != 0 {
		t.Errorf("HO-12: nothing is told she left: %v", told)
	}

	// Once Drive works again, the same deactivation goes through.
	w.files.fail = nil
	if code, msg := w.leave(w.owner(), w.asha, w.rex.String()); code != http.StatusOK || w.active(w.asha) {
		t.Errorf("HO-12: the deactivation goes through afterwards: %d %s", code, msg)
	}
}

// HO-15: without members.manage, the hand-over route and the deactivation
// answer 403, and nothing is handed over.
func TestHO15WithoutMembersManageNothingIsHandedOver(t *testing.T) {
	w := newLeaverWorld(t, true)
	if code, _ := w.handover(w.as(w.mia, "member"), w.asha); code != http.StatusForbidden {
		t.Errorf("HO-15: GET /users/:id/handover: want 403, got %d", code)
	}
	if code, _ := w.leave(w.as(w.mia, "member"), w.asha, w.mia.String()); code != http.StatusForbidden {
		t.Errorf("HO-15: DELETE /users/:id: want 403, got %d", code)
	}
	if !w.active(w.asha) {
		t.Error("HO-15: Asha is still active")
	}
	if calls := w.files.callsMade(); len(calls) != 0 {
		t.Errorf("HO-15: nothing is handed over: %+v", calls)
	}
}
