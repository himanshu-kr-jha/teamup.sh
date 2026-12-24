# Shared inboxes, aliases and team addresses: the routes (stage 5)

The shapes the screens, the e2e spec and the Go tests share.
Errors are `{"error": "<sentence>"}`; a refused address also says `fields` and `reserved`, as a person's address change does.

## The mail screens (`/api/mail`)

Every stage 3 and stage 4 route works on a shared inbox as on the person's own mailbox, given its id as `:box`.
Reading, marking, moving (to Trash too) and Undo need a `read` or `reply` grant.
Writing (`/compose`, `/drafts`, `/uploads`, sending) needs `reply`, and with only `read` answers 403 "You can read Orders but not reply from it.".
Deleting for good (`POST /boxes/:box/trash/empty`) needs `reply` too, and with only `read` answers 403 "You can read Orders but not delete from it." (owner's decision, 24 December 2026).
Anybody else gets 404, as for a mailbox that does not exist.

```ts
type Box = {
  id: string; kind: 'personal' | 'shared'; name: string; address: string;
  role?: 'read' | 'reply';  // shared inboxes only
  watching?: boolean;       // shared inboxes only: "Notify me about new mail here"
  unread: number;           // unread conversations in its Inbox
  folders: Folder[];        // as stage 3
};

type Handled = {
  state: 'replied' | 'handled';
  byId: string | null;      // null once that person's account is gone
  byName: string;           // "a former member" then
  at: string;
  line: string;             // "Replied by Asha Patel, 14:05" (the reader's time zone) or "Handled by Ravi Kumar"
};
```

| Route | What |
| --- | --- |
| `GET /boxes` | the person's own mailbox first, then the shared inboxes granted to them or to a team they are a direct member or the manager of, by name |
| `GET /boxes/:box/threads/:thread` | as stage 3, plus `handled: Handled \| null`, the newest reply or mark in a shared inbox |
| `POST /boxes/:box/threads/:thread/handled` | records "handled" by the caller now; answers `Handled`; 400 on one's own mailbox, 404 for a conversation that is not there |
| `PUT /boxes/:box/watch` | `{on: boolean}`; answers `{watching}`; 400 on one's own mailbox |
| `POST /boxes/:box/drafts/:id/send` | as stage 4; a reply sent from a shared inbox goes from its address under its name, into its Sent, and records "replied" by the sender |
| `GET /unread` | as stage 3, every box; the tab's badge counts the person's own only |

`GET /boxes` and `GET /unread` leave out a shared inbox the engine cannot read (its account gone wrong), and say so in the server's log, so one broken inbox never hides the others; the person's own mailbox, or an engine that does not answer, still fails them.

## The administrator's routes (`/api/mail/admin`, needing `mail.manage`, else 403)

```ts
type Grant = { userId?: string; teamId?: string; role: 'read' | 'reply'; name?: string }; // one of userId, teamId
type SharedInbox = { id: string; name: string; address: string; grants: Grant[]; usedBytes: number; inEngine: boolean };
type Person = { userId: string; name: string; address: string };
type Alias = { id: string; address: string; domainId: string; people: Person[]; createdAt: string };
type TeamAddress = { id: string; address: string; domainId: string; teamId: string; teamName: string; people: Person[]; createdAt: string; teamActive: boolean };
```

| Route | Body | Answer |
| --- | --- | --- |
| `GET /shared` | | `{shared: SharedInbox[]}` |
| `POST /shared` | `{name, localPart, domainId}` | 201 `SharedInbox`; 409 for an address taken or reserved |
| `PATCH /shared/:id` | `{name}` | `SharedInbox`; the engine's account is described by the new name too |
| `DELETE /shared/:id` | | 204; its mail goes, its address stays reserved |
| `PUT /shared/:id/grants` | `Grant[]` (replaces them all) | `SharedInbox` |
| `GET /aliases` | | `{aliases: Alias[]}` |
| `POST /aliases` | `{localPart, domainId, userIds}` | 201 `Alias` |
| `PUT /aliases/:id` | `{userIds}` | `Alias` |
| `DELETE /aliases/:id` | | `{deleted: true}` |
| `GET /team-addresses` | | `{teamAddresses: TeamAddress[]}` |
| `POST /team-addresses` | `{localPart, domainId, teamId}` | 201 `TeamAddress` |
| `DELETE /team-addresses/:id` | | `{deleted: true}` |

Audit rows: `mail.shared_made`, `mail.shared_changed` (a rename), `mail.shared_removed`, `mail.shared_grants_changed`, `mail.alias_changed`, `mail.team_address_changed`.
