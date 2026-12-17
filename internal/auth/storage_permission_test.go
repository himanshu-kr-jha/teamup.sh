package auth

// The new permission for Drive stage 1. Written before the build, from
// .scratch/drive/spec.md ("internal/auth/permissions.go gains PermStorage")
// and Q-21, Q-24.

import (
	"slices"
	"testing"
)

func TestQ24StorageManageIsOnTheRolesScreen(t *testing.T) {
	if PermStorage != "storage.manage" {
		t.Fatalf("PermStorage is storage.manage, got %q", PermStorage)
	}
	if !IsPermission(PermStorage) {
		t.Fatalf("Q-24: a custom role can be given storage.manage on the Roles screen")
	}
	i := slices.IndexFunc(Catalog, func(p Permission) bool { return p.Key == PermStorage })
	p := Catalog[i]
	if p.Area != "Organization" || p.Label != "Manage storage" {
		t.Errorf("in the Organization area, labelled Manage storage: %+v", p)
	}
	want := "How much each person and the organization may store, everybody's usage, the size of every team folder, and changing the organization folder."
	if p.Description != want {
		t.Errorf("the description:\n got %q\nwant %q", p.Description, want)
	}
	// With the other organization permissions, right after Manage all teams.
	if i == 0 || Catalog[i-1].Key != PermTeams {
		t.Errorf("listed after %s, got after %s", PermTeams, Catalog[max(i-1, 0)].Key)
	}
}

func TestQ24AdminsHoldStorageManageAndMembersDoNot(t *testing.T) {
	for _, d := range DefaultRolePermissions() {
		has := slices.Contains(d.Permissions, PermStorage) || slices.Contains(d.Permissions, Every)
		switch d.Name {
		case "owner", "admin":
			if !has {
				t.Errorf("Q-24: %s holds storage.manage: %v", d.Name, d.Permissions)
			}
		default:
			if has {
				t.Errorf("Q-24: %s does not hold storage.manage: %v", d.Name, d.Permissions)
			}
		}
	}
	for role, want := range map[string]bool{"owner": true, "admin": true, "manager": false, "member": false} {
		u := &UserContext{Roles: []string{role}}
		if got := u.Can(PermStorage); got != want {
			t.Errorf("Q-21: a session with only the %s role: Can(storage.manage) = %v", role, got)
		}
	}
	if (&UserContext{Roles: []string{"member"}, Permissions: []string{PermMembers}}).Can(PermStorage) {
		t.Errorf("Q-21: members.manage does not imply storage.manage")
	}
}
