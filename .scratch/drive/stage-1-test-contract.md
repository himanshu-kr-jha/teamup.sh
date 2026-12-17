# Drive stage 1: the test contract

Status: tests written, production code not yet.
Date: 2026-12-17
Spec: `.scratch/drive/spec.md`, section "1. Quotas and usage (stage 1)", criteria Q-1 to Q-47.

The tests on branch `drive-stage-1` were written from the spec before the build.
Where the spec did not fix a name, a route, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
Anything the spec already fixes (routes in the stage 1 table, the refusal sentences, the banner sentences, migration 0069) is repeated only where the tests lean on a detail of it.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/quota/rule_test.go` | The quota rule as pure functions: Q-1, Q-6, Q-7, Q-8, Q-9, Q-13, Q-15, Q-16, Q-17, Q-18 |
| `internal/quota/quota_test.go` | Usage from the database, settings, people, teams, audit, migration 0069, the locked check: Q-1 to Q-5, Q-13, Q-15 to Q-20, Q-22 to Q-25, Q-34 |
| `internal/quota/routes_test.go` | The `/api/storage/*` routes: Q-1, Q-19, Q-21, Q-22, Q-23, Q-25, input checks |
| `internal/audit/audit_test.go` | The audit writer |
| `internal/auth/storage_permission_test.go` | `storage.manage` on the Roles screen and in the admin defaults: Q-24 |
| `internal/httpx/quota_error_test.go`, `pkg/errors/quota_test.go` | The 413 shape: Q-8 |
| `internal/files/quota_test.go` | Upload refusal in `internal/files`: Q-7, Q-8, Q-9, Q-13, Q-14, Q-15, Q-16, Q-18 |
| `internal/files/remove_test.go` | Removing a sent chat or task comment file, and the removal listeners: Q-34 to Q-39, Q-41 to Q-46 (server half), Q-44 |
| `internal/chat/quota_test.go` | Forwarding and sending while full, removed files in history and search, the live event: Q-10, Q-11, Q-41, Q-42, Q-45 (server half) |
| `internal/tasks/removed_files_test.go` | Removed files on task comments, the live event: Q-3, Q-10, Q-38, Q-42, Q-46 (server half) |
| `internal/calls/quota_test.go` | Meeting chat: refusal, guests, removal, the room's packet: Q-5, Q-12, Q-13, Q-16, Q-38, Q-39, Q-40, Q-43, Q-46 (server half) |
| `web/src/features/storage/storage.test.ts` | Pure web logic: sizes, states, banner, quota labels, the quota field |
| `web/e2e/meetings.y-drive-quota.spec.ts` | UI: Q-26 to Q-33, Q-45 to Q-47 |

Test support changed with the tests:

- `internal/testsupport/db.go`: `org_storage_settings` and `storage_quotas` are added to `tablesToClean`, so every package's tests fail until migration 0069 exists.
- `internal/testsupport/fixtures.go`: the seeded `admin` role holds `storage.manage`, because `auth.DefaultRolePermissions` gives admins every permission in the catalog and `TestTheSeededRolesAreTheRealOnes` keeps the two equal.
- `internal/files/multipart_test.go`: the fake object store gains `failRemove`, so a delete storage refuses can be tested (Q-37).

## pkg/errors and internal/httpx

- `apperrors.CodeQuotaExceeded = "QUOTA_EXCEEDED"`, and `apperrors.HTTPStatus` maps it to 413.
- A quota refusal is an `*apperrors.AppError` with that code, the readable sentence as `Message`, and `Details` holding `usedBytes` (int64), `quotaBytes` (int64, or nil for no limit) and `scope` (`"person"` or `"organization"`).
- `httpx.Error` writes, for an error with code `QUOTA_EXCEEDED`: `{"error": <sentence>, "code": "QUOTA_EXCEEDED", "usedBytes": n, "quotaBytes": n, "scope": "person" | "organization"}`.
  `usedBytes` and `quotaBytes` are the person's for scope `person`, and the organization's used and total for scope `organization`.
  Other errors keep today's shape.

## internal/quota

Depends only on the database and `pkg/errors`; it must not import `internal/files` (the files tests import quota).

```go
const DefaultQuotaBytes int64 = 5368709120          // 5 GiB
const MaxQuotaBytes     int64 = 102400 * 1073741824 // 100 TiB, the largest a quota may be set to

type State string
const (
    OK      State = "ok"
    Warning State = "warning"
    Full    State = "full"
)

func StateOf(used int64, quota *int64) State  // nil quota: always OK; Warning when 10*used >= 9*quota; Full when used >= quota
func Fits(used, size int64, quota *int64) bool  // used+size <= quota, or true for nil
func HumanBytes(n int64) string                 // exactly files.HumanBytes: "1000 bytes", "1.5 KB", "5 GB", "120 MB"

// The refusal sentences, word for word as the spec gives them.
func PersonRefusal(filename string, size, used, quota int64) string
//   used >= quota: "You have used all <Q> of your storage, so new files cannot be uploaded. Delete files in Drive or empty its trash, or ask an administrator for more space."
//   otherwise:     "<filename> is <S>, and you have <Q-U> of your <Q> left. Delete files in Drive or empty its trash, or ask an administrator for more space."
func OrgRefusal(total int64) string
//   "Your organization has used all of its <T> of storage, so new files cannot be uploaded. Ask an administrator."

type Breakdown struct {
    MyFiles  int64 `json:"myFiles"`
    Trash    int64 `json:"trash"`
    Chat     int64 `json:"chat"`
    Tasks    int64 `json:"tasks"`
    Meetings int64 `json:"meetings"`
}
type Me struct {
    UsedBytes  int64     `json:"usedBytes"`
    QuotaBytes *int64    `json:"quotaBytes"`
    State      State     `json:"state"`
    OrgState   State     `json:"orgState"`
    // The organization's total, so everybody's banner can say it when the
    // organization is full; null when there is no limit. Not in the spec's
    // table, added for the banner's words.
    OrgQuotaBytes *int64    `json:"orgQuotaBytes"`
    Breakdown     Breakdown `json:"breakdown"`
}
type Settings struct {
    DefaultQuotaBytes int64  `json:"defaultQuotaBytes"`
    OrgQuotaBytes     *int64 `json:"orgQuotaBytes"`
    OrgUsedBytes      int64  `json:"orgUsedBytes"`
    OrgState          State  `json:"orgState"`
}
type Person struct {
    UserID         uuid.UUID `json:"userId"`
    Name           string    `json:"name"`
    UsedBytes      int64     `json:"usedBytes"`
    QuotaBytes     *int64    `json:"quotaBytes"`
    QuotaIsDefault bool      `json:"quotaIsDefault"`
    State          State     `json:"state"`
}
type People struct {
    People             []Person `json:"people"`
    FormerMembersBytes int64    `json:"formerMembersBytes"`
    GuestBytes         int64    `json:"guestBytes"`
}
type Team struct {
    TeamID           uuid.UUID `json:"teamId"`
    Name             string    `json:"name"`
    MemberCount      int       `json:"memberCount"`
    MembersUsedBytes int64     `json:"membersUsedBytes"`
    TeamFolderBytes  int64     `json:"teamFolderBytes"`
}
type Change struct {
    ID         uuid.UUID       `json:"id"`
    ActorID    *uuid.UUID      `json:"actorId"`
    ActorName  string          `json:"actorName"`
    Action     string          `json:"action"`     // storage.default_quota_changed | storage.org_quota_changed | storage.person_quota_changed
    PersonID   *uuid.UUID      `json:"personId"`   // the person whose quota changed; nil for the two organization actions
    PersonName string          `json:"personName"` // "" for the two organization actions
    OldValue   json.RawMessage `json:"oldValue"`
    NewValue   json.RawMessage `json:"newValue"`
    CreatedAt  time.Time       `json:"createdAt"`
}

// Modes for SetPersonQuota and PUT /storage/people/:id.
const (
    ModeDefault   = "default"   // the row is deleted
    ModeCustom    = "custom"    // a row with quota_bytes = quotaBytes
    ModeUnlimited = "unlimited" // a row with quota_bytes NULL
)

func NewService(db *pgxpool.Pool) *Service
func RegisterRoutes(rg *gin.RouterGroup, s *Service)

func (s *Service) Me(ctx context.Context, orgID, userID uuid.UUID) (*Me, error)
func (s *Service) Used(ctx context.Context, orgID, userID uuid.UUID) (int64, error)
func (s *Service) OrgUsed(ctx context.Context, orgID uuid.UUID) (int64, error)
func (s *Service) Settings(ctx context.Context, orgID uuid.UUID) (*Settings, error)
func (s *Service) SetSettings(ctx context.Context, orgID, actorID uuid.UUID, defaultQuota int64, orgQuota *int64) error
func (s *Service) People(ctx context.Context, orgID uuid.UUID) (*People, error)
func (s *Service) SetPersonQuota(ctx context.Context, orgID, actorID, userID uuid.UUID, mode string, quotaBytes *int64) error
func (s *Service) Teams(ctx context.Context, orgID uuid.UUID) ([]Team, error)
func (s *Service) Changes(ctx context.Context, orgID uuid.UUID) ([]Change, error)

// The check every upload path calls with the declared size.
func (s *Service) Check(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) error
// The same for a guest: the organization's total only.
func (s *Service) CheckGuest(ctx context.Context, orgID uuid.UUID, filename string, size int64) error
// The check with the stored size, inside the caller's transaction; it takes
// pg_advisory_xact_lock on the owner's id first.
func (s *Service) CheckTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, filename string, size int64) error
```

Every refusal from `Check`, `CheckGuest` and `CheckTx` is the `QUOTA_EXCEEDED` error above.
When both the person's quota and the organization's total refuse, the organization's refusal wins, because asking an administrator for a bigger personal quota would not help.

Usage, as the tests seed it:

- `attachments` with category `chat` and `uploaded_by` the person, counted while `deleted_at`, `removed_at` and the message's `deleted_at` are all NULL; a row with `message_id` NULL (not yet sent) counts.
- `attachments` with category `tasks`, counted while `deleted_at` and `removed_at` are NULL and the task (`ref_id`) is not deleted.
- `call_message_files` with `uploaded_by_user` the person and `removed_at` NULL.
- Nothing else: `attachments` with category `avatars`, `exports` or `recordings`, `call_recordings`, organization logos and call pictures count against nobody.
- `Breakdown.Chat`, `.Tasks`, `.Meetings` are those three sums; `MyFiles` and `Trash` are 0 in stage 1.

The organization's usage is every person's usage, plus files of members no longer active (`formerMembersBytes`), plus guests' meeting files (`guestBytes`), plus `call_recordings.size_bytes` of recordings not deleted.
`People` lists active members only (`is_active` and `deleted_at IS NULL`), sorted by `usedBytes` descending, then name.

`SetSettings` and `SetPersonQuota` refuse a negative value or one over `MaxQuotaBytes` with `CodeValidation` and the field `defaultQuotaBytes`, `orgQuotaBytes` or `quotaBytes`.
`SetPersonQuota` for a user not in the organization, or not active, is `apperrors.ErrNotFound` and writes nothing, audit included.
`SetPersonQuota` with mode `custom` and no `quotaBytes` is `CodeValidation`; an unknown mode is `CodeValidation`.
A change that changes nothing (the same value again) writes no audit row.

Audit rows (`audit_logs`), one per change, with `resource_type` `storage`:

| Action | `resource_id` | `old_value` / `new_value` |
| --- | --- | --- |
| `storage.default_quota_changed` | NULL | `{"quotaBytes": n}` |
| `storage.org_quota_changed` | NULL | `{"quotaBytes": n}` or `{"quotaBytes": null}` |
| `storage.person_quota_changed` | the person's user id | `{"mode": "default" \| "custom" \| "unlimited", "quotaBytes": n \| null}`; for `default`, `quotaBytes` is the default at the time |

`PUT /storage/settings` with both values changed writes two rows.
`GET /storage/changes` returns `{"changes": [Change...]}`, newest first, at most 50.

## The /api/storage routes

| Route | Body in | Answer |
| --- | --- | --- |
| `GET /storage/me` | | 200 `Me` |
| `GET /storage/settings` | | 200 `Settings` |
| `PUT /storage/settings` | `{"defaultQuotaBytes": n, "orgQuotaBytes": n \| null}`, both required keys | 200 `Settings` after the change |
| `GET /storage/people` | | 200 `People` |
| `PUT /storage/people/:id` | `{"mode": "...", "quotaBytes": n \| null}` | 200 `Person` after the change; 404 for a user of another organization |
| `GET /storage/teams` | | 200 `{"teams": [Team...]}` |
| `GET /storage/changes` | | 200 `{"changes": [Change...]}` |

Every route but `/storage/me` answers 403 `{"error": "your role does not allow this"}` without `storage.manage`.
Bad input is 400 with `fields`, as `httpx.Bind` and `apperrors.Field` already produce.

## internal/audit

```go
type Execer interface {
    Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}
type Entry struct {
    OrgID        uuid.UUID
    ActorID      uuid.UUID  // uuid.Nil writes NULL
    Action       string
    ResourceType string
    ResourceID   *uuid.UUID
    Old, New     any        // marshalled to JSON; nil writes NULL
}
func Write(ctx context.Context, db Execer, e Entry) error
```

## internal/auth

`PermStorage = "storage.manage"`, in `Catalog` after `PermTeams`, area `Organization`, label `Manage storage`, and the description the spec gives.

## internal/files

```go
type QuotaChecker interface { ... } // whatever the builder needs; *quota.Service must satisfy it
func (s *Service) SetQuota(q QuotaChecker)

var ErrFileRemoved = apperrors.New(apperrors.CodeNotFound, "File removed by the sender")
func (s *Service) RemoveSentFile(ctx context.Context, orgID, userID, attachmentID uuid.UUID) error

type RemovedFile struct {
    ID        uuid.UUID
    OrgID     uuid.UUID
    Category  string     // "chat" or "tasks"
    RefID     string     // the channel or the task
    MessageID *uuid.UUID // chat
    CommentID *uuid.UUID // tasks
    RemovedBy uuid.UUID
}
type RemovalListener interface {
    SentFileRemoved(ctx context.Context, f RemovedFile)
}
func (s *Service) AddRemovalListener(l RemovalListener) // every listener added is told, after the commit
```

- The quota check runs for categories `chat` and `tasks` only, in `GenerateUploadURL` and `InitiateMultipart` (declared size) and `RecordAttachment` and `CompleteMultipart` (stored size, with `CheckTx`).
  A refusal at record or completion removes the object; at completion the `multipart_uploads` row goes too; no `attachments` row is written.
- `POST /api/files/:id/remove`: 200 `{"message": "removed"}`.
  404 for a row that does not exist, is in another organization, was uploaded by somebody else, is not sent (`message_id` and `comment_id` both NULL), is already removed, or is deleted.
- After a removal, `GET /api/files/download-url` for its key is 404 with `error` `File removed by the sender`, and `GenerateDownloadURL` returns `ErrFileRemoved`.
- `GET /api/files?category=..&refId=..` returns a removed file as `{"id": "...", "removed": true}` with no other fields: `files.Attachment` gains `Removed bool` with `json:"removed,omitempty"`, and every other field is `omitempty` or empty for a removed one, so the JSON carries no `filename`, `sizeBytes`, `objectKey` or `contentType` keys.
- The object is deleted after the commit through the object store's `RemoveObject`; on success `bytes_deleted_at` is set.
  On failure the removal still answers 200 and `bytes_deleted_at` stays NULL.
- `SweepAbandonedUploads` also deletes the objects of rows with `removed_at` set and `bytes_deleted_at` NULL, and sets `bytes_deleted_at` for each one storage accepted.
- A full person can still upload an avatar (category `avatars`): only `chat` and `tasks` are checked.

## internal/chat

- `func (s *Service) SetQuota(q QuotaChecker)`; `*quota.Service` satisfies `chat.QuotaChecker`.
- `ForwardMessages` checks the total stored size of all the files it would copy, to every target, against the forwarder before copying anything; a refusal is the `QUOTA_EXCEEDED` error and nothing is copied or sent.
  A forward with no files is never checked.
- `chat.Attachment` and `protocol.Attachment` gain `Removed bool` with `json:"removed,omitempty"`, and their other fields become `omitempty`, so a removed file marshals as `{"id": "...", "removed": true}` and nothing else.
  History (`GetMessages`, `GetThread`) returns a removed file as `Attachment{ID: id, Removed: true}` with every other field empty, in its place among the message's files.
- `SearchFiles` never returns a removed file.
- A removed file is never forwarded: `ForwardMessages` copies only the files that are not removed, and a message whose only file was removed forwards as its text.
- `chat.Service` implements `files.RemovalListener`.
  For `Category == "chat"` it broadcasts to the channel, excluding nobody, a `protocol.TypeChatMessage` whose `ChatMessagePayload.Message` is partial, as an edit is: `ID`, `ChannelID`, `Content` (unchanged) and `Attachments` (the message's full list, the removed file as `{id, removed: true}`), with no `UserID` and no `CreatedAt`.
  Other categories are ignored.

## internal/tasks

- `tasks.Attachment` gains `Removed bool` with `json:"removed,omitempty"`, and its other fields become `omitempty`; `ListComments` returns a removed file as `{ID, Removed: true}` with every other field empty, in its place among the comment's files.
- `tasks.Service` implements `files.RemovalListener`.
  For `Category == "tasks"` it sends `task.comment` with `{"taskId", "commentId", "userName"}` to everybody involved in the task, the remover included, as a new comment does, so open pages fetch the comments again.

## internal/calls

- `func (s *Service) SetQuota(q QuotaChecker)`; `*quota.Service` satisfies `calls.QuotaChecker`.
- `PrepareChatFile` checks the member with the declared size; `PrepareGuestChatFile` checks only the organization's total; `claimChatFiles` checks the member with the stored size, inside the send's transaction.
  A refusal is 413 `QUOTA_EXCEEDED` and no `call_message_files` row is written.
- `POST /api/calls/:id/chat/files/:fileId/remove`: 200 `{"message": "removed"}`.
  404 (`ErrNoChatFile`) for a file that does not exist, is another call's, is not sent, is already removed, or was not uploaded by the caller as a member, whatever the caller's permissions.
- There is no guest route to remove a file: `POST /api/guest/:token/chat/files/:fileId/remove` is not registered.
- After a removal, `ChatFileLink` and `GuestChatFileLink` answer 404 `File removed by the sender`; the meeting chat (`GET /api/calls/:id/chat` and the guest's) returns the file as `{"id": "...", "removed": true}`: `ChatFile` gains `Removed bool` with `json:"removed,omitempty"` and its other fields become `omitempty`.
- The removal sends the room, on `MeetingChatTopic`, the whole message again (`ChatMessage` with the same `id`, its `files` carrying the removed one as `{id, removed: true}`), so pages replace the message they have.
- The object is removed through `MeetingFileStore.RemoveStored`.

## Web modules

`web/src/features/storage/storage.ts`, pure, no React:

```ts
export type StorageState = 'ok' | 'warning' | 'full';
export interface StorageMe {
  usedBytes: number;
  quotaBytes: number | null;
  state: StorageState;
  orgState: StorageState;
  orgQuotaBytes: number | null;
  breakdown: { myFiles: number; trash: number; chat: number; tasks: number; meetings: number };
}
export const GB = 1073741824;
export const MAX_QUOTA_GB = 102400;
export const BANNER_HIDDEN_FOR_MS = 24 * 60 * 60 * 1000;
export const BANNER_DISMISS_KEY = 'storage-banner-dismissed-at';

export function formatBytes(n: number): string;              // as files.HumanBytes: "1000 bytes", "1.5 KB", "5 GB"
export function stateOf(used: number, quota: number | null): StorageState;
export function usageLine(used: number, quota: number | null): string; // "1.2 GB of 5 GB used" | "1.2 GB used, no limit"
export function usedFraction(used: number, quota: number | null): number; // 0..1, clamped; 0 with no limit
export function quotaLabel(quota: number | null, isDefault: boolean): string; // "5 GB (default)" | "20 GB" | "No limit"
export function parseQuotaGB(input: string): { bytes: number } | { error: string };
//   accepts a plain number (digits, at most one decimal place, surrounding spaces
//   ignored) from 0 to 102400; bytes = Math.round(gb * GB); anything else,
//   "1e3", "1,5" and "20 GB" included, is the error
//   "Enter a number of GB from 0 to 102,400, with at most one decimal."
export interface Banner { tone: 'amber' | 'red'; text: string; closable: boolean; scope: 'person' | 'organization' }
export function bannerFor(me: StorageMe, opts: { canManage: boolean; orgUsedBytes?: number; dismissedAt: number | null; now: number }): Banner | null;
```

Banner texts, from the spec:

- Person warning, amber, closable: `You have used <U> of your <Q>. Delete files you no longer need, or ask an administrator for more space.`
- Person full, red, not closable: `Your storage is full, so new files cannot be uploaded.`
- Organization full, red, not closable, everybody: `Your organization has used all of its <T> of storage, so new files cannot be uploaded. Ask an administrator.` (T is `me.orgQuotaBytes`)
- Organization warning, amber, closable, only with `canManage`: `Your organization has used <O> of its <T>. Delete files you no longer need, or raise its limit.` (O is `orgUsedBytes`, read from `GET /storage/settings`)

Red wins over amber; the organization being full wins over the person being full.
A closed amber banner stays hidden while `now - dismissedAt < 24 hours`; red banners ignore `dismissedAt`.

## UI: test ids, labels and words

Settings, Storage (`/settings?tab=storage`, a tab named `Storage` in "Settings sections"):

- The card: `data-testid="storage-card"`, title `Storage`.
- The line: `data-testid="storage-usage"`, text from `usageLine`.
- The bar: `role="progressbar"` named `Storage used`, `aria-valuemin="0"`, `aria-valuemax="100"`, `aria-valuenow` the whole percent.
- The breakdown: `data-testid="storage-breakdown"`, one row per source with the labels `My files`, `Trash`, `Chat`, `Task comments`, `Meetings` and each amount from `formatBytes`.
- Warning: `data-testid="storage-note"`, `data-tone="amber"`, text `You have used 90% of your storage.`
- Full: `data-testid="storage-note"`, `data-tone="red"`, text the "used all" refusal sentence.

Banner (in `Layout.tsx`, below the header):

- `data-testid="storage-banner"`, `data-tone="amber"` or `"red"`, the text from `bannerFor`.
- A link `See storage` to `/settings?tab=storage`.
- On amber only, a button named `Close storage warning`.

Refusal where an upload was tried:

- In a channel's or a direct message's composer and in a task's comment box: `data-testid="upload-refusal"` with the server's sentence and a link `See storage` to `/settings?tab=storage`.
- In a meeting's chat: the existing `data-testid="meeting-chat-file-problem"` with the server's sentence and the same link.

Organization, Storage (`/organization?tab=storage`, a tab `Storage` shown only with `storage.manage`):

- `data-testid="storage-org-total"`: `<used> of <limit> used` or `<used> used, No limit`, with a button `Edit organization limit`.
- `data-testid="storage-default"`: the default, as `5 GB`, with a button `Edit default quota`.
- `data-testid="storage-people"`: one `data-testid="storage-person"` per person with `data-user-id`, showing the name, used (`formatBytes`), quota (`quotaLabel`), a `progressbar`, and a button `Edit quota for <name>`; then `data-testid="storage-former-members"` (`Former members`) and `data-testid="storage-guests"` (`Guests in meetings`) with no Edit.
  A search box labelled `Search people`, and a sort button `Sort by used`.
- `data-testid="storage-teams"`: one `data-testid="storage-team"` per team.
- `data-testid="storage-changes"`: one `data-testid="storage-change"` per row, newest first.
- The quota dialog: `role="dialog"` named `Quota for <name>`, radios `Default`, `Custom` and `No limit`, a number field labelled `Quota in GB`, buttons `Save` and `Cancel`.
  A bad number shows the `parseQuotaGB` error in `data-testid="quota-error"` next to the field, the field gets `aria-invalid="true"`, and nothing is sent.
- On a phone (under 768 pixels wide) the people and teams lists are cards (`data-testid="storage-person"` and `data-testid="storage-team"` stay the same) and the page does not scroll sideways.

Removing a file you sent (`AttachmentChip`, in chat, task comments and the meeting chat).
The tests find a chat message by its existing `data-message-id` attribute, a task comment as an `li` inside `data-testid="task-comments"`, and a meeting chat message by the existing `data-testid="meeting-chat-message"`.

- A button `More actions for <filename>` opens a menu; the sender's own sent file has the item `Remove file`; nobody else's file has it.
- The confirm dialog: `role="alertdialog"` named `Remove <filename> from this conversation?`, with the words `Nobody will be able to open it, and it will no longer count towards your storage. This cannot be undone.`, and buttons `Remove` and `Cancel`.
- A removed file shows in its place as `data-testid="attachment-removed"` with the text `File removed by the sender`, with no button to open or download it.
- The other people looking at the conversation, the task or the meeting see that change without reloading: the chat through the `chat.message` partial, the task page through `task.comment`, the meeting chat through the data packet (see the server sections above).
- The banner fetches `GET /storage/me` again after the person removes a file, so a person who was full and removed enough loses the red banner at once (Q-47).

## The e2e spec's own people

`web/e2e/meetings.y-drive-quota.spec.ts` adds two ordinary members with `ensureMember`: Quinn Quota (`quinn@e2e.test`) and Rita Reader (`rita@e2e.test`), and talks in a direct message between them, so no other spec's files change their usage.
It sets Quinn's quota through `PUT /storage/people/:id` as the owner and puts Quinn back on the default after every test.
It uploads files as the browser does: `POST /files/upload-url`, a `PUT` of the bytes to `uploadUrl` with `headers`, `POST /files/record`, then `POST /channels/:id/messages` with `attachmentIds` or `POST /tasks/:id/comments` with `attachmentIds`.
Screenshots go to `test-results/drive-quota-*.png`.
