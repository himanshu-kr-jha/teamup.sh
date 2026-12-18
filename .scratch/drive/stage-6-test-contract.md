# Drive stage 6: the test contract

Status: tests written, production code not yet.
Date: 2026-12-19
Spec: `.scratch/drive/spec.md`, section "6. Drive and conversations (stage 6)", criteria SC-1 to SC-19.

The tests on branch `drive-stage-6` were written from the spec before the build.
Where the spec did not fix a name, a route's shape, a JSON field, a test id or a sentence, the tests chose one, and it is listed here.
The builder implements to this file; a change to anything here is a change to the tests too.
What the spec already fixes (the routes it names, the empty-state words, the copy note, the toast words, the owner decisions) is repeated only where the tests lean on a detail of it.
Everything in the stage 1, 2 and 4 contracts still holds.
Stage 5 (team folders) is built in parallel; nothing here depends on it.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/drive/conv_world_test.go` | The stage 6 fixture on top of `share_world_test.go`: the real `chat` and `tasks` services given to Drive, files sent in channels, task comments and a meeting's chat, and Drive's conversation routes as the browser asks for them |
| `internal/drive/conversations_test.go` | Shared in conversations: SC-1 to SC-4, SC-18 |
| `internal/drive/save_test.go` | Save to Drive: SC-5 to SC-7 |
| `internal/drive/send_test.go` | Sending a Drive file into channels and onto a task: SC-8 to SC-13 |
| `web/e2e/meetings.y-drive-conversations.spec.ts` | UI: SC-14 to SC-17, SC-19 |

No test support file changed, and no table was added to `tablesToClean`.

## No migration

The stages table says stage 6 has no migration, and the tests need none.
Every row the tests read already exists: `attachments` (with stage 1's `removed_at`), `call_message_files`, `messages`, `task_comments`, `calls`, `channels`, `drive_items`.
A copy sent from Drive is an ordinary `attachments` row; a copy saved into Drive is an ordinary `drive_items` row.
Nothing records that a Drive item was saved from a conversation, or that an attachment was sent from Drive, and the tests ask for no such column.

## How the Go tests run

As in stages 2 and 4: the test Postgres, a real MinIO through `TEAMUP_TEST_MINIO_ENDPOINT`, the real `files` and `quota` services, and Drive's routes mounted next to `files.RegisterRoutes` under `/api` behind a stand-in session.
`newConvWorld` is `newShareWorld` plus:

```go
c := chat.NewService(pool, nil)   // no Redis, no broadcaster, no notifier
c.SetQuota(quotaService)
c.SetObjectCopier(filesService)
tk := tasks.NewService(pool)
driveService.SetChat(c)
driveService.SetTasks(tk)
filesService.AddRemovalListener(c)
filesService.AddRemovalListener(tk)
```

Files are sent the way people send them: `POST /api/files/upload-url`, a PUT of the bytes, `POST /api/files/record`, then `chat.Service.SendMessage` or `tasks.Service.AddComment` with the attachment's id.
Meeting files are seeded with SQL as the calls service records them: a `calls` row with a `title`, a `call_participants` row for each member, a `call_messages` row, and a `call_message_files` row with `uploaded_by_user`, its bytes stored under `org-<org>/meetings/<call>/...`.
Channels are private `group` channels seeded with `testsupport.SeedChannel`; a direct message is opened with `chat.Service.OpenDirectMessage`.
Leaving a channel is `chat.Service.RemoveMember`; deleting a message is `chat.Service.DeleteMessage` inside its 3 minutes.
Tasks are seeded with SQL; any member of the organization may open one, comment on it and open its files, as today.
A copy in a conversation is opened as its own page does: `GET /api/files/download-url?objectKey=..&filename=..`, then a GET of `downloadUrl`.
Ann Archer, Bob Baker, Cy Cooper and Hal Admin are the world's people, as before.

## internal/drive

```go
// What Drive needs from chat to send a file into channels: check that the
// caller may post in each, and post a message carrying already-recorded
// attachments. *chat.Service must satisfy it.
type Chat interface { ... }
func (s *Service) SetChat(c Chat)

// What Drive needs from tasks to attach a file: check the task, and add a
// comment carrying an already-recorded attachment. *tasks.Service must
// satisfy it.
type Tasks interface { ... }
func (s *Service) SetTasks(t Tasks)
```

- The method sets of `Chat` and `Tasks` are the builder's choice; the tests only pass `*chat.Service` and `*tasks.Service` to the setters.
  `chat.Service` already has `AuthorizePost` and `SendMessage`, and `tasks.Service` already has `GetTask` and `AddComment`, which claim unsent attachments by id; methods may be added to either.
- `internal/chat` and `internal/tasks` must not import `internal/drive`; the Drive tests import both.
- cmd/teamup wires `driveService.SetChat(chatService)` and `driveService.SetTasks(tasksService)`.
- Without chat wired, the send routes answer 503; without tasks wired, the attach route answers 503; listing and saving still work.
- For meeting files Drive may take a third dependency (for example `SetMeetings(m Meetings)`, satisfied by `*calls.Service`) to decide who may open a meeting file and whether its sender can still open the meeting.
  The Go tests do not wire one: without it, meeting rows are still listed from the database, and nothing panics.
  The e2e test (SC-17) saves a meeting file through the real server, so cmd/teamup must wire whatever it is.
- Copies are made inside the bucket with `files.Service.CopyObject`, never through the server's memory.

## Shared in conversations

`GET /api/drive/conversations?kind=chat|tasks|meetings&sort=date|size`, for any member, 200:

```json
{
  "items": [
    {
      "id": "uuid",
      "kind": "chat" | "tasks" | "meetings",
      "name": "contract.pdf",
      "sizeBytes": 200,
      "contentType": "application/pdf",
      "sentAt": "time",
      "where": "design-review" | "Direct message with Bob Baker" | "Write the brief" | "Weekly review",
      "canOpenSource": true,
      "channelId": "uuid" | null,
      "messageId": "uuid" | null,
      "taskId": "uuid" | null,
      "commentId": "uuid" | null,
      "callId": "uuid" | null
    }
  ]
}
```

- `id` is the `attachments` row's id for `chat` and `tasks`, and the `call_message_files` row's id for `meetings`.
- It lists the caller's own files only: `attachments.uploaded_by` or `call_message_files.uploaded_by_user` is the caller.
- It lists only sent files: a chat file with a `message_id`, a task file with a `comment_id`, a meeting file with a `message_id`.
- It leaves out a file that is deleted (`deleted_at`), whose chat message is deleted, whose task is deleted, or that its sender removed (`removed_at`) (SC-2, SC-18).
- It lists files from channels the caller has left (SC-3).
- `where` is the channel's name for a channel; for a direct message it is `Direct message with <the other person's name>`; for a task file the task's title; for a meeting file the call's `title`.
- `sentAt` is when the file was sent: its message's or comment's `created_at` (the attachment's own `created_at` is set to the same time by the tests).
- `canOpenSource` is whether the caller can open the conversation now: for chat, whether they may read the channel (a member, or an open channel they have not left); for tasks, whether the task is not deleted; for meetings, whether the calls service lets them open the meeting's page.
- `channelId` and `messageId` are set for chat; `taskId` and `commentId` for tasks; `callId` for meetings; the others are null.
- `sort=date` (the default) is newest `sentAt` first; `sort=size` is largest first; equal values go newest first.
- Without `kind` every kind is listed; with it only that kind.
- An unknown `kind` or `sort` answers 400.
- Without a session it answers 401.

`GET /api/drive/conversations/:kind/:id/link?inline=1`, 200 `{"url": "...", "expiresAt": "time"}`, the same shape as `GET /drive/items/:id/link`:

- It is for Preview and Download on a row, so a sender can still get their own file after leaving its conversation (SC-3).
- It answers only for a file the caller sent that is listed: anything else (somebody else's file, a removed or deleted file, an id under the wrong kind, nothing) is 404.
- The link works for 1 hour and is served through `servingParams`, as every file link is: in place with `inline=1` for the kinds that may be, otherwise as a download under the file's name.
- For a meeting file the object is in the same bucket; the route reads its key from `call_message_files`.

These files are not Drive items: every `/api/drive/items...` route given one of their ids answers 404, including `GET /items/:id`, `GET /items/:id/link`, `PATCH /items/:id`, `POST /items/move`, `POST /items/trash`, `POST /items/restore`, `POST /items/delete-forever`, `GET` and `PUT /items/:id/sharing`, `POST /items/:id/send` and `POST /items/:id/attach` (SC-4).

Removing a row's file uses stage 1's routes unchanged: `POST /api/files/:id/remove` for `chat` and `tasks`, and `POST /api/calls/:callId/chat/files/:id/remove` for `meetings` (that is why a meeting row carries `callId`).

## Save to Drive

`POST /api/drive/save`:

```json
{"source": {"kind": "chat" | "tasks" | "meetings", "id": "uuid"}, "parentId": "uuid"}
```

- 201 with the new item, in the stage 2 `Item` shape (`id`, `kind: "file"`, `name`, `parentId`, `sizeBytes`, `contentType`, `ownerName`, `role: "owner"`, ...).
- The caller must be able to open the file where it is, with the same checks as downloading it there: for chat, `files`' parent access on the attachment's channel; for tasks, the task not deleted; for meetings, the calls service's rule for the meeting chat's file link.
  Anything the caller cannot open, and an id under the wrong kind, is 404, and the answer does not name the file (SC-6).
- A file its sender removed is 404 with `error` exactly `File removed by the sender`, for everybody (SC-18).
- An unknown `kind` is 400.
- The destination must be a folder the caller is an editor of: a folder they only view is 403; one they cannot see, or a file, is 404 (as uploading into a file is) (SC-6).
- The quota is checked with the file's stored size against the caller before anything is copied; a refusal is stage 1's 413 `QUOTA_EXCEEDED` with the person's numbers and sentence, built with the file's name, and nothing is copied or recorded (SC-7).
  It is checked again with `CheckTx` when the item is recorded, as a completed upload is.
- The bytes are copied inside the bucket to a new key `org-<org>/drive/<newItemId>/...`; the new item is owned (`owner_id`) and created (`created_by`) by the caller, and counts against the caller under My files (SC-5).
- The name is the file's name; a name taken in the folder gets ` (2)`, ` (3)` as an upload does (SC-5).
- The conversation's file is not changed in any way (SC-5).
- Without a session it answers 401.

## Send a Drive file into conversations

`POST /api/drive/items/:id/send`:

```json
{"channelIds": ["uuid", "..."], "message": "The new pitch"}
```

`POST /api/drive/send`, the same with several files, which the chat composer's "From Drive" uses:

```json
{"itemIds": ["uuid", "..."], "channelIds": ["uuid", "..."], "message": ""}
```

- Both answer 201 `{"messages": [Message, ...]}`, one message per channel, in `chat.Message`'s JSON shape (`id`, `channelId`, `userId`, `content`, `attachments: [{id, filename, contentType, sizeBytes, objectKey}]`, ...).
- `message` may be empty: the files are then the message, as in chat today.
- `channelIds` holds 1 to 10 channels (`chat.MaxForwardTargets`), and `itemIds` 1 to 10 files; none, or more, is 400 and nothing is sent (SC-8).
- The caller needs viewer on every file (a file they cannot see, or one in the trash, is 404), and each item must be a file (a folder is 400) (SC-10).
- The caller needs the right to post in every channel, decided by `chat.Service.AuthorizePost`: a channel they are not in answers its 403, a channel that does not exist or is in another organization 404 (SC-10).
- Everything is checked before anything is copied or sent, so one refusal sends nothing anywhere and leaves no object in the bucket (SC-10).
- The quota is checked first for the total of every copy (each file's size times the number of channels) against the caller; a refusal is 413 `QUOTA_EXCEEDED` and nothing is sent (SC-11).
  For one file into one channel the sentence names the file; otherwise it may say `This send`, as forwarding says `This forward`.
- Each copy is made inside the bucket under the channel's chat key, `org-<org>/chat/<channelId>/<something>-<filename>` (exactly four `/`-separated parts, so `files` can parse it), recorded as an `attachments` row with `category` `chat`, `ref_id` the channel, `uploaded_by` the caller, `filename`, `content_type` and `size_bytes` of the Drive file, and bound to the new message (SC-8).
- So everybody in the channel opens it through the ordinary chat file routes, whatever the Drive file's sharing, and trashing or deleting the Drive file later changes nothing about the copy (SC-9, SC-12).
- The message is posted and delivered as chat posts any message (live to the channel, notifications as usual), from the caller, not marked forwarded.
- Each copy counts against the caller under Chat, and shows in the caller's Shared in conversations (SC-8).
- A viewer of a shared Drive file may send it; the copy is the viewer's (SC-9).

## Attach a Drive file to a task

`POST /api/drive/items/:id/attach`:

```json
{"taskId": "uuid"}
```

- 201 with the new comment in `tasks.TaskComment`'s JSON shape (`id`, `taskId`, `userId`, `content`, `attachments: [{id, filename, ...}]`).
- The caller needs viewer on the file (otherwise 404) and the task must exist in the organization and not be deleted (otherwise 404) (SC-10, SC-13).
- The quota is checked first, as for sending; a refusal is 413 and no comment is written and nothing is copied (SC-11).
- The copy goes under `org-<org>/tasks/<taskId>/...`, recorded as an `attachments` row with `category` `tasks`, `ref_id` the task, `uploaded_by` the caller, bound to a new comment from the caller with empty `content`, written through `tasks.Service` so the task's followers hear of it as of any comment (SC-13).
- It counts against the caller under Task comments, and anybody who can open the task opens it (SC-13).

## UI: test ids, labels and words

People in the e2e spec are made per test by `newPerson`, named `<First> Conv<TAG>` with a tag nobody else has, with an empty Drive and nothing sent.
Channels are private `group` channels made through `POST /channels` and `POST /channels/:id/members`; a direct message through `POST /channels/direct`.
Chat files are sent as the composer sends them (`POST /files/upload-url`, PUT, `POST /files/record`, `POST /channels/:id/messages`).

Shared in conversations (`/drive/conversations`):

- `navigation` "Drive sections" gains a link `Shared in conversations` to `/drive/conversations`, `aria-current="page"` there; on the phone it is one of the section picker's links and must fit at 375 pixels.
- The page's `h1` is `Shared in conversations`.
- Each file is a `data-testid="conversation-row"` with `data-name` (the file's exact name), `data-kind` (`chat`, `tasks` or `meetings`) and `data-file-id` (the row's `id`).
- A row shows the name, the size (`formatBytes`), the date sent, and where it was sent in `data-testid="conversation-where"`, whose text is exactly the row's `where`.
- A native `select` (`combobox`) named `Sort by` with the options `Date sent` (value `date`, the default) and `Size` (value `size`); the rows are in that order (SC-14).
- A button `More actions for <name>` opens a `menu` with the `menuitem`s `Preview`, `Download`, `Open where it was sent`, `Save to My files` and `Remove from conversation`, and never `Rename`, `Move`, `Move to trash` or `Share` (SC-14).
- `Open where it was sent` goes to `/chat/<channelId>?message=<messageId>` for chat, `/tasks/<taskId>` for a task, and `/calls/<callId>` for a meeting.
- When `canOpenSource` is false that item has `aria-disabled="true"` and the row says `You are no longer in this conversation`.
- `Preview` opens the file with the chat's viewers (`ImageLightbox`, `PdfViewer`, the players) on the conversation link route with `inline=1`; `Download` downloads it through the same route.
- `Save to My files` saves into the root of My files and shows the Save to Drive toast below with `My files`.
- `Remove from conversation` asks with stage 1's `alertdialog` named `Remove <name> from this conversation?`, with the same words and the buttons `Remove` and `Cancel`; confirming calls stage 1's route, the row leaves the list, and `GET /storage/me` is fetched again so the banner and Settings follow (SC-19).
- With nothing listed, `data-testid="drive-empty"` says exactly `Files you send in chats, task comments and meetings show here. They count towards your storage.` (SC-14, SC-19).
- On a phone the list does not scroll sideways, `layoutProblems` finds nothing, and every row's `More actions` button is visible (SC-14).

Save to Drive, on `AttachmentChip`, in chat, on task comments and in a meeting's chat:

- The chip's `More actions for <filename>` menu gains a `menuitem` `Save to Drive` for every signed-in member who can see the file, the sender included; a guest in a meeting never has it (SC-15, SC-17).
- It is not offered on a removed file.
- It opens a `dialog` named `Save <filename> to Drive` holding a `data-testid="folder-picker"` as the Move dialog has, starting at My files (the picker's text includes `My files`), listing the folders the person can edit as buttons named exactly their names (a button goes into that folder), and a button `Save here` that saves into the folder the picker is in.
- After saving, a toast `data-testid="saved-to-drive"` says `Saved to Drive, in <folder name>.`, with `My files` for the root, and holds a link `Open` to `/drive/folder/<folderId>` (SC-15, SC-17).
- A refusal (413, 403, 404) shows the server's words in the dialog, with `See storage` for a quota refusal, and saves nothing.

From Drive, in the chat composer:

- The composer's paperclip, the `button` named `Attach a file`, opens a `menu` with the `menuitem`s `From this device` (the existing file chooser, `input[type="file"][aria-label="Attach a file"]`, unchanged) and `From Drive` (SC-16).
- `From Drive` opens a `dialog` named `Send from Drive` holding `data-testid="drive-file-picker"`, starting at My files, with folders as buttons named exactly their names (going into them) and each file as a `checkbox` named `Select <filename>`; at most 10 may be ticked.
- With files ticked, `data-testid="drive-send-note"` says exactly `Sends a copy (<formatBytes of the total>). It counts towards your storage.` (SC-16).
- A button `Send` posts `POST /api/drive/send` with the ticked files, this conversation, and `message` empty, closes the dialog, and the message appears in the conversation as any sent message does (SC-16).
- The task comment box's `Attach` button gains the same choice, with the same dialog named `Attach from Drive` and a button `Attach` that calls `POST /api/drive/items/:id/attach` for each file; no test drives it.

Send to..., in Drive:

- A file's `More actions for <name>` menu in Drive gains a `menuitem` `Send to...` for anybody who can see it, opening a `dialog` named `Send <name>` with the Forward dialog's conversation picker, a task search, a textbox `Message`, the copy note, and a button `Send`.
  No test drives it.

Screenshots go to `test-results/drive-conversations-*.png`: `list-desktop-light`, `list-phone-light`, `list-phone-dark`, `empty-desktop-light`, `save-picker`, `saved-toast`, `from-drive-picker`, `sent-copy-opened`, `meeting-guest-menu`, `meeting-member-menu`, `remove-confirm`, `removed-in-conversation`.

## Decided here by the tests (the spec left these open)

- Drive is given chat and tasks through `SetChat` and `SetTasks`, so the send and attach routes live under `/api/drive` as the spec names them, and chat and tasks stay unaware of Drive.
- The JSON shape of `GET /conversations`, including `where`, `sentAt`, `canOpenSource` and the ids that lead back to the conversation.
- `kind` and `sort` are optional query parameters; unknown values are 400.
- Shared in conversations lists only sent files, not uploads still waiting in a composer, although those count in usage (stage 1).
- A sender reaches their own listed file through `GET /api/drive/conversations/:kind/:id/link`, which is what lets them download it after leaving the conversation (SC-3).
- A direct message's `where` is `Direct message with <the other person's full name>`.
- Saving into a file is 404, as uploading into one is.
- Several files go together through `POST /api/drive/send` (`itemIds`), one message per channel, because the spec allows up to 10 files at once and `/items/:id/send` names one.
- An empty `channelIds` is 400, and sending a folder is 400.
- A copy sent from Drive is not marked forwarded.
- A comment made by attaching a Drive file has empty `content`.
- The Save to Drive toast is `data-testid="saved-to-drive"` and its `Open` is a link to the folder.
- The composer's paperclip becomes a menu with `From this device` and `From Drive`.

## Criteria only partly testable in stage 6

- SC-17's member half saves a meeting file through the real server; the Go tests do not cover saving a meeting file, because the rule for who may open one lives in the calls service, which the Drive tests do not build.
  SC-1 and SC-18 cover meeting rows in the list.
- SC-3's `canOpenSource` is checked for a channel; for tasks and meetings it is only checked to be true while the person can open them (SC-1).
- SC-9's "opens" is a presigned link answered 200 with the same bytes; the browser half is SC-16.
- What's new should gain a Drive entry for this stage, as every stage has one; no test asks for its words.
