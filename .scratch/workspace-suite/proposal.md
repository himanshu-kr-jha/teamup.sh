# A self-hosted workspace suite: a proposal

Status: future plan, for the owner to decide on.
Date: 14 November 2026.
Scope: direction only; no code was changed.

## The goal in one paragraph

TeamUp should be able to stand in for Google Workspace for an organization that wants to run everything itself.
Each person gets their own storage for files, the organization gets shared storage for its teams, and documents, spreadsheets and presentations can be opened and edited together in the browser.
The organization hosts all of it on its own server and keeps its files in its own bucket, and pays for the server and the storage rather than a fee per person.

## What TeamUp already covers

| Google Workspace | TeamUp today |
| --- | --- |
| Chat | Channels, direct messages, threads, reactions, files in conversations |
| Meet | Video calls, screen sharing, recording, standing meetings, knocking, AI meeting notes |
| Calendar | Calendar, scheduling over busy time, focus time, Google Calendar sync |
| Admin console | Organization, roles and permissions, teams, branding, service status |
| Tasks | Tasks, boards, the scrum dashboard, projects, GitHub |
| Mobile apps | The Android app (iOS still to do) |

## What is missing, and how to get each

### 1. Drive: files that belong to people and teams (build)

Today a file exists only as part of a chat message or a task comment.
Drive gives files a home of their own:

- "My files" for each person, with folders.
- Shared folders for a team or the whole organization.
- Sharing a file or folder with people or teams, as viewer or editor, and a link that only signed-in members can open.
- Previews in the browser for pictures, PDFs, audio and video, which the chat already does.
- A file from Drive can be sent into a conversation or attached to a task, and the reverse.
- Trash, with recovery for a number of days.

Storage quotas:

- A quota for each person, for example 5 GB, and one for the organization, both set by an administrator.
- Usage shown to each person in Settings and to the administrator per person and per team.
- The quota is counted from `size_bytes`, which `internal/files` already records from what storage reports rather than what the browser claims.
- Today there is only a largest-file limit (`MaxUploadBytes`); nothing counts a person's total yet.

Why build rather than integrate: Drive is mostly permissions, and TeamUp already has the people, teams, roles and the permission checks.
A separate product such as Nextcloud would bring a second set of accounts and a second idea of who may see what.

Storage costs little: with files in an outside bucket (PR #103) a Lightsail bucket holds 100 GB for 3 dollars a month, and grows without touching the server.

### 2. Docs, Sheets and Slides (integrate)

Do not write an editor.
Plug a self-hosted office suite into Drive instead:

- **ONLYOFFICE Docs** or **Collabora Online** open Word, Excel and PowerPoint files in the browser with live co-editing, and save back to the file.
- Both speak WOPI, a standard where the host (TeamUp) hands the editor a file and a short-lived token, and checks who may read or write it.
- Files stay ordinary `.docx`, `.xlsx` and `.pptx` in the organization's bucket, so nothing is locked in.
- The editor runs as one more container, and needs about 2 to 4 GB of memory of its own, so the server grows from the 4 GB plan to the 8 GB one (about 44 dollars a month on Lightsail instead of 24).
- Check each suite's licence for the number of simultaneous editors before choosing.

### 3. One sign-in for everything (build, and it is overdue)

The office editor and TeamUp Mail (§4, built right after Drive) should use TeamUp accounts so people sign in once.
TeamUp would act as the identity provider for them, and also accept sign-in from Google or Microsoft for organizations that already have it.
OIDC sign-in is a stub today (README, Known gaps, #15), and the mobile app needs it too, so this is worth doing for its own sake.

### 4. TeamUp Mail: our own mail server (a feature, built right after Drive)

Decision (owner, 14 November 2026): TeamUp gets its own mail server as a feature, so an organization running TeamUp hosts its people's mail itself.
Design settled with the owner on 13 December 2026; the two decisions that are hard to undo are in `docs/adr/0002-teamup-mail.md`, and the terms are in `CONTEXT.md`.

#### When and for whom

- Mail is built right after Drive, before office editing and single sign-on: the shared quota and filing attachments into Drive need Drive first.
- Self-hosted only for now: each customer's server carries mail for that customer's own domains.
  The data model still gives each organization its own domains, so one server can later host mail for many organizations.
- Mail is opt-in for each organization, never a requirement.
  A startup can take the whole suite, mail included.
  An organization already on Google Workspace or Microsoft 365 keeps its mail there and uses TeamUp for chat, tasks and calls, with nothing to switch on and nothing to move.
- Connecting Google or Zoho mail into TeamUp is not the plan; organizations on them get Sign in with Google and Microsoft instead (stage 3).

#### Identity and domains

- A person signs in with their company address, wherever the company's mail lives: on TeamUp Mail, or on Google or Microsoft.
  Password recovery goes to an address outside the mailbox, since a locked-out person cannot read it.
- An organization can have several mail domains, one of them the primary domain; a person's main address is on the primary domain, and the others can carry aliases.
- A domain is proved with a TXT record before any address exists on it, so no other organization can claim it.
- Joining the organization by a verified domain is Off by default, and the admin can switch it to Admin approval.
  There is no automatic joining, which is how contractors and leavers with a stray address would get in.

#### Addresses

- The admin sets an address pattern, such as `first.last` or `firstinitial.last`, and TeamUp fills each new person's address from it; the admin can edit any address, with a check for clashes.
- A changed address stays forever as an alias that still delivers.
- An address once used, by a leaver or as an old address, is reserved: it is never given to somebody else without the admin explicitly agreeing.
- Kinds of address:
  - a personal mailbox, made with the account;
  - a shared inbox, such as `orders@`, `info@` or `support@`, with its own mail kept apart from personal inboxes;
    access is granted to people or to teams (a team grant follows the team's members), each grant either read, or read and reply as the shared address, and the inbox shows who replied to or handled each message;
  - an alias, which delivers to one or more people's own inboxes;
  - a team address, such as `sales@`, that follows a TeamUp team's members with no separate list to keep;
  - `noreply@`, send-only: once mail is on, TeamUp's own messages (invitations, reminders, leave approvals) come from `noreply@` on the organization's domain, signed with its DKIM key, and mail sent to it gets an automatic reply saying it is not read.

#### Reading mail

- In TeamUp's own mail screens on the web and in the phone app, designed for phone widths from the start.
- In any mail app (Gmail, Outlook, iPhone Mail, Thunderbird) over IMAP and SMTP, signed in with an app password made in TeamUp, never the main password, until single sign-on exists.
- Notifications: an unread count on a Mail tab, and desktop and phone notifications that each person sets to all mail, mail from inside the organization, or none.
  A shared inbox notifies nobody until someone switches it on.
  New-mail push on the phone comes with the phone app's push work, built once for chat, calls and mail.

#### Mail and the rest of TeamUp (all in v1)

- Make a task from a mail.
- Share a mail into a conversation.
- Save attachments to Drive.
- Invitations from outside land on the TeamUp calendar; invitations to outside guests for a TeamUp meeting go out from the organizer's own address, and the guest's Accept or Decline lands there and updates who is coming.
  Organizations without TeamUp Mail keep today's guest invitations.
- Approved leave turns on an out-of-office reply for its dates; the person can change the wording or turn it off.

#### Limits

- Attachments up to 25 MB; a bigger file goes as a Drive link.
- A daily sending cap for each person, 500 by default, so a stolen account cannot ruin the domain's reputation.
- The mailbox counts against the person's one quota, shared with Drive.
- The admin can change each of these for the organization.

#### Safety and privacy

- Spam goes to each person's Spam folder, emptied after 30 days; marking spam or not spam trains the filter, and the admin does not see anyone's spam.
- Attachments are scanned for viruses by ClamAV in its own container, since Stalwart has no virus scanner.
- An admin can read somebody else's mail only through an explicit action, behind its own permission, recorded in an audit log that cannot be deleted (as with Google Vault), for legal holds and investigations; the person is not told.
- When someone leaves, the admin chooses what happens to the mailbox; the default forwards new mail to the manager with an automatic reply for 30 days, then keeps the mailbox read-only for the manager.

#### The engine

- TeamUp owns everything a person and an administrator see: accounts, mail screens, addresses, quotas, DNS checks and admin settings.
- The mail engine underneath (SMTP, IMAP and JMAP, spam filtering, DKIM signing, queues and retries) is **Stalwart**, run unmodified in its own container and driven over its API (ADR 0002 has why, and the licence boundary).
  Stalwart's own admin screens are not shown to customers.
- Message metadata goes in TeamUp's Postgres and message bodies and attachments in the same bucket as Drive, so the existing backups cover mail with no second backup system.
  The layout should allow restoring one person's mailbox later.
- `internal/mail` today only sends TeamUp's own messages, such as invitations; it is not a mailbox.

#### Setup and its checks

Running a mail server is the part of a workspace most likely to go wrong: messages land in spam unless the server's address has a good reputation and DNS has SPF, DKIM and DMARC, and AWS blocks sending on port 25 until asked.
The admin's setup screen therefore:

1. adds a domain and proves it with the TXT record;
2. shows the exact MX, SPF, DKIM and DMARC records, each with a live green or red check;
3. tests whether the server can send on port 25, and if not, asks for a relay (Amazon SES or Postmark) on the same screen;
4. says plainly that a new server's mail can land in spam for its first weeks;
5. re-checks the records every day afterwards and tells the admin when one breaks.

What the organization has to bring: its own domain, and a server allowed to send mail or a relay.

#### Not in v1

- Importing mail from Google or Microsoft over IMAP (later; import is only adding messages to a mailbox, so the design must stay ready for it).
- Hosting mail for many organizations on one server (later).
- Restoring one person's deleted mailbox (later).
- Signed or encrypted mail (S/MIME, PGP).
- Calendars and contacts for outside apps (CalDAV, CardDAV).
- Never: bulk or marketing sending such as newsletters; one campaign can get the whole domain blocklisted, so customers are pointed at a newsletter service.

### 5. Later

- Forms, with answers into a sheet.
- A wiki or knowledge base for each team.
- One search across chat, Drive and documents, respecting who may see what (chat search already does this for messages).
- Retention and export for compliance.

## Suggested order

1. Drive with quotas.
2. TeamUp Mail, our own mail server (moved up on 13 December 2026: it shares Drive's quota and files attachments into Drive).
3. Office editing through ONLYOFFICE or Collabora, opened from Drive.
4. Single sign-on, with TeamUp as the identity provider for the editor and mail apps, and Sign in with Google and Microsoft.

Each stage is useful on its own, so the order can stop at any point.

## What a self-hosting organization would pay

For 50 people, at Lightsail prices in Mumbai:

| Setup | Server | Files | About a month |
| --- | --- | --- | --- |
| TeamUp with Drive | 4 GB plan, 24 dollars | 100 GB bucket, 3 dollars | 27 dollars |
| Plus office editing | 8 GB plan, 44 dollars | 100 GB bucket, 3 dollars | 47 dollars |

Google Workspace for the same 50 people costs about 7 to 14 dollars each, 350 to 700 dollars a month.

## Drive decisions (owner, 17 December 2026)

- Each person gets 5 GB by default, and the organization has no total limit; an administrator can change both.
- At 90% of a quota the person sees a banner and a note in Settings; at 100% new uploads are refused with a clear message, and nothing is ever deleted.
- Files sent in chat, task comments and the call chat count against the sender's quota.
  They show in Drive under a read-only "Shared in conversations" section, apart from My files.
- When a person is deactivated, the administrator picks who receives their Drive files, their manager by default.
  The files move into that person's Drive, in a folder named after the person who left, and shared links keep working.

## Still to settle

- ONLYOFFICE or Collabora, after trying both with real documents (stage 3).
