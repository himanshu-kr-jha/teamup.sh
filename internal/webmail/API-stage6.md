# Mail and the rest of TeamUp: the routes (stage 6)

The shapes the screens, the e2e spec and the Go tests share.
Errors are `{"error": "<sentence>"}`; a copy that does not fit the person's storage is 413 with `code: "QUOTA_EXCEEDED"`, `usedBytes`, `quotaBytes` and `scope`, as every upload's refusal is.

Each of the three message routes opens the mailbox for reading only (none of them sends mail), so a shared inbox's `read` grant is enough; anybody else gets 404 "That mailbox was not found.".
A message that is not there is 404 "That message was not found."; an attachment id the message does not show as an attachment, or whose bytes are not the account's own (`Blob/lookup`), is 404 "That attachment was not found.".
At most 10 attachments go in one call.
The three share the `mail-upload` rate limit (300 an hour per person) with mail uploads, because the attachments pass through the server.

```ts
type TaskBody = {
  title?: string;          // the subject when empty
  description?: string;    // the words below the first line; the message's text when absent
  priority?: string; taskType?: string; status?: string;
  assigneeId?: string; projectId?: string;
  dueDate?: string;        // RFC 3339, or a day "2026-12-31"
  attachmentIds?: string[];
};

// GET /api/tasks/:id (and the task the route above answers) gains:
type MailSource = {
  canOpen: boolean;
  // Only when canOpen:
  subject?: string; from?: string;   // from is the sender's address
  mailboxId?: string;
  folder?: 'inbox' | 'archive' | 'sent' | 'drafts' | 'junk' | 'trash';  // where the message is now
  threadId?: string;                 // folder and threadId are absent when the message is gone or the engine is away
};

type MailCard = { from: string; subject: string; date: string; excerpt: string };  // date RFC 3339 UTC
```

| Route | What |
| --- | --- |
| `POST /boxes/:box/messages/:id/task` | `TaskBody`; 201 with the task as `GET /api/tasks/:id` answers it, `mailSource` included. The description is always `From mail: <subject>, sent by <name> <address> on <2 January 2006 at 15:04 in the maker's time zone>`, a blank line, then `description` (or the message's text, at most 20,000 characters). The task keeps `task_mail_sources`. Ticked attachments are copied onto the task in a comment of the maker's with no words, as files uploaded by them and counted against them; storage is checked before the task is made, so a refusal makes nothing |
| `POST /boxes/:box/messages/:id/share` | `{channelIds: string[], attachmentIds?: string[]}`, 1 to 10 conversations (channels and direct messages, as the forward picker lists them); 201 `{messages: ChatMessage[]}`, one in each. Each is `kind: "mail_card"` with `content` the card as a JSON string; the excerpt is the text with white space folded, cut at the last word within 300 characters (or at 300 for one long word), any stop or comma it ends on dropped, and `...` after it, so at most 303 characters. The card never links into the mailbox. Ticked attachments are copies filed under each conversation, uploaded by and counted against the sharer, in the message's `attachments`. Every conversation is checked (`AuthorizePost`) and storage for every copy together before anything is posted. A card cannot be edited (400) or forwarded (400) |
| `POST /boxes/:box/messages/:id/attachments/save` | `{attachmentIds: string[], folderId: string}`; 201 `{items: DriveItem[]}`, each a new Drive file owned by the saver with the attachment's bytes, streamed from the engine; a free name when the folder already has one. 400 with no attachment or no folder; a folder the saver cannot edit, or that is not there, answers as Drive does (404 "Not found."); storage is checked for all of them first and again as each is recorded. The mail keeps its attachment, so the bytes count twice (ADR 0004) |
| `GET /me/out-of-office` | `{on, source, startsOn, endsOn, subject, body}`; `source` is `"manual"`, `"leave"` or `null` for somebody who never had one (then everything is off and empty); 404 "You have no mailbox." without a mailbox |
| `PUT /me/out-of-office` | `{on, startsOn, endsOn, subject, body}`, answers the same shape. While on: both days, a subject (at most 200 characters) and a message (at most 5000). Off keeps the row and its words. Changing the words of a leave-made reply keeps `source: "leave"`; changing its days makes it `"manual"` |

The engine's `VacationResponse` is set with `fromDate` at midnight of the first day and `toDate` at the last second of the last day, in the person's time zone (`users.timezone`, which the browser keeps), UTC when they have none.
Approving leave (`leave.Decide`, and leave added already approved) makes a `leave` reply for its days unless an enabled manual one overlaps them, with the subject `Away until <Weekday D Month>` and the message `I am on leave until <Weekday D Month>. I will reply when I am back.`; cancelling the leave, or changing it so it is no longer approved, removes it, and a manual one is never touched.
