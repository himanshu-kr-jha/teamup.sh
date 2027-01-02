package tasks

// Undo after deleting a task: deleting only marks the task deleted, Undo
// brings it back with its comments, labels, watchers and history, and a job
// deletes for good what has been deleted longer than the retention period.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

func restoreTaskRoute(t *testing.T, r http.Handler, id string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tasks/"+id+"/restore", nil))
	return w
}

func TestUndoBringsBackADeletedTaskWithItsCommentsAndHistory(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	task := createTask(t, svc, org, "Keep me")
	if _, err := svc.AddComment(ctx, org.ID, task.ID, org.OwnerID, "first thoughts", nil); err != nil {
		t.Fatalf("comment: %v", err)
	}
	if _, err := svc.UpdateTask(ctx, org.ID, task.ID, org.OwnerID, map[string]interface{}{"priority": "high"}, true); err != nil {
		t.Fatalf("update: %v", err)
	}
	before, err := svc.GetActivities(ctx, org.ID, task.ID)
	if err != nil {
		t.Fatalf("activities: %v", err)
	}

	if err := svc.DeleteTask(ctx, org.ID, task.ID, org.OwnerID, false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := svc.RestoreTask(ctx, org.ID, task.ID, org.OwnerID, false); err != nil {
		t.Fatalf("restore: %v", err)
	}

	back, err := svc.GetTask(ctx, org.ID, task.ID)
	if err != nil {
		t.Fatalf("the restored task does not load: %v", err)
	}
	if back.Priority != "high" || back.Title != "Keep me" {
		t.Errorf("restored task changed: %+v", back)
	}
	comments, err := svc.ListComments(ctx, org.ID, task.ID)
	if err != nil || len(comments) != 1 || comments[0].Content != "first thoughts" {
		t.Errorf("comments after restore: %+v %v", comments, err)
	}
	after, err := svc.GetActivities(ctx, org.ID, task.ID)
	if err != nil {
		t.Fatalf("activities: %v", err)
	}
	if len(after) < len(before) {
		t.Errorf("history lost: %d entries before, %d after", len(before), len(after))
	}
	list, _ := svc.ListTasks(ctx, org.ID, Filters{})
	if len(list) != 1 {
		t.Errorf("the restored task is not on the board: %+v", list)
	}
}

func TestUndoIsOnlyForADeletedTaskOfTheCallersOrganization(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedOrg(t, pool)
	task := createTask(t, svc, org, "Alive")

	if err := svc.RestoreTask(ctx, org.ID, task.ID, org.OwnerID, true); !apperrors.IsCode(err, apperrors.CodeNotFound) {
		t.Errorf("restoring a task that is not deleted: want not found, got %v", err)
	}
	if err := svc.DeleteTask(ctx, org.ID, task.ID, org.OwnerID, false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := svc.RestoreTask(ctx, other.ID, task.ID, other.OwnerID, true); !apperrors.IsCode(err, apperrors.CodeNotFound) {
		t.Errorf("another organization's admin restored a task: %v", err)
	}
	if _, err := svc.GetTask(ctx, org.ID, task.ID); err == nil {
		t.Error("the task came back through another organization")
	}
}

func TestUndoIsForWhoeverMayDeleteTheTask(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	stranger := testsupport.SeedUser(t, pool, org, "stranger@example.test", "member")
	task := createTask(t, svc, org, "Owner's")
	if err := svc.DeleteTask(ctx, org.ID, task.ID, org.OwnerID, false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	err := svc.RestoreTask(ctx, org.ID, task.ID, stranger, false)
	if !apperrors.IsCode(err, apperrors.CodeForbidden) {
		t.Errorf("somebody who may not delete the task restored it: %v", err)
	}
}

func TestRestoreRouteAnswersTheTaskAndHidesOtherOrganizations(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	task := createTask(t, svc, org, "Routed")
	r := asOwner(t, svc, org)
	if w := deleteTask(t, r, task.ID.String()); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}

	elsewhere := testsupport.SeedOrg(t, pool)
	theirs := asUser(t, svc, elsewhere.ID, elsewhere.OwnerID, "owner")
	if w := restoreTaskRoute(t, theirs, task.ID.String()); w.Code != http.StatusNotFound {
		t.Errorf("another organization: want 404, got %d", w.Code)
	}

	w := restoreTaskRoute(t, r, task.ID.String())
	if w.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	if _, err := svc.GetTask(context.Background(), org.ID, task.ID); err != nil {
		t.Errorf("not restored: %v", err)
	}
}

func TestPurgeDeletesForGoodOnlyTasksDeletedLongerThanTheRetention(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	old := createTask(t, svc, org, "Long gone")
	recent := createTask(t, svc, org, "Just deleted")
	alive := createTask(t, svc, org, "Alive")
	if _, err := svc.AddComment(ctx, org.ID, old.ID, org.OwnerID, "goes with it", nil); err != nil {
		t.Fatalf("comment: %v", err)
	}
	for _, id := range []string{old.ID.String(), recent.ID.String()} {
		if _, err := pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() - interval '31 days' WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}

	n, err := svc.PurgeDeletedTasks(ctx, time.Now().Add(-DeletedTaskRetention))
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if n < 1 {
		t.Errorf("purged %d", n)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ANY($1)`,
		[]string{old.ID.String(), recent.ID.String(), alive.ID.String()}).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 2 {
		t.Errorf("want the recently deleted and the live task left, got %d rows", left)
	}
	var comments int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM task_comments WHERE task_id = $1`, old.ID).Scan(&comments)
	if comments != 0 {
		t.Errorf("the purged task's comments stayed: %d", comments)
	}
	if err := svc.RestoreTask(ctx, org.ID, recent.ID, org.OwnerID, false); err != nil {
		t.Errorf("a task inside the retention can still be restored: %v", err)
	}
}
