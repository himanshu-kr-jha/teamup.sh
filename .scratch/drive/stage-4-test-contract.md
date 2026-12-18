# Drive stage 4: the test contract

Status: tests written, production code not yet.
Date: 2026-12-18
Spec: `.scratch/drive/spec.md`, section "4. Sharing (stage 4)", criteria SH-1 to SH-20.

The tests on branch `drive-stage-4` were written from the spec before the build.
Where the spec did not fix a name, a route's shape, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
What the spec already fixes (the route table, migration 0071's SQL, the role table, the not-found and empty-state words) is repeated only where the tests lean on a detail of it.
Everything in `.scratch/drive/stage-2-test-contract.md` still holds, except where this file widens it (who may see an item, the `shared` field, the path of a folder seen through a grant).

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/share_world_test.go` | The stage 4 fixture on top of `world_test.go`: a recording notifier, teams, sharing and Shared with me as the browser asks for them |
| `internal/drive/sharing_test.go` | Viewers and editors, who owns and pays, grants through folders, moving out, viewers and inherited grants on `PUT /sharing`, My files' root, malformed requests, migration 0071: SH-1 to SH-6, SH-8, SH-12, SH-14 |
| `internal/drive/share_access_test.go` | Team grants, link access, other organizations and no session, who may be given access, notifications, Shared with me: SH-7, SH-9 to SH-11, SH-13, SH-15 |
| `web/e2e/meetings.y-drive-share.spec.ts` | UI with two or three people: SH-16 to SH-20 |

Test support changed with these:

- `internal/testsupport/db.go`: `drive_grants` is added to `tablesToClean`, so every package's tests fail until migration 0071 makes the table.

## How the Go tests run

As in stage 2: the test Postgres, a real MinIO through `TEAMUP_TEST_MINIO_ENDPOINT`, the real `files` and `quota` services, and Drive's routes mounted with `files.RegisterRoutes` under `/api` behind a stand-in session.
`newShareWorld` is `newWorld` plus `svc.SetNotifier(n)` with a notifier that records every call.
Team membership is changed with SQL on `team_members`, as the Teams screen's routes do, so Drive must read membership on every request and keep no cache of it.
Ann Archer, Bob Baker, Cy Cooper and Hal Admin (holding `storage.manage`) are the world's people; the organization's owner is Olivia Owner.

### Stage 3 and SH-1's zip

SH-1 says a viewer can download the folder as a zip, and the zip route (`GET /api/drive/items/:id/zip`) is stage 3's, built in parallel on another branch.
CI fails any run in which a test skipped, so this half is not a `t.Skip`.
It is the subtest `TestSH1AViewerCanSeeAndDownloadButNotChangeAnything/zip_download_(stage_3)`: it asks for the folder's zip as its owner first, and while gin answers its own `404 page not found` (the route is not mounted) it only logs that stage 3 is not merged and passes.
Once stage 3 is on the branch, the owner's zip must answer 200 and the viewer's must answer 200 with a body starting `PK`.
So stage 4 can merge before or after stage 3 without a change to the tests.
Stage 3 was brought up to date with stage 4 before it merged, so on that branch the guard is gone: the subtest always asks for both zips and requires 200 and a body starting `PK` for the owner and the viewer.

## internal/drive

```go
// The notification Drive sends when it shares an item with a person; the same
// interface every other service takes, satisfied by *notifications.Service.
type Notifier interface {
    Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}
func (s *Service) SetNotifier(n Notifier)
```

- cmd/teamup wires it with `driveService.SetNotifier(notificationsService)`.
- Without a notifier wired, sharing still works and nobody is told.
- `Notify` is called before `PUT /sharing` answers, so a test may look right after the request.
- A failure to notify is logged and does not fail the share.

## Migration 0071

`migrations/0071_drive_grants.up.sql` and `.down.sql`, with the spec's `drive_grants` table and indexes as written.
`TestMigration0071HoldsTheRules` leans on: one grant per person per item and one per team per item; a grant names a person or a team, never both or neither; a role is `viewer` or `editor`; a grant goes when its item, its person or its team is deleted (`ON DELETE CASCADE`).
The generic `TestEveryDownMigrationStepsBackCleanly` in `cmd/teamup` covers the down migration; it must drop the table and its indexes.

## Who may do what

A person's role on an item is the highest of: owner (they own it), their space role (My files: the space's person is editor of everything in it), a grant on the item or on any folder above it to them or to a team they are a direct member of, and link access "viewer" on the item or any folder above it.
A team grant reaches the team's direct members only: not the members of a sub-team, and not the team's manager unless they are a member (SH-7).
A grant to a deleted team (`teams.deleted_at` set) gives nobody anything.
A grant to a person who is no longer active gives them nothing; their requests are refused anyway.

Status codes:

- An item the caller cannot see at all is 404, whatever the route and whatever the reason, as in stage 2.
- An item the caller can see but may not change is 403 on every changing route: `POST /drive/uploads` into it, `POST /drive/folders` into it, `PATCH /drive/items/:id`, `POST /drive/items/move` (the item, or into a folder the caller only views), `POST /drive/items/trash`, `PUT /drive/items/:id/sharing`, `POST /drive/items/delete-forever` (SH-1, SH-9, SH-12).
- Delete forever by an editor who is not the owner is 403 (SH-2), and nothing is removed.
- Restore stays as stage 2 has it: the owner or the person who trashed it.
- Moving an item into another space by somebody who does not own it, or a folder holding a file they do not own, is 403 with `Only the owner of <name> can move it out of <space>.`, where `<name>` is the item's current name (for a folder, the name of the first file inside it the caller does not own is also acceptable to the tests, which check the message only for a single file).
- `<space>` for a My files space is `<person's name>'s My files`, for example `Only the owner of plan v2.pdf can move it out of Ann Archer's My files.` (SH-2).
- Moving an item one owns out of somebody else's shared folder into one's own My files is allowed (SH-2).
- A file uploaded into a shared folder is owned by the uploader, counts against the uploader, and is checked against the uploader's quota (SH-3).
- Moving never changes `owner_id` (SH-4, SH-5).

## Item, as stage 2 has it, widened

- `role` is the caller's role on that item: `owner`, `editor` or `viewer`.
- The owner of a space sees `editor` on a file somebody else owns in it (SH-3).
- `shared` is true when the item has at least one grant of its own or its own `linkAccess` is `viewer`; it is false for an item that is only inside a shared folder.
- `linkAccess` is the item's own link access.
- `GET /drive/folders/:id` for somebody who reaches the folder through a grant or link access answers `path` starting at the highest folder above (or the folder itself) the caller can see, never at a root they cannot see: for Bob on Ann's shared folder `Shared`, `path` is `[{"id": <Shared>, "name": "Shared"}]` (SH-1).
- `role` on `GET /drive/folders/:id` is the caller's role on that folder; each of `items` carries the caller's role on it.
- `GET /drive/items/:id` answers `{"item": Item, "path": [...]}` to anybody who can see the item, with the same path rule.

## The sharing routes

`GET /api/drive/items/:id/sharing`, for any viewer, 200:

```json
{
  "owner": {"id": "uuid", "name": "Ann Archer"},
  "linkAccess": "none" | "viewer",
  "grants": [
    {
      "id": "uuid",
      "user": {"id": "uuid", "name": "Bob Baker"} | null,
      "team": {"id": "uuid", "name": "Sales"} | null,
      "role": "viewer" | "editor",
      "inherited": false,
      "fromFolder": null | {"id": "uuid", "name": "Plans"}
    }
  ]
}
```

- `grants` lists the item's own grants (`inherited: false`, `fromFolder: null`) and every grant on a folder above it (`inherited: true`, `fromFolder` that folder, nearest first).
- An inherited grant's `id` is the folder's grant row id.
- `owner` is the item's owner; for a folder in My files it is the space's person.
- The owner is never listed in `grants`.

`PUT /api/drive/items/:id/sharing`, for an editor or the owner:

```json
{"grants": [{"userId": "uuid", "role": "viewer"}, {"teamId": "uuid", "role": "editor"}], "linkAccess": "none" | "viewer"}
```

- It replaces the item's own grants with these and sets its own link access, in one transaction; it never touches a folder's grants (SH-12).
- It answers 200 with the same shape as `GET /sharing`, after the change.
- `linkAccess` is required.
- Answers 400 and saves nothing (no grant, no link change, no notification) when: `linkAccess` is missing or not `none` or `viewer` (so `editor` is 400); a grant has no `role` or a role other than `viewer` or `editor`; a grant names both `userId` and `teamId`, or neither; a person does not exist, is in another organization, or is not active; a team does not exist, is in another organization, or is deleted (SH-11).
- One bad grant refuses the whole request, the good grants beside it included (SH-11).
- A grant to the item's owner is dropped without an error, and no row is written for it (SH-13).
- The same person or team twice in one request is one grant with the higher of the roles.
- On My files' root, any grant or `linkAccess: "viewer"` is 400 (SH-14); `linkAccess: "none"` with no grants is allowed and changes nothing.
- On a team or organization root (stage 5) link access is 400, as the spec says.
- 403 for a viewer, 404 for somebody who cannot see the item, 401 without a session.

`GET /api/drive/shared`, for any member, 200:

```json
{"items": [ Item + {"sharedByName": "Ann Archer", "sharedAt": "time"} ]}
```

- It lists items with a grant on the item itself to the caller or to a team the caller is a direct member of, that the caller does not own, that are not in the trash.
- An item inside a shared folder is not listed on its own, only the folder (SH-15).
- An item reachable only through link access is not listed (SH-9).
- Each item is listed once; with a person grant and a team grant, `role` is the caller's role and `sharedAt` and `sharedByName` come from the newest of those grants.
- `sharedAt` is the grant's `created_at`, and `sharedByName` the name of its `granted_by`.
- Newest `sharedAt` first.
- A restored item is listed again (its grants stayed while it was in the trash).
- A member of another organization gets their own (empty) list, never somebody else's item.

## Notifications

- Sharing an item with a person who had no grant of their own on it sends them one notification through `Notifier.Notify`.
- `kind` is `drive.shared`.
- `title` is `<sharer's name> shared <item name> with you`, for example `Ann Archer shared Plans with you`; the sharer is whoever saved the sharing, owner or editor.
- `data` carries `itemId` (the item's id as a string) and `itemKind` (`folder` or `file`).
- `body` is not tested; `Viewer` or `Editor`, or a sentence about the role, is suggested.
- Saving again with the person still granted, or changing only their role, sends nothing new.
- A team grant sends nothing to anybody (SH-13).
- A refused request sends nothing (SH-11).
- The web's notification bell opens a `drive.shared` notification at `/drive/folder/<itemId>` for a folder and `/drive/f/<itemId>` for a file.

## UI: test ids, labels and words

People in the e2e spec are made per test by `newPerson`, named `<First> Share<tag>` with a tag nobody else has, so the picker finds exactly one.
Grants are set through `PUT /drive/items/:id/sharing` where a test is not about the dialog.

Opening the dialog:

- The `More actions for <name>` menu of a row gains a `menuitem` `Share`, for an owner or editor of the item only; a viewer's menu has no `Share` (SH-17).
- It opens a `dialog` named `Share <name>`.

The sharing dialog:

- `data-testid="share-owner"` holds the owner's name and the word `Owner`.
- A `combobox` named `Add people or teams` searches active members and teams of the organization; each match is an `option` whose accessible name starts with the person's or team's name.
- Choosing an option adds a row `data-testid="share-row"` with `data-name` the person's or team's name, as a `Viewer` by default.
- Each row has a native `select` named `Role for <name>` with options `Viewer` (value `viewer`) and `Editor` (value `editor`), and a button `Remove <name>`.
- An inherited row has `data-inherited="true"`, says `from <folder name>`, its `Role for <name>` select is disabled, and it has no `Remove` button.
- A `switch` named `Anyone in <organization name> with the link can view`, with `aria-checked` showing whether link access is on.
- A button `Copy link` copies `<origin>/drive/folder/<id>` for a folder or `<origin>/drive/f/<id>` for a file, and shows `Link copied.`; it saves nothing.
- A button `Save` sends `PUT /sharing` with the rows and the switch, and closes the dialog when it succeeds.
- A button `Cancel` closes it without saving.
- On a phone (375 by 812) the dialog is a full-screen sheet: its box covers the whole screen, the picker, the switch, `Copy link`, `Save` and `Cancel` can each be scrolled wholly into view inside the screen's width, nothing scrolls sideways, and `layoutProblems` finds nothing, with the picker's suggestions open too (SH-20).

Lists:

- A row of an item whose `shared` is true holds `data-testid="shared-icon"` with `aria-label="Shared"`; a row of an item not shared has none.

Shared with me:

- `navigation` "Drive sections" gains a link `Shared with me` to `/drive/shared`, `aria-current="page"` there.
- The page's `h1` is `Shared with me`.
- Each item is a `data-testid="drive-row"` as in a folder, holding the sharer's name and the caller's role as `Viewer` or `Editor`; a folder's name is a `link` to it.
- With nothing shared, `data-testid="drive-empty"` says `Nothing has been shared with you yet.`.

A folder seen as a viewer (SH-17, SH-19):

- No `Upload` or `New folder` button, no `input[type="file"][aria-label="Upload files"]`, and on a phone no `drive-upload-fab`.
- A file's menu has `Download` and none of `Rename`, `Move`, `Move to trash`, `Share`; a folder's menu, if it has one, has none of them either.
- The `selection-bar` has `Download` and neither `Move` nor `Move to trash`.
- F2 opens no rename dialog and Delete moves nothing to the trash.
- An empty folder's `drive-empty` says `This folder is empty.`.

Not found:

- `/drive/folder/:id` and `/drive/f/:id` for an item the person cannot see show `data-testid="drive-not-found"` with exactly `This file does not exist, or you do not have access to it. Ask the person who sent you the link.`, and nothing on the page names the item, what is in it, or its owner.
- The page's 404 from the API is the only console error the e2e spec forgives on purpose (`status of 404`).
- Opening a Drive address signed out goes to `/login?next=...`, and signing in comes back to that address (SH-18), as every other page already does.

Screenshots go to `test-results/drive-share-*.png`: `dialog-desktop-light`, `notification`, `shared-with-me-desktop-light`, `shared-with-me-empty-dark`, `viewer-desktop-light`, `viewer-phone-dark`, `link-copied`, `not-found`, `link-read-only`, `dialog-phone-light`, `dialog-phone-dark`, `picker-phone-light`, `picker-phone-dark`.

## Decided here by the tests (the spec left these open)

- The JSON shapes of `GET /sharing`, `PUT /sharing` and `GET /shared` above, including `user` and `team` as `{id, name}` objects and `fromFolder` as `{id, name}`.
- `linkAccess` is required on `PUT /sharing`, so a request cannot clear it by leaving it out.
- The same person twice in one request is merged to the higher role rather than refused.
- A role change for somebody already granted sends no notification; only a new grant to a person does.
- The owner's move refusal names a My files space as `<name>'s My files`.
- A viewer's path starts at the highest folder they can see.
- `shared` is about the item's own grants and link access, not what it inherits.
- Shared with me lists each item once.
- Sharing is saved with a `Save` button, not on each change in the dialog.

## Criteria only partly testable in stage 4

- SH-1's zip half waits for stage 3, as described above, and is fully checked once stage 3 is merged.
- SH-5 says "a folder shared with a team"; team folders are stage 5, so the test uses a folder in Ann's My files shared with a team.
- SH-10's unsigned redirect is a browser matter; the Go test checks 401 for every sharing route without a session, and SH-18 checks the sign-in round trip in the browser.
- SH-7's "next request" is tested by changing `team_members` directly between requests; that the Teams screen's routes write the same rows is already covered by `internal/org`.
- What's new should gain a Drive entry for sharing, as every stage has one; no test asks for its words.
