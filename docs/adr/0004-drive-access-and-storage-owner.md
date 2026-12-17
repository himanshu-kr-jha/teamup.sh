# 4. Drive: access from the database, never the storage key, and every byte has one owner

Date: 2026-12-17

Status: accepted

## Context

TeamUp Drive (`.scratch/drive/spec.md`) gives files a home of their own: My files, team folders and an organization folder, shared with people and teams, moved between folders, and handed over when somebody leaves.
The owner decided on 17 December 2026 that each person has a storage quota (5 GB by default), that files sent in chat, task comments and the meeting chat count against the sender, and that a leaver's files move into a receiver's Drive with their shared links still working.

Today the storage key decides access for chat and task files: `org-<org>/<category>/<ref>/...` names the conversation or task, and `internal/files` checks the caller against it.
That is why forwarding a chat message copies its files into the target conversation's key.
Applied to Drive, the same idea would mean every move, every share and every hand-over copies bytes, a folder of a few gigabytes moved between team folders would take minutes, and a shared link would break when its file moved.

The quota needs one answer to "whose bytes are these?" for every stored file, including files that sit in somebody else's shared folder or in a team folder.

## Decision

A Drive file's bytes are stored once, at `org-<org>/drive/<itemId>/<time>-<random>-<name>`, and the key never changes.
Who may open, change or share a Drive item is decided only from database rows: the item's space (My files, a team folder, the organization folder), its owner, grants on it and on the folders above it, and its link access.
`drive` is not one of the categories the generic `/api/files/*` routes serve, so a Drive key leaked into a request there is refused; Drive serves its files only through its own routes, as the calls service does for meeting files and recordings.

Every stored file counts against exactly one person, its owner: whoever put its bytes there (uploaded it, saved it from a conversation, or received it in a hand-over).
Moving, sharing, or placing a file in a team or organization folder never changes its owner.
A person's usage is a sum over sources (Drive files, chat and task files they uploaded, meeting files they shared, and later their mailbox), computed by one query in `internal/quota` rather than kept in a counter, and every upload path checks it with the declared size first and the stored size again under a lock for the owner.

Chat and task files keep their key-based access unchanged.
Moving a file between Drive and a conversation copies its bytes, because the two sides decide access differently; the copy belongs to whoever made it (owner decision, 17 December 2026).

A sender may remove a file they sent from its conversation at any time (owner decision, 17 December 2026).
The row is marked removed, which takes it out of their usage and out of every link route at once, and the object is deleted from the bucket straight away, not trashed, with the hourly sweep retrying a delete storage refused.
A forwarded or saved copy is a different object with a different owner and is not touched.

Holders of `storage.manage` see a team folder's size, never its contents, unless they are on the team or run it (owner decision, 17 December 2026).
So that no folder is left that nobody may open, deleting a team hands its folder over to a receiver, the team's manager by default, in the same transaction.

## Consequences

- Moving, renaming, sharing and handing over are database changes only: instant, and shared links keep working because a link names the item, not the key.
- An access check is a recursive query up the folder tree (at most 20 deep), not a string match on the key; it must be tested for every route, because a missed check is no longer backed up by the key.
- A file sent from Drive into a chat, or saved from a chat into Drive, is stored twice and counts twice for the person who did it.
- A team folder has no pool of its own; a team's storage is reported as what its members use and what its folder holds.
- A removed conversation file cannot be brought back; a presigned link fetched before the removal can work at worst until its 1-hour life ends, if storage refused the delete.
- A team folder whose team still exists but has no members and no manager can be opened by nobody until somebody is added to the team or the team is deleted and its folder handed over.
- TeamUp Mail adds its mailboxes as one more usage source and saves attachments into Drive through the same copy path, without changing this decision.
