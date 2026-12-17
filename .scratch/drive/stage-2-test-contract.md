# Drive stage 2: the test contract

Status: tests written, production code not yet.
Date: 2026-12-17
Spec: `.scratch/drive/spec.md`, section "2. My files (stage 2)", criteria MF-1 to MF-35.

The tests on branch `drive-stage-2` were written from the spec before the build.
Where the spec did not fix a name, a route, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
What the spec already fixes (the route table, migration 0070's SQL, the clash and depth sentences, the empty-state words) is repeated only where the tests lean on a detail of it.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/names_test.go` | Name rules and numbered names as pure functions, the stage's constants: MF-6, MF-7 |
| `internal/drive/world_test.go` | The fixture: test Postgres, real MinIO, real `files` and `quota` services, Drive and generic file routes mounted together |
| `internal/drive/myfiles_test.go` | Spaces, folders, uploads (one PUT and in parts), listing, names, depth, moves, roots, throwing an upload away, migration 0070: MF-1 to MF-4, MF-6 to MF-10, MF-24 |
| `internal/drive/access_test.go` | 404 for everybody else, other organizations, no session, deactivated people, links, the item page, trashed items, uploads into a folder since lost: MF-11 to MF-14, MF-23, MF-25 |
| `internal/drive/quota_test.go` | Drive uploads against the quota and the organization's total, trash counting: MF-15 to MF-17 |
| `internal/drive/trash_test.go` | Trash, restore, delete forever, empty trash, the 30-day sweep: MF-17 to MF-22 |
| `internal/files/drive_access_test.go` | The generic routes refuse Drive keys; a Drive upload's parts are signed only with Drive's say-so: MF-5, MF-25 |
| `internal/quota/drive_usage_test.go` | Drive files in usage, the My files and Trash breakdown, the organization's total |
| `web/src/features/drive/drive.test.ts` | Pure web logic: names, viewers, drop label, empty states, trash dates, the upload queue, range selection, picture neighbours |
| `web/src/shared/shortcuts/catalogue.test.ts` | `go.drive` and the Drive section of the shortcuts sheet |
| `web/src/features/whatsnew/releases.test.ts` | One added test: a change with area `drive` linking to `/drive` (MF-35) |
| `web/e2e/meetings.y-drive-myfiles.spec.ts` | UI: MF-26 to MF-35, and the running server's half of MF-13 and MF-14 |

Test support and other tests changed with these:

- `internal/testsupport/db.go`: `drive_uploads` and `drive_items` are added to `tablesToClean`, so every package's tests fail until migration 0070 makes both tables.
- `web/e2e/meetings.y-shortcuts.spec.ts`: G then D goes to `/drive`; the sheet has a `Drive` section heading and the labels `Open the file or folder`, `Rename`, `Move to trash`.
- Nothing else needed changing: no role-count assertion moves (stage 2 adds no permission), no spec counts the sidebar's or the bottom bar's links, and the welcome tour is not asked to show Drive.

## How the Go tests run

`internal/drive` tests run against a real object store, as `internal/files/minio_integration_test.go` does, through `TEAMUP_TEST_MINIO_ENDPOINT` (with `TEAMUP_TEST_MINIO_ACCESS_KEY`, `_SECRET_KEY`, `_BUCKET`), which CI sets; without it they skip, and CI's skip guard fails a skip.
They build `files.NewService(files.Config{..., MaxUploadBytes: 64 MiB, MultipartThresholdBytes: 1 MiB})`, so a 2 MiB file goes up in parts.
Bytes go up with real presigned PUTs, so MF-3 is what MinIO really does with a body of the wrong size.

## internal/drive

```go
const TrashDays  = 30        // days an item stays in the trash
const MaxDepth   = 20        // folders nest at most this deep below a space's root
const LinkExpiry = time.Hour // presigned download and preview links

// The object storage Drive keeps bytes in: whatever interface the builder
// needs, as long as *files.Service satisfies it (the tests pass one).
type Storage interface{ ... }
// The quota check, which *quota.Service satisfies (Check and CheckTx, as files.QuotaChecker).
type QuotaChecker interface{ ... }

func NewService(db *pgxpool.Pool, store Storage, q QuotaChecker) *Service
func RegisterRoutes(rg *gin.RouterGroup, s *Service) // mounts /drive/... on the group it is given (/api in production)

// files.DriveAccess: nil while userID may still upload into folderID, otherwise an
// apperrors NOT_FOUND (the folder is unseen, trashed, deleted, or the caller lost editor).
func (s *Service) RequireUploadInto(ctx context.Context, orgID, userID, folderID uuid.UUID) error

// Deletes forever, rows and objects, every trash root (and what is under it) whose
// trashed_at is more than TrashDays before now. Answers how many trash roots it deleted.
// cmd/teamup runs it hourly with time.Now().
func (s *Service) SweepTrash(ctx context.Context, now time.Time) (int, error)

func ValidateName(name string) (string, error) // the trimmed name, or a CodeValidation error
func NumberedName(name string, n int) string   // "a.pdf", 2 -> "a (2).pdf"
```

`ValidateName` trims spaces, then refuses, with `apperrors.CodeValidation` and these messages (the web shows the same words):

| Name | Message |
| --- | --- |
| empty after trimming | `Enter a name.` |
| contains `/` | `A name cannot contain /.` |
| contains a control character (below U+0020, or U+007F) | `A name cannot contain control characters.` |
| `.` or `..` | `"." and ".." cannot be used as names.` |
| over 255 characters (counted in characters, not bytes) | `A name can be at most 255 characters.` |

`NumberedName` puts ` (n)` before the last extension: `Plans` → `Plans (2)`, `archive.tar.gz` → `archive.tar (2).gz`, `report.PDF` (12) → `report (12).PDF`.
A name that is all extension, as a dotfile is, is numbered at its end: `.env` → `.env (2)`.
A numbered name that would pass 255 characters is shortened before the number, keeping ` (n)` and the extension.

## internal/files

```go
type DriveAccess interface {
    RequireUploadInto(ctx context.Context, orgID, userID, folderID uuid.UUID) error
}
func (s *Service) SetDriveAccess(a DriveAccess)
```

- `drive` stays out of `allowedCategories`: `GET /api/files/download-url` with a Drive key is 403 and logs `file_access_refused` with `action` `download_url` and `reason` `unknown_category` (MF-5, already true on `main`, kept by a test).
- `POST /api/files/upload-url` and `POST /api/files/multipart` with category `drive` are 400; `POST /api/files/record` of a Drive key is refused whatever its category, and no `attachments` row ever points at a Drive key.
- A Drive upload in parts is a `multipart_uploads` row with `category` `drive`, `ref_id` the parent folder's id, and its object key under the item (`org-<org>/drive/<itemId>/...`).
  For such a row, `POST /api/files/multipart/:id/parts` and `GET /api/files/multipart/:id` ask `DriveAccess.RequireUploadInto(org, caller, folder)` every time, instead of parsing the key; a refusal is 404 or 403, and no part URL is handed out.
  Without a `DriveAccess` wired, a Drive row is always refused.
- `POST /api/files/multipart/:id/complete` never finishes a Drive row (any non-2xx); Drive's own `POST /api/drive/uploads/:id/complete` does.

## internal/quota

- Usage gains Drive: every `drive_items` row with `kind = 'file'` and `owner_id` the person counts, wherever it sits, trashed or not, until the row is deleted.
- `Breakdown.MyFiles` is the person's Drive files not in the trash (`trashed_at IS NULL`), in any space; `Breakdown.Trash` is those in the trash.
- `OrgUsed` and `People` include Drive files.
- `Check` and `CheckTx` count them, so Drive fills the quota for chat, task and meeting uploads too.

## Migration 0070

`migrations/0070_drive_items.up.sql` and `.down.sql`, with the spec's `drive_items` table and indexes as written.
The tests lean on: the unique `lower(name)` index among items not trashed; the checks that a folder has no key and no bytes and a file has a key; `space_user_id` required for `personal`; a trashed item's `trashed_at`, `trashed_by` and `trash_root_id` (the trash root itself and everything under it carry the root's id).

The migration also makes `drive_uploads`, an upload asked for but not yet completed, because `complete` and `DELETE /uploads/:id` need to know who asked, for which folder, under which key.
Its columns are the builder's choice; it must be in `tablesToClean`, and a completed or thrown-away upload leaves no row in it.
Suggested: `id` (the future item's id), `org_id`, `created_by`, `parent_id`, `name`, `content_type`, `size_bytes` (declared), `object_key`, `multipart_id` (the `multipart_uploads` row, or NULL for one PUT), `created_at`; the hourly sweep removes rows and objects older than a day.

## The /api/drive routes

Every route answers 401 without a session (MF-13).
An item the caller may not see answers 404 whatever the reason, also to the organization's owner and to holders of `storage.manage` (MF-11), and to a member of another organization (MF-12).
A request from a person who is no longer active is refused by the service too (401, 403 or 404), should a session outlive the deactivation.

| Route | Body in | Answer |
| --- | --- | --- |
| `GET /drive/spaces` | | 200 `{"myFiles": id, "teams": [...], "organization": id}`; the My files root is made at the first call, once even for calls at the same moment |
| `GET /drive/folders/:id` | | 200 `{"folder": Item, "path": [{"id", "name"}], "role": "owner" \| "editor" \| "viewer", "items": [Item...]}` |
| `GET /drive/items/:id` | | 200 `{"item": Item, "path": [{"id", "name"}]}`; for the owner also when trashed, with `trashedAt` and `deletesOn` set |
| `POST /drive/folders` | `{"parentId", "name"}` | 201 `Item` |
| `PATCH /drive/items/:id` | `{"name"}` | 200 `Item` |
| `POST /drive/items/move` | `{"ids": [...], "parentId"}` | 200 `{"items": [Item...]}`, the moved items where they now are |
| `POST /drive/uploads` | `{"parentId", "filename", "size", "contentType"}` | 201 `{"uploadId", "uploadUrl", "headers", "expiresAt"}` for one PUT, or `{"uploadId", "multipart": files.MultipartUpload}` over `MultipartThreshold()` |
| `POST /drive/uploads/:uploadId/complete` | | 201 `Item`, whose `id` is the `uploadId` |
| `DELETE /drive/uploads/:uploadId` | | 204; its object is removed from the bucket |
| `GET /drive/items/:id/link` (`?inline=1`) | | 200 `{"url", "expiresAt"}`, a presigned GET lasting 3600 seconds, served through `servingParams` under the item's current name; not for a folder |
| `POST /drive/items/trash` | `{"ids"}` | 200 |
| `GET /drive/trash` | | 200 `{"items": [Item...]}`, trash roots the caller trashed or owns, with `trashedAt`, `trashedByName`, `deletesOn` |
| `POST /drive/items/restore` | `{"ids"}` | 200 `{"items": [Item...]}`, the restored items where they now are, with their names after any numbering |
| `POST /drive/items/delete-forever` | `{"ids"}` | 200 |
| `POST /drive/trash/empty` | | 200 `{"deleted": n}`, the number of trash roots deleted forever |

`Item`:

```json
{
  "id": "uuid", "kind": "file" | "folder", "name": "Plans", "parentId": "uuid" | null,
  "sizeBytes": 1000, "contentType": "application/pdf",
  "ownerName": "Ann Archer", "updatedAt": "time", "updatedByName": "Ann Archer",
  "role": "owner" | "editor" | "viewer", "shared": false, "linkAccess": "none" | "viewer",
  "trashedAt": "time" | null, "trashedByName": "", "deletesOn": "time" | null
}
```

`deletesOn` is exactly `trashedAt` plus 30 days.
The root's name, in `folder.name` and in `path[0].name`, is `My files`.
`path` runs from the space's root to the folder itself, both included.
`items` lists folders first, then files, each by name ignoring case.

Status codes and words beyond the spec's:

- A taken name, on making a folder, renaming or moving, is 409 `There is already something called <name> in this folder.`, where `<name>` is the name asked for, as typed after trimming (for a move, the moving item's name).
- Renaming an item to its own name in another case is allowed.
- A name `ValidateName` refuses is 400 with its message, on folders, renames and uploads.
- Depth: 400 `Folders can be at most 20 deep.` for a new folder or a move that would put anything below level 20 (the root is level 0).
- Renaming, moving or trashing a space's root is 400; moving a folder into itself or below itself is 400.
- Delete forever of an item not in the trash is 400; by somebody who can see it but does not own it, 403 or 404, and nothing is removed.
- Trash, move, restore and delete forever are all or nothing; one unseen id makes the whole request 404.
- A completion that does not fit the quota is 413 `QUOTA_EXCEEDED` (stage 1's shape), its object is removed, and no item is made; a completion whose object is missing or of another size than declared is refused and makes nothing.
- Uploading, completing or making a folder into a trashed or deleted folder is 404 (MF-25: the stage 2 way to lose editor).
- Deleting a folder forever does not take with it a file that was trashed on its own from inside it earlier; that file restores to the owner's My files root (MF-18).

## Web module

`web/src/features/drive/drive.ts`, pure, no React:

```ts
export const UPLOAD_CONCURRENCY = 3;
export const PANEL_CLOSE_MS = 5000;
export const UNDO_MS = 10_000;
export const TRASH_DAYS = 30;

export type Viewer = 'image' | 'pdf' | 'video' | 'audio' | 'panel';
export function viewerFor(name: string): Viewer;
//   by the name's extension, ignoring case, matching internal/files' inlineTypes:
//   image .png .jpg .jpeg .gif .webp .avif .bmp; pdf .pdf; video .mp4 .m4v .webm .mov .ogv;
//   audio .mp3 .m4a .ogg .oga .wav .opus .aac .flac; everything else (svg and html included) 'panel'
export function nameProblem(name: string): string | null; // ValidateName's messages, or null
export function dropLabel(folderName: string): string;    // "Drop to upload to Plans"
export function emptyText(where: 'myFiles' | 'folder' | 'trash', canEdit: boolean): string; // the spec's words
export function deletesOnLabel(deletesOn: string): string; // "Deleted forever on 16 January 2027" (en-GB day month year, local time)
export type UploadStatus = 'waiting' | 'uploading' | 'done' | 'failed' | 'cancelled';
export function toStart(statuses: UploadStatus[], max?: number): number[];
//   indexes of waiting rows to start now, in order, so that at most max (default 3) are uploading
export function closesBySelf(statuses: UploadStatus[]): boolean;
//   true when nothing is waiting, uploading or failed, and at least one is done
export function rangeSelect(order: string[], anchor: string | null, target: string): string[];
//   ids from anchor to target in list order; just [target] with no anchor or one not listed
export function pictureNeighbours(items: { id: string; name: string; kind: 'file' | 'folder' }[], id: string): { previous: string | null; next: string | null };
//   the previous and next pictures (viewerFor 'image') around id, no wrapping
```

## Shortcuts and What's new

- `ShortcutId` gains `go.drive` (section `Go to`, label `Drive`, keys `['g d']`, listed right after `go.tasks`), and `drive.open` (`Open the file or folder`, `['enter']`), `drive.rename` (`Rename`, `['f2']`), `drive.trash` (`Move to trash`, `['delete']`), in a new section `Drive` listed in `SECTIONS`.
- The sidebar's Drive link shows `Drive (G then D)` as its title, through `GO_KEYS`.
- `Area` gains `drive`, shown with the label `Drive` (the `title` of the change's icon) and the `HardDrive` icon; the stage's release has a change with `area: 'drive'` and `link: '/drive'`.

## UI: test ids, labels and words

Navigation:

- Sidebar (`navigation` "Main"): a link `Drive` to `/drive`, right after Tasks.
- Phone tabs (`navigation` "Sections"): `Chat`, `Calls`, `Calendar`, `Tasks`, `Drive`, `Settings`, in that order, each label a direct `span` child of its link, whole at 360 pixels wide.

Pages:

- `/drive` (My files), `/drive/folder/:id`, `/drive/f/:id` (a file open in its viewer over its folder; closing returns to the folder's address), `/drive/trash`.
- A `h1`: `My files`, the folder's name in a folder, `Trash` in the trash.
- `navigation` "Drive sections" with links `My files` and `Trash` (the current one `aria-current="page"`); on a laptop it is the left column, on a phone a picker at the top.
- `data-testid="drive-storage"` at the foot of the left column, with `usageLine`'s words (`... of 5 GB used`).
- `navigation` "Folder path": a link per folder above, and the current folder as text with `aria-current="page"`.
- Buttons `Upload` and `New folder`; the chooser is `input[type="file"][aria-label="Upload files"]` with `multiple`.
- `data-testid="drive-zone"`: the drop zone around the list or the empty state.
- `data-testid="drive-empty"` with the spec's empty words; in My files it holds `Upload` and `New folder` buttons.
- `Could not load this folder.` with a `Try again` button when the folder fails to load.

Rows:

- `data-testid="drive-row"` with `data-name` (the exact name), `data-kind` (`file` or `folder`) and `data-item-id`; focusable (`tabindex="0"`).
- A folder's name is a `link` named exactly its name; a file's name is a `button` named exactly its name, which opens it.
- A checkbox `Select <name>`; shift-click selects a range; a selection bar `data-testid="selection-bar"` with `Download`, `Move`, `Move to trash`.
- A button `More actions for <name>` opening a `menu` with `menuitem`s: for a file `Rename`, `Move`, `Download`, `Move to trash`; for a folder `Rename`, `Move`, `Move to trash`; in the trash `Delete forever`.
- On a phone a row shows the name, then the size (`formatBytes`) and date on a second line.
- Keys on the focused row: Enter opens, F2 renames, Delete moves to trash.

Dialogs:

- `dialog` "New folder": textbox `Name`, buttons `Create` and `Cancel`.
- `dialog` "Rename <name>": textbox `Name` filled with the name, buttons `Rename` and `Cancel`.
- In both, a name `nameProblem` refuses is shown in `data-testid="name-error"`, the field gets `aria-invalid="true"`, and nothing is sent.
- `dialog` "Move <name>" (one item) or "Move <n> items": `data-testid="folder-picker"` listing, as buttons named exactly their names, the folders the person can edit, starting in the current space (a button goes into that folder; the path above it goes back), and a button `Move here`.
- Trash: toast `Moved to trash.` with a button `Undo` for 10 seconds.

Upload panel:

- `region` "Uploads" (`data-testid="upload-panel"`) at the bottom right, staying while moving between folders, closing by itself 5 seconds after the last upload finishes when none failed; a button `Close uploads`.
- One `data-testid="upload-row"` per file with `data-name` and `data-status` (`waiting`, `uploading`, `done`, `failed`, `cancelled`), a `progressbar` named `Uploading <name>`, a button `Cancel upload of <name>`.
- A failed row shows the server's words in `data-testid="upload-error"`; a quota refusal adds a link `See storage` to `/settings?tab=storage`.

Drag and drop:

- `data-testid="drive-drop"` over the zone while files are dragged, saying `dropLabel` of the open folder.
- Over a folder row, that row gets `data-drop-target="true"` and the overlay names that folder; dropping there uploads into it.

Opening a file:

- A picture: the existing `ImageLightbox` (`dialog` named the file's name); ArrowRight and ArrowLeft go to the next and previous picture of the folder (`pictureNeighbours`).
- A PDF: the existing `PdfViewer`.
- Audio and video: a `dialog` named the file's name holding the player (`audio` or `video` element) on the file's inline link.
- Anything else: a `dialog` named the file's name holding `data-testid="drive-file-panel"` with the name, size, owner's name and a button `Download`.

Phone:

- The upload button is `data-testid="drive-upload-fab"`, named `Upload`, round, at the bottom right, wholly above the bottom tabs.

Trash page:

- Each row shows `Deleted forever on <date>` (`deletesOnLabel`) and a button `Restore <name>`.
- A button `Empty trash`, asking in an `alertdialog` "Empty the trash?" with a button `Empty trash`.
- `Delete forever` from a row's menu asks in an `alertdialog` "Delete <name> forever?" with a button `Delete forever`.

## The e2e spec's own people

`web/e2e/meetings.y-drive-myfiles.spec.ts` makes a new member per test with `ensureMember` (`drive-<word>-<stamp>@e2e.test`, named `<Word> Drive`), so every test starts with an empty My files and no test depends on another.
It puts files in as the page does: `POST /drive/uploads`, a `PUT` of the bytes to `uploadUrl` with `headers`, `POST /drive/uploads/:uploadId/complete`.
MF-33 sets the person's quota to 1,000 bytes through `PUT /storage/people/:id` and puts them back on the default afterwards.
MF-14 deactivates its own person with `DELETE /users/:id`.
Screenshots go to `test-results/drive-myfiles-*.png`.
The only error the browser is made to log on purpose is a 500 for the folder that cannot be loaded, forgiven in that test; quota refusals' 413 is already in `EXPECTED_NOISE`.

## Criteria only partly testable in stage 2

- MF-4 says the key does not change after sharing or hand-over; sharing is stage 4 and hand-over stage 7, so the tests cover rename, move and a trip to the trash and back.
- MF-11 and MF-23 speak of an item "shared with" a person; with no sharing until stage 4, the tests use another member of the organization, who must get the same 404.
- MF-19, MF-20 and MF-21 need a file one person owns inside another's space, which only stage 4 can make through the product; the tests seed that row directly, with its bytes in the bucket.
- MF-25 says "lost editor"; in stage 2 the only way is for the folder to go to the trash or be deleted forever, so those are tested, and the files half is tested with a stand-in `DriveAccess`; stage 4 and 5 add grants and team membership to the same check.
- MF-13's guest half and MF-14's 401 come from the session middleware, so they are tried against the running server in the e2e spec; the Go tests check every Drive route is 401 without a session and that the service refuses a deactivated person.
- MF-22 is tested by calling `SweepTrash` with a chosen `now`; that cmd/teamup runs it hourly is not tested.
- MF-30's video is a WebM the browser records from a canvas, played muted, since a headless browser blocks sound.
