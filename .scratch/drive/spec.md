# TeamUp Drive, version 1

Status: ready-for-agent
Date: 2026-12-17
Built from: `.scratch/workspace-suite/proposal.md`, section "1. Drive" and "Drive decisions (owner, 17 December 2026)".
Decision record: `docs/adr/0004-drive-access-and-storage-owner.md`.
Terms: the Drive section of `CONTEXT.md`.

## How to read this spec

Each section has a design, then numbered acceptance criteria written as behaviour a tester can watch.
A criterion's number, such as `Q-7`, is stable: tests name it, and a later edit adds numbers rather than renumbering.
Backend criteria are proven by Go tests in the package the section names, against the test Postgres and MinIO that `make check` already starts.
UI criteria are proven by Playwright specs under `web/e2e/`, named `meetings.y-drive-<area>.spec.ts` like the other feature specs.
"Phone" means the Android fixture at 375 by 812 pixels, and "dark" means `theme: 'dark'`; every criterion that names either saves a screenshot, and the screenshots are looked at before the PR.
Sizes are in bytes on the wire and in the database.
On screen they are shown the way `files.HumanBytes` and `web/src/features/files/size.ts` already show them, where 1 GB is 1,073,741,824 bytes, so "5 GB" is 5,368,709,120 bytes.
Anything marked **Decided here (owner can change)** was not settled by the owner; the reason is given beside it, and it is collected again at the end.
Anything marked **Owner decision (17 December 2026)** was settled by the owner after reading the first draft; those are collected at the end too.

## Context: how files work today

This is what Drive builds on, read from `main` at `6774b56`.

- `internal/files` signs every upload and download; the bytes go straight between the browser and the bucket.
  A small file goes up in one presigned PUT with its size signed in (`GenerateUploadURL`); anything over `MultipartThreshold()` goes up in resumable parts (`multipart.go`), and the browser side is `uploadFile` in `web/src/features/files/useUpload.ts`.
- `MaxUploadBytes` (default 5 GiB) is the largest single file; nothing counts a person's total.
- An upload becomes real when it is recorded: `RecordAttachment` and `CompleteMultipart` stat the object and store `size_bytes` from what storage reports, never what the browser claimed.
- Keys are `org-<org>/<category>/<ref>/<time>-<random>-<name>` (`buildObjectKey`), and for chat and tasks the key's category and ref are what decide who may open the file (`parseObjectKey`, `requireParentAccess`).
  That is why forwarding a chat message copies its files into the target conversation's key (`internal/chat/forward.go`) rather than pointing at them.
- Keys under a category not in `allowedCategories` are refused by the generic `/api/files/*` routes; meeting files (`meetings/`) and recordings are served only through the calls service, which decides access itself.
- `servingParams` decides how a file is served: in place only for the kinds in `inlineTypes` (pictures, audio, video, PDF), everything else as a download under its own name.
- Files in chat are rows in `attachments` with `uploaded_by`, `category` `chat`, `message_id`; files on task comments are rows in `attachments` with `category` `tasks`, `ref_id` the task and `comment_id`.
  Deleting a message sets `attachments.deleted_at`; a message can only be deleted in its first 3 minutes (#181).
- Files in a meeting's chat are rows in `call_message_files` (migration 0068), sent by a member (`uploaded_by_user`) or a guest (`uploaded_by_guest`), up to `MeetingFileLimit()` (16 MB in production), with `size_bytes` replaced by the stored size when the message is sent (`claimChatFiles`).
- The web shows files with `AttachmentChip`, `ImageLightbox`, `PdfViewer`, `VideoNotePlayer` and `VoicePlayer`, stages them with `StagedFiles`, and takes drops with `useFileDrop` and `DropOverlay`; folders are not read from a drop today (nothing calls `webkitGetAsEntry`).
- Permissions are keys in `internal/auth/permissions.go` (`Catalog`), checked with `h.require(auth.PermX)`; a new key reaches existing admin roles by a migration, as 0060 did for `leave.approve`.
- A person's manager is the nearest `teams.manager_id` up the org chart from the teams they are on, as `approvers` in `internal/leave/approvals.go` finds it.
- Deactivation is `DELETE /api/users/:id` (`members.manage`), which sets `is_active = false` and `deleted_at` in one transaction and revokes sessions (`internal/org/org.go` `DeactivateUser`); the web asks in a confirm dialog in `AdminPage.tsx`.
- An `audit_logs` table has existed since migration 0001, but nothing writes to it.
- Guests in a meeting have no account and no session; they reach only the token routes in `internal/calls/guest_routes.go`.
- The Mail design (ADR 0002 and proposal section 4) says a mailbox counts against the same quota as Drive, and attachments can be saved into Drive; Drive must leave room for both.

## Overall design

### Packages

- `internal/quota` (new): how much each person and the organization use and may use, and the one check every upload path calls.
  It depends only on the database, so `files`, `chat`, `tasks`, `calls`, `drive` and later `mail` can all call it without import cycles; each gets it as a small interface through a setter, the way `files` gets `RecordingAccess`.
- `internal/drive` (new): items, folders, sharing, trash, previews and downloads, the bridge to conversations, and the hand-over.
  It uses `internal/files` for signing, multipart and storage calls.
- `internal/audit` (new, small): one function that writes a row to `audit_logs`.

### Storage keys and access

Drive bytes live under `org-<org>/drive/<itemId>/<time>-<random>-<name>`, written once at upload and never changed.
Renaming, moving, sharing and handing over change only database rows, so they are instant and never copy bytes.
Who may open a Drive file is decided only from the database (the item's space, owner, grants and link setting), never from the key.
`drive` is deliberately not added to `allowedCategories`, so the generic `/api/files/*` routes refuse every Drive key, as they refuse meeting files.
This is the decision in ADR 0004.

### Spaces

Every item belongs to exactly one space:

- **My files**: one per person.
- **Team folder**: one per team that is not deleted, named after the team.
- **Organization folder**: one per organization, named after the organization.

Each space has a root folder row, made the first time it is needed, so every file and folder except a root has a parent folder.
That gives uploads, moves and sharing one shape whatever the space.

### Roles

A person's role on an item is the highest of these, in the order viewer, editor, owner:

1. Owner: they own the item.
2. Space role:
   - My files: the person whose space it is is an editor of everything in it.
   - Team folder: the team's direct members and its manager are editors.
   - Organization folder: every active member is a viewer.
   - Holders of the new `storage.manage` permission are editors of the organization folder.
     They see each team folder's size, but not what is in it, and open a team folder's files only if they are on that team or run it, like anybody else; they never see anybody's My files.
3. A grant on the item or on any folder above it, to the person or to a team they are a direct member of.
4. Link access: if the item or a folder above it has link access "viewer", every active member of the organization is a viewer.

What each role allows:

| Action | Viewer | Editor | Owner |
| --- | --- | --- | --- |
| See, preview, download, download a folder as zip, copy link | yes | yes | yes |
| Upload into a folder, make a folder, rename, move within the space | no | yes | yes |
| Change sharing (grants and link access) | no | yes | yes |
| Move to trash | no | yes | yes |
| Restore from trash | no | the person who trashed it | yes |
| Move into another space | no | no | yes |
| Delete forever | no | no | yes |

**Decided here (owner can change):** editors may change sharing, as in Google Drive's default, because a team that edits a folder together also decides who joins it; the alternative (owner only) makes a team folder unmanageable once its creator is away.

**Owner decision (17 December 2026):** holders of `storage.manage` see each team folder's size only, never its contents, unless they are on the team or run it; they stay editors of the organization folder.
A team folder whose team is deleted is handed over to a receiver when the team is deleted (section 5), so no folder is left that nobody may open.

**Decided here (owner can change):** a team folder follows the team's direct members only, not members of its sub-teams or parent teams, because membership on the Teams screen is per team and inheriting it would surprise people who run a parent team with many sub-teams.

### Storage owner

Every file counts against exactly one person: its owner.
The owner of a Drive file is whoever put its bytes there: uploaded it, saved it from a conversation, or received it in a hand-over.
Moving a file, sharing it, or putting it in a team or organization folder never changes its owner.
A file an editor uploads into somebody else's shared folder belongs to the editor.
Folders own no bytes.

**Decided here (owner can change):** files in team and organization folders count against the person who uploaded them, not a separate pool for the team, because the owner decided chat files count against the sender, and one rule ("who put it there pays") with one number per person is simpler than a second kind of limit with its own warnings.

### What counts against a person's quota

A person's usage is the sum of:

- Drive files they own, including files in the trash, until they are deleted forever.
- Files they uploaded in chat (`attachments`, `category` `chat`), sent or still waiting to be sent, while neither the file nor its message is deleted; forwarded copies count against whoever forwarded them, as `forward.go` already records them.
- Files they uploaded on task comments (`attachments`, `category` `tasks`), while neither the file nor its task is deleted; deleting a task today sets only `tasks.deleted_at`, so the usage query joins the task.
- Files they shared in a meeting's chat (`call_message_files.uploaded_by_user`).
- Later, their mailbox (ADR 0002), as one more source added to the same sum.

Not counted against anybody: profile pictures, the organization's logo and call pictures, exports, and call recordings.

**Decided here (owner can change):** call recordings do not count, because recording is off in production, a recording belongs to the whole meeting rather than to whoever pressed Record, and counting a two-hour recording against one person would fill their quota by surprise.
They still show in the organization's total.

**Decided here (owner can change):** files in the trash count until deleted forever, because their bytes are still stored, and otherwise trashing would be a way round the quota.

Files a guest shares in a meeting count against nobody, only against the organization's total.
Files of a person who has been deactivated count against nobody once the hand-over has moved their Drive files; their conversation files stay in their conversations and count only in the organization's total, shown to administrators as "Former members".
A file its sender has removed from its conversation (section 1, "Removing a file you sent") counts against nobody from the moment it is removed.

### The quota rule

With usage U, quota Q, and a new file of S bytes:

- The upload is allowed when U + S ≤ Q, so a person can reach exactly 100%.
- The person is in **warning** when U ≥ 90% of Q, computed in whole numbers as `10 × U ≥ 9 × Q`.
- The person is **full** when U ≥ Q.
- If the organization has a total limit T and the organization uses O, the upload also needs O + S ≤ T; the organization's warning and full states follow the same formulas.
- A person with no limit is never in warning or full; the organization's total can still refuse them.
- A quota of 0 is allowed and means the person cannot upload at all.
- Nothing is ever deleted because of a quota: lowering a quota below what somebody uses leaves them full, with all their files.

The check runs twice:

1. When an upload is asked for, with the size the browser declares, so a file that cannot fit is refused before any bytes move.
2. When it is recorded, with the size storage reports, inside a transaction holding a lock for the owner (`pg_advisory_xact_lock` on the owner's id), so two uploads at once cannot both slip under the limit.
   If the recorded size does not fit, the object is removed and the upload is refused with the same message.

A refusal is HTTP 413 with `code: "QUOTA_EXCEEDED"` (a new code in `pkg/errors`), the person's `usedBytes` and `quotaBytes`, and words a person can read, one of:

- "You have used all 5 GB of your storage, so new files cannot be uploaded. Delete files in Drive or empty its trash, or ask an administrator for more space."
- "report.mp4 is 800 MB, and you have 120 MB of your 5 GB left. Delete files in Drive or empty its trash, or ask an administrator for more space."
- "Your organization has used all of its 500 GB of storage, so new files cannot be uploaded. Ask an administrator."

The web shows the message where the upload was tried, with a "See storage" link to Settings, Storage.

### Organization settings and quotas: data

Migration `0069_storage_quotas`:

```sql
CREATE TABLE org_storage_settings (
    org_id               UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    default_quota_bytes  BIGINT NOT NULL DEFAULT 5368709120 CHECK (default_quota_bytes >= 0),
    -- NULL: the organization has no total limit (the default).
    org_quota_bytes      BIGINT CHECK (org_quota_bytes >= 0),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by           UUID REFERENCES users(id) ON DELETE SET NULL
);

-- A person's own quota. No row: the organization's default.
-- A row with quota_bytes NULL: no limit for this person.
CREATE TABLE storage_quotas (
    user_id      UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id       UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    quota_bytes  BIGINT CHECK (quota_bytes >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by   UUID REFERENCES users(id) ON DELETE SET NULL
);

-- Summing a person's conversation files quickly.
CREATE INDEX idx_attachments_uploader_live ON attachments(uploaded_by) WHERE deleted_at IS NULL;
CREATE INDEX idx_call_message_files_uploader ON call_message_files(uploaded_by_user) WHERE uploaded_by_user IS NOT NULL;

-- The new permission reaches existing admin roles, as 0060 did for leave.approve.
UPDATE roles SET permissions = permissions || '["storage.manage"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'storage.manage';
```

An organization without a row in `org_storage_settings` behaves as if it had the defaults; the row is written the first time an administrator saves.
Usage is computed with one query over its sources, not kept in a counter, so it cannot drift; at the sizes TeamUp runs (tens to hundreds of people) a sum over indexed rows is cheap, and the query is the one place Mail adds its source.

Migration 0069 also adds, for removing a file you sent:

```sql
ALTER TABLE attachments ADD COLUMN removed_at TIMESTAMPTZ;
ALTER TABLE attachments ADD COLUMN removed_by UUID REFERENCES users(id) ON DELETE SET NULL;
-- Set once the object is confirmed gone from the bucket; until then the sweep keeps trying.
ALTER TABLE attachments ADD COLUMN bytes_deleted_at TIMESTAMPTZ;
ALTER TABLE call_message_files ADD COLUMN removed_at TIMESTAMPTZ;
ALTER TABLE call_message_files ADD COLUMN removed_by UUID REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE call_message_files ADD COLUMN bytes_deleted_at TIMESTAMPTZ;
```

A removed row stops counting in usage as soon as `removed_at` is set.

`internal/auth/permissions.go` gains `PermStorage = "storage.manage"` in the Organization area: "Manage storage", "How much each person and the organization may store, everybody's usage, the size of every team folder, and changing the organization folder."

---

## 1. Quotas and usage (stage 1)

### Design

Routes, all under `/api`:

| Route | Who | What |
| --- | --- | --- |
| `GET /storage/me` | any member | `{usedBytes, quotaBytes (null for no limit), state: "ok" \| "warning" \| "full", orgState, breakdown: {myFiles, trash, chat, tasks, meetings}}` |
| `GET /storage/settings` | `storage.manage` | `{defaultQuotaBytes, orgQuotaBytes, orgUsedBytes, orgState}` |
| `PUT /storage/settings` | `storage.manage` | sets `defaultQuotaBytes` and `orgQuotaBytes` (null for no limit) |
| `GET /storage/people` | `storage.manage` | every active member: `{userId, name, usedBytes, quotaBytes, quotaIsDefault, state}`, plus `formerMembersBytes` and `guestBytes` |
| `PUT /storage/people/:id` | `storage.manage` | `{mode: "default" \| "custom" \| "unlimited", quotaBytes}` |
| `GET /storage/teams` | `storage.manage` | every team: `{teamId, name, memberCount, membersUsedBytes, teamFolderBytes}` |
| `GET /storage/changes` | `storage.manage` | the latest 50 storage audit rows, newest first |

A team's `membersUsedBytes` is the sum of its direct members' usage, so a person on two teams counts in both; `teamFolderBytes` is the size of the files in the team folder, whoever owns them.
Until stage 2 ships, `myFiles` and `trash` are 0 and `teamFolderBytes` is 0.

The check is wired into every path that stores a person's bytes:

- `internal/files`: `GenerateUploadURL` and `InitiateMultipart` (declared size), `RecordAttachment` and `CompleteMultipart` (stored size), for `chat` and `tasks` only.
- `internal/calls`: `PrepareChatFile` (declared size) and `claimChatFiles` (stored size) for members; `PrepareGuestChatFile` checks only the organization's total.
- `internal/chat` forwarding: a forward that copies files checks the total size of the copies against the forwarder before copying anything; a forward with no files is never refused.

**Removing a file you sent** (owner decision, 17 December 2026): a sender can remove a file they sent from its conversation at any time, and the space it took is freed.

- It is in stage 1 because stage 1 is where uploads start being refused, and before Drive exists most of a person's usage is what they sent in conversations; the way to free that space has to ship with the refusal.
  Stage 6 adds the same action to Drive's Shared in conversations list.
- Routes:
  - `POST /api/files/:id/remove` for a sent chat file or task comment file (a row in `attachments`).
  - `POST /api/calls/:callId/chat/files/:fileId/remove` for a sent file in a meeting's chat (a row in `call_message_files`).
- Who: only the member who uploaded that row (`attachments.uploaded_by`, `call_message_files.uploaded_by_user`), at any time; the 3-minute window for editing or deleting a message does not apply.
  Anybody else, including administrators with `channels.all`, `tasks.all`, `meetings.all` or `storage.manage`, gets 404, the same answer as for a file that does not exist.
  Guests cannot remove meeting files: they have no account, and their files count against nobody.
- Only a sent file can be removed; a file not yet sent is thrown away with the existing discard routes, and `remove` answers 404 for it.
- What happens:
  1. In one transaction, `removed_at` and `removed_by` are set; from then usage leaves it out, every link route (`/api/files/download-url`, the meeting chat's file link, Drive's Save to Drive) answers 404 "File removed by the sender", and listings return the file as `{id, removed: true}` without its name, size, type or key.
  2. After the commit the object is deleted from the bucket and `bytes_deleted_at` is set.
     If storage refuses, the hourly sweep that already removes abandoned uploads deletes the objects of removed rows whose `bytes_deleted_at` is empty, until it succeeds.
- **Decided here (owner can change):** the bytes are deleted at once, not put in a trash, because the person is taking the file away from a place other people read, there is nowhere to restore it to, and a trash would keep counting against them (files in the trash count until deleted forever), which is the opposite of what removing is for.
- A presigned link somebody fetched before the removal stops working as soon as the object is deleted, which is normally immediate; at worst, if storage refused the delete, it works until its 1-hour life ends, since the sweep runs hourly and the link expires within the hour anyway.
- The message, its text, its reactions, its thread and its other files stay; the removed file shows in its place as "File removed by the sender", and a message that carried only that file stays with only that line.
  People who have the conversation open see the change without reloading, through the same WebSocket event an edited message sends (for the meeting chat, the same data packet a new meeting chat message uses).
- A forwarded copy is a separate row and object uploaded by the forwarder, so the original sender's removal does not touch it; it counts against the forwarder, who can remove it themselves.
  A copy somebody saved into Drive (stage 6) is likewise theirs and stays.
- UI: the menu of each file the person sent (on `AttachmentChip`, in chat, task comments and a meeting's chat) gains "Remove file", which asks "Remove report.pdf from this conversation? Nobody will be able to open it, and it will no longer count towards your storage. This cannot be undone." with Remove and Cancel.
  It is not offered on files other people sent.

Each audited change writes `audit_logs` with `resource_type` `storage`, `action` one of `storage.default_quota_changed`, `storage.org_quota_changed`, `storage.person_quota_changed`, and `old_value` and `new_value` as JSON.

UI:

- **Settings, Storage** (a new card on `SettingsPage.tsx`, also reachable as `/settings?tab=storage`): a bar and "1.2 GB of 5 GB used", or "1.2 GB used, no limit"; the breakdown My files, Trash, Chat, Task comments, Meetings; at warning an amber note "You have used 90% of your storage."; at full a red note with the refusal words; a link "Open Drive" once stage 2 ships.
- **Banner** (in `Layout.tsx`, above the page, below the header): amber at warning, "You have used 4.6 GB of your 5 GB. Delete files you no longer need, or ask an administrator for more space.", with "See storage" and a close button that hides it for 24 hours in this browser; red at full, "Your storage is full, so new files cannot be uploaded.", which cannot be closed.
  The organization being full shows the red banner to everybody with the organization's words.
  Administrators with `storage.manage` also see an amber banner when the organization is in warning.
  The banner reads `GET /storage/me`, refetched after every upload, delete and empty trash, on window focus, and every 5 minutes.
- **Organization, Storage** (a new tab in `AdminPage.tsx`, shown to `storage.manage`):
  - The organization's total used, and its limit or "No limit", with Edit.
  - Default for each person, "5 GB", with Edit.
  - People: name, used, quota ("5 GB (default)", "20 GB", "No limit"), a bar, and Edit, sortable by used, searchable with `memberSearch`; then a "Former members" row and a "Guests in meetings" row, without Edit.
  - Teams: name, members, members' usage, team folder.
  - Recent changes: who changed which quota from what to what, and when.
  - The quota dialog takes a number in GB with up to one decimal, from 0 to 102,400 (100 TB), or "Default" or "No limit"; a number outside that range is refused next to the field.
  - Phone: the tables become cards, one per person or team, with the same facts.

### Acceptance criteria

Backend (`internal/quota`, `internal/files`, `internal/calls`, `internal/chat`):

- Q-1 A member with no `storage_quotas` row in an organization with no `org_storage_settings` row has `quotaBytes` 5,368,709,120 from `GET /storage/me`.
- Q-2 Migration 0069 deletes no file, attachment or object; a member who already uses more than 5 GB is "full" after it, with every file still there.
- Q-3 Usage counts chat files, task comment files and meeting chat files the person uploaded, and stops counting a chat file once its message is deleted and a task file once its comment's task is deleted.
- Q-4 Usage does not count profile pictures, branding, exports or call recordings.
- Q-5 A file a guest shares in a meeting adds nothing to any person's usage and adds its size to `guestBytes` and the organization's usage.
- Q-6 With Q = 1,000 bytes: at U = 899 the state is "ok"; at U = 900 it is "warning"; at U = 999 it is "warning"; at U = 1,000 it is "full".
- Q-7 With Q = 1,000 and U = 900, a 100-byte chat upload is allowed and leaves U = 1,000 and the state "full".
- Q-8 With Q = 1,000 and U = 1,000, asking for a 1-byte chat upload URL answers 413 with `code` `QUOTA_EXCEEDED`, the "used all" message, `usedBytes` 1,000 and `quotaBytes` 1,000, and no object is created.
- Q-9 With Q = 1,000 and U = 950, asking to upload a 100-byte task comment file answers 413 with the "is 100 bytes, and you have 50 bytes of your ... left" message.
- Q-10 A person who is full can still send a chat message with no files, post a task comment with no files, and forward a message with no files.
- Q-11 A person who is full who forwards a message carrying a file is refused with 413, and nothing is forwarded to any target.
- Q-12 A member who is full is refused when adding a file to a meeting's chat; a guest in the same meeting can still add one.
- Q-13 With Q = 1,000 and U = 0, two 600-byte uploads both get upload URLs; the first to be recorded succeeds, the second is refused with 413 when recorded, its object is removed from the bucket, and U ends at 600.
- Q-14 A multipart upload whose stored size would pass the quota at completion is refused, its object removed, and its `multipart_uploads` row gone.
- Q-15 A person with "No limit" is never "warning" or "full" and is never refused by their own quota, however much they upload.
- Q-16 With the organization's limit T = 10,000 and O = 10,000, a member with plenty of personal room is refused with the organization's message, and a guest's meeting file is refused too.
- Q-17 With T unset, the organization is never "warning" or "full".
- Q-18 Setting a person's quota to 0 makes them "full"; setting it below their usage keeps every file and makes them "full".
- Q-19 `PUT /storage/people/:id` with mode "default" removes their row so they follow later changes to the default.
- Q-20 Changing the default quota changes the quota of everybody on the default and of nobody with a custom quota or "No limit".
- Q-21 Without `storage.manage`, every `/storage/*` route except `/storage/me` answers 403, including for somebody with `members.manage` only.
- Q-22 `PUT /storage/people/:id` for a user in another organization answers 404 and changes nothing.
- Q-23 Every quota change writes one `audit_logs` row with the actor, the action, and the old and new values; `GET /storage/changes` returns it.
- Q-24 Migration 0069 gives `storage.manage` to existing system admin roles, and the owner role keeps `*`; a custom role gets it only when ticked on the Roles screen.
- Q-25 `GET /storage/teams` counts a person on two teams in both teams' `membersUsedBytes`.

UI (`meetings.y-drive-quota.spec.ts`):

- Q-26 Settings shows a Storage card with the used amount, the quota, a bar and the breakdown; phone and dark screenshots.
- Q-27 At warning the amber banner shows on every page with the used and quota amounts; closing it hides it, and a reload within 24 hours keeps it hidden.
- Q-28 At full the red banner shows, has no close button, and the Settings card shows the refusal words.
- Q-29 Attaching a file in a channel while full shows the refusal message beside the composer with a "See storage" link, and the file is not staged.
- Q-30 Organization shows a Storage tab only to `storage.manage`; a member without it who opens `/organization?tab=storage` does not see storage figures.
- Q-31 An administrator sets a person's quota to 20 GB; their row shows "20 GB" and the person's Settings shows 20 GB after a reload.
- Q-32 Entering 0.05 or 200000 GB shows an error next to the field and saves nothing.
- Q-33 On a phone the People and Teams lists are cards with no horizontal scrolling; screenshot.

Removing a file you sent, backend (`internal/files`, `internal/chat`, `internal/tasks`, `internal/calls`):

- Q-34 A removes a chat file A sent two days ago: the answer is 200, A's usage drops by its size at once, and the object is gone from the bucket.
- Q-35 Afterwards B, a member of the channel, gets 404 asking for its download link, and the channel's history returns it as `{id, removed: true}` with no name, size or key.
- Q-36 A presigned link B fetched before the removal answers 404 from storage after it.
- Q-37 With storage made to refuse the delete, the removal still succeeds, usage still drops, B's old link still works, and the next sweep deletes the object and sets `bytes_deleted_at`, after which the link fails.
- Q-38 The same works for a file on a task comment and for a file A sent in a meeting's chat; for the meeting file, a guest in the call then gets 404 for it.
- Q-39 B, and an administrator holding every permission, asking to remove A's file get 404, and nothing changes.
- Q-40 A guest has no route to remove a meeting file.
- Q-41 B forwards A's message with the file; A removes the original; B's forwarded copy still opens for the people in its conversation and still counts against B.
- Q-42 The message's text, reactions, replies and other files are unchanged; a message that carried only the removed file is still in the history.
- Q-43 Removing an already removed file, or a file not yet sent, answers 404.
- Q-44 A person who is full removes enough sent files to drop below the quota, and their next upload is allowed.

Removing a file you sent, UI (`meetings.y-drive-quota.spec.ts`):

- Q-45 In a channel, A's own file has "Remove file" in its menu and B's file does not; confirming shows "File removed by the sender" for A and, without a reload, for B; phone and dark screenshots.
- Q-46 The same works on a task comment and in a meeting's chat.
- Q-47 A person at full removes a large file they sent, and the red banner disappears at its next refresh.

---

## 2. My files (stage 2)

### Design

Migration `0070_drive_items`:

```sql
CREATE TABLE drive_items (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    space_kind       VARCHAR(10) NOT NULL CHECK (space_kind IN ('personal', 'team', 'org')),
    space_user_id    UUID REFERENCES users(id) ON DELETE CASCADE,
    space_team_id    UUID REFERENCES teams(id) ON DELETE CASCADE,
    parent_id        UUID REFERENCES drive_items(id) ON DELETE CASCADE,  -- NULL only for a space's root
    kind             VARCHAR(6) NOT NULL CHECK (kind IN ('folder', 'file')),
    name             VARCHAR(255) NOT NULL,
    owner_id         UUID REFERENCES users(id) ON DELETE SET NULL,      -- NULL for team and organization roots
    object_key       TEXT UNIQUE,                                         -- files only
    content_type     VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes       BIGINT NOT NULL DEFAULT 0,
    link_access      VARCHAR(6) NOT NULL DEFAULT 'none' CHECK (link_access IN ('none', 'viewer')),
    handed_over_from UUID REFERENCES users(id) ON DELETE SET NULL,
    created_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    trashed_at       TIMESTAMPTZ,
    trashed_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    -- The item somebody put in the trash: itself, or the folder it was inside.
    trash_root_id    UUID REFERENCES drive_items(id) ON DELETE CASCADE,
    -- Where a trashed item goes back to.
    trashed_from_id  UUID REFERENCES drive_items(id) ON DELETE SET NULL,
    CHECK ((space_kind = 'personal') = (space_user_id IS NOT NULL)),
    CHECK ((space_kind = 'team') = (space_team_id IS NOT NULL)),
    CHECK ((kind = 'file') = (object_key IS NOT NULL)),
    CHECK (kind = 'file' OR size_bytes = 0)
);

-- One root per space.
CREATE UNIQUE INDEX drive_root_personal ON drive_items(space_user_id) WHERE parent_id IS NULL AND space_kind = 'personal';
CREATE UNIQUE INDEX drive_root_team ON drive_items(space_team_id) WHERE parent_id IS NULL AND space_kind = 'team';
CREATE UNIQUE INDEX drive_root_org ON drive_items(org_id) WHERE parent_id IS NULL AND space_kind = 'org';
-- Names are unique in a folder, ignoring case, among items not in the trash.
CREATE UNIQUE INDEX drive_name_in_folder ON drive_items(parent_id, lower(name)) WHERE trashed_at IS NULL;
CREATE INDEX drive_children ON drive_items(parent_id);
CREATE INDEX drive_owner_files ON drive_items(owner_id) WHERE kind = 'file';
CREATE INDEX drive_trash ON drive_items(org_id, trashed_at) WHERE trashed_at IS NOT NULL AND trash_root_id = id;
CREATE INDEX drive_name_search ON drive_items USING gin (lower(name) gin_trgm_ops);
```

Rules:

- A name is 1 to 255 characters after trimming spaces, and may not contain `/`, a control character, or be `.` or `..`.
- Uploading, saving or restoring an item whose name is taken in that folder keeps both: the new one becomes "name (2).ext", then "(3)", and so on.
  Renaming or making a folder with a taken name is refused with 409 and "There is already something called Plans in this folder.".
  **Decided here (owner can change):** no version history and no "replace" prompt in v1, because keeping both never loses anything and versions are a later feature with their own storage cost.
- Folders nest at most 20 deep, counted from the space's root, as teams do; a move or a folder upload that would pass that is refused with "Folders can be at most 20 deep.".
- A space's root cannot be renamed, moved, trashed or shared with link access; My files' root cannot be shared at all.
- A move within a space needs editor on the item's current folder and on the destination.
  A move into another space needs the mover to own the item, and for a folder to own every file inside it; otherwise it is refused with "Only the owner of Q4 plan can move it out of Sales.".
  Moving a folder into itself or below itself is refused.
- Moving keeps an item's own grants and link access; what it inherited changes with where it now is.
- Single-file limit is `MaxUploadBytes`, as everywhere.
- Downloads and previews use presigned links that work for 1 hour, served through `servingParams`, the same lifetime as chat files, long enough to seek through a video.
  A link already handed out keeps working until it expires even if access is taken away; that is today's behaviour for chat files too.

Routes, all under `/api/drive`, all scoped to the caller's organization; an item the caller may not see answers 404 whatever the reason, so its existence is never revealed:

| Route | Needs | What |
| --- | --- | --- |
| `GET /spaces` | member | `{myFiles: rootId, teams: [{teamId, name, rootId}], organization: rootId}`; roots are made here when missing |
| `GET /folders/:id` | viewer | `{folder, path: [{id, name}], role, items: [...]}`, items carrying `id, kind, name, sizeBytes, contentType, ownerName, updatedAt, updatedByName, role, shared, linkAccess` |
| `POST /folders` | editor on parent | `{parentId, name}` |
| `PATCH /items/:id` | editor | `{name}` |
| `POST /items/move` | see the move rules | `{ids, parentId}`, all or nothing |
| `POST /uploads` | editor on parent, quota | `{parentId, filename, size, contentType}`; answers a single PUT URL or a multipart plan, as `/files/upload-url` and `/files/multipart` do |
| `POST /uploads/:id/complete` | the uploader | stats the object, checks the quota again, records the item, answers it |
| `DELETE /uploads/:id` | the uploader | throws away an upload not yet completed |
| `GET /items/:id/link?inline=1` | viewer | a 1-hour presigned link |
| `POST /items/trash` | editor on each item's folder | `{ids}`, all or nothing |
| `GET /trash` | member | items the caller trashed or owns that are trash roots, with `trashedAt`, `trashedByName`, `deletesOn` |
| `POST /items/restore` | owner or who trashed it | `{ids}` |
| `POST /items/delete-forever` | owner | `{ids}`, items already in the trash only |
| `POST /trash/empty` | member | deletes forever every trash root the caller owns |

Multipart reuses `internal/files` (`planParts`, part signing, resume, the abandoned-upload sweep) with a Drive record step in place of `attachments`: the plan's category is `drive` and its ref is the parent folder, and its access check asks `internal/drive` whether the caller is still an editor of that folder.
An upload's item id is fixed when it is asked for, so its key `org-<org>/drive/<itemId>/...` is known before any bytes go up.

Trash:

- Trashing a folder trashes everything inside it, all with the folder as their `trash_root_id`, and the trash shows the folder once.
- Items in the trash are hidden from folders, search, Shared with me and links; a link to a trashed item answers 404 to everybody but its owner, whose page says "This file is in the trash" with Restore.
- Restore puts an item back where it was trashed from; if that folder is gone or itself in the trash, it goes to the owner's My files root.
- **Decided here (owner can change):** items stay in the trash for 30 days, then are deleted forever by an hourly sweep (rows and objects), because 30 days is what Google Drive and the Mail design's Spam folder use, so people meet one number across the suite, and it is long enough to cover a holiday.
  This is not the quota deleting anything: a person put them in the trash.
- Trash counts against the owner until deleted forever, and the Settings breakdown shows it separately so people know emptying it frees space.

UI (`web/src/features/drive/`):

- Nav: "Drive" in `Sidebar.tsx` after Tasks, with the `HardDrive` icon and a `go.drive` shortcut on the next free key; on the phone `BottomNav.tsx` gets Drive between Tasks and Settings.
  **Decided here (owner can change):** Drive is a sixth bottom tab on the phone, because files are something people reach for on the phone (a photo to share, a PDF to read) and hiding Drive behind a menu makes it undiscoverable; at 360 pixels six labels still fit.
- Routes: `/drive` (My files), `/drive/folder/:id`, `/drive/f/:id` (a file opened in its preview over its folder), `/drive/trash`; later stages add `/drive/shared`, `/drive/conversations`, `/drive/search`.
- Layout on a laptop: a left column with My files, (stage 4) Shared with me, (stage 5) Team folders and Organization, (stage 6) Shared in conversations, Trash, and the storage bar at the bottom; the main area has the breadcrumb path, Upload, New folder, and a list with Name, Owner, Modified, Size.
- Phone: the left column becomes a section picker at the top, the list shows name, size and date on two lines, actions are under a "More" button on each row, and Upload is a round button at the bottom right above the bottom tabs.
- Uploading many: the file chooser takes several files; each goes up through `uploadFile`, three at a time, and an upload panel at the bottom right lists each with progress, a cancel button, and its error if it fails; the panel stays when moving between folders and closes by itself 5 seconds after the last finishes without error.
- Drag and drop: `useFileDrop` with `DropOverlay` over the list ("Drop to upload to Plans"); a drop on a folder row uploads into that folder.
- Opening a file uses the chat's viewers: `ImageLightbox` for pictures (left and right go through the folder's pictures), `PdfViewer` for PDFs, the media players for audio and video, and for anything else a panel with the name, size, owner and a Download button.
- Selecting: a checkbox per row, shift-click for a range, and a bar with Download, Move, Move to trash; on the phone a long press starts selecting.
- Move opens a folder picker that starts in the current space and shows only folders the person can edit.
- Move to trash shows "Moved to trash." with Undo for 10 seconds.
- Keyboard: Enter opens, F2 renames, Delete moves to trash, all listed in the shortcuts sheet.
- Empty states:
  - My files: "Nothing here yet. Upload files or drop them here." with Upload and New folder.
  - A folder: "This folder is empty. Drop files here or press Upload." (for a viewer: "This folder is empty.")
  - Trash: "The trash is empty. Things in the trash are deleted forever after 30 days."
- Errors: a list that fails to load shows "Could not load this folder." with Try again; a refused upload shows its reason in its row of the upload panel; a quota refusal also shows "See storage".
- What's new gains an area `drive` and an entry for this stage.

### Acceptance criteria

Backend (`internal/drive`):

- MF-1 `GET /spaces` for a new member makes their My files root and returns it; calling it twice returns the same id.
- MF-2 A member makes a folder "Plans" in My files and uploads a 1,000-byte file into it; the folder lists the file with its stored size, and the member's usage rises by 1,000.
- MF-3 The recorded size is what storage holds, not what was declared: a single-PUT upload whose body differs from its declared size is refused by storage, and nothing is recorded.
- MF-4 A file's key starts `org-<org>/drive/<itemId>/` and does not change after rename, move, sharing or hand-over.
- MF-5 `GET /api/files/download-url` with a Drive key answers 403 and logs `file_access_refused` with reason `unknown_category`.
- MF-6 Uploading "a.pdf" into a folder that has "A.PDF" makes "a (2).pdf"; uploading it again makes "a (3).pdf".
- MF-7 Renaming to a name taken in the same folder (ignoring case) answers 409 with the message; renaming to "", "a/b", ".", ".." or 256 characters answers 400.
- MF-8 Making a folder 21 levels deep answers 400 with "Folders can be at most 20 deep."
- MF-9 Moving a folder into its own sub-folder answers 400, and nothing moves.
- MF-10 Moving two items where one name clashes in the destination moves neither (all or nothing) and answers 409.
- MF-11 Another member asking for `GET /folders/:id`, `GET /items/:id/link`, `PATCH`, move, trash or restore on somebody's My files item gets 404, including a holder of `storage.manage`.
- MF-12 A member of another organization gets 404 for every Drive route on the item.
- MF-13 A request without a session gets 401; a guest's meeting token gives no way into any `/api/drive` route.
- MF-14 A deactivated member's next request gets 401.
- MF-15 Asking to upload with Q = 1,000 and U = 1,000 answers 413 `QUOTA_EXCEEDED` and makes no item; completing an upload that no longer fits removes the object and makes no item.
- MF-16 With U = 900 of Q = 1,000, uploading exactly 100 bytes into Drive is allowed; U is then 1,000 and the state "full".
- MF-17 Trashing a folder with three files hides all four from listings; the trash shows the folder once; usage is unchanged.
- MF-18 Restoring the folder brings back all four to where they were; restoring a file whose folder was deleted forever puts it in the owner's My files root; restoring into a folder that now has the same name gives "name (2)".
- MF-19 Only the owner or the person who trashed an item may restore it; anybody else gets 404.
- MF-20 Delete forever by the owner removes the rows and the objects from the bucket and lowers usage at once; by anybody else it answers 404 or 403 and removes nothing.
- MF-21 Empty trash deletes forever only items the caller owns; an item the caller trashed but somebody else owns stays.
- MF-22 The sweep deletes forever items trashed 30 days and 1 minute ago, rows and objects, and leaves items trashed 29 days and 23 hours ago.
- MF-23 A link to a trashed file answers 404 to a person it is shared with, and the owner's page says it is in the trash.
- MF-24 Roots cannot be renamed, moved or trashed: each answers 400.
- MF-25 An upload asked for into a folder the caller has since lost editor on is refused when its parts are signed and when it is completed.

UI (`meetings.y-drive-myfiles.spec.ts`):

- MF-26 Drive is in the sidebar after Tasks and in the phone's bottom tabs between Tasks and Settings, all six labels whole at 360 pixels wide; screenshot.
- MF-27 A new person sees the My files empty state with Upload and New folder; phone and dark screenshots.
- MF-28 Choosing three files uploads all three, the panel shows each finishing, and the list shows them without a reload.
- MF-29 Dropping two files on the list uploads them into the open folder; dropping one on a folder row uploads it into that folder.
- MF-30 Opening a picture shows it in the lightbox; a PDF opens in the PDF viewer; a video plays; a `.zip` shows the panel with Download.
- MF-31 Renaming with F2, making a folder, and moving a file through the folder picker each show at once.
- MF-32 Move to trash shows Undo; pressing it brings the file back; otherwise the file is in Trash with "Deleted forever on" its date.
- MF-33 An upload over quota shows its refusal in the panel with "See storage", and the file is not in the list.
- MF-34 On a phone the list has no horizontal scroll, every row's More button opens Rename, Move, Download and Move to trash, and the upload button does not cover the bottom tabs; phone and dark screenshots.
- MF-35 What's new shows the Drive entry with the `drive` area.

---

## 3. Finding, sorting, folders in and out (stage 3)

### Design

- **Search**: `GET /api/drive/search?q=` finds files and folders whose name contains the words, ignoring case, among every item the caller may see in every space and not in the trash, best match first, at most 50; each result carries its folder path.
  The search box is at the top of Drive; on the phone it opens from a search button.
  Results open `/drive/search?q=`, with "No files or folders called "budget"." when there are none.
  Search covers Drive items only, not files in conversations, which the header's message search already finds.
- **Sort**: by Name (A to Z, ignoring case, numbers in order, so "2" before "10"), Modified, or Size, either way, with folders always first; the choice is remembered in this browser and applies to every folder.
- **Folder upload**: on a laptop, "Upload folder" (an input with `webkitdirectory`) and dropping a folder (read through `webkitGetAsEntry`, a new helper next to `fileDrop.ts`) upload the whole tree.
  `POST /api/drive/folders/tree {parentId, folders: ["Photos", "Photos/2024", ...]}` makes the folders in one transaction and answers each path's id; the top folder takes " (2)" if its name is taken, and the folders under it are new.
  At most 1,000 folders and 5,000 files per folder upload, and the 20-deep limit; past them the upload is refused before anything is made, with the reason.
  The quota is checked for the whole folder's size before anything is made, and then per file as always.
  Folder upload is not offered on the phone, where browsers do not support it.
- **Drag to move**: on a laptop, dragging selected rows onto a folder row or a breadcrumb moves them there, with the same rules as Move.
- **Download a folder or a selection as a zip**: `GET /api/drive/items/:id/zip` and `POST /api/drive/zip {ids}` stream a zip built on the fly from the bucket, with the folder tree inside, files stored without compression.
  At most 2,000 files and 4 GB in one zip, checked before it starts; past that it is refused with "That is too much to download at once. Download the folders inside it one at a time.".
  At most 2 zips are built at once on a server; a third is refused with 429 and "Another download is being prepared. Try again in a minute.".
  **Decided here (owner can change):** folders download as a zip, because a folder that can only be downloaded one file at a time is the first complaint people make about a drive, and a person handing over work or leaving needs their files out; streaming without compression keeps the 2-core server's CPU free and needs no temporary disk, and the limits stop one download from tying up the server's bandwidth.
  A single file still downloads straight from the bucket through its presigned link.

### Acceptance criteria

Backend (`internal/drive`):

- FS-1 Searching "budg" finds "Budget 2026.xlsx" in My files, in a team folder the caller is on, and in a folder shared with them, and not one in somebody's My files that is not shared with them, nor one in the trash.
- FS-2 Search results carry each item's path; at most 50 come back.
- FS-3 `POST /folders/tree` with "Photos", "Photos/2024" and "Photos/2024/May" makes three nested folders and answers their ids; with "Photos" taken, the top becomes "Photos (2)".
- FS-4 A tree with 1,001 folders, or one 21 deep, is refused, and no folder is made.
- FS-5 A folder upload whose total size is over the person's room is refused before any folder is made, with the 413 message.
- FS-6 A zip of a folder holds every file in it at its path inside the folder, byte for byte, and skips items in the trash.
- FS-7 A zip asked for by a viewer works; by somebody with no access answers 404.
- FS-8 A zip of 2,001 files or of more than 4 GB is refused with the message before any bytes are sent.
- FS-9 With two zips being built, a third answers 429.

UI (`meetings.y-drive-find.spec.ts`):

- FS-10 Typing in the search box shows matching files with their paths; a search with no match shows the empty message; phone screenshot.
- FS-11 Sorting by Size puts the largest file first with folders still on top; after a reload the sort is the same.
- FS-12 "10.pdf", "2.pdf" and "a.pdf" sort as 2, 10, a by Name.
- FS-13 Dropping a folder with sub-folders recreates the tree and uploads every file into its place.
- FS-14 Dragging two selected rows onto a folder moves both.
- FS-15 Downloading a folder saves a `.zip` named after the folder.
- FS-16 The phone shows no Upload folder choice; screenshot.

---

## 4. Sharing (stage 4)

### Design

Migration `0071_drive_grants`:

```sql
CREATE TABLE drive_grants (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    item_id     UUID NOT NULL REFERENCES drive_items(id) ON DELETE CASCADE,
    user_id     UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id     UUID REFERENCES teams(id) ON DELETE CASCADE,
    role        VARCHAR(6) NOT NULL CHECK (role IN ('viewer', 'editor')),
    granted_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((user_id IS NULL) <> (team_id IS NULL))
);
CREATE UNIQUE INDEX drive_grant_user ON drive_grants(item_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX drive_grant_team ON drive_grants(item_id, team_id) WHERE team_id IS NOT NULL;
CREATE INDEX drive_grants_for_user ON drive_grants(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX drive_grants_for_team ON drive_grants(team_id) WHERE team_id IS NOT NULL;
```

Routes:

| Route | Needs | What |
| --- | --- | --- |
| `GET /api/drive/items/:id/sharing` | viewer | `{owner, linkAccess, grants: [{id, user or team, role, inherited, fromFolder}]}`; inherited grants come from folders above and cannot be changed here |
| `PUT /api/drive/items/:id/sharing` | editor | `{grants: [{userId or teamId, role}], linkAccess}`; replaces the item's own grants |
| `GET /api/drive/shared` | member | items granted directly to the caller or a team they are on, not owned by them, not in the trash, newest grant first |

- A grant may go to an active member or a team of the same organization; anything else answers 400 and saves nothing.
- A grant to the owner is ignored.
- A team grant follows the team: somebody added to the team can open the item at once, somebody removed loses it at once.
- Link access "viewer" lets every active member of the organization open the item and everything under it as a viewer, if they have the link; it does not list the item in their Shared with me.
- Nobody outside the organization can ever open a Drive link: a link opened without being signed in goes to the sign-in page and comes back after; a member of another organization sees the not-found page.
- **Decided here (owner can change):** link access is viewer only, not editor, because editing is something to give to named people or teams; a link that lets anybody in the organization edit is how files get changed by people nobody can name.
- **Decided here (owner can change):** there is no "ask for access" in v1; the not-found page says "This file does not exist, or you do not have access to it. Ask the person who sent you the link.", without the file's name or owner, so a link reveals nothing about a file the reader may not see.
- Sharing with a person sends them a TeamUp notification, "Asha shared Q4 plan with you", which opens the item; a team grant notifies nobody, so sharing with a large team does not flood it.
- The sharing dialog: a person or team picker (the same search as elsewhere), a Viewer or Editor choice for each, a list of who has access with their role and a Remove button, inherited access shown greyed with "from Plans", the link access switch "Anyone in Acme with the link can view", and "Copy link", which copies `https://<host>/drive/f/<id>` (or `/drive/folder/<id>`) and says "Link copied.".
  On the phone it is a full-screen sheet.
- A shared item shows a small "shared" icon in lists; Shared with me lists name, who shared it, when, and its role.
- Empty state: "Nothing has been shared with you yet."

### Acceptance criteria

Backend (`internal/drive`):

- SH-1 A shares a folder with B as viewer; B can list it, open its files and download it as a zip, and is refused (403) uploading, renaming, moving, trashing and changing sharing.
- SH-2 A shares a folder with B as editor; B can upload into it, rename and move inside it, trash items in it, and change its sharing; B cannot delete forever A's files (403) and cannot move A's file into B's My files (403 with the owner message).
- SH-3 A file B uploads into A's shared folder is owned by B and counts against B, not A; A's usage does not change.
- SH-4 B moving A's file between folders inside A's shared folder leaves it owned by and counting against A.
- SH-5 A moving their own file from My files into a folder shared with a team keeps it counting against A.
- SH-6 A grant on a folder gives the same role on everything under it, including items added after the grant.
- SH-7 A grant to team T lets a member of T open the item; removing that person from T takes it away on their next request; adding somebody to T gives it on their next request.
- SH-8 Moving a shared file out of a shared folder into a folder that is not shared removes B's inherited access and keeps grants made on the file itself.
- SH-9 With link access "viewer", C (any member) can open the item and its contents as a viewer; C cannot edit; the item does not appear in C's Shared with me; with link access "none" again, C gets 404.
- SH-10 A member of another organization gets 404 for a link-shared item; an unsigned request gets 401.
- SH-11 A grant to a user or team of another organization, or to a deactivated member, answers 400 and saves nothing.
- SH-12 A viewer calling `PUT /sharing` gets 403; an inherited grant cannot be removed through a sub-item's `PUT /sharing`.
- SH-13 Sharing with B sends B one notification; sharing with team T sends none.
- SH-14 Setting link access on My files' root, or any grant on it, answers 400.
- SH-15 `GET /shared` lists items granted directly to the caller or their teams, newest first, and not items in the trash or owned by the caller.

UI (`meetings.y-drive-share.spec.ts`, with two people):

- SH-16 A opens Share on a folder, adds B as Editor, and B finds it under Shared with me with A's name, after the notification opens it.
- SH-17 B, as a viewer, sees no Upload, New folder, Rename, Move or Move to trash on that folder.
- SH-18 Copy link copies the address and says so; B opening it lands on the folder.
- SH-19 C opening the link without access sees the not-found page without the file's name; after A turns on link access, C's reload opens it read-only.
- SH-20 The sharing dialog on a phone is a full-screen sheet with nothing cut off; phone and dark screenshots.

---

## 5. Team folders and the organization folder (stage 5)

### Design

- Every team that is not deleted has a team folder named after it, made when first listed; renaming the team renames the folder's root.
- Team members and the team's manager are editors of the whole team folder; the organization's members are viewers of the organization folder; holders of `storage.manage` are editors of the organization folder and see each team folder's size only.
- Editors of the organization folder can share any part of it with people or teams as editors, which is how an organization lets, say, HR keep a "Policies" folder everybody reads.
- Grants and link access work on team and organization folders as in section 4, so a team can share a sub-folder with another team.
- Deleting a team hands its folder over, in the same way as a leaver's files:
  - `GET /api/teams/:id/folder-handover` (whoever may delete the team, `teams.manage`) answers `{defaultReceiverId, fileCount, bytes}`; the default receiver is the team's manager, and with none, the person deleting the team.
  - `DELETE /api/teams/:id?folderTo=<userId>` deletes the team and moves its folder's whole tree, trash included, into the receiver's My files as a folder named "Sales (team folder)" (with " (2)" if taken), in one transaction; if the move fails, the team is not deleted.
    `folderTo` must be an active member of the organization; otherwise 400 and nothing changes.
  - Files keep their owners, so nobody's usage changes; grants on items inside and link access stay, so links keep working; the folder's items carry `handed_over_from_team` (a nullable column added to `drive_items` by this stage's migration, `0072_drive_team_handover`) and show "From the Sales team folder".
  - The receiver gets a notification: "The Sales team's folder is now in your Drive, in the folder Sales (team folder)."
  - The delete-team dialog in `AdminPage.tsx` gains "Give the team's folder to", a member picker set to the default, with the count and size; it is not shown when the folder is empty, and an empty folder is simply removed.
  - **Decided here (owner can change):** the default receiver is the team's manager, because they ran the team and are the person most likely to know what its files are; administrators do not see inside team folders (owner decision), so without a receiver the files would be reachable by nobody.
- A team folder whose team still exists but has no members and no manager can be opened by nobody; an administrator who needs it adds themselves to the team on the Teams screen, where everybody can see the change, or deletes the team and receives the folder.
- The Organization, Storage tab lists every team folder's size, with no way to open it.
- In Drive's left column: "Team folders" lists the person's teams' folders (hidden when they are on none), and "Organization" opens the organization folder.
- Empty states: a team folder, "Nothing in Sales's folder yet. Everybody on the team can add files here."; the organization folder, for a viewer, "Nothing here yet. Files your organization shares with everybody appear here."
- A team folder hand-over writes an `audit_logs` row (`drive.team_folder_handed_over`) with the actor, the team, the receiver, the file count and the bytes.

### Acceptance criteria

Backend (`internal/drive`):

- TF-1 `GET /spaces` lists a folder for every team the member is directly on, and not for teams they are not on, nor for sub-teams of their team.
- TF-2 A team member can upload into the team folder; the file counts against them; another member can rename, move and trash it but not delete it forever.
- TF-3 A non-member gets 404 for the team folder and its contents, unless a grant or link access gives them access.
- TF-4 The team's manager who is not a member is an editor.
- TF-5 Every active member can list and download from the organization folder and is refused (403) uploading to it, unless granted editor.
- TF-6 A holder of `storage.manage` who is not on a team and does not run it gets 404 for that team folder and every item in it, sees its size in `GET /storage/teams`, is an editor of the organization folder, and gets 404 on anybody's My files.
- TF-7 Renaming a team renames its folder's root; the folder's items are unchanged.
- TF-8 Deleting team Sales, whose manager is M, without `folderTo` moves its folder's tree into M's My files as "Sales (team folder)"; its former members then get 404 for it unless a grant or link access gives them access; every file still counts against the same owner; one audit row is written and M gets one notification.
- TF-13 Deleting a team with `folderTo` = R gives the folder to R; with `folderTo` naming a deactivated member or a member of another organization the answer is 400 and the team is not deleted; a hand-over forced to fail leaves the team and its folder as they were.
- TF-14 Deleting a team with no manager and no `folderTo` gives the folder to the person deleting it; deleting a team whose folder is empty makes no folder anywhere.
- TF-15 A link to a file in the deleted team's folder that had link access "viewer" still opens for any member afterwards.
- TF-9 A team folder's root cannot be renamed through Drive, moved or trashed (400).

UI (`meetings.y-drive-teams.spec.ts`):

- TF-10 A member on two teams sees both under Team folders and the Organization entry; a member on no team sees no Team folders heading; phone screenshot.
- TF-11 A team member uploads into the team folder and a teammate sees the file after opening the folder.
- TF-12 The organization folder shows no Upload to a member who is only a viewer, and the viewer empty state.
- TF-16 The delete-team dialog shows "Give the team's folder to" with the manager chosen and the count and size; after confirming, the folder is in that member's Drive; phone and dark screenshots.
- TF-17 An administrator not on a team sees no entry for its folder in Drive, and sees its size in Organization, Storage with no way to open it.

---

## 6. Drive and conversations (stage 6)

### Design

**Shared in conversations** (`/drive/conversations`): the files the person sent that count against them, apart from My files, read-only except that the sender can remove one.

- `GET /api/drive/conversations?kind=chat|tasks|meetings&sort=date|size` lists the person's own sent chat files (not deleted, message not deleted), task comment files, and meeting chat files (sent), each with its name, size, date sent, and where: the channel's name or "Direct message with Ravi", the task's title, or the meeting's title.
- Each row offers Preview, Download, Open where it was sent, and Save to My files.
  "Open where it was sent" goes to the message, the task, or the meeting's page, and is greyed with "You are no longer in this conversation" when the person cannot open it any more; the person can still preview and download their own file there.
- There is no rename, move or trash there: a file in a conversation belongs to the conversation.
  Each row does have "Remove from conversation", the action stage 1 added to the message's own menu, with the same confirmation, route and effect; the row then leaves the list.
- Sorting by size lets a person see what is filling their quota.
- Empty state: "Files you send in chats, task comments and meetings show here. They count towards your storage."
- **Decided here (owner can change):** the section lists only files the person sent, which is what counts against them, and not files others sent to them, which they already find in each conversation.

**Save a conversation file to Drive**: `POST /api/drive/save {source: {kind: "chat" | "tasks" | "meetings", id}, parentId}`.

- The person must be able to open the file where it is (the same checks as downloading it there) and be an editor of the destination folder.
- The bytes are copied inside the bucket (`files.CopyObject`) to a new Drive key; the new item is owned by and counts against the person saving it, and the quota is checked first.
- `AttachmentChip`'s menu in chat, on task comments and in a meeting's chat (members only) gains "Save to Drive", which opens a folder picker starting at My files and then says "Saved to Drive, in Plans." with Open.
- This is the same path Mail will use for "Save attachments to Drive".

**Send a Drive file into a conversation or a task**:

- From Drive, a file's "Send to..." opens a picker of conversations (as Forward has) and tasks; from the chat composer and task comment box, the paperclip gains "From Drive", which opens a Drive file picker.
- `POST /api/drive/items/:id/send {channelIds, message}` and `POST /api/drive/items/:id/attach {taskId}` need viewer on the file and the right to post in each conversation or comment on the task.
- The file is copied into the conversation's or task's key as an ordinary attachment, uploaded by the sender, exactly as forwarding does, so everybody there can open it whatever the Drive file's sharing, and deleting or unsharing the Drive file later does not break the message.
- The copy counts against the sender like any file they send, the quota is checked first, and the picker says so: "Sends a copy (12 MB). It counts towards your storage."
- Up to 10 files at once, as a chat message carries; up to 10 conversations, as forwarding allows.
- Not in v1: sending from Drive into a meeting's chat, which takes small files only and has guests.
- **Owner decision (17 December 2026):** sending a Drive file sends a copy, not a link, counted against the sender, because a file in chat is opened by whoever is in the conversation (that is how chat access works today and why forwarding copies), and a link would show "no access" to everybody the file was not shared with; the cost is that the bytes count twice for the sender.

### Acceptance criteria

Backend (`internal/drive`, `internal/chat`, `internal/tasks`):

- SC-1 `GET /conversations` lists a chat file, a task comment file and a meeting file the caller sent, each with where it was sent, and not files other people sent.
- SC-2 A chat file whose message is deleted is no longer listed and no longer counts.
- SC-3 A person who has left a channel still sees their file from it, can download it, and gets `canOpenSource: false`.
- SC-4 The Shared in conversations items cannot be renamed, moved or trashed through any Drive route (404).
- SC-18 A file removed from its conversation is no longer listed and no longer counts.
- SC-5 Saving a chat file into My files makes a new Drive item owned by the saver with its own key, the same bytes, and adds its size to the saver's usage; the chat file is unchanged.
- SC-6 Saving a file from a channel the caller is not in answers 404; saving into a folder where the caller is a viewer answers 403.
- SC-7 Saving when the file does not fit answers 413 and copies nothing.
- SC-8 Sending a Drive file into two channels makes one message in each with an attachment uploaded by the sender, under each channel's chat key, and adds its size twice to the sender's usage.
- SC-9 A member of the target channel who has no access to the Drive file can open the sent copy.
- SC-10 Sending into a channel the caller cannot post in, or a file the caller cannot view, answers 403 or 404, and nothing is sent anywhere.
- SC-11 Sending when full answers 413 and nothing is sent.
- SC-12 Trashing and deleting forever the Drive file afterwards leaves the sent copies openable.
- SC-13 Attaching a Drive file to a task adds it to a new comment from the sender, opened by anyone who can open the task.

UI (`meetings.y-drive-conversations.spec.ts`):

- SC-14 After sending a file in a channel, Shared in conversations lists it with the channel's name; sorting by size puts the largest first; phone screenshot.
- SC-15 "Save to Drive" on a chat file, choosing Plans, says where it was saved, and the file is in Plans.
- SC-16 "From Drive" in the composer picks a Drive file, shows the copy note with its size, and sends it; the other member opens it in the channel.
- SC-17 A meeting chat file shows "Save to Drive" to a member and not to a guest.
- SC-19 "Remove from conversation" on a row, confirmed, takes the row out of the list, lowers the Settings usage, and the conversation shows "File removed by the sender".

---

## 7. Leaver hand-over (stage 7)

### Design

When an administrator deactivates somebody, they choose who receives the person's Drive files: their manager by default.

- `GET /api/users/:id/handover` (`members.manage`) answers `{defaultReceiverId, fileCount, bytes, receivers: [...]}`, where the default is the person's nearest manager on the org chart (as `approvers` finds them; with several at the same distance, the first by name), and with none, the administrator asking.
- `DELETE /api/users/:id?filesTo=<userId>` deactivates and hands over in one transaction: if the hand-over fails, the person is not deactivated.
  Without `filesTo` the default receiver is used.
  `filesTo` must be an active member of the same organization other than the person leaving; otherwise 400 and nothing changes.
- What moves:
  - Everything in the leaver's My files, files and folders, including the trash, goes into a new folder in the receiver's My files named after the leaver ("Asha Patel", or "Asha Patel (2)" if taken), keeping its tree; trashed items stay in the trash with their days left, and restore into that folder.
  - Every Drive file the leaver owns anywhere else (team folders, the organization folder, other people's folders) stays where it is and becomes owned by the receiver.
  - Items moved or re-owned carry `handed_over_from` = the leaver, shown as "From Asha Patel" in the details panel.
  - Grants given to the leaver are removed; grants the leaver gave, and link access, stay, so shared links keep working.
  - Items owned by somebody else inside the leaver's My files move with the folder and keep their owner.
- What does not move: the leaver's files in conversations stay where they were sent; they count against nobody and show as "Former members" in the organization's storage.
- The receiver's usage rises by what they now own, even past their quota; nothing is refused or deleted, and the dialog warns first: "Ravi will then use 6.2 GB of his 5 GB, so he will not be able to upload until he frees space or you give him more."
- The receiver gets a notification: "Asha Patel's files are now in your Drive, in the folder Asha Patel."
- An `audit_logs` row `storage.handover` records the actor, the leaver, the receiver, the file count and the bytes.
- The deactivate dialog in `AdminPage.tsx` gains "Give their Drive files to", a member picker set to the default, with the count and size ("214 files, 3.1 GB") and the over-quota warning when it applies.
  When the leaver has no Drive files the picker is not shown.

### Acceptance criteria

Backend (`internal/drive`, `internal/org`):

- HO-1 Deactivating A, with manager M, without `filesTo` moves A's My files tree into M's My files under a folder "A's name", same structure, and every moved file is owned by M.
- HO-2 With `filesTo` = R, the files go to R instead.
- HO-3 With M already having a folder of A's name, the new one is "A's name (2)".
- HO-4 A's file in a team folder stays in the team folder and is owned by M afterwards.
- HO-5 A link to A's file shared with C, and a link with link access "viewer", both still open for C after the hand-over.
- HO-6 Grants to A are gone; grants A gave remain.
- HO-7 A file owned by B inside A's My files moves with the folder and still counts against B.
- HO-8 A's trashed items move still trashed, with the same `trashed_at`, and M can restore them into the hand-over folder.
- HO-9 M's usage rises by A's Drive bytes (trash included), even past M's quota; nothing is deleted; M is then "full" if over.
- HO-10 A's chat, task and meeting files stay in their conversations, count against nobody, and appear in `formerMembersBytes`.
- HO-11 `filesTo` naming A, a deactivated member, or a member of another organization answers 400, and A is not deactivated.
- HO-12 If the hand-over fails part-way (forced in the test), A stays active and nothing moved.
- HO-13 A with no manager and no `filesTo` hands over to the administrator who deactivated them.
- HO-14 One `storage.handover` audit row is written with the leaver, receiver, count and bytes; M gets one notification.
- HO-15 Without `members.manage`, `GET /users/:id/handover` and the deactivation answer 403.

UI (`meetings.y-drive-handover.spec.ts`):

- HO-16 The deactivate dialog shows "Give their Drive files to" with the manager chosen and the count and size; choosing another member and confirming puts the folder in that member's Drive; phone and dark screenshots.
- HO-17 When the receiver would go over quota, the dialog shows the warning with the numbers before confirming.
- HO-18 For a member with no Drive files, the dialog has no picker.

---

## Stages

Each stage is its own PR, test-first, passing `make check`, with its own What's new entry where people see a change, and shipped from `main` as usual.
Migration numbers follow the stage order; a stage that merges out of order takes the next free number.
Sizes are rough: S under 500 lines of production code, M 500 to 1,500, L over 1,500, tests not counted.

| Stage | What | Migration | Size | Depends on |
| --- | --- | --- | --- | --- |
| 1 | Quotas and usage: `internal/quota`, enforcement on chat, task and meeting uploads and forwarding, removing a file you sent, Settings card, banner, Organization Storage tab, `storage.manage`, `internal/audit` | 0069 | L | |
| 2 | My files: items, folders, upload many with drag and drop, previews, rename, move, download, trash with 30-day purge, Drive in the nav and on the phone | 0070 | L | 1 |
| 3 | Search, sort, folder upload, drag to move, zip download | none | M | 2 |
| 4 | Sharing with people and teams, link access, Shared with me, notifications | 0071 | M | 2 |
| 5 | Team folders and the organization folder, team folder hand-over when a team is deleted | 0072 | M | 4 |
| 6 | Shared in conversations (with Remove), Save to Drive, send a Drive file into a chat or task | none | M | 1, 2 (4 for picking shared files) |
| 7 | Leaver hand-over in the deactivate flow | none | M | 2 (5 for team-folder files) |

Stage 1 goes first, on its own, because it is useful without Drive (an administrator finally sees who stores what) and it changes behaviour people already rely on (chat uploads can now be refused).
Before stage 1 ships, run the usage query against production and tell the owner who would be over 90% or over 5 GB on the day, so nobody is surprised by a red banner.
Stages 3 to 7 can be built in parallel once stage 2 is merged, except as the table says.

## Not in v1

- Version history, and "replace" when uploading a file whose name is taken.
- Editing documents in the browser (proposal stage 3, ONLYOFFICE or Collabora).
- Previews of text, Office files or code; they download.
- "Ask for access" requests.
- Editor link access, and links for people outside the organization.
- Live updates of a folder another person is changing; a folder refreshes when opened, on window focus and after your own changes.
- Sending a Drive file into a meeting's chat.
- Recent files, starred files, comments on files, file activity history.
- Drive on the Android app beyond what the web page already gives it.
- Counting a mailbox (comes with TeamUp Mail, as a new usage source).

## Decided here (owner can change)

1. Editors can change sharing, as in Google Drive; otherwise a team folder stalls when its creator is away.
2. A team folder follows its team's direct members and manager, not sub-teams or parent teams, matching how team membership is shown.
3. Files in team and organization folders count against whoever uploaded them, not a team pool: one rule, "who put it there pays", as for chat.
4. Call recordings do not count against a person, because they belong to the whole meeting and are off in production; they count in the organization's total.
5. Files in the trash count until deleted forever, so trashing is not a way round the quota.
6. Items stay in the trash for 30 days, matching Google Drive and the Mail design's Spam folder.
7. No version history and no replace prompt: a clashing name gets " (2)", which never loses anything.
8. Drive is a sixth tab in the phone's bottom bar, because files are used on the phone.
9. Folders download as a streamed, uncompressed zip, limited to 2,000 files and 4 GB, two at a time per server.
10. Link access is viewer only, and links never work outside the organization.
11. No "ask for access"; a link to something you cannot see reveals nothing about it.
12. Sharing with a person notifies them; sharing with a team notifies nobody.
13. Shared in conversations lists only files the person sent.
14. With no manager, the hand-over default is the administrator deactivating the person; with several managers at the same level, the first by name.
15. A receiver may go over their quota in a hand-over; the administrator is warned first and nothing is refused.
16. Presigned Drive links work for 1 hour, as chat's do.
17. A file removed by its sender has its bytes deleted at once, not trashed, so usage drops immediately; the hourly sweep retries a delete storage refused.
18. Removing a file you sent ships in stage 1, with the quota refusal it answers.
19. A deleted team's folder goes to the team's manager by default, or to the person deleting the team, into their My files as "Sales (team folder)".

## Owner decisions (17 December 2026)

The owner answered the first draft's three open questions:

1. A sender can remove a file they sent from its conversation at any time, from the file's menu in the conversation and from Drive's Shared in conversations; the message stays with "File removed by the sender", nobody can open the file any more, its bytes are deleted, and the sender's usage drops.
   This works for chat, task comments and the meeting chat; a forwarded copy belongs to the forwarder and is not removed.
2. Holders of `storage.manage` see each team folder's size only, not its contents; they open a team folder's files only if they are on the team or run it.
   They stay editors of the organization folder.
3. Sending a Drive file into a chat or task sends a copy counted against the sender, as forwarding does.

## Open questions for the owner

None at present.
