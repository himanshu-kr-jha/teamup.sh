package tasks

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/teamup/teamup/internal/testsupport"
)

// The owner's request of 17 November 2026: one list of every task that is
// somebody's, however it is: assigned to them, created by them for somebody
// else, or one they were added to. Each says which, and none is there twice.
func TestAllOfMineHasEveryKindAndSaysWhichEachIs(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	me := testsupport.SeedUser(t, pool, org, "all-of-mine@example.test", "member")
	other := testsupport.SeedUser(t, pool, org, "someone-else@example.test", "member")

	create := func(title string, reporter uuid.UUID, assignee *uuid.UUID) *Task {
		t.Helper()
		task, err := svc.CreateTask(ctx, org.ID, reporter, title, "", "", "", "", nil, assignee, nil, nil, nil, true)
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return task
	}
	assigned := create("Given to me", org.OwnerID, &me)
	raised := create("Raised, not handed out", me, nil)
	handedOut := create("Handed to somebody", me, &other)
	followed := create("Following along", org.OwnerID, &other)
	both := create("Mine and followed", org.OwnerID, &me)
	create("Nothing to do with me", org.OwnerID, &other)
	for _, task := range []*Task{followed, both} {
		if _, err := svc.AddWatcher(ctx, org.ID, task.ID, me, org.OwnerID); err != nil {
			t.Fatalf("add to task: %v", err)
		}
	}

	all, err := svc.ListTasks(ctx, org.ID, Filters{Mine: &me, MineAs: MineAll})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, task := range all {
		if _, twice := got[task.Title]; twice {
			t.Errorf("%q is listed twice", task.Title)
		}
		got[task.Title] = task.Mine
	}
	want := map[string][]string{
		assigned.Title:  {MineIsAssigned},
		raised.Title:    {MineIsAssigned},
		handedOut.Title: {MineIsCreated},
		followed.Title:  {MineIsAdded},
		both.Title:      {MineIsAssigned, MineIsAdded},
	}
	if len(got) != len(want) {
		t.Errorf("want %d tasks, got %v", len(want), got)
	}
	for title, kinds := range want {
		if !slices.Equal(got[title], kinds) {
			t.Errorf("%q: want %v, got %v", title, kinds, got[title])
		}
	}

	// The single kinds still say how, too.
	created, err := svc.ListTasks(ctx, org.ID, Filters{Mine: &me, MineAs: MineCreated})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || !slices.Equal(created[0].Mine, []string{MineIsCreated}) {
		t.Errorf("created by me: %+v", created)
	}
	// Nobody asking for their own gets no marks.
	everything, err := svc.ListTasks(ctx, org.ID, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range everything {
		if task.Mine != nil {
			t.Errorf("%q is marked though nobody asked for their own", task.Title)
		}
	}
}

// "My tasks first on the board" (13 December 2026): the whole board, and a
// manager's team board, say on every card how it is the viewer's, so the
// client can put the viewer's own work on top and colour it.
func TestTheWholeBoardSaysWhichTasksAreTheViewers(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mia := testsupport.SeedUser(t, pool, org, "mia-viewer@example.test", "member")
	alice := testsupport.SeedUser(t, pool, org, "alice-on-mias-team@example.test", "member")
	// Mia manages a team she is also on, with Alice.
	testsupport.SeedTeam(t, pool, org, "mia's team", &mia, nil, mia, alice)

	create := func(title string, reporter uuid.UUID, assignee *uuid.UUID) *Task {
		t.Helper()
		task, err := svc.CreateTask(ctx, org.ID, reporter, title, "", "", "", "", nil, assignee, nil, nil, nil, true)
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return task
	}
	follow := func(task *Task) {
		t.Helper()
		if _, err := svc.AddWatcher(ctx, org.ID, task.ID, mia, org.OwnerID); err != nil {
			t.Fatalf("follow %s: %v", task.Title, err)
		}
	}
	assigned := create("Assigned to Mia", org.OwnerID, &mia)
	raised := create("Raised by Mia, nobody on it", mia, nil)
	followed := create("Mia follows Alice's", org.OwnerID, &alice)
	follow(followed)
	both := create("Mia's and followed", org.OwnerID, &mia)
	follow(both)
	handedOut := create("Mia made it for Alice", mia, &alice)
	unrelated := create("Nothing to do with Mia", org.OwnerID, &alice)

	want := map[string][]string{
		assigned.Title:  {MineIsAssigned},
		raised.Title:    {MineIsAssigned},
		followed.Title:  {MineIsAdded},
		both.Title:      {MineIsAssigned, MineIsAdded},
		handedOut.Title: {MineIsCreated},
		unrelated.Title: nil,
	}
	check := func(t *testing.T, list []Task, expect map[string]bool) {
		t.Helper()
		seen := map[string]int{}
		for _, task := range list {
			seen[task.Title]++
			kinds, known := want[task.Title]
			if !known {
				continue
			}
			if len(kinds) == 0 {
				if len(task.Mine) != 0 {
					t.Errorf("%q is not Mia's, yet carries %v", task.Title, task.Mine)
				}
				continue
			}
			if !slices.Equal(task.Mine, kinds) {
				t.Errorf("%q: want %v, got %v", task.Title, kinds, task.Mine)
			}
		}
		for title, should := range expect {
			switch {
			case should && seen[title] != 1:
				t.Errorf("%q: listed %d times, want once", title, seen[title])
			case !should && seen[title] != 0:
				t.Errorf("%q: listed though it is not on this board", title)
			}
		}
	}

	t.Run("all tasks", func(t *testing.T) {
		list, err := svc.ListTasks(ctx, org.ID, Filters{Viewer: &mia})
		if err != nil {
			t.Fatal(err)
		}
		every := map[string]bool{}
		for title := range want {
			every[title] = true
		}
		check(t, list, every)
	})

	t.Run("team tasks", func(t *testing.T) {
		list, err := svc.ListTasks(ctx, org.ID, Filters{Viewer: &mia, ManagedBy: &mia})
		if err != nil {
			t.Fatal(err)
		}
		// The team board is the work of Mia's team: everything assigned to Mia
		// or Alice. The task nobody is on yet is not team work.
		check(t, list, map[string]bool{
			assigned.Title:  true,
			followed.Title:  true,
			both.Title:      true,
			handedOut.Title: true,
			unrelated.Title: true,
			raised.Title:    false,
		})
	})
}
