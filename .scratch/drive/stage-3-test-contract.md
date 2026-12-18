# Drive stage 3: the test contract

Status: tests written, production code built on the same branch.
Date: 2026-12-18
Spec: `.scratch/drive/spec.md`, section "3. Finding, sorting, folders in and out (stage 3)", criteria FS-1 to FS-16.

The tests on branch `drive-stage-3` were written from the spec before the build.
Where the spec did not fix a name, a route's shape, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
Everything in `.scratch/drive/stage-2-test-contract.md` still holds; this file only adds to it.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/search_test.go` | `GET /drive/search`: FS-1, FS-2, matching every word, wildcards taken literally, best match first |
| `internal/drive/tree_test.go` | `POST /drive/folders/tree`: FS-3, FS-4, FS-5, all or nothing, editor on the parent |
| `internal/drive/zip_test.go` | `GET /drive/items/:id/zip` and `POST /drive/zip`: FS-6, FS-7, FS-8, FS-9 |
| `web/src/features/drive/find.test.ts` | Natural name order, sorting, the remembered sort, search words: FS-10, FS-11, FS-12 |
| `web/src/features/drive/tree.test.ts` | A folder upload's limits and total size, checked in the browser: FS-4, FS-5 |
| `web/src/features/files/folderDrop.test.ts` | Reading a dropped folder through `webkitGetAsEntry`, and a chosen folder through `webkitRelativePath`: FS-13 |
| `web/e2e/meetings.y-drive-find.spec.ts` | UI: FS-10 to FS-16, and Upload folder on a laptop |

The Go tests use the stage 2 world (`world_test.go`) unchanged and add their own helpers in their own files.
No new table, so `internal/testsupport/db.go` is not touched.

## Moved to later stages

CI refuses a run in which any test skipped, so the three tests first written here as `t.Skip` placeholders were taken out of this branch.
The stage that makes the thing adds each test, with a body, in its own branch:

- `TestFS1SearchFindsItInATeamFolderYouAreOn`, stage 5 (team folders): searching "budg" finds `Budget 2026.xlsx` in a team folder the caller is directly on, and not in the folder of a team they are not on.
- `TestFS1SearchFindsItInAFolderSharedWithYou`, stage 4 (sharing, `drive_grants` from migration 0071): searching "budg" finds `Budget 2026.xlsx` inside a folder of Ann's shared with Bob, by a grant to Bob or by a grant to a team he is directly on; and no longer once the grant is removed, he leaves the team or the team is deleted.
  Added when stage 3 was brought up to date with stage 4.
  Link access does not make an item findable: spec section 4 says it "does not list the item in their Shared with me", and search follows the same rule, so turning on link access never puts a file in front of everybody in the organization.
  The test checks that a member opens the folder through link access but does not find it.
- `TestFS7AViewerOfASharedFolderGetsItsZip`, stage 4: Ann shares a folder with Bob as viewer, and Bob's `GET /drive/items/:id/zip` and `POST /drive/zip` of it answer the zip (SH-1); link access gives any member the same zip; stage 5 adds a member zipping what they view in the organization folder.
  Added when stage 3 was brought up to date with stage 4.

Search and zip both decide access in one place, so those stages extend it rather than the routes: `seenBy` in `internal/drive/search.go` is the SQL rule for "the caller may see this item" that search filters with, and it says what `roleOf` says in Go, which every zip checks each chosen item against through `visible`.
Everything under a folder the caller may see is in its zip, since a grant on a folder reaches everything below it.

What stage 3 does test of FS-1 and FS-7: the caller's own My files, other people's My files (never found, 404), the trash, another organization, and no session.

## internal/drive: constants and one method

```go
const MaxSearchResults = 50          // FS-2
const MaxTreeFolders   = 1000        // FS-4, folders in one folder upload
const MaxTreeFiles     = 5000        // FS-4, files in one folder upload
const MaxZipFiles      = 2000        // FS-8
const MaxZipBytes      int64 = 4 << 30 // FS-8, 4 GB as files.HumanBytes counts it; a zip of exactly this many bytes is allowed
const MaxZipsAtOnce    = 2           // FS-9, per Service (one server)

// TakeZipSlot takes one of the MaxZipsAtOnce slots without waiting.
// ok is false when all are taken. release gives the slot back; calling it
// more than once gives back one slot only (sync.Once or the like).
// Every zip route takes a slot this way for as long as it streams, and the
// tests hold slots through it to make "two zips being built".
func (s *Service) TakeZipSlot() (release func(), ok bool)
```

## GET /api/drive/search?q=

- Answers 200 `{"items": [SearchItem...]}`; 401 without a session.
- `SearchItem` is the stage 2 `Item` with one more field, `"path": [{"id", "name"}]`: the folders from the space's root down to the folder holding the item, both included.
  An item straight in My files has `path` `[{"id": <root>, "name": "My files"}]`, and its `parentId` is always the last entry's id.
- `q` is split on white space into words; an item matches when its name contains every word, ignoring case, in any order.
- The words are plain text: `%`, `_` and `\` match only themselves.
- An empty `q`, or one of only spaces, answers 200 with `items: []`.
- Found: files and folders the caller may see (viewer or better) in every space, not in the trash and not under a folder in the trash.
  A space's root is never a result.
  In stage 3 that is the caller's own My files only; a holder of `storage.manage` and the organization's owner find nothing in anybody else's My files.
- At most `MaxSearchResults` (50), each item once.
- Best match first, by these ranks, then within a rank shorter names first, then by name ignoring case (the whole `q`, trimmed and with runs of spaces made one, is "the query"):
  1. the name, or the name without its last extension, equals the query, ignoring case;
  2. the name starts with the query;
  3. a word of the name (after a space, `-`, `_` or `.`) starts with the query's first word;
  4. anything else that matches.
- The test: for `budget`, `Budget.xlsx`, `Budgetary.pdf`, `Old budget.txt`, `mybudget.txt`, in that order.

## POST /api/drive/folders/tree

Body:

```json
{ "parentId": "uuid", "folders": ["Photos", "Photos/2024", "Photos/2024/May"], "fileCount": 3, "totalBytes": 300 }
```

- `folders` are paths relative to `parentId`, separated by `/`; every folder above a listed path is made too, even when it is not listed.
- Paths that differ only in case name the same folder.
- Answers 201 `{"folders": {"<path as sent>": "uuid", ...}}`, one entry for every folder made, listed or implied.
- Each top-level folder whose name is taken in `parentId` (ignoring case, among items not in the trash) takes the next free `NumberedName`: `Photos (2)`, then `Photos (3)`; each top is numbered on its own.
  The folders under a numbered top keep their names and are all new; the answer's keys stay the paths as sent (`"Photos"` points at `Photos (2)`).
- Everything is made in one transaction; any refusal makes nothing.
- Needs editor on `parentId`; otherwise, or for a parent in the trash or deleted, 404. Without a session, 401.
- Refusals, all checked before anything is made:

| When | Status | Words (`error`) |
| --- | --- | --- |
| `folders` empty or missing | 400 | any |
| a segment empty (`a//b`, `/a`), or one `ValidateName` refuses (`..`, 256 characters, a control character) | 400 | `ValidateName`'s message, or any for an empty segment |
| more than `MaxTreeFolders` folders, counting implied ones | 400 | `A folder upload can have at most 1,000 folders.` |
| `fileCount` over `MaxTreeFiles` | 400 | `A folder upload can have at most 5,000 files.` |
| any folder would sit deeper than 20 below the space's root (the root is level 0) | 400 | `Folders can be at most 20 deep.` |
| `totalBytes` does not fit the person's quota or the organization's total | 413 | stage 1's `QUOTA_EXCEEDED` body |

- The quota refusal is stage 1's exactly, with `usedBytes`, `quotaBytes` and `scope` (`person` or `organization`), and the file name in its words is the first listed path's top folder as sent: `Photos is 601 bytes, and you have 600 bytes of your 1000 bytes left. Delete files in Drive or empty its trash, or ask an administrator for more space.` (sizes through `files.HumanBytes`).
  When the person is already full the words are stage 1's "You have used all ..." sentence.
- `totalBytes` of 0 never needs room, so a tree of empty folders is made for a person who is full.
- Exactly the room left fits, as with one file (U + S ≤ Q).
- The files then go up one by one through `POST /drive/uploads` into the answered folder ids, each checked against the quota as always.

## GET /api/drive/items/:id/zip and POST /api/drive/zip

- `GET /drive/items/:id/zip` zips one folder; `POST /drive/zip` with `{"ids": [...]}` zips a selection.
- Needs viewer on every item; anything unseen, trashed or deleted makes the whole request 404, also for the item's owner when it is in the trash.
  Without a session, 401.
- `GET` of a file (not a folder) is 400.
- `POST` with `ids` empty or missing is 400.
- A zip answers 200 with `Content-Type: application/zip` and `Content-Disposition: attachment` with the file name (a plain `filename=` and, for names that are not plain ASCII, `filename*=UTF-8''...`; Go's `mime.ParseMediaType` must read the name back):
  - a folder: `<folder name>.zip`, so My files' root is `My files.zip`;
  - a selection: `Drive.zip`.
- Entries, for a folder: every file under it, at its path relative to the folder (`2024/May/big.bin`, never `Photos/...`, never starting with `/` or holding `..`); every folder under it as an entry ending in `/` (`Empty/`), so empty folders keep their place.
- Entries, for a selection: each chosen file at its name, each chosen folder as `<name>/` with what is under it at `<name>/<path>`; a name already in the zip at the top takes the next `NumberedName` (`a.txt`, then `a (2).txt`), in the order of `ids`.
- Every file entry is stored (`zip.Store`), byte for byte what the bucket holds; names are UTF-8.
- Items in the trash, and everything under a folder in the trash, are left out and are not counted against the limits.
- Before anything is written, the files and bytes are counted across the whole request; over `MaxZipFiles` files or over `MaxZipBytes` bytes it is 400 with `That is too much to download at once. Download the folders inside it one at a time.`.
- With no slot free (`TakeZipSlot`), 429 with `Another download is being prepared. Try again in a minute.`.
  The limit is the server's: one person's two zips refuse anybody's third.
- A refusal is an ordinary JSON error (`Content-Type: application/json`, `{"error": ...}`) with no `Content-Disposition`.
- A request refused for its size takes no slot; a finished zip gives its slot back.

## Web modules

`web/src/features/drive/find.ts`, pure:

```ts
export type DriveSort = 'name-asc' | 'name-desc' | 'modified-desc' | 'modified-asc' | 'size-desc' | 'size-asc';
export const SORTS: { value: DriveSort; label: string }[];
//   in this order: Name (A to Z), Name (Z to A), Modified (newest first), Modified (oldest first),
//   Size (largest first), Size (smallest first)
export const DEFAULT_SORT: DriveSort; // 'name-asc'
export const SORT_STORAGE_KEY = 'teamup.drive.sort';
export interface SortableItem { kind: 'file' | 'folder'; name: string; sizeBytes: number; updatedAt: string }
export function naturalCompare(a: string, b: string): number;
//   ignoring case, digits read as numbers ("2" before "10"), numbers before letters; 0 for names equal ignoring case
export function sortItems<T extends SortableItem>(items: T[], sort: DriveSort): T[];
//   a new array; folders always first; under name and modified sorts folders follow the same order as files;
//   under either size sort folders stay A to Z; equal sizes or times go by name A to Z
export function loadSort(storage: Pick<Storage, 'getItem'> | null | undefined): DriveSort;
//   the saved value, or DEFAULT_SORT for nothing saved, an unknown value, or a storage that throws
export function saveSort(storage: Pick<Storage, 'setItem'> | null | undefined, sort: DriveSort): void; // never throws
export function noMatchText(q: string): string; // 'No files or folders called "budget".', q trimmed
export function pathLabel(path: { name: string }[]): string; // 'My files / Plans / Finance'
export function searchHref(q: string): string; // '/drive/search?q=' + encodeURIComponent(q)
```

`web/src/features/drive/tree.ts`, pure:

```ts
export const MAX_TREE_FOLDERS = 1000;
export const MAX_TREE_FILES = 5000;
export function treeProblem(tree: { folders: string[]; files: { path: string }[] }, parentDepth: number): string | null;
//   parentDepth: the level of the folder the tree goes into (My files' root is 0);
//   checks, in this order, the folder count, the file count, then depth (deepest folder's segments + parentDepth > 20),
//   with the server's words; null when it fits
export function treeBytes(tree: { files: { file: { size: number } }[] }): number;
```

`web/src/features/files/folderDrop.ts`, next to `fileDrop.ts`:

```ts
export interface DroppedFile { path: string; file: File } // path relative to the drop: 'Trip/day1/a.txt', or 'a.txt'
export interface DroppedTree { folders: string[]; files: DroppedFile[] }
export function readDroppedTree(data: DataTransfer): Promise<DroppedTree>;
export function treeFromInput(files: ArrayLike<File>): DroppedTree;
```

- `readDroppedTree` reads `data.items`, calling `webkitGetAsEntry()` on every item of `kind` `file` synchronously, before its first `await`, because a drop's items stop answering once the event is over.
- An item whose `webkitGetAsEntry` is missing or answers null is read with `getAsFile()` at its name; items of `kind` `string` are left out.
- A directory's reader is asked again until it hands back an empty batch.
- `folders` holds every folder once, empty ones included, each after the folder it is in; files keep their bytes.
- `treeFromInput` reads `webkitRelativePath` (a file without one is at its name); it cannot see empty folders.

## UI: what the e2e spec leans on

Search:

- A `searchbox` named `Search Drive` at the top of Drive on a laptop, on every Drive page.
- Typing in it shows results without pressing Enter (after a short pause) at `/drive/search?q=<encodeURIComponent(q)>`; opening that address directly shows the same results with the box filled.
- On a phone the box is hidden until a `button` named exactly `Search` is pressed.
- The results page has a `h1` `Search results`.
- Each result is a `data-testid="drive-row"` as in a folder (`data-name`, `data-kind`, a folder's name a `link`, a file's name a `button` that opens its viewer) holding `data-testid="drive-row-path"` with `pathLabel` of its path.
- No match: `data-testid="drive-empty"` with exactly `noMatchText(q)`.

Sort:

- A native `select` (`combobox`) named `Sort by` with the `SORTS` labels as its options and their values as option values, above the list in every folder.
- Its value is saved under `teamup.drive.sort` in `localStorage` and read on every folder; rows render in `sortItems` order.

Folder upload, laptop only:

- A `button` `Upload folder` beside `Upload`, opening `input[type="file"][aria-label="Upload a folder"]` with the `webkitdirectory` attribute.
- Dropping a folder on the zone (`drive-zone`) or on a folder row uploads its tree there; the overlay says `dropLabel` as for files.
- The page first calls `POST /drive/folders/tree`, then uploads each file into its folder's id through the stage 2 upload panel.
- In the upload panel a file of a folder upload has `data-name` its path from the drop, as `Trip/day1/a.txt`; a lone file keeps its name.
- Limits are checked with `treeProblem` before anything is sent, and the server's refusal (400 or 413) is shown in the panel as other refusals are.
- On a phone there is no `Upload folder` text anywhere and no `input[webkitdirectory]` in the page.

Drag to move, laptop:

- Rows are `draggable="true"`.
- Dragging a selected row moves every selected row; dragging a row that is not selected moves only it.
- A folder row and each link of `navigation` "Folder path" take the drop and move there by `POST /drive/items/move`, with Move's rules and errors.

Zip:

- A folder's `More actions for <name>` menu now has `Rename`, `Move`, `Download`, `Move to trash`; `Download` saves `<name>.zip` from `GET /api/drive/items/:id/zip`.
- The selection bar's `Download` with a folder in the selection, or several items, saves a zip (`POST /api/drive/zip`); one file alone still downloads straight from its link.

## The e2e spec's own people

Every test makes a new member with `ensureMember` (`drive-<word>-<stamp>@e2e.test`, named `<Word> Drive`), as stage 2's spec does.
Names a search looks for carry a word of the test's own (`q` and the stamp in base 36), so nothing another spec made can match.
FS-13 builds the dropped folder in the page: a real `DataTransfer` holding one file (so its `types` has `Files`) whose `items` and `files` are replaced with own properties, the items answering `webkitGetAsEntry` with entries that behave as Chrome's.
The Upload folder test uses Playwright's `setInputFiles` with a real temporary directory.
Screenshots go to `test-results/drive-find-*.png`: `results-desktop`, `results-phone`, `no-match-phone`, `sorted-by-size`, `folder-dropped`, `phone-no-folder-upload-light`, `phone-no-folder-upload-dark`.

## Ambiguities settled here

- "Each result carries its folder path": the path runs from the space's root to the folder holding the item, both included, not to the item itself.
- "Best match first" is the four ranks above, so it can be tested; trigram similarity may break ties inside a rank only after length.
- "Folders always first" under a Size sort: folders have no size, so they stay A to Z.
- A folder's zip holds paths relative to the folder, without the folder's own name as a top directory, because "at its path inside the folder"; the zip's file name carries the folder's name.
- A selection's zip is named `Drive.zip`.
- FS-5's "total size" is sent by the browser as `totalBytes`, with `fileCount` for the 5,000 limit, since the tree route makes folders only; each file is checked again when it uploads.
- The 413 words for a folder name the top folder, as the single-file words name the file.
