package org

// Deleting a team hands its Drive folder over (Drive stage 5, spec section 5,
// TF-13 and the folder-handover route). Written before the build; the names
// the spec does not fix are in .scratch/drive/stage-5-test-contract.md.
//
// Drive itself is stood in for here, so these tests are about what the Teams
// routes promise: who receives the folder, that folderTo is checked before
// anything changes, that the hand-over runs inside the transaction that
// deletes the team (a hand-over forced to fail leaves the team as it was), and
// that what Drive does afterwards (telling the receiver) waits for the commit.
// What Drive does with the folder is tested in internal/drive.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// handoverCall is one call to HandOverTeamFolder.
type handoverCall struct {
	org, actor, team, receiver uuid.UUID
}

// fakeFolders stands in for Drive. The embedded interface is nil, so a method
// the builder adds to TeamFolders and these tests do not expect panics.
type fakeFolders struct {
	TeamFolders
	pool *pgxpool.Pool

	fileCount int
	bytes     int64
	// fail, when set, makes the hand-over write in the transaction and then
	// fail, as a hand-over that breaks half way does.
	fail error

	mu    sync.Mutex
	calls []handoverCall
	// afters records, for each call of the function the hand-over answered,
	// whether the team was already deleted for everybody (committed).
	afters []bool
}

func (f *fakeFolders) TeamFolderContents(_ context.Context, _, _ uuid.UUID) (int, int64, error) {
	return f.fileCount, f.bytes, nil
}

func (f *fakeFolders) HandOverTeamFolder(ctx context.Context, tx pgx.Tx, orgID, actorID, teamID, receiverID uuid.UUID) (func(context.Context), error) {
	f.mu.Lock()
	f.calls = append(f.calls, handoverCall{org: orgID, actor: actorID, team: teamID, receiver: receiverID})
	f.mu.Unlock()
	if f.fail != nil {
		if _, err := tx.Exec(ctx, `UPDATE teams SET description = 'touched by a hand-over' WHERE id = $1`, teamID); err != nil {
			return nil, err
		}
		return nil, f.fail
	}
	return func(ctx context.Context) {
		var deleted bool
		_ = f.pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM teams WHERE id = $1`, teamID).Scan(&deleted)
		f.mu.Lock()
		f.afters = append(f.afters, deleted)
		f.mu.Unlock()
	}, nil
}

func (f *fakeFolders) callsMade() []handoverCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]handoverCall(nil), f.calls...)
}

func (f *fakeFolders) aftersRun() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.afters...)
}

type handoverWorld struct {
	t       *testing.T
	svc     *Service
	pool    *pgxpool.Pool
	org     *testsupport.Org
	folders *fakeFolders
	// Mia runs Sales; Ann is on it; Rex is a member who will receive.
	mia, ann, rex uuid.UUID
	sales         uuid.UUID
}

func newHandoverWorld(t *testing.T, wired bool) *handoverWorld {
	t.Helper()
	svc, pool := newService(t)
	w := &handoverWorld{t: t, svc: svc, pool: pool, org: testsupport.SeedOrg(t, pool)}
	w.folders = &fakeFolders{pool: pool, fileCount: 3, bytes: 350}
	if wired {
		svc.SetTeamFolders(w.folders)
	}
	w.mia = testsupport.SeedUser(t, pool, w.org, "mia-"+uuid.NewString()[:6]+"@example.test", "member")
	w.ann = testsupport.SeedUser(t, pool, w.org, "ann-"+uuid.NewString()[:6]+"@example.test", "member")
	w.rex = testsupport.SeedUser(t, pool, w.org, "rex-"+uuid.NewString()[:6]+"@example.test", "member")
	w.sales = testsupport.SeedTeam(t, pool, w.org, "Sales", &w.mia, nil, w.ann)
	return w
}

// as is a router whose caller is who, holding role.
func (w *handoverWorld) as(who uuid.UUID, role string) *gin.Engine {
	return asUser(w.t, w.svc, w.org.ID.String(), who.String(), role)
}

func (w *handoverWorld) owner() *gin.Engine { return w.as(w.org.OwnerID, "owner") }

func (w *handoverWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *handoverWorld) deleted(team uuid.UUID) bool {
	w.t.Helper()
	var deleted bool
	if err := w.pool.QueryRow(context.Background(), `SELECT deleted_at IS NOT NULL FROM teams WHERE id = $1`, team).Scan(&deleted); err != nil {
		w.t.Fatalf("read team: %v", err)
	}
	return deleted
}

func request(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

type folderHandoverAnswer struct {
	DefaultReceiverID uuid.UUID `json:"defaultReceiverId"`
	FileCount         int       `json:"fileCount"`
	Bytes             int64     `json:"bytes"`
}

func (w *handoverWorld) handover(r *gin.Engine, team uuid.UUID) (int, folderHandoverAnswer) {
	w.t.Helper()
	rec := request(w.t, r, http.MethodGet, "/api/teams/"+team.String()+"/folder-handover")
	var out folderHandoverAnswer
	if rec.Code == http.StatusOK {
		out = decodeAs[folderHandoverAnswer](w.t, rec)
	}
	return rec.Code, out
}

func decodeAs[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return v
}

func (w *handoverWorld) deleteTeam(r *gin.Engine, team uuid.UUID, folderTo string) *httptest.ResponseRecorder {
	w.t.Helper()
	path := "/api/teams/" + team.String()
	if folderTo != "" {
		path += "?folderTo=" + folderTo
	}
	return request(w.t, r, http.MethodDelete, path)
}

const badReceiver = "Choose an active member of your organization to receive the team's folder."

// GET /teams/:id/folder-handover answers the default receiver (the team's
// manager, or with none the person asking) and what Drive says the folder
// holds; it is for whoever may delete the team.
func TestTheFolderHandoverNamesTheDefaultReceiverAndWhatTheFolderHolds(t *testing.T) {
	w := newHandoverWorld(t, true)

	code, got := w.handover(w.owner(), w.sales)
	if code != http.StatusOK || got.DefaultReceiverID != w.mia || got.FileCount != 3 || got.Bytes != 350 {
		t.Errorf("the manager, and what the folder holds: %d %+v", code, got)
	}

	// No manager: the person asking.
	lone := testsupport.SeedTeam(t, w.pool, w.org, "Lone", nil, nil, w.ann)
	if code, got := w.handover(w.owner(), lone); code != http.StatusOK || got.DefaultReceiverID != w.org.OwnerID {
		t.Errorf("no manager: the person asking: %d %+v", code, got)
	}
	// A manager who has been deactivated cannot receive: the person asking.
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, w.mia)
	if code, got := w.handover(w.owner(), w.sales); code != http.StatusOK || got.DefaultReceiverID != w.org.OwnerID {
		t.Errorf("a deactivated manager: the person asking: %d %+v", code, got)
	}

	// Somebody who may not delete teams may not ask.
	if code, _ := w.handover(w.as(w.ann, "member"), w.sales); code != http.StatusForbidden {
		t.Errorf("a member without teams.manage: want 403, got %d", code)
	}
	// A team that does not exist, of another organization, or deleted.
	other := testsupport.SeedOrg(t, w.pool)
	theirs := testsupport.SeedTeam(t, w.pool, other, "Theirs", nil, nil)
	gone := testsupport.SeedTeam(t, w.pool, w.org, "Gone", nil, nil)
	w.exec(`UPDATE teams SET deleted_at = NOW() WHERE id = $1`, gone)
	for _, team := range []uuid.UUID{uuid.New(), theirs, gone} {
		if code, _ := w.handover(w.owner(), team); code != http.StatusNotFound {
			t.Errorf("team %s: want 404, got %d", team, code)
		}
	}
	if n := len(w.folders.callsMade()); n != 0 {
		t.Errorf("asking hands nothing over: %d calls", n)
	}
}

// Without Drive wired, the route answers a folder holding nothing.
func TestTheFolderHandoverWithoutDriveHoldsNothing(t *testing.T) {
	w := newHandoverWorld(t, false)
	if code, got := w.handover(w.owner(), w.sales); code != http.StatusOK || got.DefaultReceiverID != w.mia || got.FileCount != 0 || got.Bytes != 0 {
		t.Errorf("no Drive: %d %+v", code, got)
	}
	rec := w.deleteTeam(w.owner(), w.sales, "")
	if rec.Code != http.StatusOK || !w.deleted(w.sales) {
		t.Errorf("no Drive: deleting a team works as before: %d %s", rec.Code, rec.Body.String())
	}
}

// DELETE /teams/:id hands the folder to the manager without folderTo, and to
// folderTo when given, inside the transaction that deletes the team; what
// Drive does afterwards runs once the delete is committed.
func TestDeletingATeamHandsItsFolderOverInTheSameTransaction(t *testing.T) {
	w := newHandoverWorld(t, true)

	rec := w.deleteTeam(w.owner(), w.sales, "")
	if rec.Code != http.StatusOK || !w.deleted(w.sales) {
		t.Fatalf("delete Sales: %d %s", rec.Code, rec.Body.String())
	}
	calls := w.folders.callsMade()
	if len(calls) != 1 || calls[0] != (handoverCall{org: w.org.ID, actor: w.org.OwnerID, team: w.sales, receiver: w.mia}) {
		t.Errorf("one hand-over to Mia, by the owner: %+v", calls)
	}
	if afters := w.folders.aftersRun(); len(afters) != 1 || !afters[0] {
		t.Errorf("what Drive does afterwards runs once, after the commit: %v", afters)
	}

	support := testsupport.SeedTeam(t, w.pool, w.org, "Support", &w.mia, nil, w.ann)
	rec = w.deleteTeam(w.owner(), support, w.rex.String())
	if rec.Code != http.StatusOK || !w.deleted(support) {
		t.Fatalf("delete Support to Rex: %d %s", rec.Code, rec.Body.String())
	}
	if calls := w.folders.callsMade(); len(calls) != 2 || calls[1].receiver != w.rex || calls[1].team != support {
		t.Errorf("folderTo chooses the receiver: %+v", calls)
	}

	// The person deleting may name themselves.
	lone := testsupport.SeedTeam(t, w.pool, w.org, "Lone", nil, nil)
	if rec := w.deleteTeam(w.owner(), lone, w.org.OwnerID.String()); rec.Code != http.StatusOK {
		t.Errorf("folderTo the person deleting: %d %s", rec.Code, rec.Body.String())
	}
	// Without a manager and without folderTo, the person deleting receives.
	empty := testsupport.SeedTeam(t, w.pool, w.org, "Empty", nil, nil)
	if rec := w.deleteTeam(w.owner(), empty, ""); rec.Code != http.StatusOK {
		t.Fatalf("delete Empty: %d %s", rec.Code, rec.Body.String())
	}
	if calls := w.folders.callsMade(); len(calls) != 4 || calls[3].receiver != w.org.OwnerID {
		t.Errorf("no manager: the person deleting receives: %+v", calls)
	}

	// A member without teams.manage cannot delete a team at all.
	other := testsupport.SeedTeam(t, w.pool, w.org, "Other", &w.ann, nil)
	if rec := w.deleteTeam(w.as(w.ann, "member"), other, ""); rec.Code != http.StatusForbidden || w.deleted(other) {
		t.Errorf("a member deletes a team: want 403, got %d", rec.Code)
	}
	if calls := w.folders.callsMade(); len(calls) != 4 {
		t.Errorf("a refused delete hands nothing over: %+v", calls)
	}
}

// TF-13: folderTo must be an active member of the organization; otherwise the
// answer is 400 and nothing changes, Drive not even asked.
func TestTF13FolderToMustBeAnActiveMemberOfTheOrganization(t *testing.T) {
	w := newHandoverWorld(t, true)
	gone := testsupport.SeedUser(t, w.pool, w.org, "gone-"+uuid.NewString()[:6]+"@example.test", "member")
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, gone)
	other := testsupport.SeedOrg(t, w.pool)

	for _, bad := range []struct{ what, to string }{
		{"a deactivated member", gone.String()},
		{"a member of another organization", other.OwnerID.String()},
		{"nobody", uuid.NewString()},
		{"not an id", "rex"},
	} {
		rec := w.deleteTeam(w.owner(), w.sales, bad.to)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("TF-13: folderTo %s: want 400, got %d: %s", bad.what, rec.Code, rec.Body.String())
		}
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body.Error != badReceiver {
			t.Errorf("TF-13: folderTo %s: got %q, want %q", bad.what, body.Error, badReceiver)
		}
		if w.deleted(w.sales) {
			t.Fatalf("TF-13: folderTo %s: the team is not deleted", bad.what)
		}
	}
	if calls := w.folders.callsMade(); len(calls) != 0 {
		t.Errorf("TF-13: Drive is not asked to hand anything over: %+v", calls)
	}
}

// TF-13: a hand-over forced to fail leaves the team and its folder as they
// were: the team is not deleted, its sub-teams stay under it, and whatever the
// hand-over wrote before failing is rolled back.
func TestTF13AHandoverThatFailsLeavesTheTeamAsItWas(t *testing.T) {
	w := newHandoverWorld(t, true)
	w.folders.fail = errors.New("forced: the hand-over broke half way")
	east := testsupport.SeedTeam(t, w.pool, w.org, "Sales East", nil, &w.sales, w.rex)

	rec := w.deleteTeam(w.owner(), w.sales, w.rex.String())
	if rec.Code < 500 {
		t.Errorf("TF-13: a failed hand-over is a server error: %d %s", rec.Code, rec.Body.String())
	}
	if w.deleted(w.sales) {
		t.Fatal("TF-13: the team is not deleted")
	}
	var description string
	var parent *uuid.UUID
	if err := w.pool.QueryRow(context.Background(), `SELECT COALESCE(description, '') FROM teams WHERE id = $1`, w.sales).Scan(&description); err != nil {
		t.Fatalf("read team: %v", err)
	}
	if description == "touched by a hand-over" {
		t.Error("TF-13: what the hand-over wrote is rolled back with the delete")
	}
	if err := w.pool.QueryRow(context.Background(), `SELECT parent_id FROM teams WHERE id = $1`, east).Scan(&parent); err != nil {
		t.Fatalf("read sub-team: %v", err)
	}
	if parent == nil || *parent != w.sales {
		t.Errorf("TF-13: the sub-team is still under Sales: %v", parent)
	}
	if afters := w.folders.aftersRun(); len(afters) != 0 {
		t.Errorf("TF-13: nothing runs after a failed hand-over: %v", afters)
	}

	// Once Drive works again, the same delete goes through.
	w.folders.fail = nil
	if rec := w.deleteTeam(w.owner(), w.sales, w.rex.String()); rec.Code != http.StatusOK || !w.deleted(w.sales) {
		t.Errorf("TF-13: the delete goes through afterwards: %d %s", rec.Code, rec.Body.String())
	}
}
