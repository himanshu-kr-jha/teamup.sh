# TeamUp

Terms used across TeamUp's code, issues and docs.
Decisions behind them are in `docs/adr/`.

## Mail

**TeamUp Mail**:
TeamUp's own mail service, which an organization turns on to give its people mailboxes on its own domains.
_Avoid_: email integration, Gmail sync.

**Mail domain**:
A domain an organization has proved it owns with a TXT record, on which TeamUp Mail makes addresses.
_Avoid_: site domain, subdomain (the organization's TeamUp subdomain is something else).

**Primary domain**:
The one mail domain of an organization on which each person's main address is made.

**Address pattern**:
The organization's rule, such as `first.last`, from which TeamUp fills in a new person's address; the admin can edit the result.

**Mailbox**:
A person's own place for mail, made with their account when TeamUp Mail is on.

**Shared inbox**:
A mailbox of its own for an organization's address such as `orders@` or `info@`, read by the people and teams granted access, some of whom may reply as it.
_Avoid_: group mailbox, alias (an alias has no inbox of its own).

**Alias**:
An extra address that delivers into one or more people's own mailboxes, such as an old address kept after a change.

**Team address**:
An address such as `sales@` that delivers to whoever is in a TeamUp team at the time.
_Avoid_: mailing list, distribution list.

**Reserved address**:
An address once used, by a leaver or as an old address, which is never given to somebody else without the admin explicitly agreeing.

**App password**:
A password made in TeamUp for one mail app to use over IMAP and SMTP, never the person's main password.

**Mail engine**:
The Stalwart server underneath TeamUp Mail, which TeamUp drives through its API and never shows to anybody.
_Avoid_: mail server (ambiguous with the SMTP server the setup wizard is given).

**Mail host name**:
The one name, such as `mail.cognecto.com`, that every mail domain's MX points to and that mail apps connect to.

**Automatic reply**:
The reply a mailbox sends while its person is away, set by hand or made from approved leave.
_Avoid_: vacation (the engine's word), auto-responder.

**Audited access**:
An administrator holding `mail.access` opening somebody else's mailbox read-only, with a written reason, every opening and every message read recorded in an audit log nobody can delete.
_Avoid_: admin access, impersonation.

**Leaver's mailbox**:
A deactivated person's mailbox, which forwards for 30 days, keeps receiving or stops receiving, as the administrator chose, and stays readable by a receiver.

**Sign-in address**:
The address a person signs in with: their mailbox's main address while their organization has mailboxes on and they have a mailbox of their own, their personal email otherwise.
_Avoid_: login, username.

**Personal email** (also **recovery email**):
The email a person's account was made with, outside TeamUp Mail, where their welcome and password reset links go even when they sign in with a work address.
_Avoid_: private email, backup email.

**Joining by domain**:
The admin's setting, Off or Admin approval, for whether somebody signing in with an address on a verified domain may join the organization.

## Drive

**Drive**:
TeamUp's place for files that belong to people and teams rather than to one message or task.
_Avoid_: file manager, documents.

**My files**:
A person's own space in Drive, which nobody else sees unless it is shared with them.

**Team folder**:
The Drive space of one team, which its direct members and its manager can add to and change; administrators see only its size, and when the team is deleted it is handed over to a receiver.
_Avoid_: shared drive, team drive.

**Organization folder**:
The Drive space every member of the organization can read, and only the people given editor can change.

**Owner** (of a file):
The one person a stored file counts against: whoever uploaded it, saved it from a conversation, or received it in a hand-over; moving or sharing a file never changes it.
_Avoid_: creator, author.

**Viewer** and **Editor**:
The two roles a grant gives on a file or folder and everything under it; a viewer opens and downloads, an editor also adds, renames, moves, trashes and shares.

**Grant**:
Access to a file or folder given to a person or a team, as viewer or editor.
_Avoid_: permission (a permission is what a role gives on the Roles screen).

**Link access**:
An item's setting that lets every signed-in member of the organization who has its link open it as a viewer; a link never works outside the organization.
_Avoid_: public link.

**Shared with me**:
The Drive list of items granted to a person or a team they are on, owned by somebody else.

**Shared in conversations**:
The Drive list of files a person sent in chats, task comments and meetings, which count against their quota but belong to the conversation; the sender can only view, download, save or remove them.

**Removed file**:
A file its sender took out of a conversation to free space: the message stays and shows "File removed by the sender", nobody can open the file, and its bytes are deleted.
_Avoid_: deleted message (the message is not deleted).

**Trash**:
Where a deleted Drive item waits for 30 days, still counting against its owner, until it is restored or deleted forever.

**Quota**:
How many bytes a person, or the whole organization, may store; 5 GB for each person by default and no limit for the organization.
_Avoid_: storage limit, space limit (the largest single file is the upload limit, something else).

**Usage**:
The bytes counted against a person's quota: Drive files they own, including the trash, and the files they sent in conversations.

**Hand-over**:
Moving a deactivated person's Drive files, or a deleted team's folder, to a receiver (the person's or the team's manager by default), into a folder named after the person who left or the team.

**Receiver**:
The member who gets a leaver's Drive files in a hand-over, and from then on owns them.
