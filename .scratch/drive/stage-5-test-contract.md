# Drive stage 5: the test contract

Status: tests written, production code not yet.
Date: 2026-12-19
Spec: `.scratch/drive/spec.md`, section "5. Team folders and the organization folder (stage 5)", criteria TF-1 to TF-17, and FS-1's team folder half from stage 3.

The tests on branch `drive-stage-5` were written from the spec before the build.
Where the spec did not fix a name, a route's shape, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
Everything in the stage 2 and stage 4 contracts still holds, except where this file widens it (who may see an item, `GET /drive/spaces`, the Item JSON).
Stage 7 (leaver hand-over) reuses the names marked **Shared with stage 7** below, so keep them as they are.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/team_world_test.go` | The stage 5 fixture on top of `share_world_test.go`: the Teams routes of `internal/org` and the storage routes of `internal/quota` mounted beside Drive's, with Drive wired into `internal/org`; spaces, hand-over, audit and storage helpers |
| `internal/drive/teams_test.go` | Team folders and the organization folder while the team lives: TF-1 to TF-7, TF-9, FS-1's team half (`TestFS1SearchFindsItInATeamFolderYouAreOn`), migration 0072 |
| `internal/drive/team_handover_test.go` | Deleting a team with the real Drive: the folder-handover route, TF-8, TF-13, TF-14, TF-15, a taken hand-over name |
| `internal/org/team_folder_handover_test.go` | The Teams routes with a stand-in Drive: the default receiver, `folderTo` checks, the hand-over inside the delete's transaction, a hand-over forced to fail (TF-13), the route without Drive wired |
| `web/e2e/meetings.y-drive-teams.spec.ts` | UI: TF-10, TF-11, TF-12, TF-16, TF-17 |

Test support: stage 5 adds no table, only a column, so `internal/testsupport/db.go` is unchanged.

## How the Go tests run

As in stages 2 and 4: the test Postgres, a real MinIO, the real `files` and `quota` services, and Drive's routes behind a stand-in session.
`newTeamWorld` is `newShareWorld` plus `orgs := org.NewService(pool)`, `orgs.SetTeamFolders(driveService)`, and a router (`everything`) that mounts `files.RegisterRoutes`, `drive.RegisterRoutes`, `org.RegisterRoutes` and `quota.RegisterRoutes` on `/api`.
The session carries `org_id`, `user_id`, `user_roles` and, when given, `user_permissions`.
Olivia Owner has `["*"]`; Hal Admin has `storage.manage` and `members.manage` but not `teams.manage`; Ann, Bob and Cy are members with no permissions.
Team membership and managers are changed with SQL on `team_members` and `teams.manager_id`, so Drive must read both on every request and cache neither.
The organization's name in the Go world is `Test Org`.

## internal/org

```go
// Drive's side of deleting a team. *drive.Service satisfies it.
type TeamFolders interface {
    // What the team's folder holds: its files, trash included, and their bytes.
    // It makes nothing: a team whose folder was never made answers 0, 0.
    TeamFolderContents(ctx context.Context, orgID, teamID uuid.UUID) (fileCount int, bytes int64, err error)
    // Hands the team's folder to receiverID inside tx, the transaction that
    // deletes the team. The answered function (nil allowed) runs once the
    // transaction has committed, and never when it rolls back: Drive tells the
    // receiver there.
    HandOverTeamFolder(ctx context.Context, tx pgx.Tx, orgID, actorID, teamID, receiverID uuid.UUID) (func(context.Context), error)
}
func (s *Service) SetTeamFolders(f TeamFolders)
```

- cmd/teamup wires it with `orgService.SetTeamFolders(driveService)`.
- Without it wired, `GET /teams/:id/folder-handover` answers `fileCount` 0 and `bytes` 0, and `DELETE /teams/:id` works as it does today.
- The tests' stand-in embeds `TeamFolders`, so a method added to the interface compiles but panics if a delete calls it; add any such method to the stand-in in `internal/org/team_folder_handover_test.go` too.
- `pgx` is `github.com/jackc/pgx/v5`.
- The existing `Service.DeleteTeam(ctx, orgID, teamID)` is called by several existing tests; keep it compiling (for example as a delete with no hand-over) or change those tests with it.

### GET /api/teams/:id/folder-handover

- Needs `teams.manage`, as `DELETE /teams/:id` does: 403 `{"error": "your role does not allow this"}` without it.
- 404 for a team that does not exist, is deleted, or is in another organization.
- 200 `{"defaultReceiverId": "uuid", "fileCount": 3, "bytes": 350}`; more fields are allowed.
- `defaultReceiverId` is the team's manager when the manager is an active member of the organization (`is_active` and no `deleted_at`), otherwise the caller.
- `fileCount` and `bytes` count every file in the team folder's tree, trash included, and nothing else.
- Asking makes no root and moves nothing.

### DELETE /api/teams/:id?folderTo=<userId>

- Without `folderTo` the receiver is the default receiver above.
- `folderTo` must be the id of an active member of the caller's organization; the caller may name themselves, and a member who was never on the team is fine.
- Anything else (a deactivated member, a member of another organization, an id nobody has, something that is not an id) is 400 with exactly `Choose an active member of your organization to receive the team's folder.`, checked before anything changes: the team is not deleted, and `HandOverTeamFolder` is not called.
- The hand-over runs inside the transaction that deletes the team and grafts its sub-teams; if it fails, the whole transaction rolls back, the answer is a 5xx, and the team, its sub-teams and its folder are as they were (TF-13).
- The answer on success stays 200 `{"message": "deleted"}`; more fields are allowed.
- Without `teams.manage` it stays 403, and nothing is handed over.

## internal/drive

```go
func (s *Service) TeamFolderContents(ctx context.Context, orgID, teamID uuid.UUID) (int, int64, error)
func (s *Service) HandOverTeamFolder(ctx context.Context, tx pgx.Tx, orgID, actorID, teamID, receiverID uuid.UUID) (func(context.Context), error)
```

The test file asserts `var _ org.TeamFolders = (*Service)(nil)`, so `internal/drive` must not be imported by `internal/org`.

### Who may do what, widened

A person's space role now also comes from team folders and the organization folder:

- Team folder: a direct member of the team (`team_members`) or its manager (`teams.manager_id`), the team not deleted, is an editor of everything in the team's space.
- Nobody else gets anything from the team folder's space: not members of a sub-team, not members or the manager of a parent team, not the organization's owner, not holders of `storage.manage`.
- Somebody who stops being a member or the manager loses the role on their next request (TF-4, TF-6).
- Organization folder: every active member of the organization is a viewer of everything in it.
- A holder of `storage.manage` (read from the session, `auth.GetUserFromContext(c).Can(auth.PermStorage)`, so `"*"` counts) is an editor of everything in the organization folder.
- Grants and link access work in team and organization folders as in stage 4, and the owner of an item is still its owner wherever it is.
- So a person who uploaded a file into a team folder still opens it as its owner after leaving the team or after the team is deleted (TF-4, TF-8).

Status codes are as stage 4 has them: 404 for anything the caller cannot see, 403 on a changing route for somebody who can see it but may not change it.
A viewer of the organization folder gets 403 uploading, making a folder, renaming, trashing and changing sharing there (TF-5).
An editor who does not own a file gets 403 deleting it forever (TF-2).
Moving an item one does not own out of a team folder is 403 with `Only the owner of <name> can move it out of <team name>.`, for example `Only the owner of plan v2.txt can move it out of Sales.` (TF-2).

### Roots

- A team folder's root is made the first time it is listed by `GET /drive/spaces`, once even for calls at the same moment (the unique index `drive_root_team` decides).
- Its row has `space_kind` `team`, `space_team_id` the team, `parent_id` NULL, `owner_id` NULL, and `name` the team's name.
- A team root and the organization root, like My files' root, answer 400 to a rename through Drive, a move, a trash, and `PUT /sharing` with `linkAccess: "viewer"` (TF-9).
- Renaming the team (`PATCH /api/teams/:id`) renames its folder's root at once: `GET /drive/spaces`, `folder.name`, `path[0].name` and search paths show the new name (TF-7); how (a hook from `internal/org`, or reading the team's name) is the builder's choice, as long as `TeamFolders` keeps the two methods above or the stand-in is updated.
- The organization root is named after the organization (`Test Org` in the Go tests) and made when first listed, as stage 2 already does.

### GET /drive/spaces

```json
{"myFiles": "uuid", "teams": [{"teamId": "uuid", "name": "Sales", "rootId": "uuid"}], "organization": "uuid"}
```

- `teams` lists every team, not deleted, of which the caller is a direct member or the manager, by name ignoring case; `[]`, never `null`, when there is none.
- Not a sub-team of a team the caller is on, and not a team the caller is on only through a sub-team.
- `name` is the team's current name; `rootId` is the same on every call and for every member.

### GET /drive/folders/:id of a team root

- `folder.name` and `path[0].name` are the team's name; `path` is `[{"id": root, "name": "Sales"}]` at the root.
- `role` is `editor` for a member or the manager.

### Search

`GET /drive/search` finds items in the team folders of every team the caller is a direct member of or manages, with `path` starting at the team's root (`[{"id": root, "name": "Sales"}, ...]`), and nothing in any other team's folder (FS-1).

### Item, widened

```json
{ ...the stage 4 Item..., "handedOverFromTeam": {"id": "uuid", "name": "Sales"} | null }
```

- `handedOverFromTeam` is set on every item of a handed-over tree, the hand-over folder itself included, with the team's name at the time of the hand-over (the team row is soft-deleted, so its name is still there).
- It is `null` on everything else, and once the team's row is really deleted (the column is cleared).

## Migration 0072

`migrations/0072_drive_team_handover.up.sql` and `.down.sql`:

```sql
ALTER TABLE drive_items ADD COLUMN handed_over_from_team UUID REFERENCES teams(id) ON DELETE SET NULL;
```

`TestMigration0072HoldsTheRules` leans on: one file of that name, a down file beside it, the column a nullable `uuid`, a foreign key to `teams` (an id of no team is refused), and `ON DELETE SET NULL` (deleting the team's row keeps the item and clears the column).
The down migration drops the column; the generic `TestEveryDownMigrationStepsBackCleanly` in `cmd/teamup` covers it.

## The hand-over

`HandOverTeamFolder(ctx, tx, org, actor, team, receiver)`:

- When the team's folder holds no file (trash included), or was never made, it deletes the team's whole tree (its root and any empty folders under it) and makes nothing anywhere: no folder, no audit row, no notification (TF-14).
- Otherwise it moves the whole tree, trash included, into the receiver's My files, in `tx`:
  - The team root keeps its id and becomes a folder whose parent is the receiver's My files root, named `<team name> (team folder)`.
  - If that name is taken there (ignoring case, among items not in the trash), it is `<team name> (team folder) (2)`, then `(3)`, the number always at the very end of the name.
  - Every item of the tree gets `space_kind` `personal`, `space_user_id` the receiver, `space_team_id` NULL and `handed_over_from_team` the team.
  - Every folder of the tree, the hand-over folder included, becomes owned by the receiver (`owner_id`), so the former members who made them stop seeing them; files keep their `owner_id`, so nobody's usage changes.
  - Trashed items stay trashed with the same `trashed_at`, `trashed_by` and `trash_root_id`.
  - Grants and link access on every item stay as they were.
  - Object keys do not change and no bytes are copied.
- It writes one audit row, through `internal/audit` in `tx` (**Shared with stage 7**: the same `audit.Write`):
  - `action` `drive.team_folder_handed_over`, `user_id` the actor, `resource_type` `team`, `resource_id` the team;
  - `new_value` `{"teamId": "uuid", "teamName": "Sales", "receiverId": "uuid", "folderId": "uuid", "fileCount": 3, "bytes": 350}`, where `folderId` is the hand-over folder (the old root) and the counts are the files moved, trash included.
- The function it answers sends the receiver one notification through Drive's `Notifier` after the commit (**Shared with stage 7**: the kind):
  - `kind` `drive.handover`;
  - `title` `The Sales team's folder is now in your Drive, in the folder Sales (team folder).`, with a straight apostrophe, naming the folder as it is finally called (`... in the folder Sales (team folder) (2).` when numbered);
  - `data` `{"itemId": "<hand-over folder id>", "itemKind": "folder"}`;
  - `body` is not tested.
- Nobody else is notified.
- When the receiver is the person deleting the team, the tests do not check whether they are notified.
- The web's notification bell opens a `drive.handover` notification at `/drive/folder/<itemId>`, as it opens `drive.shared`.

What the former members see afterwards (TF-8):

- The deleted team is no longer in their `GET /drive/spaces`.
- The hand-over folder, its folders, and files they do not own are 404 for them, unless a grant or link access reaches them.
- Files they own still open for them, as their owner.

What the receiver sees: the hand-over folder with `role` `owner`, the files in it with `role` `editor` (as for anything somebody else owns in their My files), and they can rename and share the hand-over folder.

## internal/quota

`GET /api/storage/teams`: each team's `teamFolderBytes` is the sum of `size_bytes` of the files in that team's space, trash included; a sub-team's folder counts only for the sub-team, and a handed-over folder counts for nobody's team (TF-6).

## UI: test ids, labels and words

People in the e2e spec are made per test by `newPerson`, named `<First> Teams<tag>`, and teams by the organization's owner through `POST /teams` and `POST /teams/:id/members`, named `<Word> <tag>`, so every name is unique.
Every test deletes its teams at the end with `DELETE /teams/:id?folderTo=<one of its own people>`.
No e2e spec may put anything in the organization folder's root: TF-12 needs it empty.

Drive sections (`navigation` "Drive sections"):

- After the stage 4 links, when the person is on or runs at least one team, a `heading` named `Team folders`, then one `link` per team of `GET /drive/spaces`, named exactly the team's name, to `/drive/folder/<rootId>`.
- With no team, no `Team folders` heading and no team links.
- Always a `link` named exactly `Organization` to `/drive/folder/<organization root id>`.
- The open team folder's or organization folder's link has `aria-current="page"` when its root is open.
- On a laptop the heading is visible.
- On a phone (375 by 812) the heading may be visually hidden but stays in the accessibility tree; every team link and `Organization` can be scrolled wholly into view inside the screen's width (a row that scrolls sideways inside itself is fine, marked as `layoutProblems` expects with `overflow-x-auto` or `data-scroll-x`), the page never scrolls sideways, and `layoutProblems` finds nothing.

Folders:

- A team root's page has the `h1` of the team's name, and the organization root's the organization's name.
- An empty team folder's `drive-empty` says `Nothing in <team name>'s folder yet. Everybody on the team can add files here.` (a straight or a typographic apostrophe both pass).
- Its editors see `Upload` and the upload input, as in any folder they edit.
- The organization folder, for a viewer: no `Upload`, `New folder` or `Upload folder` button, no `input[type="file"][aria-label="Upload files"]`, no `drive-upload-fab` on a phone, and, when empty, `drive-empty` saying exactly `Nothing here yet. Files your organization shares with everybody appear here.`.
- The organization folder's empty state for an editor is not tested.
- A folder whose `handedOverFromTeam` is set shows `data-testid="drive-origin"` with exactly `From the <team name> team folder` on its page (TF-16).
- A team root the person cannot see shows the stage 4 not-found page (`drive-not-found`), naming nothing in it (TF-17).

The delete-team dialog in `AdminPage.tsx` (the existing `dialog` named `Delete <team>?`, opened by the button `Delete the team <team>`, confirmed by `Delete team`, closed by `Cancel`):

- It asks `GET /teams/:id/folder-handover` when it opens.
- When `fileCount` is above 0: a native `select` (role `combobox`) whose accessible name is `Give the team's folder to` (straight or typographic apostrophe), one `option` per active member with `value` the member's id and text exactly their name, selected at `defaultReceiverId`.
- Beside it `data-testid="team-folder-summary"` with exactly `<n> files, <size>` (`1 file, <size>` for one), the size as `formatBytes` writes it, for example `2 files, 3 KB`.
- When `fileCount` is 0: neither the select nor the summary.
- `Delete team` sends `DELETE /teams/:id?folderTo=<the chosen id>` (or no `folderTo` when there is no picker).
- On a phone (375 by 812), light and dark, the select and `Delete team` can each be scrolled wholly into view inside the screen's width, nothing scrolls sideways, and `layoutProblems` finds nothing.

Organization, Storage (TF-17): each `data-testid="storage-team"` row shows the team folder's size (`formatBytes(teamFolderBytes)`) and holds no `link` and no `button`.

Screenshots go to `test-results/drive-teams-*.png`: `sections-desktop-light`, `team-empty-desktop-light`, `sections-phone-light`, `team-empty-phone-light`, `no-teams-desktop-light`, `teammate-sees-desktop-light`, `org-viewer-desktop-light`, `org-viewer-phone-dark`, `dialog-phone-dark`, `dialog-phone-light`, `dialog-desktop-dark`, `handed-over-desktop-dark`, `storage-team-size-desktop-light`.
The only console error the spec forgives on purpose is the 404 of TF-17's not-found page (`status of 404`).

## Decided here by the tests (the spec left these open)

- The `TeamFolders` interface, with the hand-over run inside the team delete's transaction and the notification after the commit.
- `GET /drive/spaces` lists the teams the person runs as well as the teams they are on, since the manager is an editor (TF-4) and needs a way in.
- A manager who is deactivated is not a default receiver; the person deleting is.
- `folderTo` naming an id nobody has, or something that is not an id, is 400 with the same words as a deactivated member.
- "Empty" means no file in the tree, trash included: a team folder holding only empty folders is removed with them, and the dialog shows no picker for it.
- An empty or never-made folder's hand-over writes no audit row and sends no notification.
- The team root keeps its id when it becomes the hand-over folder, so links to it keep working too.
- Every folder of a handed-over tree becomes the receiver's, so former members stop seeing folders they made; files keep their owners, who still open them as owners.
- A taken hand-over name is numbered at the very end (`Sales (team folder) (2)`), not before an extension.
- `teamFolderBytes` counts the team folder's trash.
- The notification kind is `drive.handover`, meant to be reused by stage 7's leaver hand-over.
- The audit row's `new_value` keys above, and `resource_type` `team`.
- The item field `handedOverFromTeam` as `{id, name}`; stage 7 is expected to add `handedOverFrom` as `{id, name}` for a person in the same way.
- The receiver picker is a native `select`, as simple on a phone as on a laptop.
- The UI shows where a handed-over folder came from with `drive-origin` on the folder's page.

## Criteria only partly testable in stage 5

- TF-13's "a hand-over forced to fail" is tested in `internal/org` with a stand-in Drive that writes inside the transaction and then fails; the real Drive's hand-over is tested to succeed in `internal/drive`.
- TF-16 checks the dialog's default choice and confirms it; choosing another member is TF-13's backend half, and stage 7's HO-16 tests choosing another member in the browser.
- TF-17 uses the organization's owner as the administrator, who holds `storage.manage` through `"*"` and is on none of the test's teams.
- What's new should gain a Drive entry for team folders; no test asks for its words.
