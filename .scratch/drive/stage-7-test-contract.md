# Drive stage 7: the test contract

Status: tests written, production code not yet.
Date: 2026-12-19
Spec: `.scratch/drive/spec.md`, section "7. Leaver hand-over (stage 7)", criteria HO-1 to HO-18, and HO-19 added here.

The tests on branch `drive-stage-7` were written from the spec before the build, on top of the stage 5 tests (branch `drive-stage-5`).
Where the spec did not fix a name, a route's shape, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
Everything in the stage 2, 4 and 5 contracts still holds, except where this file widens it (the Item JSON, `DELETE /api/users/:id`).

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/leaver_world_test.go` | The stage 7 fixture on top of `team_world_test.go`: Drive and the quota service wired into `internal/org`'s deactivation; Asha's Drive; hand-over, item and usage helpers |
| `internal/drive/leaver_handover_test.go` | Deactivating with the real Drive: `GET /users/:id/handover`, HO-1 to HO-11, HO-13 to HO-15, a leaver with no Drive files, a file the leaver put in somebody else's folder, migration 0073 |
| `internal/org/leaver_handover_test.go` | The member routes with a stand-in Drive: the default receiver on the org chart, `filesTo` checks, the hand-over inside the deactivation's transaction, a hand-over forced to fail (HO-12), the routes without Drive wired, HO-11, HO-13, HO-15 |
| `web/e2e/meetings.y-drive-handover.spec.ts` | UI: HO-16, HO-17, HO-18, HO-19 |

Test support: stage 7 adds no table, only a column, so `internal/testsupport/db.go` is unchanged.

## Criteria numbering

The spec already numbers HO-14 (audit row and notification) and HO-15 (403) as backend criteria, and HO-16 to HO-18 as UI criteria; the tests keep those numbers.
The one new UI criterion is HO-19: the receiver is told, the notification opens the folder named after the leaver, and the folder (and every folder inside it) says `From <leaver>`; phone and dark.

## How the Go tests run

As in stage 5: the test Postgres, a real MinIO, the real `files` and `quota` services, and the routes behind a stand-in session.
`newLeaverWorld` is `newTeamWorld` plus `orgs.SetLeaverFiles(driveService)` and `orgs.SetStorageUsage(quotaService)`, and calls go through the same router (`everything`) that mounts `files`, `drive`, `org` and `quota` routes on `/api`.
The administrator who deactivates is always the organization's owner (Olivia Owner, permissions `["*"]`), so `MayActOn` never stands in the way.
Ann, Bob, Cy and Mo have no permissions; Hal has `storage.manage` and `members.manage`.
Team membership and managers are set with SQL on `team_members` and `teams.manager_id`.

## internal/org

```go
// Drive's side of deactivating somebody. *drive.Service satisfies it.
type LeaverFiles interface {
    // The Drive files the person owns, wherever they are, trash included,
    // and their bytes. It makes nothing: somebody who never used Drive answers 0, 0.
    LeaverFilesContents(ctx context.Context, orgID, userID uuid.UUID) (fileCount int, bytes int64, err error)
    // Hands the person's Drive to receiverID inside tx, the transaction that
    // deactivates them. The answered function (nil allowed) runs once the
    // transaction has committed, and never when it rolls back: Drive tells the
    // receiver there.
    HandOverLeaverFiles(ctx context.Context, tx pgx.Tx, orgID, actorID, leaverID, receiverID uuid.UUID) (func(context.Context), error)
}
func (s *Service) SetLeaverFiles(f LeaverFiles)

// What each person uses and may use, for the dialog's over-quota warning.
// *quota.Service satisfies it.
type StorageUsage interface {
    People(ctx context.Context, orgID uuid.UUID) (*quota.People, error)
}
func (s *Service) SetStorageUsage(u StorageUsage)
```

- cmd/teamup wires both: `orgService.SetLeaverFiles(driveService)` and `orgService.SetStorageUsage(quotaService)`.
- `internal/org` may import `internal/quota` (quota imports neither org nor drive); `internal/drive` must still not be imported by `internal/org`.
- The tests' stand-in embeds `LeaverFiles`, so a method added to the interface compiles but panics if a deactivation calls it; add any such method to the stand-in in `internal/org/leaver_handover_test.go` too.
- The two interfaces may be one with `TeamFolders` only if both stand-ins (`fakeFolders` and `fakeLeaverFiles`) are changed with it.
- The existing `Service.DeactivateUser(ctx, orgID, userID)` is called by existing tests (`deactivate_sessions_test.go`, `reset_password_test.go`, `org_test.go`); keep it compiling, as a deactivation with no hand-over, or change those tests with it.

### Who receives by default

- The person's nearest manager on the org chart, found as `approvers` in `internal/leave/approvals.go` finds them: from every team, not deleted, the person is a direct member of, up through `parent_id`, the managers at the smallest distance.
- Never the person themself (a team they run is passed over, and the walk goes on up).
- Never a manager who is deactivated (`is_active` false or `deleted_at` set).
- With several at the same distance, the first by name (`Mia Moss` before `Zed Zane`).
- With none, the caller (the administrator asking or deactivating).
- `approvers`' fallback to everybody who approves leave does not apply here; the fallback is the caller.
- The tests do not cover a leaver who administers the organization, for whom `approvers` ignores the chart.

### GET /api/users/:id/handover

- Needs `members.manage`, as `DELETE /users/:id` does: 403 without it (HO-15).
- 404 for somebody who does not exist, is deactivated, or is in another organization.
- 200 with:

```json
{
  "defaultReceiverId": "uuid",
  "fileCount": 4,
  "bytes": 750,
  "receivers": [{"id": "uuid", "name": "Ann Archer", "usedBytes": 40, "quotaBytes": 5368709120}]
}
```

- `fileCount` and `bytes` are what `LeaverFilesContents` answers: the Drive files the person owns anywhere (their My files, team folders, the organization folder, other people's folders), trash included.
- Files somebody else owns inside the person's My files are not counted (they move, but nobody's usage changes).
- `receivers` is every active member of the organization except the person leaving, the caller included, ordered by name ignoring case; `[]`, never `null`.
- `usedBytes` and `quotaBytes` are the member's usage and quota as `quota.People` answers them (`quotaBytes` `null` for no limit).
- Without `SetStorageUsage` wired, `usedBytes` is 0 and `quotaBytes` is `null`; the stand-in tests in `internal/org` check only `id` and `name`.
- Without `SetLeaverFiles` wired, `fileCount` and `bytes` are 0.
- Asking makes no My files root and moves nothing.
- The route does not need `MayActOn`; the tests call it only as the owner and as members without `members.manage`.

### DELETE /api/users/:id?filesTo=<userId>

- Without `filesTo` the receiver is the default receiver above.
- `filesTo` must be the id of an active member of the caller's organization other than the person leaving; the caller may name themselves.
- Anything else (the person leaving, a deactivated member, a member of another organization, an id nobody has, something that is not an id) is 400 with exactly `Choose an active member of your organization, other than the person leaving, to receive their Drive files.`, checked before anything changes: the person stays active, their sessions stay live, and `HandOverLeaverFiles` is not called.
- The existing checks keep their order and words: 403 without `members.manage`, 400 `you cannot deactivate your own account`, then `MayActOn`.
- `HandOverLeaverFiles` is called on every deactivation through the route when Drive is wired, also for somebody with no Drive files; Drive then does nothing.
- The hand-over runs inside the transaction that sets `is_active = false` and `deleted_at` and revokes the refresh tokens; if it fails, the whole transaction rolls back, the answer is a 5xx, the person is active, their sessions are live, and the `OnDeactivated` hooks are not run (HO-12).
- On success the answer stays 200 `{"message": "deactivated"}`, the `OnDeactivated` hooks run once after the commit, and the function `HandOverLeaverFiles` answered runs once after the commit.
- Without Drive wired, deactivating works as it does today.

## internal/drive

```go
func (s *Service) LeaverFilesContents(ctx context.Context, orgID, userID uuid.UUID) (int, int64, error)
func (s *Service) HandOverLeaverFiles(ctx context.Context, tx pgx.Tx, orgID, actorID, leaverID, receiverID uuid.UUID) (func(context.Context), error)
```

The test file asserts `var _ org.LeaverFiles = (*Service)(nil)`.

### The hand-over

`HandOverLeaverFiles(ctx, tx, org, actor, leaver, receiver)`:

- When the leaver owns no Drive file and their My files holds no file (trash included), it makes nothing anywhere: no folder, no audit row, no notification.
- Otherwise, in `tx`:
  - Everything in the leaver's My files (every item below its root, files and folders, in and out of the trash, whoever owns it) moves into one folder in the receiver's My files, keeping its tree.
  - That folder is named the leaver's name (`users.name`), for example `Asha Patel`.
  - If that name is taken in the receiver's My files root (ignoring case, among items not in the trash), it is `Asha Patel (2)`, then `(3)`, the number always at the very end.
  - The folder may be a new row or the leaver's old My files root renamed and moved; the tests do not depend on which, nor on the folder's id.
  - Every item keeps its id, so links to it keep working.
  - Every moved item gets `space_kind` `personal` and `space_user_id` the receiver.
  - Every moved item the leaver owned (files and folders) becomes owned by the receiver; the folder named after the leaver is owned by the receiver.
  - An item somebody else owns inside the leaver's My files moves and keeps its owner, so it still counts against them (HO-7).
  - Trashed items stay trashed with the same `trashed_at`, `trashed_by` and `trash_root_id`, so their days left are the same; a trashed item whose parent was the leaver's root has the folder named after the leaver as its parent, so restoring it puts it there (HO-8).
  - Every Drive item the leaver owns outside their My files (in a team folder, the organization folder, or somebody else's folder), files and folders, stays where it is and becomes owned by the receiver (HO-4).
  - Every item moved or re-owned, and the folder named after the leaver, gets `handed_over_from` = the leaver.
  - Grants to the leaver (`drive_grants.user_id` = the leaver) are deleted (HO-6).
  - Grants the leaver gave stay as they are, `granted_by` included; grants to teams the leaver was on stay; link access stays (HO-5).
  - Object keys do not change and no bytes are copied.
  - The receiver's usage rises by what they now own, even past their quota; nothing is refused or deleted (HO-9).
- It writes one audit row through `internal/audit` in `tx`:
  - `action` `storage.handover`, `user_id` the actor, `resource_type` `user`, `resource_id` the leaver;
  - `new_value` `{"leaverId": "uuid", "leaverName": "Asha Patel", "receiverId": "uuid", "folderId": "uuid", "fileCount": 4, "bytes": 750}`, where `folderId` is the folder named after the leaver and the counts are what `LeaverFilesContents` answered before the move.
- The tests only check `folderId` when the leaver's My files held something; when only files elsewhere were re-owned and no folder was made, `folderId` is `null`.
- The function it answers sends the receiver one notification through Drive's `Notifier` after the commit:
  - `kind` `drive.handover` (the kind stage 5 uses);
  - `title` `Asha Patel's files are now in your Drive, in the folder Asha Patel.`, with a straight apostrophe, naming the folder as it is finally called (`... in the folder Asha Patel (2).` when numbered);
  - `data` `{"itemId": "<folder id>", "itemKind": "folder"}`;
  - `body` is not tested.
- Nobody else is notified, the leaver included.
- When the receiver is the person deactivating, the tests do not check whether they are notified.
- When no folder was made (the leaver's My files held nothing), the notification's words are the builder's choice and not tested.
- The web's notification bell opens a `drive.handover` notification at `/drive/folder/<itemId>`, as stage 5 has it.

### Item, widened

```json
{ ...the stage 5 Item..., "handedOverFrom": {"id": "uuid", "name": "Asha Patel"} | null }
```

- `handedOverFrom` is set on every item whose `handed_over_from` is set, with the leaver's name now (the user row is soft-deleted, so the name is still there).
- It is `null` on everything else, and once the person's row is really deleted (the column is cleared).
- It is in every place an Item is answered: `GET /drive/folders/:id` (`folder` and `items`), `GET /drive/items/:id` (`item`), and the trash.
- `handedOverFromTeam` stays as stage 5 has it; an item has at most one of the two set by these tests.

### What the receiver sees

- The folder named after the leaver with `role` `owner`, `handedOverFrom` the leaver, and `path` `[My files, Asha Patel]` inside it.
- Inside it, folders first then files by name, as stage 2 lists them: what the leaver owned with `role` `owner` and `ownerName` the receiver's name, and somebody else's file with `role` `editor` and its owner's name.
- In a team folder, the leaver's file with `ownerName` the receiver's name; the team's members stay editors of it.
- The leaver's trashed files in the receiver's trash (`GET /drive/trash`), with the same `trashedAt` and `deletesOn`; restoring puts them back into the folder named after the leaver.

## Migration 0073

The spec's stage table says stage 7 needs no migration, but `handed_over_from` needs a column, so stage 7 adds one.
`migrations/0073_drive_leaver_handover.up.sql` and `.down.sql`:

```sql
ALTER TABLE drive_items ADD COLUMN handed_over_from UUID REFERENCES users(id) ON DELETE SET NULL;
```

`TestMigration0073HoldsTheRules` leans on: one file of that name, a down file beside it, the column a nullable `uuid`, a foreign key to `users` (an id of nobody is refused), and `ON DELETE SET NULL` (deleting the person's row keeps the item and clears the column).
The down migration drops the column; the generic `TestEveryDownMigrationStepsBackCleanly` in `cmd/teamup` covers it.
If stage 6 or another stage takes 0073 first, this one takes the next free number, and the test's file name changes with it.

## internal/quota

- No change is asked for.
- After a hand-over the leaver owns no Drive file, so `People`' `formerMembersBytes` is exactly the leaver's conversation files (chat, task and meeting files they sent), which stay where they were sent (HO-10).
- The leaver is no longer in `People`' list.
- A `storage.handover` row has `resource_type` `user`, so it does not show among the Storage tab's changes (`resource_type` `storage`).

## UI: test ids, labels and words

People in the e2e spec are made per test by `newPerson`, named `<First> Leave<tag>`, and teams by the organization's owner through `POST /teams` (with `managerId`) and `POST /teams/:id/members`, named `Handover <tag>`, so every name is unique.
Every test deactivates the people it made at the end with `DELETE /users/:id?filesTo=<one of its own people>` and deletes its team with `DELETE /teams/:id?folderTo=<one of its own people>`.

The deactivate dialog in `AdminPage.tsx` (the existing `dialog` named `Deactivate <name>?`, opened from Organization, Members, `/organization?tab=members`, by the button `Deactivate <name>` after searching the `searchbox` `Search members` for the name, confirmed by `Deactivate`, closed by `Cancel`):

- It asks `GET /users/:id/handover` when it opens.
- When `fileCount` is above 0: a native `select` (role `combobox`) whose accessible name is exactly `Give their Drive files to`, one `option` per entry of `receivers` with `value` the member's id and text exactly their name, selected at `defaultReceiverId`; the leaver is not an option.
- Beside it `data-testid="handover-summary"` with exactly `<n> files, <size>` (`1 file, <size>` for one), the size as `formatBytes` writes it, for example `2 files, 3 KB`.
- When the chosen receiver would then be full, that is `usedBytes + bytes >= quotaBytes` with a `quotaBytes` that is not `null`, `data-testid="handover-over-quota"` says exactly `<receiver name> will then use <formatBytes(usedBytes + bytes)> of their <formatBytes(quotaBytes)>, so they will not be able to upload until they free space or you give them more.` (a straight or a typographic apostrophe both pass, though the sentence has none).
- The warning follows the choice: it appears when a receiver who would be full is chosen and goes when one who would not is chosen.
- Otherwise there is no `handover-over-quota` element.
- `Deactivate` stays enabled with the warning showing.
- When `fileCount` is 0: no select, no summary and no warning.
- `Deactivate` sends `DELETE /users/:id?filesTo=<the chosen id>`, or no `filesTo` at all when there is no picker.
- On a phone (375 by 812), light and dark, the select, `Deactivate` and the warning can each be scrolled wholly into view inside the screen's width, nothing scrolls sideways, and `layoutProblems` finds nothing.
- After confirming, the dialog closes and the member is no longer listed.

The words "his" and "her" of the spec's example sentence are "their" and "they", since TeamUp does not know anybody's pronouns.

Drive:

- The folder named after the leaver is a `drive-row` with `data-name` the leaver's name and a `link` named exactly that name.
- A folder whose `handedOverFrom` is set shows `data-testid="drive-origin"` with exactly `From <leaver name>` on its page, as stage 5's `From the <team name> team folder` does; this stands for the spec's "details panel", which Drive does not have.
- The notification bell lists `<leaver name>'s files are now in your Drive, in the folder <folder name>.` (a straight or a typographic apostrophe), and clicking it opens `/drive/folder/<folder id>`.
- On a phone in the dark, the handed-over folder's page shows `drive-origin` inside the screen's width, nothing scrolls sideways, and `layoutProblems` finds nothing.

Screenshots go to `test-results/drive-handover-*.png`: `dialog-phone-dark`, `dialog-phone-light`, `dialog-desktop-dark`, `handed-over-desktop-dark`, `over-quota-desktop-light`, `over-quota-phone-dark`, `no-files-desktop-light`, `notification-desktop-light`, `handed-over-phone-dark`.
No console error is forgiven on purpose.

## Decided here by the tests (the spec left these open)

- The `LeaverFiles` and `StorageUsage` interfaces, with the hand-over run inside the deactivation's transaction and the notification after the commit.
- `receivers` carries each member's `usedBytes` and `quotaBytes`, so the dialog can warn for whichever member is chosen without a second request and without `storage.manage`.
- `fileCount` and `bytes` count the files the leaver owns anywhere, trash included, which is exactly what the receiver's usage rises by; somebody else's file in the leaver's My files moves but is not counted.
- Folders the leaver made outside their My files are re-owned too, like their files, so no folder is left owned by somebody who has left.
- The folder named after the leaver and everything moved or re-owned are marked with `handed_over_from`, so `drive-origin` shows on the folder and on every folder inside it.
- `handed_over_from` needs migration 0073, which the spec's stage table did not foresee.
- `filesTo` naming an id nobody has, or something that is not an id, is 400 with the same words as a deactivated member.
- The default receiver skips a deactivated manager and a team the leaver runs themself, and falls back to the caller, not to leave approvers.
- A leaver with no Drive file at all hands over nothing: no folder, no audit row, no notification.
- A taken folder name is numbered at the very end (`Asha Patel (2)`).
- The audit row's `resource_type` is `user` and its `new_value` keys are as above.
- The warning is shown when the receiver would be full (at or over 100%), since that is when they cannot upload.
- The receiver picker is a native `select`, as stage 5's is.

## Criteria only partly testable in stage 7

- HO-12's "forced in the test" is tested in `internal/org` with a stand-in Drive that writes inside the transaction and then fails; the real Drive's hand-over is tested to succeed in `internal/drive`.
- HO-16 checks the default choice on a phone and on a laptop, then chooses another member in the browser and confirms, as stage 5's contract asked.
- HO-14's notification is checked in Go; HO-19 checks the browser opens it.
- What's new should gain a Drive entry for the hand-over; no test asks for its words.
