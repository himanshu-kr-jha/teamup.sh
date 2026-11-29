package leave

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// The fixture's clock is Monday 16 November 2026. Mia manages Ann and Bob on
// Backend; Cat is on Sales, which has no manager.

func (e *env) asWith(user uuid.UUID, perms ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", e.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", perms)
		c.Next()
	})
	RegisterRoutes(api, e.svc)
	return r
}

func f(v float64) *float64 { return &v }

// leaveType makes a type as the owner, made on the date given.
func (e *env) leaveType(t *testing.T, name string, days *float64, carry float64, made string) Type {
	t.Helper()
	w := do(t, e.as(e.org.OwnerID, "owner"), http.MethodPost, "/api/leave/types",
		map[string]any{"name": name, "daysPerYear": days, "carryOverMax": carry})
	want(t, w, http.StatusCreated)
	typ := decode[Type](t, w)
	if _, err := e.pool.Exec(context.Background(), `UPDATE leave_types SET created_at = $2::date WHERE id = $1`, typ.ID, made); err != nil {
		t.Fatal(err)
	}
	return typ
}

func (e *env) joined(t *testing.T, user uuid.UUID, on string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET created_at = $2::date WHERE id = $1`, user, on); err != nil {
		t.Fatal(err)
	}
}

func (e *env) balance(t *testing.T, as uuid.UUID, role string, user uuid.UUID, typ uuid.UUID) Balance {
	t.Helper()
	w := do(t, e.as(as, role), http.MethodGet, "/api/leave/balance?userId="+user.String(), nil)
	want(t, w, http.StatusOK)
	for _, b := range decode[struct {
		Balances []Balance `json:"balances"`
	}](t, w).Balances {
		if b.TypeID == typ {
			return b
		}
	}
	t.Fatalf("no balance for type %s", typ)
	return Balance{}
}

func (e *env) quote(t *testing.T, as uuid.UUID, body map[string]any) Quote {
	t.Helper()
	w := do(t, e.as(as, "member"), http.MethodPost, "/api/leave/quote", body)
	want(t, w, http.StatusOK)
	return decode[Quote](t, w)
}

func approxEq(a, b float64) bool { return a-b < 0.001 && b-a < 0.001 }

func left(b Balance) float64 {
	if b.Left == nil {
		return -999
	}
	return *b.Left
}

// ── allowances ────────────────────────────────────────────────────────────

func TestDaysAreEarnedMonthlyFromJoiningOrFromTheTypeWhicheverIsLater(t *testing.T) {
	e := newEnv(t)
	casual := e.leaveType(t, "Casual", f(12), 0, "2025-06-01")
	sick := e.leaveType(t, "Sick", f(6), 0, "2026-04-20")
	unpaid := e.leaveType(t, "Unpaid", nil, 0, "2025-01-01")
	e.joined(t, e.ann, "2024-03-01")
	e.joined(t, e.bob, "2026-06-25")

	// January to November, credited on the 1st: 11 of Casual's 12.
	if b := e.balance(t, e.ann, "member", e.ann, casual.ID); !approxEq(b.Earned, 11) || !approxEq(left(b), 11) {
		t.Errorf("Ann earns a day a month all year, got %+v", b)
	}
	// Bob joined in June, which counts in full: June to November.
	if b := e.balance(t, e.bob, "member", e.bob, casual.ID); !approxEq(b.Earned, 6) {
		t.Errorf("Bob earns from the month he joined, got %+v", b)
	}
	// Sick was made in April: April to November at half a day a month.
	if b := e.balance(t, e.ann, "member", e.ann, sick.ID); !approxEq(b.Earned, 4) {
		t.Errorf("a type made mid-year earns from its month, got %+v", b)
	}
	if b := e.balance(t, e.ann, "member", e.ann, unpaid.ID); b.Left != nil || b.DaysPerYear != nil {
		t.Errorf("no limit counts nothing, got %+v", b)
	}

	// Her manager reads it; a colleague does not.
	e.balance(t, e.mgr, "manager", e.ann, casual.ID)
	want(t, do(t, e.as(e.cat, "member"), http.MethodGet, "/api/leave/balance?userId="+e.ann.String(), nil), http.StatusNotFound)
}

func TestUnusedDaysCarryOverUpToTheCapAndOtherwiseLapse(t *testing.T) {
	e := newEnv(t)
	casual := e.leaveType(t, "Casual", f(12), 5, "2025-01-01")
	earned := e.leaveType(t, "Earned", f(12), 0, "2025-01-01")
	e.joined(t, e.ann, "2024-03-01")
	// Two days of each last year, approved by her manager: 10 unused of each.
	e.add(t, e.mgr, "manager", map[string]any{"userId": e.ann.String(), "startsOn": "2025-11-03", "endsOn": "2025-11-04", "typeId": casual.ID.String()})
	e.add(t, e.mgr, "manager", map[string]any{"userId": e.ann.String(), "startsOn": "2025-11-05", "endsOn": "2025-11-06", "typeId": earned.ID.String()})
	b := e.balance(t, e.ann, "member", e.ann, casual.ID)
	if !approxEq(b.Carried, 5) || !approxEq(left(b), 16) {
		t.Errorf("10 unused, 5 carried, 11 earned: 16 left, got %+v", b)
	}
	if b := e.balance(t, e.ann, "member", e.ann, earned.ID); !approxEq(b.Carried, 0) || !approxEq(left(b), 11) {
		t.Errorf("a cap of 0 lapses on 31 December, got %+v", b)
	}
}

func TestAdjustmentsAndOwnRatesAreKeptWithWhoMadeThem(t *testing.T) {
	e := newEnv(t)
	casual := e.leaveType(t, "Casual", f(12), 0, "2026-01-01")
	e.joined(t, e.ann, "2024-03-01")
	hr := e.person(t, "Hana Hr", "member")
	asHR := e.asWith(hr, "leave.approve")

	want(t, do(t, asHR, http.MethodPost, "/api/leave/allowances/adjust",
		map[string]any{"userId": e.ann.String(), "typeId": casual.ID.String(), "days": 3, "reason": "Opening balance"}), http.StatusNoContent)
	want(t, do(t, asHR, http.MethodPost, "/api/leave/allowances/adjust",
		map[string]any{"userId": e.ann.String(), "typeId": casual.ID.String(), "days": -1, "reason": "Correction"}), http.StatusNoContent)
	want(t, do(t, asHR, http.MethodPost, "/api/leave/allowances/adjust",
		map[string]any{"userId": e.ann.String(), "typeId": casual.ID.String(), "days": 2}), http.StatusBadRequest)
	if b := e.balance(t, e.ann, "member", e.ann, casual.ID); !approxEq(b.Adjustments, 2) || !approxEq(left(b), 13) {
		t.Errorf("11 earned and 2 adjusted, got %+v", b)
	}

	// Her own 18 a year: a day and a half a month.
	want(t, do(t, asHR, http.MethodPost, "/api/leave/allowances/rate",
		map[string]any{"userId": e.ann.String(), "typeId": casual.ID.String(), "days": 18}), http.StatusNoContent)
	if b := e.balance(t, e.ann, "member", e.ann, casual.ID); !b.Own || !approxEq(b.Earned, 16.5) {
		t.Errorf("her own rate, got %+v", b)
	}

	// Neither a manager nor a member keeps allowances.
	for _, r := range []*gin.Engine{e.as(e.mgr, "manager"), e.as(e.ann, "member")} {
		want(t, do(t, r, http.MethodPost, "/api/leave/allowances/adjust",
			map[string]any{"userId": e.ann.String(), "typeId": casual.ID.String(), "days": 30, "reason": "Please"}), http.StatusForbidden)
	}

	w := do(t, e.as(e.ann, "member"), http.MethodGet, "/api/leave/allowances", nil)
	want(t, w, http.StatusOK)
	changes := decode[struct {
		Changes []AllowanceChange `json:"changes"`
	}](t, w).Changes
	if len(changes) != 3 || changes[0].Kind != "rate" || changes[2].Reason != "Opening balance" || changes[2].Actor == nil || changes[2].Actor.ID != hr {
		t.Errorf("every change, newest first, with who made it, got %+v", changes)
	}
}

func TestOnlyWorkingDaysCountAndNeverAHoliday(t *testing.T) {
	e := newEnv(t)
	casual := e.leaveType(t, "Casual", f(12), 0, "2026-01-01")
	q := func(body map[string]any) float64 {
		body["typeId"] = casual.ID.String()
		return e.quote(t, e.ann, body).Days
	}
	// Friday 20 to Tuesday 24 November: the weekend does not count.
	if got := q(map[string]any{"startsOn": "2026-11-20", "endsOn": "2026-11-24"}); got != 3 {
		t.Errorf("Friday, Monday and Tuesday, got %v", got)
	}
	if _, err := e.svc.AddHoliday(context.Background(), e.org.ID, e.org.OwnerID, "2026-11-23", "Founders' day"); err != nil {
		t.Fatal(err)
	}
	if got := q(map[string]any{"startsOn": "2026-11-20", "endsOn": "2026-11-24"}); got != 2 {
		t.Errorf("and never the holiday, got %v", got)
	}
	if got := q(map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-25", "part": "morning"}); got != 0.5 {
		t.Errorf("half a day is a half, got %v", got)
	}
	// With no return date it counts up to today: Thursday 12 to Monday 16.
	if got := q(map[string]any{"startsOn": "2026-11-12"}); got != 3 {
		t.Errorf("open-ended to today, got %v", got)
	}

	// Saturday made a working day counts it.
	want(t, do(t, e.as(e.ann, "member"), http.MethodPut, "/api/leave/working-days", map[string]any{"days": []int{1, 2, 3, 4, 5, 6}}), http.StatusForbidden)
	want(t, do(t, e.as(e.org.OwnerID, "owner"), http.MethodPut, "/api/leave/working-days", map[string]any{"days": []int{6, 1, 2, 3, 4, 5}}), http.StatusOK)
	if got := q(map[string]any{"startsOn": "2026-11-20", "endsOn": "2026-11-24"}); got != 3 {
		t.Errorf("Friday, Saturday and Tuesday, got %v", got)
	}
	w := do(t, e.as(e.ann, "member"), http.MethodGet, "/api/leave/types", nil)
	want(t, w, http.StatusOK)
	if got := decode[struct {
		WorkingDays []int `json:"workingDays"`
	}](t, w).WorkingDays; len(got) != 6 || got[5] != 6 {
		t.Errorf("everybody reads the working days, in order, got %v", got)
	}
}

func TestAskingBeyondWhatIsLeftGoesThroughFlaggedAndALaterMonthCountsWhatWillBeEarned(t *testing.T) {
	e := newEnv(t)
	sick := e.leaveType(t, "Sick", f(6), 0, "2026-01-01")
	e.joined(t, e.ann, "2024-03-01")
	// 5.5 earned by November. Monday 23 to Monday 30 November is six days.
	q := e.quote(t, e.ann, map[string]any{"typeId": sick.ID.String(), "startsOn": "2026-11-23", "endsOn": "2026-11-30"})
	if q.Days != 6 || q.OverBy != 0.5 || q.Left == nil || *q.Left != -0.5 {
		t.Errorf("over by half a day, got %+v", q)
	}
	// By the end of December all six are earned: Tuesday 1 to Monday 7 December is five.
	q = e.quote(t, e.ann, map[string]any{"typeId": sick.ID.String(), "startsOn": "2026-12-01", "endsOn": "2026-12-07"})
	if q.Days != 5 || q.OverBy != 0 || q.Left == nil || *q.Left != 1 {
		t.Errorf("checked against December's, got %+v", q)
	}

	// It still goes through, flagged for her manager.
	l := e.add(t, e.ann, "member", map[string]any{"typeId": sick.ID.String(), "startsOn": "2026-11-23", "endsOn": "2026-11-30"})
	if l.Status != StatusPending || l.TypeName != "Sick" {
		t.Fatalf("asked for, got %+v", l)
	}
	w := do(t, e.as(e.mgr, "manager"), http.MethodGet, "/api/leave/requests", nil)
	want(t, w, http.StatusOK)
	got := decode[struct {
		Pending []Request `json:"pending"`
	}](t, w).Pending
	if len(got) != 1 || got[0].ID != l.ID || got[0].OverBy != 0.5 || got[0].Days == nil || *got[0].Days != 6 {
		t.Errorf("the manager sees it with the over flag, got %+v", got)
	}
	var body string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT body FROM notifications WHERE type = 'leave.asked' AND user_id = $1`, e.mgr).Scan(&body); err != nil ||
		body != "Sick: Mon 23 Nov 2026 to Mon 30 Nov 2026, 6 days. Over the allowance by 0.5 days" {
		t.Errorf("the manager is told, with the flag, got %q (%v)", body, err)
	}
	// Pending days come off what is left.
	if b := e.balance(t, e.ann, "member", e.ann, sick.ID); b.Pending != 6 || left(b) != -0.5 {
		t.Errorf("six pending, got %+v", b)
	}
}

func TestOnceThereAreTypesLeaveNeedsOneAndOldLeaveKeepsWorking(t *testing.T) {
	e := newEnv(t)
	// Leave from before types: approved, and counted against nothing.
	old := e.add(t, e.mgr, "manager", map[string]any{"userId": e.ann.String(), "startsOn": "2026-11-02", "endsOn": "2026-11-03"})
	if old.Status != StatusApproved || old.TypeID != nil {
		t.Fatalf("got %+v", old)
	}
	casual := e.leaveType(t, "Casual", f(12), 0, "2026-01-01")
	want(t, do(t, e.as(e.ann, "member"), http.MethodPost, "/api/leave", map[string]any{"startsOn": "2026-12-01"}), http.StatusBadRequest)
	// Changing the old record keeps it as it was.
	w := do(t, e.as(e.mgr, "manager"), http.MethodPatch, "/api/leave/"+old.ID.String(), map[string]any{"startsOn": "2026-11-02", "endsOn": "2026-11-04"})
	want(t, w, http.StatusOK)
	if got := decode[Leave](t, w); got.TypeID != nil || got.Status != StatusApproved {
		t.Errorf("still untyped and approved, got %+v", got)
	}
	if b := e.balance(t, e.ann, "member", e.ann, casual.ID); b.Used != 0 {
		t.Errorf("old leave counts against nothing, got %+v", b)
	}
	// An archived type can no longer be picked.
	want(t, do(t, e.as(e.org.OwnerID, "owner"), http.MethodPatch, "/api/leave/types/"+casual.ID.String(),
		map[string]any{"name": "Casual", "daysPerYear": 12, "archived": true}), http.StatusOK)
	want(t, do(t, e.as(e.ann, "member"), http.MethodPost, "/api/leave", map[string]any{"startsOn": "2026-12-01", "typeId": casual.ID.String()}), http.StatusBadRequest)
	// Only an administrator keeps types.
	want(t, do(t, e.as(e.mgr, "manager"), http.MethodPost, "/api/leave/types", map[string]any{"name": "Study"}), http.StatusForbidden)
}

// ── who approves ──────────────────────────────────────────────────────────

func TestTheManagerApprovesNotAColleagueAndNobodyTheirOwn(t *testing.T) {
	e := newEnv(t)
	l := e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-26"})
	if l.Status != StatusPending {
		t.Fatalf("her own leave is asked for, got %+v", l)
	}
	path := "/api/leave/" + l.ID.String()
	want(t, do(t, e.as(e.bob, "member"), http.MethodPost, path+"/approve", nil), http.StatusNotFound)
	want(t, do(t, e.as(e.ann, "member"), http.MethodPost, path+"/approve", nil), http.StatusForbidden)
	w := do(t, e.as(e.mgr, "manager"), http.MethodPost, path+"/approve", map[string]any{"note": "Enjoy"})
	want(t, w, http.StatusOK)
	got := decode[Leave](t, w)
	if got.Status != StatusApproved || got.DecidedBy == nil || got.DecidedBy.ID != e.mgr || got.DecisionNote != "Enjoy" {
		t.Errorf("approved by Mia, got %+v", got)
	}
	want(t, do(t, e.as(e.mgr, "manager"), http.MethodPost, path+"/reject", nil), http.StatusConflict)
	var title string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT title FROM notifications WHERE type = 'leave.decided' AND user_id = $1`, e.ann).Scan(&title); err != nil || title != "Mia Manager approved your leave" {
		t.Errorf("Ann is told, got %q (%v)", title, err)
	}
}

func TestSomebodyWithApproveLeaveCoversPeopleWithNoManager(t *testing.T) {
	e := newEnv(t)
	hr := e.person(t, "Hana Hr", "member")
	role := uuid.New()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, org_id, name, permissions) VALUES ($1, $2, 'HR', '["leave.approve"]')`, role, e.org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, hr, role); err != nil {
		t.Fatal(err)
	}
	// Cat's team has no manager: HR and the owner are asked.
	l := e.add(t, e.cat, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-25"})
	var told []uuid.UUID
	rows, _ := e.pool.Query(ctx, `SELECT user_id FROM notifications WHERE type = 'leave.asked' ORDER BY user_id`)
	for rows.Next() {
		var id uuid.UUID
		_ = rows.Scan(&id)
		told = append(told, id)
	}
	rows.Close()
	if len(told) != 2 {
		t.Errorf("HR and the owner are told, got %v", told)
	}
	asHR := e.asWith(hr, "leave.approve")
	w := do(t, asHR, http.MethodGet, "/api/leave/requests/count", nil)
	want(t, w, http.StatusOK)
	if got := decode[struct {
		Pending  int  `json:"pending"`
		Approver bool `json:"approver"`
	}](t, w); got.Pending != 1 || !got.Approver {
		t.Errorf("one waiting for HR, got %+v", got)
	}
	want(t, do(t, asHR, http.MethodPost, "/api/leave/"+l.ID.String()+"/reject", map[string]any{"note": "Busy week"}), http.StatusOK)

	// Ann has a manager, so only Mia is told; HR can still decide it.
	ann := e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-11-27", "endsOn": "2026-11-27"})
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM notifications WHERE type = 'leave.asked' AND data->>'leaveId' = $1`, ann.ID.String()).Scan(&n)
	if n != 1 {
		t.Errorf("her manager alone is told, got %d", n)
	}
	want(t, do(t, asHR, http.MethodPost, "/api/leave/"+ann.ID.String()+"/approve", nil), http.StatusOK)

	// A member with no permission sees no requests.
	w = do(t, e.as(e.bob, "member"), http.MethodGet, "/api/leave/requests/count", nil)
	if got := decode[struct {
		Approver bool `json:"approver"`
	}](t, w); got.Approver {
		t.Error("Bob decides nobody's leave")
	}
}

func TestALoneOwnersLeaveIsApprovedAtOnce(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	e := &env{pool: pool, org: org, svc: NewService(pool, tasks.NewService(pool))}
	e.svc.SetClock(func() time.Time { return now })
	l := e.add(t, org.OwnerID, "owner", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-25"})
	if l.Status != StatusApproved {
		t.Errorf("nobody else could approve it, got %+v", l)
	}
}

func TestARequestMovesThroughItsStatuses(t *testing.T) {
	e := newEnv(t)
	ann, mgr := e.as(e.ann, "member"), e.as(e.mgr, "manager")
	l := e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-26"})
	path := "/api/leave/" + l.ID.String()

	// Changing a pending request keeps it pending; she can withdraw it.
	w := do(t, ann, http.MethodPatch, path, map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-27"})
	want(t, w, http.StatusOK)
	if got := decode[Leave](t, w); got.Status != StatusPending {
		t.Errorf("still asked, got %+v", got)
	}
	want(t, do(t, ann, http.MethodDelete, path+"?today=2026-11-16", nil), http.StatusNoContent)
	if got := e.list(t, e.ann, "member", ""); len(got) != 0 {
		t.Errorf("withdrawn, got %+v", got)
	}
	want(t, do(t, mgr, http.MethodPost, path+"/approve", nil), http.StatusNotFound)

	// Approved, then her own change of dates goes back to asked.
	l = e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-26"})
	path = "/api/leave/" + l.ID.String()
	want(t, do(t, mgr, http.MethodPost, path+"/approve", nil), http.StatusOK)
	w = do(t, ann, http.MethodPatch, path, map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-27"})
	want(t, w, http.StatusOK)
	if got := decode[Leave](t, w); got.Status != StatusPending || got.DecidedBy != nil {
		t.Errorf("asked again, got %+v", got)
	}
	// Her manager's change keeps it approved.
	want(t, do(t, mgr, http.MethodPost, path+"/approve", nil), http.StatusOK)
	w = do(t, mgr, http.MethodPatch, path, map[string]any{"startsOn": "2026-11-24", "endsOn": "2026-11-27"})
	want(t, w, http.StatusOK)
	if got := decode[Leave](t, w); got.Status != StatusApproved {
		t.Errorf("still approved, got %+v", got)
	}
	// Approved leave that has not started can be cancelled; once it has, not.
	e.svc.SetClock(func() time.Time { return time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC) })
	want(t, do(t, ann, http.MethodDelete, path+"?today=2026-11-24", nil), http.StatusConflict)
	e.svc.SetClock(func() time.Time { return now })
	want(t, do(t, ann, http.MethodDelete, path+"?today=2026-11-16", nil), http.StatusNoContent)

	// Turned down, it is listed with the note, cannot be changed, and frees the days.
	l = e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-12-01", "endsOn": "2026-12-01"})
	path = "/api/leave/" + l.ID.String()
	want(t, do(t, mgr, http.MethodPost, path+"/reject", map[string]any{"note": "Release week"}), http.StatusOK)
	got := e.list(t, e.ann, "member", "")
	if len(got) != 1 || got[0].Status != StatusRejected || got[0].DecisionNote != "Release week" {
		t.Errorf("she reads why, got %+v", got)
	}
	want(t, do(t, ann, http.MethodPatch, path, map[string]any{"startsOn": "2026-12-02", "endsOn": "2026-12-02"}), http.StatusConflict)
	e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-12-01", "endsOn": "2026-12-01"})

	// The history says all of it.
	w = do(t, ann, http.MethodGet, path+"/history", nil)
	changes := decode[struct {
		Changes []Change `json:"changes"`
	}](t, w).Changes
	if len(changes) != 2 || changes[0].Action != "asked" || changes[1].Action != "rejected" || changes[1].Note != "Release week" {
		t.Errorf("asked, then turned down with the note, got %+v", changes)
	}
}

func TestAskedLeaveKeepsCallsAwayAndTurnedDownLeaveDoesNot(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	asked := e.add(t, e.ann, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-25"})
	refused := e.add(t, e.bob, "member", map[string]any{"startsOn": "2026-11-25", "endsOn": "2026-11-25"})
	want(t, do(t, e.as(e.mgr, "manager"), http.MethodPost, "/api/leave/"+refused.ID.String()+"/reject", nil), http.StatusOK)

	away, err := OnLeaveAt(ctx, e.pool, e.org.ID, []uuid.UUID{e.ann, e.bob}, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := away[e.ann]; !ok {
		t.Error("Ann asked for the day: she is away")
	}
	if _, ok := away[e.bob]; ok {
		t.Error("Bob's was turned down: he is not")
	}
	book, err := Load(ctx, e.pool, e.org.ID, []uuid.UUID{e.ann, e.bob}, "2026-11-25", "2026-11-25")
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := book.On(e.ann, "2026-11-25", at); !ok || !d.Asked {
		t.Errorf("Ann's day is asked, got %+v %v", d, ok)
	}
	if _, ok := book.On(e.bob, "2026-11-25", at); ok {
		t.Error("Bob's day is an ordinary one")
	}
	if asked.Status != StatusPending {
		t.Errorf("asked, got %s", asked.Status)
	}
}
