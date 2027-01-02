package leave

import (
	"context"
	"net/http"
	"testing"
)

// The leave request beside Activity (the revamp's Side5Inbox board) says
// "Casual leave · 9 of 12 left after this", and lists who else is away on
// those days: only people whose leave the approver may see anyway.
func TestARequestSaysTheAllowanceAndWhoElseIsAwayThen(t *testing.T) {
	e := newEnv(t)
	casual := e.leaveType(t, "Casual", f(12), 0, "2026-01-01")
	e.joined(t, e.ann, "2024-03-01")
	l := e.add(t, e.ann, "member", map[string]any{"typeId": casual.ID.String(), "startsOn": "2026-12-01", "endsOn": "2026-12-03"})

	ctx := context.Background()
	// Bob, on Ann's team, is away on the 2nd; Cat, whose leave Mia does not
	// see, on the 1st; Bob again, in January, which does not overlap.
	typ := casual.ID.String()
	bobAway := e.add(t, e.bob, "member", map[string]any{"typeId": typ, "startsOn": "2026-12-02", "endsOn": "2026-12-02"})
	e.add(t, e.cat, "member", map[string]any{"typeId": typ, "startsOn": "2026-12-01", "endsOn": "2026-12-01"})
	e.add(t, e.bob, "member", map[string]any{"typeId": typ, "startsOn": "2027-01-11", "endsOn": "2027-01-12"})
	if _, err := e.pool.Exec(ctx, `UPDATE leave_periods SET status = 'approved' WHERE user_id <> $1`, e.ann); err != nil {
		t.Fatal(err)
	}

	w := do(t, e.as(e.mgr, "manager"), http.MethodGet, "/api/leave/requests", nil)
	want(t, w, http.StatusOK)
	got := decode[struct {
		Pending []Request `json:"pending"`
	}](t, w).Pending
	if len(got) != 1 || got[0].ID != l.ID {
		t.Fatalf("pending %+v", got)
	}
	r := got[0]
	if r.Allowance == nil || *r.Allowance != 12 {
		t.Errorf("the type's yearly allowance, got %v", r.Allowance)
	}
	if len(r.Overlaps) != 1 || r.Overlaps[0].UserID != e.bob || r.Overlaps[0].UserName != "Bob Baker" ||
		r.Overlaps[0].ID != bobAway.ID || r.Overlaps[0].StartsOn != "2026-12-02" {
		t.Errorf("overlaps %+v, want Bob's one day", r.Overlaps)
	}

	// Activity's row prints the dates and the type without opening it.
	var start, end, typeName string
	if err := e.pool.QueryRow(ctx, `SELECT data->>'startsOn', data->>'endsOn', data->>'typeName' FROM notifications
		WHERE type = 'leave.asked' AND user_id = $1 AND data->>'leaveId' = $2`, e.mgr, l.ID.String()).Scan(&start, &end, &typeName); err != nil ||
		start != "2026-12-01" || end != "2026-12-03" || typeName != "Casual" {
		t.Errorf("the manager's Activity item says %q to %q, %q (%v)", start, end, typeName, err)
	}
}
