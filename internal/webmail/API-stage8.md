# Mail stage 8: audited access and leavers, the routes and shapes

From `.scratch/mail/spec.md`, section 8, and `.scratch/mail/stage-8-test-contract.md`.
Everything here is behind the session, under `/api`.

## Audited access

Every route under `/api/mail/access` needs `mail.access` ("Read somebody else's mail"); the owner holds it through `*`.
Without it each answers 403 `{"error": "Only people allowed to read somebody else's mail can do this."}`, whatever else the caller holds (`mail.manage` included).

### Open a mailbox

`POST /api/mail/access`

```json
{ "userId": "8d3f…", "reason": "Legal hold for case 2026-114", "hours": 24 }
```

- `reason` is at least 10 characters once the spaces at either end are taken off, at most 1000; otherwise 400 "Write why, in at least 10 characters." or "Keep the reason under 1000 characters.".
- `hours` is 1 to 168 (the card offers 1, 24 and 168); otherwise 400 "Choose from 1 hour to 7 days.".
- The caller's own id is 400 "That is your own mailbox."; somebody with no mailbox (active or a leaver's) is 404 "That person has no mailbox.".

201:

```json
{
  "id": "5b1e…", "sessionId": "5b1e…",
  "mailboxId": "c0a2…", "userId": "8d3f…",
  "name": "Asha Patel", "address": "asha.patel@cognecto.com",
  "reason": "Legal hold for case 2026-114",
  "startedAt": "2026-12-26T10:00:00Z",
  "endsAt": "2026-12-27T10:00:00Z", "until": "2026-12-27T10:00:00Z"
}
```

It writes a `mail_access_sessions` row and the audit row `mail_access.opened` (`resource_type` `mail_access`, `resource_id` the session, new value `{"mailboxId", "userId", "reason", "until"}`).
Nothing tells the person.

### End it early

`POST /api/mail/access/:id/end` ends the caller's own session now: 200 `{"ended": true}`, audited as `mail_access.ended`; 404 "That access was not found." for a session that is not theirs or has ended.

### Who may be opened

`GET /api/mail/access/people` answers everybody else with a mailbox, by name: `{"people": [{"userId", "name", "address", "left"}]}` (`left` for a deactivated person).
The web's card lists `GET /users` instead and shows the server's 404 when the person chosen has no mailbox.

### The audit list

`GET /api/mail/access/log`, as the Organization page shows it, newest opening first (the 200 newest):

```json
{
  "entries": [{
    "id": "5b1e…",
    "actorName": "Lena Legal",
    "mailboxName": "Asha Patel",
    "reason": "Legal hold for case 2026-114",
    "startedAt": "2026-12-26T10:00:00Z",
    "until": "2026-12-27T10:00:00Z",
    "active": true,
    "actions": [
      { "kind": "downloaded", "what": "contract.pdf", "at": "2026-12-26T10:03:00Z" },
      { "kind": "searched", "what": "invoice", "at": "2026-12-26T10:02:00Z" },
      { "kind": "read", "what": "Signed contract", "at": "2026-12-26T10:01:00Z" }
    ]
  }]
}
```

`GET /api/mail/access` is the same in full, for tools: `{"sessions": [{"id", "actor": {"id", "name"}, "person": {"id", "name"}, "mailbox": {"id", "name"}, "address", "reason", "startedAt", "endsAt", "active", "events": [{"action", "at", "threadId", "subject", "messageId", "attachment", "query"}]}]}`, `action` being the audit action (`mail_access.read`, `mail_access.searched`, `mail_access.downloaded`, `mail_access.ended`).

### Reading during a session

The mailbox is listed by `GET /api/mail/boxes` with `"kind": "access"`, `"role": "read"`, `"name"` the person's name (the screens add "(read-only)") and `"until"`; its folders leave out Spam.
It is read through the usual routes, which then:

- never mark anything read, `?peek` or not;
- answer 404 for Spam: the folder by role (`junk`, `spam`) or id, a conversation all in Spam, a message in Spam's raw or attachments; a search without a folder already leaves Spam out;
- write `mail_access.read` (`{"mailboxId", "threadId", "subject"}`) for every `GET /boxes/:box/threads/:thread`, before answering;
- write `mail_access.searched` (`{"mailboxId", "query", "folder"}`) for the first page of every search;
- write `mail_access.downloaded` (`{"mailboxId", "messageId", "attachment"}`, the file's name, or the `.eml` name for `/raw`) for every attachment or whole message downloaded, before a byte is sent;
- answer 403 "You are reading Asha Patel's mail read-only." for every change: flags, move, restore, Mark handled, empty Trash, compose, drafts, uploads, sending, and Make a task, Share to chat and Save to Drive (refused rather than audited, as a copy would carry the mail out of the record);
- leave the mailbox out of the unread badge.

A task made from one of the person's messages does not open the mail for the actor (its "From a mail" line says they cannot open it).
Once `until` has passed every route answers 404 for that mailbox, and the list leaves it out.

Every `mail_access` audit row is append-only: the database refuses to change or delete it (migration 0086), so a person with such rows cannot be deleted for good, nor an organization.
A route that would do either answers 409 with "This holds a permanent record of reading somebody's mail, which cannot be changed or deleted. Ask the server's operator.".

## Leavers

### What the dialog is told

`GET /api/users/:id/handover` gains:

```json
{ "mail": { "hasMailbox": true, "address": "leo.leaver@cognecto.com" } }
```

and each of `receivers` gains `"hasMailbox"`.
The default receiver is `defaultReceiverId`, the same as Drive's (the nearest manager, else the person deactivating).

### Deactivating

`DELETE /api/users/:id?mail=forward|keep|close&mailTo=<userId>` (with Drive's `filesTo` as before).

- No `mail` is the default: forward to `mailTo`, or the default receiver, when they have a mailbox, otherwise keep.
- `mail=forward` to somebody with no mailbox is 400 "Ravi Kumar has no mailbox to forward to. Choose somebody with one, or keep the mail.", and nobody is deactivated.
- Any other `mail` is 400 "Choose forward, keep or close for their mail."; a `mailTo` that is not an active member, or is the person leaving, is 400 "Choose an active member of your organization, other than the person leaving, to receive their mail.".
- `mail=close` takes no receiver.

The choice is audited as `mail.leaver_mode` (`resource_type` `mail`, the mailbox, `{"mode", "receiverId", "until", "user"}`).
Under forward and keep the receiver's `GET /api/mail/boxes` lists the mailbox with `"kind": "left"`, `"role": "read"` and the person's name (the screens add "(left)"): read as a shared inbox with a read grant is (no sending, no deleting for good), and not audited.

- forward: for 30 days a copy of each new message goes to the receiver's main address and each sender gets "Leo Leaver no longer works at Cognecto. Your message has been passed to Ravi Kumar." once (subject "Leo Leaver no longer works at Cognecto"); spam is neither passed on nor answered. The hourly sweep then sets keep (audited `mail.leaver_mode` with no actor).
- keep: it keeps receiving; nothing is forwarded or answered.
- close: the engine refuses new mail to its addresses with "This address is no longer in use."; nobody reads it.

In every case the addresses stay reserved, the mailbox has no per-person limit in the engine, and what it stores counts in the organization's total only.
Releasing a closed leaver's address stops the engine refusing it.
