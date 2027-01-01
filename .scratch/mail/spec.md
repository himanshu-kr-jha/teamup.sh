# TeamUp Mail, version 1

Status: approved by the owner on 20 December 2026, ready-for-agent from stage 1; no open questions remain.
Date: 2026-12-20
Built from: `.scratch/workspace-suite/proposal.md`, section "4. TeamUp Mail: our own mail server", settled with the owner on 13 December 2026.
Decision records: `docs/adr/0002-teamup-mail.md` (opt-in per organization, unmodified Stalwart behind its API, the licence boundary) and `docs/adr/0005-mail-reads-through-stalwart.md` (TeamUp keeps no copy of mail; its screens read through the Go server).
Terms: the Mail and Drive sections of `CONTEXT.md`.

## How to read this spec

It has the same shape as `.scratch/drive/spec.md`, which was built and shipped in seven stages.
Each section has a design, then numbered acceptance criteria written as behaviour a tester can watch.
A criterion's number, such as `MD-7`, is stable: tests name it, and a later edit adds numbers rather than renumbering.
Backend criteria are proven by Go tests in the package the section names, against the test Postgres, MinIO and Stalwart that `make check` starts.
UI criteria are proven by Playwright specs under `web/e2e/`, named `meetings.y-mail-<area>.spec.ts` like the Drive specs (`meetings.y-mail.spec.ts`, the existing Mailpit spec for TeamUp's own messages, keeps its name).
"Phone" means the Android fixture at 375 by 812 pixels, and "dark" means `theme: 'dark'`; every criterion that names either saves a screenshot, and the screenshots are looked at before the PR.
Sizes are in bytes on the wire and in the database, and on screen they are shown as `files.HumanBytes` shows them.
Every bullet of the proposal's section 4 is a decision of the owner and is not reopened here.
Anything marked **Decided here (owner can change)** was not settled by the owner; the reason is given beside it, and it is collected again at the end.
Facts about Stalwart carry a link to where they were read, in "Stalwart facts this spec relies on"; a builder checks them again against the pinned version before relying on them.

## Context: what exists today

Read from `main` at `75ae443`.

- `internal/mail` sends TeamUp's own messages (welcome, password reset, guest invitations with an ICS file) through the SMTP server an administrator typed into the setup wizard, stored under the organization setting `smtp`.
  It dials through `internal/safedial`, which refuses private addresses unless `TEAMUP_OUTBOUND_ALLOW` lists them; it is not a mailbox and receives nothing.
- `internal/calls/guest_invites.go` emails outside guests with `mail.Event.ICS()`; with no mail set up, guests are still listed and the organizer sends the link themselves.
- `internal/quota` sums a person's usage from one query, `personSources`, which ADR 0004 says is "the one place a new source (Drive, Mail) is added".
  Its check is `Check` with the declared size and `CheckTx` under a per-owner advisory lock.
- `internal/drive` copies a conversation file into Drive with `Save`, owned by whoever saves it; `internal/files.VerifyContent` refuses an upload whose bytes do not match the kind its name says.
- `internal/audit.Write` writes `audit_logs` rows inside the caller's transaction.
- `internal/org/leavers.go` deactivates a person and hands their Drive to a receiver in one transaction, with `leaverReceiver` finding the nearest manager.
- `internal/leave` approves leave in `Decide`.
- `internal/notifications` stores notifications, pushes them over the WebSocket and Web Push, and counts unread ones.
- Permissions are keys in `internal/auth/permissions.go`; a new key reaches existing admin roles by a migration, as 0069 did for `storage.manage`.
- `internal/secretbox` encrypts secrets stored in the database with `AUTH_SECRET`.
- Production is one AWS EC2 t3.medium in Mumbai (2 vCPU, 4 GB, about 2.4 GB free with everything running, no swap), with files in the S3 bucket `teamup-cognecto-files` and the database dumped nightly into that bucket (`scripts/backup-db.sh`).
- `docker-compose.prod.yml` publishes only nginx (80, 443) and LiveKit's media ports.
- The test services are plain containers started by `scripts/test-services.sh` on the ports `web/e2e/test-services.env` names; CI starts its own in `.github/workflows/ci.yml`, and CI fails any run in which a Go test skipped.
- The live organization, cognecto.com, has its MX records on Google Workspace.

## Goals

- An organization that turns TeamUp Mail on gives its people addresses on its own domains, made inside TeamUp, and reads and writes mail in TeamUp on a laptop and a phone, or in any mail app over IMAP and SMTP.
- Setting it up is a screen of live checks that says exactly which DNS record is wrong, and keeps checking.
- Mail is part of TeamUp: a mail becomes a task, goes into a conversation, files its attachments in Drive, lands invitations on the calendar, and approved leave turns on an out-of-office reply.
- The engine is a proven one, Stalwart, run unmodified; TeamUp owns every screen and every decision about who may do what.
- Every stage is safe and useful on its own, and nothing changes for an organization that does not turn Mail on.

## Not in v1

Copied from the proposal, plus what this spec leaves for later:

- Importing mail from Google, Microsoft, other IMAP servers and files, and exporting it: stage 10, specified after v1's first eight stages (section 10).
- Hosting mail for many organizations on one server (later).
- Restoring one person's deleted mailbox (later).
- Signed or encrypted mail (S/MIME, PGP).
- Calendars and contacts for outside apps (CalDAV, CardDAV).
- Never: bulk or marketing sending such as newsletters; customers are pointed at a newsletter service.
- Joining by domain (Off or Admin approval) ships with Sign in with Google and Microsoft (proposal stage 4), because without single sign-on nobody outside the organization can sign in to ask to join; this spec only stores verified domains, which that setting will read.
- New-mail push on the phone while the app is closed comes with the phone app's push work, built once for chat, calls and mail; until then the phone app shows the unread count and the notifications the web already gets.
- Shared inboxes in mail apps: in v1 a shared inbox is read and answered in TeamUp's screens only; a mail app sees the person's own mailbox.
- Rules and filters a person writes themselves, labels beyond the standard folders, snoozing, scheduled sending, undo send, and read receipts.
- Showing Stalwart's own admin screens to anybody.


## Stalwart facts this spec relies on

Read from Stalwart's official documentation and GitHub releases on 20 December 2026.
`D:` stands for `https://stalw.art/docs/`.
The builder of stage 1 checks each against the pinned version; a fact that turns out wrong changes this spec before code is written.

| # | Fact | Source |
| --- | --- | --- |
| S-1 | The current stable release is v1.3.2 (21 December 2026); v1.3.1 (16 December) was withdrawn on GitHub in favour of it, so TeamUp pins v1.3.2 (the facts below marked v1.3.1 were found on it and held on v1.3.2); 1.0.0 came out on 26 October 2026, and minors arrive every week or two. Security fixes go only to the newest minor. No 1.x release changes the stored data format; minors can rename settings. | https://github.com/stalwartlabs/stalwart/releases, D:install/upgrade/ |
| S-2 | The image is `stalwartlabs/stalwart` on Docker Hub (also `ghcr.io/stalwartlabs/stalwart`), tags `v1.3.2`, `v1.3`, `v1`; its volumes are `/etc/stalwart` (`config.json`) and `/var/lib/stalwart`. | D:install/platform/docker/ |
| S-3 | The old REST management API (`/api/principal` and so on) is gone since 0.16; management is JMAP at `/jmap/` with the `urn:stalwart:jmap` capability and methods such as `x:Account/set`, `x:Domain/get`, `x:MailingList/set`. There is no OpenAPI document; the schema is served at `/api/schema`. | D:management/, D:server/http/api/ |
| S-4 | The API accepts HTTP Basic, OAuth bearer tokens, and API keys sent as `Authorization: Bearer API_...`; permissions are named like `sysAccountCreate`, and a caller must hold every permission of an account it creates or changes. | D:auth/authentication/api-key/, D:auth/authorization/administrator/ |
| S-5 | An `Account` is `@type` `User` or `Group`, with credentials, aliases, group membership and `quotas: {"maxDiskQuota": <bytes>}`; a `MailingList` has a set of `recipients`; a `Domain` is its own object. Sets and lists are JSON objects, changed with JMAP patch paths. | D:ref/object/account/, D:ref/object/mailing-list/, D:ref/object/domain/, D:auth/authorization/quotas/ |
| S-6 | App passwords are built in: an `AppPassword` object whose secret (`app_...`) the server makes and returns once, with a description, an optional expiry and allowed addresses; at most 5 per account by default (`maxAppPasswords`); they work for IMAP, SMTP and JMAP Basic; an administrator can make one for another account. | D:auth/authentication/app-password/ |
| S-7 | A domain's DKIM keys are made by the server when `dkimManagement` is Automatic (an Ed25519 and an RSA key, selector from `selectorTemplate`), and `Domain.dnsZoneFile` returns the records to publish (MX, SPF, DKIM, DMARC, autoconfig, TLSA, MTA-STS) as BIND text. | D:mta/authentication/dkim/sign/, D:server/dns/records/ |
| S-8 | The data store can be PostgreSQL and the blob store S3 at the same time (`keyPrefix`, path-style addressing, custom endpoint and region); the search store defaults to PostgreSQL's own full-text search when the data store is PostgreSQL; the in-memory store defaults to in-process on a single server, Redis only for clusters. | D:storage/, D:storage/backends/s3/, D:storage/backends/postgresql/ |
| S-9 | JMAP Core, Mail, Submission, VacationResponse, Sieve (RFC 9661), Quota (RFC 9425), WebSocket and EventSource push are supported. | D:email/jmap/capabilities/, D:email/jmap/push/ |
| S-10 | An administrator with the `impersonate` permission can send JMAP requests carrying any account's `accountId`; for password logins, master-user login is `<target>%<admin>` with the administrator's password (Basic, SASL PLAIN, IMAP LOGIN); API keys, app passwords and OAuth tokens cannot be used for master-user login; there is no OAuth client-credentials grant. | D:auth/authorization/administrator/, D:auth/oauth/endpoints/ |
| S-11 | Webhooks are in the free Community edition: a `WebHook` object with a URL, a list of event names, a `signatureKey` (header `X-Signature`, base64 HMAC-SHA256 of the body), batching, a 5-minute discard; events include `message-ingest.ham`, `message-ingest.spam`, `delivery.delivered`, `queue.authenticated-message-queued`, `smtp.rate-limit-exceeded`, and `auth.failed` (debug level). | D:telemetry/webhooks/, D:ref/events/, https://stalw.art/compare/ |
| S-12 | Vacation responses are a generated read-only Sieve script named `managed`; turning one on makes `managed` the active script unless the active script includes it. ManageSieve listens on 4190. | D:sieve/user-scripts/ |
| S-13 | The spam filter is built in (rules, DNS blocklists, greylisting, a statistical classifier); moving mail to and from Junk, or the `$junk` and `$notjunk` flags, trains it per account; the classifier needs 100 spam and 100 ham samples before it classifies and retrains every 12 hours; it needs no Redis. | D:spamfilter/, D:spamfilter/classifier/training/ |
| S-14 | Outbound throttles (`MtaOutboundThrottle`, keyed on sender and others) delay mail over the limit rather than refusing it; inbound and submission throttles can key on `authenticatedAs` and refuse. A `Relay` route sends through a smarthost (host, port, TLS, authentication). | D:mta/outbound/rate-limit/, D:mta/inbound/rate-limit/, D:mta/outbound/routing/ |
| S-15 | Enterprise-only (paid SEL licence): multi-tenancy, SCIM, the AI spam classifier, restoring deleted items and accounts, stored metrics and traces, sharded stores, branding; the Compliance add-on (retention, legal hold, eDiscovery, journaling, access auditing) is sold separately. Free: webhooks, MTA-STS, DANE, ACME, milter, MTA hooks. Pricing starts at 2 euros per mailbox per year with a minimum of 25. | D:server/enterprise/, https://stalw.art/compare/, https://stalw.art/pricing/ |
| S-16 | No official minimum memory is stated; the default limits add up to about 2.4 GiB on a 2 GiB host, about 1.45 GiB when the large-account caches stay empty, and idle use is well below the limits; the limits follow the container's memory limit and can be lowered (`maxBufferedMemory`, the caches). | D:install/requirements/, D:performance/memory/ |
| S-17 | Stalwart has no built-in virus scanner and no direct clamd client; ClamAV is reached through a milter or MTA hooks, which the docs show at the DATA stage (read again for stage 11 on 30 December 2026, section 11, V-12 to V-17). | D:mta/filter/milter/ |
| S-18 | Default listeners are 25, 465, 993, 995, 4190, 443 and 8080; there is no default listener on 587 or 143, so 587 is added in the configuration. A first start with no configuration serves only a setup wizard on 8080; a declarative plan applied with `stalwart-cli apply` sets a server up without it. | D:server/listener/, D:configuration/bootstrap-mode, D:management/cli/ |
| S-19 | The Community edition is AGPL-3.0; Stalwart states that running it unmodified triggers no source-disclosure duty. Development is now private, with source published for each release. | https://stalw.art/open-source/, https://stalw.art/legal/license/, https://github.com/stalwartlabs/stalwart/releases/tag/v1.0.0 |

Not confirmed when the spec was written, and each now proven by a stage 1 test in `internal/mailhost/facts_test.go` (MD-18), against v1.3.1:

- that the engine account can read and send mail over JMAP for another `accountId`: confirmed for the recovery administrator TeamUp signs in as (`TestFactImpersonationReadsAnotherAccountsMail`); TeamUp does not use an API key for it;
- that a person can log in to IMAP and SMTP with their address rather than the account's name: confirmed, by the account's own address or any alias; the bare account name is refused (`TestFactLoginByAddress`);
- that the `message-ingest.*` and `delivery.delivered` events carry the receiving account's id or address: an ingest event carries the account as the engine's internal number (`accountId`, not the JMAP id) and the addresses it was delivered to (`to`, a list), and a delivery event carries `from` and `to` (one address); TeamUp matches on the address (`TestFactIngestEventNamesTheAccount`);
- the exact field names of the `Relay` route's authentication: `auth: {"@type": "Basic", "username": ..., "secret": {"@type": "Value", "secret": ...}}` (`TestFactRelayRouteAuthentication`).

Found while building stage 1, against v1.3.1 (20 December 2026), where the facts above were not quite right; the code follows the engine:

- S-2 and S-18: `config.json` holds only the data store object (`{"@type": "PostgreSql", ...}`); everything else, including the other stores, lives in the data store.
  There is no fallback administrator in it: TeamUp's `teamup-engine` is the engine's recovery administrator, `STALWART_RECOVERY_ADMIN=teamup-engine:<STALWART_ENGINE_SECRET>` in the container's environment, which works outside recovery mode, holds every permission and may act for any account.
  The engine logs a warning at start because of it; it is reachable only on the compose network.
  With `config.json` present, a first start makes the default listeners (25, 465, 993, 995, 4190, 443 and 8080) and no setup wizard.
- Settings written through the API take effect only after an `x:Action` of `@type` `ReloadSettings`, which `Apply` and the relay change send; a new listener opens only when the engine restarts, so the 587 listener `Apply` makes needs one restart, which the install guide says and the log asks for.
- An account's own address is always `<name>@<its domain>`, so an account named `m-<uuid>` would also receive mail at `m-<uuid>@<domain>`.
  Owner decision 6 settled it: every account is named after its main address.
- DKIM keys are made a moment after the domain (the RSA key a second or two after the Ed25519 one), as `x:DkimSignature` objects with `selector` and `publicKey`; with DNS management Manual, which TeamUp uses, the engine never rotates them.
- TeamUp's own messages go to the engine's port 465 (implicit TLS, a default listener) rather than 587, so sending never waits for the restart that opens 587; mail apps use either.
- Blobs: stage 1 kept the engine's blob store at its default, inside its data store (the `stalwart` database).
  Stage 2 moves it to the bucket under `mail/` (S-8), before any mailbox holds mail; see the stage 2 findings below.

Found while building stage 2, against v1.3.1 (20 December 2026):

- An account's name is unique within its domain, not on the server: `asha.patel` on two domains is two accounts.
  The engine refuses any second holder of an address, account or alias or list (`primaryKeyViolation` on `email`), which backs up TeamUp's own check.
- An account's `name` and `domainId` can be changed, together with its aliases, in one `x:Account/set`; mail to the old address keeps arriving once it is an alias, and the account keeps its id and its app passwords.
- The most app passwords is enforced per account by the account's quota `maxAppPasswords`, over the server's `x:Authentication.maxAppPasswords` (5 by default); TeamUp sets 10 on every account it makes.
- The quota on what an account stores is `quotas.maxDiskQuota`; `usedDiskQuota` is what it stores.
- Mail from outside to an account over its quota is not refused at SMTP: the engine takes it, its local delivery answers `451 4.3.0 Mailbox over quota.`, and the message waits in the engine's queue, retried, never in the mailbox, until the queue gives up (3 days by default) and the sender is told by a delay notice and then a bounce.
  So a full mailbox refuses new mail, as decided, but the sender hears of it from the queue rather than at once.
- Junk and Trash are emptied by the engine's expunge after `x:DataRetention.expungeTrashAfter` (30 days by default), counted from when a message went there; an `x:Task` of `@type` `AccountMaintenance` with `maintenanceType` `purge` runs it for one account at once.
- The spam filter scores mail by the sender's real DNS (SPF, DMARC, blocklists), so the same test message can be ham on one machine and spam on another; the test engine adds one header rule so a test message says which it is meant to be (see "How the tests run Stalwart").
- A mail app cannot send from an address its account does not own: submission answers `501 5.5.4 You are not allowed to send from this address.`
- The blob store is the singleton `x:BlobStore`; `@type` `S3` with `region` `{"@type": "Custom", "region", "url"}`, `bucket` and `keyPrefix` keeps blobs in any S3 (path style), and its keys can be read from the engine's own environment (`{"@type": "EnvironmentVariable", "variableName"}`), so no secret sits in its database.
  The engine takes a new blob store only when it starts again; mail written before stays where it was, so the move must come before any mailbox holds mail.

Found while building stage 3, against v1.3.1 (22 December 2026):

- An account is made with five mailboxes (Inbox, Sent Items, Drafts, Junk Mail and Deleted Items, with the roles inbox, sent, drafts, junk and trash) and no Archive; TeamUp makes a mailbox with the role `archive`, named Archive, the first time it lists the account's folders.
- `Email/query` with `collapseThreads` and `anchor` pages conversations as it should when a `sort` is given; without one an anchor in the list can answer `anchorNotFound`.
- The `header` filter of `Email/query` finds nothing for `Message-ID`, so TeamUp finds the message an ingest event names by reading the `messageId` of the account's newest messages.
- A message's text appears in the search index a moment after it is delivered, so a search can miss mail that arrived a second ago; listing a folder does not wait for it.
- An HTML-only message is listed in `textBody` as its HTML part; TeamUp takes text only from `text/plain` parts.
- The recovery administrator downloads any account's blobs at `/jmap/download/{accountId}/{blobId}/{name}`, as it acts for any account in methods.
- `x:DataRetention.expungeTrashAfter`, already set to 30 days by `Apply` for Junk, empties Trash after the same 30 days, so stage 3 adds no setting.
- A folder a mail app makes over IMAP (CREATE "Archive") has no role, and then `Mailbox/set` cannot make another named Archive (`alreadyExists`, with `existingId`); `Mailbox/set` can give the existing one the role `archive`.
- Every message taken over SMTP from outside carries a Received header and, on top, an Authentication-Results header the engine wrote (`<host>; spf=...; iprev=...; dmarc=<result> header.from=<domain>`); a message an account of the server handed in over submission is delivered with neither.
- Submission does not save a copy of what is sent into the sender's Sent; mail apps save it themselves over IMAP.
- The inbound throttle "Sender address to recipient throttle" lets one sender's domain send one recipient 25 messages an hour, then answers `452 4.4.5 Rate limit exceeded`; tests that deliver more than 25 to one person send from different domains.
- One SMTP session takes a limited number of messages (`452 4.4.5 Maximum number of messages per session exceeded.`).

Found while building stage 4, against v1.3.1 (23 December 2026):

- The engine makes an Identity for an account's own address and for each alias, with empty `textSignature` and `htmlSignature`; `Identity/set` changes `textSignature` and `name`, and they stay, so the signature needs no table of TeamUp's (tried on test slot 6).
- A JMAP submission by the recovery administrator does not check the message's From against the identity: a message from somebody else's address, or a domain the server does not have, is signed with the account's domain key and delivered, so TeamUp's own check of the From is the only one for its screens.
- Over SMTP the same is refused, as stage 2 found: `501 5.5.4 You are not allowed to send from this address.`
- The engine leaves Bcc out of what it delivers and keeps it in the account's copy; Mailpit then shows envelope-only recipients as a Bcc header of its own at the top.
- An attachment's part `blobId` from another message of the account can be used in `Email/set` as it is, which is how a forward takes the original's attachments without copying them.
- Without a `disposition` an attachment is written with no Content-Disposition, so TeamUp always sends `attachment`.
- `Email/set` with both `textBody` and `htmlBody` makes `multipart/alternative`, with attachments around it in `multipart/mixed`; empty `to`, `cc` or `bcc` lists are written as empty headers ("Cc: "), so TeamUp leaves them out.
- `EmailSubmission/set` with `onSuccessUpdateEmail` answers with an extra `Email/set`, and the message is in Sent the moment the call returns; outside mail reached Mailpit within a second or two, with an Ed25519 and an RSA DKIM-Signature for the domain.
- The JMAP upload limit is 50,000,000 bytes and 4 uploads at once; a 25 MB message (35.8 MB after base64) went through to Mailpit, and a 26 MB set of attachments was refused by TeamUp before the engine saw it.
- Acting for an account, the recovery administrator may put any other account's blob (an upload or a part of a message) into a message, so TeamUp checks every attachment is the account's own.
- `Blob/lookup` (RFC 9404) answers a blob only in the account that has it, uploads and parts of its messages alike, and is how TeamUp checks; `Blob/get` answers for any account and cannot be used for it.
- A message's part blobs go with the message: a moment after a draft is replaced (destroyed), its attachments' blob ids are refused with `blobNotFound`, even when the new draft was made from them; right after, in CI, they still worked, so when exactly is the engine's and TeamUp never relies on either.
- A header of TeamUp's own on a draft (`header:X-TeamUp-Forward-Of:asText`) is kept and read back over JMAP.

Found while building stage 5, against v1.3.1 (23 December 2026, tried by hand on test slot 6):

- S-5 holds: an `x:Account` is `@type` `User` or `Group`, and there is no `shared` type.
  A `Group` account is made with its own five folders and takes mail into its own Inbox; a group is how the engine shares a mailbox with its members, over IMAP too, which a shared inbox must not be (MS-10), so TeamUp does not use it.
  So a shared inbox is a `User` account with empty `credentials`, no members, no app password and no quota of its own, named after its address; nobody can sign in to it, and over IMAP a person with a grant sees only their own six folders.
- The recovery administrator reads and writes a shared inbox's account as it does a person's, so every reading and writing route works on it unchanged; its Identity for its address exists from the start, and a reply submitted from it is signed for the domain and arrives from `"Orders" <orders@...>`.
- A reply's copy in the inbox's Sent joins the conversation of the message it answers, so the conversation's JMAP thread id is the key of `mail_handled`.
- A deleted team's address is refused at RCPT by a Sieve system script (`teamup-retired`) set as `x:MtaStageRcpt.script`: `503 5.5.3 This address is no longer in use.` (503, not 550; the script is replaced as a whole, so TeamUp writes it from all the retired addresses of the server each time).
- An empty `MailingList` (a team with nobody in it yet) is accepted.
- noreply@'s automatic reply is JMAP `VacationResponse/set` on its account (`urn:ietf:params:jmap:vacationresponse`), which the engine turns into its `managed` Sieve script; a sender gets one reply however many messages they send.
- noreply@ has an account only once TeamUp's own messages are switched to it (it needs sending open), so before that mail to it is refused with `550 5.1.1 Mailbox does not exist.`.

Found while building stage 6, against v1.3.1 (24 December 2026, tried by hand on test slot 6):

- `VacationResponse/set` on the account's `singleton` takes `fromDate` and `toDate` as UTC date-times (`2026-12-24T00:00:00Z`); between them the engine answers each outside sender once (a second message from the same sender the same day got no reply), and none once `toDate` has passed or `isEnabled` is false.
- The automatic reply is the engine's `managed` Sieve script, and it counts in the account's `usedDiskQuota` (about 600 bytes); turning the reply off leaves the script, inactive, still counted, so an account with no mail can store more than nothing. Turning mailboxes off therefore asks whether any account holds a message (`Email/query`), not whether it stores any bytes.
- The automatic reply goes out from the account's main address with the subject and text as set; Mailpit shows its text part base64-encoded.
- An attachment's bytes stream from `/jmap/download/{accountId}/{blobId}/{name}` with their decoded length as `Content-Length`, so a copy into the bucket is one `PutObject` of a known size.
- A JMAP email id stays the same when the message moves between folders (moved to Archive by hand, the task's link then said `archive` with the same conversation), so `task_mail_sources.email_id` finds the message after a move; the Message-ID is kept beside it in case a mail app copies rather than moves.
- `Blob/lookup` answers the part blobs of a message that is the account's, as stage 4 found for drafts, so the stage 6 routes check every ticked attachment with it.

Found while building stage 7, against v1.3.1 (26 December 2026, tried by hand on test slot 6):

- JMAP `Email/set` has no way to give a body part a `method` parameter on its Content-Type, which iMIP needs (`text/calendar; method=REPLY`), so TeamUp writes an invitation or a `REPLY` as a whole message itself (`mail.Compose`), uploads it, makes it a message of the account in Sent with `Email/import`, and submits that with the address's identity; the engine signs it with both of the domain's DKIM keys, as a draft sent from stage 4.
- A JMAP `accountId` that is not an account is not always refused: the engine reads ids as numbers in its own base 32, and one that decodes to a number with no account (`goneabcdef12`) is answered as an account with the five default folders and no mail, while one that does not decode (`gone8f3a2b1c`, `gone-0000`) is refused with `accountNotFound`; so TeamUp never makes up an account id, and a test that needs one the engine refuses puts a hyphen in it (this made stage 5's `TestBrokenSharedInboxLeavesTheRest` flaky).
- A message taken over SMTP that is `multipart/alternative` (text, then `text/calendar`) inside `multipart/mixed` with an `invite.ics` attachment comes back over JMAP with the calendar part and `invite.ics` both in `attachments`, the calendar part with no name.

Found while building stage 8, against v1.3.1 (26 December 2026, tried by hand on test slot 6):

- An account's own Sieve script is JMAP `SieveScript/set` (`urn:ietf:params:jmap:sieve`, which the session offers) with the script uploaded as a blob, `onSuccessActivateScript` to make it the active one and `onSuccessDeactivateScript` before it can be destroyed; the engine runs it on delivery and its `redirect :copy` to an account of the same server lands in that account's Inbox, while the leaver's own copy is kept as usual.
- The script's `vacation :days 30` answers a sender once (two messages from one sender got one reply, sent from the account's address through the outbound route).
- The script runs before the spam filter's headers are on the message: `header :contains "X-Spam-Status" "Yes"` never matched, so spam was forwarded and spammers answered; the `spamtest` extension (RFC 3685, with `relational` and `comparator-i;ascii-numeric`) does see the filter's verdict, and `if not spamtest :value "ge" ... "5"` keeps spam out of both. Spam is still filed into the leaver's Junk.
- Once the script is destroyed the account has no active script and delivers as before; the script counts in `usedDiskQuota` while it exists (as the `managed` vacation does, stage 6).
- A Postgres row trigger holds even for the table's owner (only `ALTER TABLE ... DISABLE TRIGGER`, a deliberate act of the owner or a superuser, or `TRUNCATE`, which fires no row trigger, gets past it); the `ON DELETE CASCADE` from `organizations` and the `ON DELETE SET NULL` from `users` both fire it, so deleting an organization or deleting a person for good fails while they have `mail_access` rows.

## Overall design
### The pieces

```
                 internet
   25 465 587 993 |          443 |
                  v              v
            +-----------+    +-------+     +-----------------------------+
            | stalwart  |    | nginx | --> | teamup (Go)                 |
            | (SMTP,    |    +-------+     |  internal/mailhost  --------+--> Stalwart HTTP :8080
            |  IMAP,    | <---- events --- |  internal/mailsetup         |    (management API, JMAP)
            |  JMAP)    |   (signed POST)  |  internal/mailbox           |    compose network only
            +-----------+                  |  internal/webmail           |
              |      |                     +-----------------------------+
              |      +--> S3 bucket (same as Drive), key prefix mail/
              +--> Postgres server (same as TeamUp), database "stalwart"
```

- **stalwart**: one new service in `docker-compose.prod.yml`, the official image pinned by tag and digest like every other service, behind the compose profile `mail`, so an installation that never turns Mail on never starts it and its memory stays free.
  It publishes 25, 465, 587 and 993; its HTTP listener (management API and JMAP) listens on 8080 inside the compose network and is never published, and nginx has no route to it.
  It reads a small `config.json` from a compose `configs:` entry holding only what it needs before it can reach its database (the data, blob and search stores, the fallback administrator `teamup-engine`), so it never starts in its setup wizard (S-18).
  Everything else (listeners including 587, TLS certificates, the spam filter, limits, the webhook, the relay route) is applied by TeamUp through the management API at start-up, idempotently, from one declaration in `internal/mailhost/settings.go`, and lives in Stalwart's own database.
  Its memory limit is 768 MB, with `maxBufferedMemory` and the large-account caches set to fit (S-16).
- **teamup** (the Go server) is the only thing that talks to Stalwart's HTTP API.
  Four new packages:
  - `internal/mailhost`: the Stalwart client and nothing else: management over JMAP (`x:Domain`, `x:Account`, `x:MailingList`, `x:AppPassword`, settings objects), mail over JMAP (mailboxes, threads, emails, submission, vacation response, Sieve, blobs), and the signed event receiver.
    It knows Stalwart's words and no TeamUp rule, so a later engine change is contained here.
  - `internal/mailsetup`: mail domains, the TXT proof, the DNS checks, the port-25 test, the relay, the daily recheck, turning Mail on and off (stages 1 and 2).
  - `internal/mailbox`: addresses, mailboxes, app passwords, shared inboxes, aliases, team addresses, usage, leavers and audited access; it decides who may open which mailbox (stages 2, 5, 8).
  - `internal/webmail`: the `/api/mail` routes a person's screens use, the live updates and notifications, and the bridges to tasks, chat, Drive, calendar and leave (stages 3 to 7).
  - `internal/mail` keeps sending TeamUp's own messages; when Mail is on it sends them as `noreply@` through Stalwart instead of the wizard's SMTP settings (stage 1).
- **Postgres**: Stalwart keeps its data (accounts it was told about, mailboxes, message metadata, threads, the search index, sieve scripts, its settings) in its own database, `stalwart`, on the same Postgres server, with its own role that cannot read `teamup`.
  TeamUp's database holds only TeamUp's facts about mail: domains, checks, addresses, who may open what, app password labels, usage figures, audit rows, links from tasks and conversations to a mail.
- **S3**: message bodies and attachments are Stalwart's blobs, stored in the same bucket as Drive under the key prefix `mail/`, through Stalwart's S3 blob store.
  `drive` and `mail` are both kept out of `allowedCategories`, so the generic `/api/files/*` routes refuse every mail key, and nothing in TeamUp reads a mail blob except through JMAP.
- **Redis** is not used by Stalwart: its in-memory store stays in-process on a single server (S-8), and its spam model lives in the blob store (S-13).
- **Backups**: `scripts/backup-db.sh` dumps the `stalwart` database next to `teamup` every night (and before every deploy), and copies it to the bucket's `_backups/` like the TeamUp dump; the blobs are covered by the bucket's versioning, as Drive's are.
  So "Postgres metadata + bucket bodies" holds as the proposal wants, with no second backup system.
  Restoring one person's mailbox (not in v1) is then: restore the `stalwart` dump into a side database, start a second Stalwart on it, and copy that account's mail into the live one over JMAP or IMAP; the layout allows it, nothing more is built for it now.

**Decided here (owner can change):** the proposal's "message metadata goes in TeamUp's Postgres" is met by Stalwart's own database on TeamUp's Postgres server, not by tables in TeamUp's schema.
Stalwart's schema is its own and changes with its versions; TeamUp never reads or writes it with SQL, only through the API, which is what ADR 0002 requires.

### How Go talks to Stalwart, and who it acts as

- **One engine account**, `teamup-engine`, the fallback administrator in `config.json`, with `impersonate` and the account-management permissions; its password is `STALWART_ENGINE_SECRET` in `.env`, made by `scripts/new-server.sh` like the other secrets, and sent only over the compose network with HTTP Basic.
- **Management** (`x:` methods) as `teamup-engine`.
- **A person's mail** over JMAP as `teamup-engine`, naming the person's `accountId` in each request (S-10).
  If stage 1's test shows Stalwart refuses that for mail methods, `internal/mailhost` uses master-user login (`<address>%teamup-engine`, same secret) instead; nothing outside that package changes.
  TeamUp never knows or stores anybody's mail password; a person's mail apps use app passwords only.
  Acting as any account is the engine account's whole power, so only `internal/mailhost` holds it, and every caller goes through `internal/mailbox`'s one check, `Open(ctx, caller, mailboxID, purpose)`, which answers the account to act as or 404.
- **Events from Stalwart** (`message-ingest.ham`, `message-ingest.spam`, `delivery.delivered`, `smtp.rate-limit-exceeded`, S-11) reach `POST /internal/mail/events` on the Go server over the compose network, signed with `STALWART_WEBHOOK_SECRET` (`X-Signature`, base64 HMAC-SHA256 of the body); nginx refuses `/internal/` from outside, and the handler refuses a body whose signature does not match.
  TeamUp uses them for unread counts, live updates and notifications; nothing is lost if one is missed, because screens refetch on focus and every 5 minutes.
- **Outbound SMTP for TeamUp's own messages** goes to `stalwart:587` as the organization's `noreply@` account; that address comes from server configuration, not from an administrator, so it does not pass through `safedial`.

ADR 0005 records the choice that is hard to undo: TeamUp's screens read mail live through the Go server over JMAP, and TeamUp keeps no copy of mail.

**Why not a copy in TeamUp's tables:** a second copy has to be kept in step with what IMAP clients change (read flags, moves, deletes) all the time, doubles the stored bytes against a shared quota, and splits "where is this person's mail?" in two for backups and for a later restore; a JMAP proxy has one truth, and JMAP was designed for exactly a web client over the network.
**Why through Go and not the browser straight to Stalwart:** Stalwart's HTTP port is not published; TeamUp's session, permissions, shared inbox grants and audit all live in Go; Go cleans every HTML body before a browser sees it; and Go is the one place that can refuse a JMAP method TeamUp does not use.
The cost is that Go writes a small typed client (a dozen JMAP methods), not a general proxy; the browser never sends raw JMAP.

### Identity: TeamUp rows and Stalwart principals

- TeamUp's tables are the truth for who has which address; Stalwart is told.
  Every change to an address, mailbox, grant or team address is written to TeamUp's database and to an outbox row (`mail_engine_jobs`) in the same transaction; a worker applies outbox rows to Stalwart in order, retries with backoff when Stalwart is down, and marks them done.
  So a Stalwart outage never loses a change or leaves TeamUp half-changed, and the admin screens show "Waiting for the mail server" on anything not yet applied.
- **Owner decision 6:** every account and list in Stalwart is named after its own main address (its name is the local part, on that address's domain), so no extra internal address such as `m-<uuid>@<domain>` ever receives mail.
  TeamUp links its rows to the engine by the engine's id (`mailboxes.engine_id`), never by the name, so changing an address renames the account and keeps the old one as an alias in one change, with nothing else to follow.
  A mailbox left with no address of its own (a leaver's address given to somebody else) is renamed `m-<mailbox id without dashes>` on the primary domain, a name nobody is told, so its mail is kept and nothing new reaches it.
  A new address is checked against every live or reserved address on the server in `mail_addresses` (people's, shared inboxes', aliases', team addresses') and against the role names, and the engine refuses a second holder of any address too.
- A personal mailbox's account has no password of its own; it signs in only with the person's app passwords, which are Stalwart `AppPassword` objects (S-6), the most per account raised from 5 to 10.
- Kinds:

| TeamUp | Stalwart principal | Addresses on it |
| --- | --- | --- |
| Personal mailbox | `Account` (`User`), named after the main address | main address, the person's old addresses as aliases |
| Shared inbox | `Account` (`User`), named after its address, no credentials, opened only through Go | its address |
| `noreply@` | `Account` (`User`), `noreply` on the primary domain, one app password TeamUp holds for sending | `noreply@` on each other verified domain as aliases |
| Alias to one person | an alias on that person's account | |
| Alias to several people | `MailingList`, named after the alias, recipients the people's main addresses | the alias |
| Team address | `MailingList`, named after the team address, recipients kept equal to the team's direct members and manager | the team address |
| Role address (`postmaster@` and the others) | `MailingList` per role name on each proved domain, recipients the main addresses of whoever manages mail and has a mailbox | the role address |

### Data in TeamUp's database

All tables carry `org_id` and are created by the stage that first needs them (see each stage).
Stalwart's `stalwart` database is created once per server by a one-shot compose service, `stalwart-db`, that runs `CREATE ROLE` and `CREATE DATABASE` when they are missing, because a TeamUp migration runs inside a transaction and cannot create a database.

### Limits

From the proposal; the administrator can change each for the organization on the Mail settings screen.

| Limit | Default | Where it is enforced |
| --- | --- | --- |
| Attachments in one mail | 25 MB in total (26,214,400 bytes) | TeamUp's compose screen refuses more and offers a Drive link; Stalwart's largest message is set to 36 MB, which is 25 MB of attachments after base64 plus room for the text, so mail apps meet the same limit |
| Mail a person sends in a day | 500 messages per sending account per rolling 24 hours | for mail apps, a Stalwart submission throttle keyed on `authenticatedAs`, which refuses (an outbound throttle would only delay, S-14); for TeamUp's screens, TeamUp counts sends in `mail_sends` before submitting, and refuses in words; both use the same number |
| Storage | the person's one quota, shared with Drive | see "Mail and the quota" |

**Decided here (owner can change):** the daily cap is the organization's setting only, not per person, because Stalwart's throttles are server settings and a self-hosted server carries one organization; a per-person exception waits until somebody asks.
The cap counts messages, not recipients, because that is what a throttle counts; a message to 50 people is one.

### Mail and the quota

The mailbox counts against the person's one quota, shared with Drive (ADR 0004 left the place for it).

- Stalwart counts each account's stored bytes and enforces a quota per account; TeamUp cannot refuse a message arriving from outside at the moment it arrives, so the two are joined like this:
  1. `mail_usage` holds each mailbox's bytes as Stalwart last reported them; it is refreshed after every delivery event for that account, after every send, delete and empty-trash in TeamUp's screens, and for everybody every hour.
  2. `internal/quota`'s `personSources` gains one more source, `'mail'`, from `mail_usage`, and the breakdown gains `mail`; so Drive, chat and meeting uploads are refused when files plus mail fill the quota.
  3. The account's quota in Stalwart is set to the person's quota minus everything else they use (Drive, chat, tasks, meetings), recomputed whenever those change and every hour; so new mail is refused by Stalwart when files plus mail fill the quota.
  A person with no limit has no quota in Stalwart.
- When a mailbox is full, mail from outside is refused with a permanent "mailbox full" error (the sender's server tells them), mail apps cannot save into it, and TeamUp shows the person the same red banner Drive does, with Mail in the breakdown.
  Nothing is deleted.
- **Decided here (owner can change):** a full mailbox refuses new mail rather than accepting it over quota, because accepting would let anybody outside fill the server's disk and the bucket by sending large mail to one person; Gmail behaves the same way.
- Shared inboxes count against nobody, only the organization's total, like guests' meeting files; `noreply@` keeps almost nothing (TeamUp's sent messages are not kept).
- The hour's lag means a person can go over their quota by what arrives in that hour; that is accepted, and nothing is deleted when it happens.

### Notifications

- An unread count on the Mail tab: unread conversations in the person's Inbox, plus, for each shared inbox they switched notifications on for, its unread conversations.
- Desktop and phone notifications through `internal/notifications`, set by each person on Settings, Notifications, Mail: "All new mail", "Mail from inside the organization" (the default), or "None".
  **Decided here (owner can change):** the default is "Mail from inside the organization", because outside mail includes every newsletter and receipt, and a team tool that buzzes for each of them gets switched off.
- Spam never notifies, and nothing in Spam counts as unread on the tab.
- A shared inbox notifies nobody until a person switches it on for themselves in that inbox's settings.
- A notification names the sender and the subject, never the body, and opens the conversation.
- New mail does not go into the bell's list of notifications: the Mail tab is its list; only the desktop or phone notification is shown.
  **Decided here (owner can change):** otherwise a busy inbox would push every chat mention and task assignment out of the bell.

### Safety

- **Spam**: Stalwart's spam filter puts spam in each person's Spam folder; mail in Spam is deleted after 30 days; "Report spam" and "Not spam" in TeamUp's screens move the mail and train the filter for that account, as moving it in a mail app does.
  Administrators never see anybody's Spam; audited access (stage 8) leaves Spam out.
  Stalwart's classifier waits for 100 spam and 100 ham samples before it classifies (S-13); until then its rules, blocklists and greylisting still work, and the setup screen says so.
- **Viruses**: ClamAV in its own container scans mail from outside and mail going out through `clamav-milter` at the engine's DATA stage, and Go scans imports, the composer's attachments and every chat, meeting, Drive and picture upload; this is stage 11 (section 11), settled by the owner on 30 December 2026 (owner decisions 1 to 5 of 30 December).
  On 19 December the owner deferred ClamAV because it needs more memory than the production server has, and on 20 December made it required before any customer turns mailboxes on (owner decision 3); on 30 December the owner decided the server moves to t3.large (8 GB) first.
  Mail already in mailboxes is not scanned again.
  What every stage does regardless: mail screens never open an attachment in place except pictures, PDFs, audio and video whose bytes match their names (`files.ContentMatches`), everything else downloads under its own name, and the risky-download warning of PR #237 applies to mail attachments as it does to chat files.
- **HTML mail**: Go cleans every HTML body with an allow-list sanitizer before it leaves the server (no scripts, no forms, no event attributes, no `<style>` that reaches outside the message), and the web shows it inside a sandboxed `iframe` with a strict CSP.
  Pictures from outside are not loaded until the person presses "Show pictures" for that mail, because a loaded picture tells the sender the mail was opened; pictures attached to the mail show at once.
- **Links in mail** open in a new tab with `rel="noopener noreferrer"`.
- **Sending as somebody else**: TeamUp's screens send only as the person's own addresses, or as a shared inbox they hold "Read and reply" on; Stalwart refuses a mail app sending from an address its account does not own.
- **Audited access** (stage 8): an administrator holding the new `mail.access` permission can open somebody else's mailbox read-only through an explicit action with a written reason; every opening and every message read is written to an audit log that nobody can delete; the person is not told.
- **Leavers** (stage 8, with a safe default from stage 2): see section 8.
- **App passwords** are shown once, stored only as Stalwart's hash, and can be revoked one by one; deactivating a person or turning Mail off revokes all of theirs at once.
- **Stalwart's secrets** (`STALWART_ENGINE_SECRET`, `STALWART_DB_PASSWORD`, `STALWART_WEBHOOK_SECRET`) live in `.env` with the others and are in the nightly `.env` backup.

### Packages each stage touches

| Stage | New | Changed |
| --- | --- | --- |
| 1 | `mailhost`, `mailsetup` | `mail` (sending as `noreply@`), `auth` (`mail.manage`), `cmd/teamup` (wiring, the outbox worker, the daily recheck), compose, scripts |
| 2 | `mailbox` | `quota` (`'mail'` source), `org` (deactivation), `mailsetup` (MX step, turning on) |
| 3 | `webmail` | `notifications`, `websocket` |
| 4 | | `webmail`, `drive` (attach from Drive, Drive links) |
| 5 | | `mailbox`, `webmail`, `org` (team membership changes) |
| 6 | | `webmail`, `tasks`, `chat`, `drive`, `leave` |
| 7 | | `webmail`, `calendar`, `calls` |
| 8 | | `mailbox`, `org`, `audit` |
| 9 | | `auth`, `mailbox`, `org`, `mail`, `notetaker` |
| 10 | `mailimport` | `mailhost` (receivedAt on import, the export reads), `mailbox` (`PurposeImport`, `PurposeExport`, Other folders), `webmail` (Other folders), `files` (the `mail_import` upload category), `cmd/teamup` (the import worker, the daily sweep) |
| 11 | `virusscan` | `mailhost` (the milter in `Apply`), `mailimport` (scan before writing), `webmail` (the composer, sending), `files` (`CheckStored`, the download guard), `drive`, `calls` (meeting files), `org` (pictures), `mailsetup` (Turn on mailboxes, the admin card), `cmd/teamup` (the monitor), compose, scripts, CI |

---

## 1. The engine, mail domains and DNS checks (stage 1)

Stage 1 changes nothing about where anybody's mail goes: it never asks for an MX change.
It is useful alone because TeamUp's own messages (invitations, reminders, leave approvals) start coming from `noreply@` on the organization's own domain, signed with its DKIM key, instead of through whatever SMTP account the setup wizard was given.

### Design

Migration `0087_mail_domains`:

```sql
CREATE TABLE org_mail_settings (
    org_id                 UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    -- Mailboxes exist only when this is true (stage 2 turns it on).
    mailboxes_on           BOOLEAN NOT NULL DEFAULT FALSE,
    -- TeamUp's own messages go out as noreply@ the primary domain through Stalwart.
    noreply_on             BOOLEAN NOT NULL DEFAULT FALSE,
    address_pattern        VARCHAR(20) NOT NULL DEFAULT 'first.last'
                           CHECK (address_pattern IN ('first.last', 'firstinitial.last', 'first', 'firstlast')),
    daily_send_limit       INT NOT NULL DEFAULT 500 CHECK (daily_send_limit BETWEEN 1 AND 10000),
    max_attachment_bytes   BIGINT NOT NULL DEFAULT 26214400 CHECK (max_attachment_bytes BETWEEN 1048576 AND 52428800),
    relay_kind             VARCHAR(10) NOT NULL DEFAULT 'none' CHECK (relay_kind IN ('none', 'ses', 'postmark', 'other')),
    relay_host             VARCHAR(255),
    relay_port             INT,
    relay_username         VARCHAR(255),
    relay_secret           BYTEA,          -- secretbox, never sent back to the browser
    port25_state           VARCHAR(10) NOT NULL DEFAULT 'unknown' CHECK (port25_state IN ('unknown', 'open', 'blocked')),
    port25_checked_at      TIMESTAMPTZ,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by             UUID REFERENCES users(id) ON DELETE SET NULL
);

-- Added while building stage 1, in org_mail_settings: noreply_account_id (the
-- engine's id of the noreply@ account) and noreply_secret (its app password,
-- secretbox); and in mail_domains: engine_id (the domain's id in the engine)
-- and dkim_keys (the keys the engine made, as it last reported them, which the
-- DKIM check compares against).
CREATE TABLE mail_domains (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name            VARCHAR(253) NOT NULL,                -- lower case, no trailing dot
    is_primary      BOOLEAN NOT NULL DEFAULT FALSE,
    verify_token    VARCHAR(64) NOT NULL,                 -- teamup-verify=<token>
    verified_at     TIMESTAMPTZ,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_at      TIMESTAMPTZ
);
-- A verified domain belongs to one organization on the whole server.
CREATE UNIQUE INDEX mail_domain_verified ON mail_domains(name) WHERE verified_at IS NOT NULL AND removed_at IS NULL;
-- An organization lists a domain once.
CREATE UNIQUE INDEX mail_domain_in_org ON mail_domains(org_id, name) WHERE removed_at IS NULL;
CREATE UNIQUE INDEX mail_domain_primary ON mail_domains(org_id) WHERE is_primary AND removed_at IS NULL;

CREATE TABLE mail_dns_checks (
    domain_id        UUID NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE,
    record           VARCHAR(10) NOT NULL CHECK (record IN ('verify', 'host', 'ptr', 'mx', 'spf', 'dkim', 'dmarc')),
    state            VARCHAR(10) NOT NULL CHECK (state IN ('ok', 'missing', 'wrong', 'error')),
    expected         TEXT NOT NULL,
    found            TEXT NOT NULL DEFAULT '',
    checked_at       TIMESTAMPTZ NOT NULL,
    failing_since    TIMESTAMPTZ,            -- first check of the current failing run
    told_admins_at   TIMESTAMPTZ,            -- the daily recheck's notification, once per failing run
    PRIMARY KEY (domain_id, record)
);

-- Changes TeamUp still has to apply to Stalwart, in order (see "Identity").
CREATE TABLE mail_engine_jobs (
    id            BIGSERIAL PRIMARY KEY,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind          VARCHAR(40) NOT NULL,
    subject_id    UUID,                    -- the domain, mailbox, address or list it is about
    payload       JSONB NOT NULL,
    attempts      INT NOT NULL DEFAULT 0,
    next_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error    TEXT,
    done_at       TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX mail_engine_jobs_due ON mail_engine_jobs(next_at) WHERE done_at IS NULL;

UPDATE roles SET permissions = permissions || '["mail.manage"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'mail.manage';
```

`internal/auth/permissions.go` gains `PermMail = "mail.manage"` in the Organization area: "Manage mail", "Mail domains and their DNS, the relay, turning TeamUp Mail on, addresses, shared inboxes and the mail limits. Does not let anybody read somebody else's mail."

The engine:

- `docker-compose.prod.yml` gains `stalwart-db` (one-shot, profile `mail`: makes the `stalwart` role and database when missing) and `stalwart` (profile `mail`, depends on `stalwart-db` and `postgres`), with the four mail ports published and 8080 on the compose network only.
- `.env` gains `COMPOSE_PROFILES=mail` (only when the owner turns the engine on for the server), `STALWART_ENGINE_SECRET`, `STALWART_DB_PASSWORD`, `STALWART_WEBHOOK_SECRET` and `MAIL_HOSTNAME` (for example `mail.cognecto.com`); `scripts/new-server.sh` makes the secrets, and `scripts/backup-db.sh` dumps `stalwart` too when it exists.
- The Go server reads `TEAMUP_MAIL_ENGINE_URL` (`http://stalwart:8080`); with it unset, every mail route answers 404 and the admin screen says "TeamUp Mail is not installed on this server." with a link to the setup guide, which is the state of every server until the owner installs it.
- On start, and every 10 minutes while the engine answers, `mailhost.Apply` brings Stalwart's settings to the declared ones (listeners on 25, 465, 587 and 993; the certificate files; the webhook; the spam filter with Junk emptied after 30 days; the largest message; the submission throttle; the relay route when one is set; `maxAppPasswords` 10); it changes only what differs, so a restart is quiet.
- `/readyz` reports the engine as a separate, non-fatal line, so a stopped Stalwart never takes TeamUp itself down.
- `docs/BUILD-AND-DEPLOY.md` and `docs/DEPLOYMENT.md` gain "Installing TeamUp Mail": the profile, the secrets, the ports, the certificate, the PTR, and the upgrade rule that Stalwart is moved to a new minor only by a PR that runs the whole mail suite against it (S-1).

Adding and proving a domain:

1. The administrator types a domain; TeamUp lower-cases it, drops a trailing dot, and refuses anything that is not a plain domain name (no scheme, no `@`, no spaces, at least one dot) or is the TeamUp server's own host name; then it makes a row with a random 32-character token.
2. The screen shows "Add this TXT record: name `_teamup-verify.<domain>`, value `teamup-verify=<token>`".
   **Decided here (owner can change):** the record sits on a `_teamup-verify` name rather than on the domain itself, so it does not crowd the domain's own TXT records (cognecto.com already has three) and cannot be mistaken for SPF.
3. "Check now" looks it up; when found, `verified_at` is set, unless another organization already verified the same name, which answers "This domain is already in use by another organization on this server." and changes nothing.
4. Once verified, an outbox job makes the domain in Stalwart with DKIM management Automatic (S-7), reads its DKIM records back from `dnsZoneFile`, and stores them for the checks; the first verified domain becomes the primary domain.
5. A domain with no addresses can be removed; from stage 2 one with addresses answers "Move or remove the addresses on example.com first.".
6. Making another domain primary changes only where new people's addresses are made; existing addresses stay.

The checks, for each verified domain, each shown as a row with a green tick or a red cross, what TeamUp expected, what it found, and a "How to fix" line:

| Record | Expected | OK when |
| --- | --- | --- |
| Ownership | TXT `_teamup-verify.<domain>` = `teamup-verify=<token>` | the value is among the TXT values |
| Mail host | A record of `MAIL_HOSTNAME` | it is the server's public address (`TEAMUP_PUBLIC_IP`) |
| Reverse DNS | PTR of the server's address | it is `MAIL_HOSTNAME`; shown on the primary domain only, as it belongs to the server |
| SPF | TXT `v=spf1 ...` on the domain | exactly one SPF record, and it allows the server's address (`ip4:`, or `a:` and `mx:` that resolve to it) or the relay's include when a relay is set; includes are followed to a depth of 10 lookups, as RFC 7208 allows |
| DKIM | TXT `<selector>._domainkey.<domain>` for each key Stalwart made | the `p=` value, with its strings joined, equals the key Stalwart reports |
| DMARC | TXT `_dmarc.<domain>`, following a CNAME | one record starting `v=DMARC1` with any `p=`; amber, not red, for `p=none`, with a note to move to `quarantine` after a clean month |
| MX | MX of the domain | stage 1 shows this row grey: "Not yet. Change MX only when mailboxes are ready."; stage 2 makes it live |

- Lookups go to the resolvers in `TEAMUP_MAIL_DNS_SERVERS` (default `1.1.1.1:53,8.8.8.8:53`), not the container's, so the answer is the world's and not a cache; a timeout is `error` ("Could not ask DNS just now"), never red.
- Every result is stored in `mail_dns_checks`, and the screen shows when each was last checked.
- "Check again" re-runs a domain's checks, at most once every 10 seconds per domain.
- **Daily recheck**: once a day at 06:00 in the organization's time zone every verified domain is checked; a record that was OK and is now not OK on two checks in a row (the second an hour after the first, so a DNS edit in progress is not reported) notifies every holder of `mail.manage` once: "The DKIM record for example.com has stopped working, so mail from it may go to spam. Open Mail settings to see what changed."; it notifies again only after the record has been OK again.

Sending, port 25 and the relay:

- **Port-25 test** ("Test sending"): TeamUp opens a TCP connection from the server to port 25 of a large public receiver (`TEAMUP_MAIL_PORT25_PROBE`, default the first MX of `gmail.com`), waits for its `220` greeting and sends `QUIT`; a greeting within 10 seconds is "open", anything else "blocked".
  Blocked shows: "This server cannot send mail directly: its provider blocks port 25 (AWS does until asked). Ask your provider to lift it, or send through a relay below."
- **Relay**: a choice of Amazon SES (region and SMTP credentials; host `email-smtp.<region>.amazonaws.com`, port 587), Postmark (the server token, used as both user name and password; host `smtp.postmarkapp.com`, port 587), or Other (host, port, user name, password).
  Saving it applies a `Relay` route for all outbound mail (S-14) and sends a test message from `noreply@` to the administrator's own address; the screen says whether the relay accepted it.
  The SPF row then expects the relay's include (`include:amazonses.com`, `include:spf.mtasrv.net`).
- A plain line on the screen: "A new mail server's mail can land in spam for its first weeks, until receivers learn to trust it. Send a little at first, and keep every check above green."

`noreply@`:

- When the primary domain's ownership, mail host, SPF and DKIM checks are green and sending works (port 25 open or a relay saved), the administrator can switch on "Send TeamUp's own messages from noreply@example.com".
- That makes the `noreply` mailbox (an `Account` with one app password, kept in `secretbox`) and sets `noreply_on`.
- From then `internal/mail.Send` for that organization submits to `stalwart:587` as `noreply@<primary domain>` with that app password, and Stalwart signs with the domain's DKIM key; the wizard's SMTP settings are kept but not used, so switching off goes back to them.
- With the engine down, sending falls back to the wizard's SMTP settings when they exist, and the fallback is logged.
- Mail sent to `noreply@` gets the automatic reply "This address does not read replies. Reply to the person who wrote to you, or sign in to TeamUp." only once MX points here (stage 2).

Routes, all under `/api/mail/admin`, all needing `mail.manage`, all 404 when the engine is not installed:

| Route | What |
| --- | --- |
| `GET /settings` | `{installed, mailboxesOn, noreplyOn, addressPattern, dailySendLimit, maxAttachmentBytes, relay: {kind, host, port, username, hasSecret}, port25: {state, checkedAt}, engine: {state: "ok" \| "down", pendingChanges}}` |
| `PUT /settings` | the limits and the address pattern |
| `POST /port25-test` | runs the test, answers `{state, checkedAt}` |
| `PUT /relay` | `{kind, region?, host?, port?, username?, secret?}`; `kind: "none"` removes it |
| `POST /relay/test` | sends the test message to the caller |
| `GET /domains` | every domain with its checks |
| `POST /domains` | `{name}` |
| `POST /domains/:id/verify` | looks up the TXT record |
| `POST /domains/:id/check` | runs every check |
| `PUT /domains/:id/primary` | makes it the primary domain |
| `DELETE /domains/:id` | removes an unused domain |
| `PUT /noreply` | `{on}` |

`POST /internal/mail/events` (not under `/api`) takes Stalwart's signed events; stage 1 only logs delivery failures from `noreply@`.

Audit rows (`resource_type` `mail`): `mail.domain_added`, `mail.domain_verified`, `mail.domain_removed`, `mail.primary_changed`, `mail.relay_changed` (never the secret), `mail.limits_changed`, `mail.noreply_changed`.

UI:

- **Organization, Mail**, a new tab in `AdminPage.tsx` shown to `mail.manage`, with three cards: "Domains", "Sending", "Limits".
- Domains: a card per domain with its name, "Primary" or "Make primary", and its check rows; an unverified domain shows only the ownership step, with a Copy button beside each value and "Check now".
- Every DNS value has a Copy button, and a long value (DKIM) is shown wrapped in a monospace box, never cut off.
- Sending: the port-25 result with "Test sending", the relay form, the warm-up sentence, and the `noreply@` switch, which lists what it still needs while it cannot be switched on ("Needs: SPF, DKIM").
- Limits: attachment size in MB, the daily sending cap, the address pattern (used from stage 2).
- Phone first: every card is one column at 375 pixels, and a check row stacks its name, state and "How to fix"; check rows are never a table.

### Acceptance criteria

Backend (`internal/mailhost`, `internal/mailsetup`, `internal/mail`):

- MD-1 Migration 0087 gives `mail.manage` to existing system admin roles, and a custom role gets it only when ticked.
- MD-2 Without `mail.manage`, every `/api/mail/admin/*` route answers 403; with the engine not configured, every one answers 404.
- MD-3 Adding "Example.COM." stores `example.com`; adding `https://example.com`, `a@b.com`, `localhost` or the server's own host name is refused with 400 and a sentence.
- MD-4 Verification succeeds only when `_teamup-verify.<domain>` has `teamup-verify=<token>` among its TXT values; another value or none leaves it unverified, and the answer says what was found.
- MD-5 A second organization verifying a domain the first already verified is refused and the first keeps it; before either verifies both may list it, and whoever verifies first owns it.
- MD-6 Verifying makes the domain in Stalwart (read back with `x:Domain/get`) with DKIM keys, and the DKIM check expects exactly the keys Stalwart reports.
- MD-7 With Stalwart stopped, verifying still sets `verified_at`, the outbox job waits, the settings answer `engine.state: "down"` with one pending change, and when Stalwart is back the job is applied within one worker pass.
- MD-8 Against a fake DNS server, each check is OK, missing or wrong for each record in the table, including: two SPF records (wrong, "There must be only one SPF record."), SPF reaching the address through two nested includes (OK), an SPF include loop (wrong, and no hang), a DKIM key split into several strings (OK), a DMARC CNAME (followed), DMARC `p=none` (OK with the amber note).
- MD-9 A DNS timeout gives `error`, never `wrong`, and never notifies.
- MD-10 The daily recheck notifies `mail.manage` holders once when a record fails on two checks an hour apart, not after one, and not again until it has been OK.
- MD-11 The port-25 test reports "open" against a listener that greets with 220, and "blocked" against a closed port, within 10 seconds.
- MD-12 Saving a relay stores its secret encrypted and never returns it, applies a `Relay` route in Stalwart, and the relay test message reaches the relay (Mailpit in tests) from `noreply@`.
- MD-13 The `noreply@` switch is refused while SPF or DKIM is not OK or sending is neither open nor relayed, and the refusal names what is missing.
- MD-14 With `noreply@` on, a password-reset message reaches the recipient from `noreply@<primary domain>` with a DKIM signature that verifies against the published key; with it off, the same message goes through the wizard's SMTP settings as before.
- MD-15 With `noreply@` on and Stalwart stopped, the message goes through the wizard's SMTP settings and the fallback is logged.
- MD-16 `mailhost.Apply` run twice makes no change the second time, and a setting changed by hand in Stalwart is put back by the next run.
- MD-17 An event posted to `/internal/mail/events` with a wrong or missing `X-Signature` answers 401 and is not processed; `nginx.conf` refuses `/internal/` from outside.
- MD-18 Each fact the spec has not confirmed (S-10 impersonation for mail methods, login by address, the account in ingest events, the relay's authentication fields) has a test against the real Stalwart, named for the fact.
- MD-19 Every change in this section writes one audit row with the actor; the relay row holds no secret.

UI (`meetings.y-mail-domains.spec.ts`):

- MD-20 Organization shows a Mail tab only to `mail.manage`; with the engine not installed it says so and shows nothing else.
- MD-21 Adding a domain shows the TXT record with Copy buttons; once the fake DNS server has the record, "Check now" verifies it and the other checks appear; phone and dark screenshots.
- MD-22 A red check shows what was expected, what was found and how to fix it; a long DKIM value wraps inside its box with no horizontal scrolling at 375 pixels.
- MD-23 The MX row is grey with its "Not yet" sentence.
- MD-24 "Test sending" shows open or blocked with its sentence; the relay form saves and its test message lands in Mailpit.
- MD-25 The `noreply@` switch lists what is missing until the checks are green, then switches on.

---

## 2. Mailboxes, addresses and mail apps (stage 2)

Stage 2 is where an organization actually has mail: everybody gets an address and a mailbox, and reads it in any mail app with an app password.
It is useful alone (a team can run its mail on Thunderbird, Outlook or the phone's own mail app) and it proves the parts most likely to go wrong (receiving, IMAP, quotas, spam) before TeamUp's own screens are built on them.

### Design

Migration `0088_mailboxes`:

```sql
CREATE TABLE mailboxes (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind             VARCHAR(10) NOT NULL CHECK (kind IN ('personal', 'shared', 'noreply')),
    user_id          UUID REFERENCES users(id) ON DELETE SET NULL,   -- personal only
    name             VARCHAR(255) NOT NULL,                          -- shown in screens: the person's or the inbox's name
    engine_id        VARCHAR(64),                                    -- the engine's id of the account, once made (owner decision 6)
    state            VARCHAR(10) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'leaver', 'closed')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((kind = 'personal') = (user_id IS NOT NULL) OR state <> 'active')
);
CREATE UNIQUE INDEX mailbox_per_person ON mailboxes(user_id) WHERE kind = 'personal' AND state <> 'closed';
CREATE UNIQUE INDEX mailbox_noreply ON mailboxes(org_id) WHERE kind = 'noreply';

CREATE TABLE mail_addresses (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    domain_id     UUID NOT NULL REFERENCES mail_domains(id),
    local_part    VARCHAR(64) NOT NULL,
    address       VARCHAR(320) NOT NULL,          -- local_part@domain, lower case
    kind          VARCHAR(10) NOT NULL CHECK (kind IN ('main', 'old', 'alias', 'team', 'noreply')),
    mailbox_id    UUID REFERENCES mailboxes(id),  -- main, old, noreply, and an alias to one mailbox
    -- Reserved: once used, never given to somebody else without the admin agreeing.
    reserved      BOOLEAN NOT NULL DEFAULT TRUE,
    released_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    released_at   TIMESTAMPTZ,
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_at    TIMESTAMPTZ
);
-- One owner for an address on the whole server, while it is live or reserved.
CREATE UNIQUE INDEX mail_address_taken ON mail_addresses(address) WHERE released_at IS NULL;
CREATE UNIQUE INDEX mail_address_main ON mail_addresses(mailbox_id) WHERE kind = 'main' AND removed_at IS NULL;

-- Labels of app passwords; the secret lives only in Stalwart, hashed.
CREATE TABLE mail_app_passwords (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label         VARCHAR(60) NOT NULL,
    engine_id     VARCHAR(64),                  -- Stalwart's AppPassword id, once made
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at    TIMESTAMPTZ
);

-- Bytes each mailbox holds, as Stalwart last reported them, and the quota
-- last set on its account (added while building: so the quota worker writes
-- to the engine only when it changes).
CREATE TABLE mail_usage (
    mailbox_id          UUID PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
    org_id              UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    bytes               BIGINT NOT NULL DEFAULT 0,
    measured_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    engine_quota_bytes  BIGINT,
    engine_quota_known  BOOLEAN NOT NULL DEFAULT FALSE
);

-- Messages sent from TeamUp's screens, for the daily cap.
CREATE TABLE mail_sends (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    sent_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    sent_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX mail_sends_recent ON mail_sends(mailbox_id, sent_at);
```

Turning mailboxes on:

- "Turn on mailboxes" on Organization, Mail needs a verified primary domain whose checks other than MX are green, and the engine keeping message bodies in the bucket under `mail/` (built here: `mailhost.Apply` moves the engine's blob store from its default to the Drive bucket, which the engine takes at its next start, the same restart the 587 listener needs; the list of what is missing says "mail storage in the bucket" until then).
- It first shows a preview: every active member with the address the pattern gives them, clashes already solved, and any address the administrator wants to change, editable in place before confirming.
- Confirming makes one mailbox and one main address per active member in one transaction, with the outbox jobs to make them in Stalwart, sets `mailboxes_on`, and from then a new member gets a mailbox when their account is made.
- Then the MX row goes live: "Point MX for example.com to mail.cognecto.com. Until you do, mail keeps going where it goes today."
  The screen does not change MX itself; nothing reaches the new mailboxes until the administrator changes it at their DNS host.
- Turning mailboxes off is refused while any mailbox holds mail, with "Mailboxes hold mail. Remove the MX record first, then ask the owner to close Mail."; **decided here (owner can change):** there is no one-click off, because it would strand people's mail.
  While no mailbox holds anything (as right after turning on by mistake), `POST /api/mail/admin/mailboxes/turn-off` closes every mailbox, removes their accounts and lets their addresses go (built here; the browser tests use it to leave the server as they found it).
- The role addresses deliver through one list per role name on each proved domain, kept equal to the main addresses of whoever manages mail and has a mailbox; `noreply@` stays its own account.

Addresses:

- The pattern fills the local part from the person's name, folded to `a` to `z`, `0` to `9`, `.` and `-` (accents removed, other characters dropped): `first.last` gives `asha.patel`, `firstinitial.last` gives `a.patel`, `first` gives `asha`, `firstlast` gives `ashapatel`.
- A clash with a live or reserved address adds a number: `asha.patel2`, `asha.patel3`.
- A local part is 1 to 64 characters, starts and ends with a letter or digit, and is not one of the role names kept for the organization: `postmaster`, `abuse`, `hostmaster`, `webmaster`, `admin`, `noreply`, `mailer-daemon`, which deliver to the holders of `mail.manage`.
- The administrator can change anybody's main address on the person's row; the old one becomes an `old` address on the same mailbox, still delivering, forever.
- An address once used (a leaver's, an old one, a removed alias) stays reserved; giving it to somebody else needs the administrator to tick "Give this address to somebody else. Mail sent to it will go to them from now on." and is audited as `mail.address_released`.
- A person can see their addresses but cannot change them.

App passwords:

- Settings, Mail (a new card for anybody with a mailbox) lists the person's app passwords by label and date, with "Revoke", and "Make an app password" asking for a label ("Phone", "Thunderbird").
- Making one creates a Stalwart `AppPassword` on their account (S-6) and shows the secret once, grouped in fours for reading, with Copy, and "You will not see this again."; TeamUp stores only the label and Stalwart's id.
- At most 10 per person; the eleventh is refused with "You have 10 app passwords. Revoke one you no longer use first.".
- The same card shows the settings a mail app needs: IMAP `mail.cognecto.com` port 993 SSL/TLS, SMTP port 465 SSL/TLS (or 587 STARTTLS), user name the person's address, password an app password.
- Deactivating somebody revokes all their app passwords at once, in the deactivation's transaction (through the outbox).

Leavers until stage 8:

- Deactivating a person with a mailbox revokes their app passwords, sets the mailbox to `leaver`, and keeps it receiving; nobody can open it until stage 8 ships; its address is reserved.
- **Decided here (owner can change):** the mail keeps arriving rather than bouncing, because bouncing loses mail customers send, and stage 8 gives the administrator the proposal's choices over it.

Mail, the quota and the limits:

- `internal/quota` adds the `'mail'` source from `mail_usage` for personal mailboxes and the breakdown's `mail`; shared and leaver mailboxes count only in the organization's total.
- The Stalwart quota of each account is kept at the person's quota minus their other usage, as "Mail and the quota" says, by a worker that runs after usage changes and every hour.
- Stalwart's largest message and the submission throttle follow the organization's limits through `mailhost.Apply`.
- Spam: the Junk folder is emptied after 30 days by Stalwart; mail apps see it as Junk.

Routes:

| Route | Who | What |
| --- | --- | --- |
| `POST /api/mail/admin/mailboxes/preview` | `mail.manage` | every member with their proposed address |
| `POST /api/mail/admin/mailboxes/turn-on` | `mail.manage` | `{overrides: [{userId, localPart}]}` |
| `GET /api/mail/admin/addresses` | `mail.manage` | every address with its kind, mailbox, person and whether reserved; searchable |
| `GET /api/mail/admin/mailboxes` | `mail.manage` | the people list: every person's mailbox with its main address, usage and whether the engine has it yet; `?q=` searches name and address (added while building) |
| `POST /api/mail/admin/mailboxes/turn-off` | `mail.manage` | only while no mailbox holds mail (added while building) |
| `PUT /api/mail/admin/people/:id/address` | `mail.manage` | `{localPart, domainId}`; 409 with "asha.patel@example.com is taken by Asha Patel." on a clash |
| `POST /api/mail/admin/addresses/:id/release` | `mail.manage` | `{confirm: true}` |
| `GET /api/mail/me` | member | `{on, addresses, mailbox: {id, usedBytes}, appPasswords, connect: {imapHost, imapPort, smtpHost, smtpPort, username}}` |
| `POST /api/mail/me/app-passwords` | member with a mailbox | `{label}`; answers `{id, label, secret}` once |
| `DELETE /api/mail/me/app-passwords/:id` | its owner | revokes |

Audit rows: `mail.mailboxes_on`, `mail.address_changed`, `mail.address_released`, `mail.app_password_made` and `mail.app_password_revoked` (the label, never the secret); added while building, `mail.mailboxes_off` and `mail.mailbox_leaver`.

UI:

- Organization, Mail gains a "Mailboxes" card: before turning on, the "Turn on mailboxes" button and the preview list; after, a searchable list of people with their address, usage and an Edit button, and the MX row live in the domain's checks.
- Settings, Mail: addresses, usage ("Mail uses 120 MB of your 5 GB storage"), app passwords, and the connection settings, each with Copy.
- Settings, Storage's breakdown gains "Mail".
- Phone first: the preview and the people list are cards at 375 pixels.

### Acceptance criteria

Backend (`internal/mailbox`, `internal/quota`, `internal/org`):

- MB-1 Turning on is refused without a verified primary domain with green checks, naming what is missing.
- MB-2 The preview gives `asha.patel`, `a.patel`, `asha` or `ashapatel` per pattern, folds "Zoë Ñúñez" to `zoe.nunez`, and numbers a clash with a live or reserved address.
- MB-3 Turning on makes one mailbox and one main address per active member, and the accounts in Stalwart with those addresses (read back); a member added afterwards gets one with their account.
- MB-4 Mail sent to a person's address on Stalwart's port 25 arrives in their Inbox, read over IMAP with an app password and the address as user name.
- MB-5 A role name such as `postmaster@` is refused as a person's address and delivers to `mail.manage` holders.
- MB-6 Changing a main address keeps the old one delivering into the same mailbox, and the old one is listed as `old`.
- MB-7 An address used before cannot be given to somebody else without `confirm`; with it, it moves and an audit row is written.
- MB-8 An app password is shown once, works for IMAP and SMTP, stops working when revoked, and is never returned by any later route; the eleventh is refused.
- MB-9 The person's main TeamUp password does not open IMAP.
- MB-10 Deactivating a person revokes their app passwords (IMAP refuses them), keeps their mailbox receiving, and reserves their address.
- MB-11 Mail usage appears in the person's usage and breakdown after a delivery event, and a Drive upload is refused when files plus mail fill the quota.
- MB-12 With files using all but 1 MB of a person's quota, a 2 MB message from outside is refused by Stalwart as "mailbox full" and nothing of theirs is deleted (the engine refuses it at delivery, `451 Mailbox over quota.`, and holds it in its queue, out of the mailbox; see the stage 2 findings).
- MB-13 A message over the organization's largest size is refused at SMTP; a 26th message in a day over submission with a cap of 25 is refused.
- MB-14 A message Stalwart marks as spam lands in Junk; mail in Junk older than 30 days is gone after Stalwart's purge (tested with the purge period shortened in the test configuration).
- MB-15 Without `mail.manage`, every admin route answers 403; `/api/mail/me` for a member without a mailbox answers `{on: false}`.
- MB-16 Stalwart stopped while turning on: TeamUp's rows commit, jobs wait, and the accounts appear when it is back.

UI (`meetings.y-mail-mailboxes.spec.ts`):

- MB-17 The administrator previews, edits one address, turns on, and sees the people list and the live MX row; phone and dark screenshots.
- MB-18 A clash while editing shows "... is taken by ..." beside the field.
- MB-19 A member makes an app password, sees it once with Copy, and after closing sees only its label; revoking removes it.
- MB-20 Settings, Storage shows Mail in the breakdown.
- MB-21 At 375 pixels the people list and Settings, Mail have no horizontal scrolling.

---

## 3. Reading mail in TeamUp (stage 3)

### Design

Migration `0089_mail_reading`:

```sql
CREATE TABLE mail_notify_prefs (
    user_id     UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    level       VARCHAR(10) NOT NULL DEFAULT 'inside' CHECK (level IN ('all', 'inside', 'none')),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
-- Senders whose pictures a person always shows.
CREATE TABLE mail_trusted_senders (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address     VARCHAR(320) NOT NULL,
    PRIMARY KEY (user_id, address)
);
```

Everything else is read live from Stalwart over JMAP through `internal/webmail` (ADR 0005).

Routes, all under `/api/mail`, all needing a mailbox the caller may open (`mailbox.Open`), answering 404 otherwise:

| Route | What |
| --- | --- |
| `GET /boxes` | the mailboxes the caller may open: their own (and from stage 5, shared inboxes), each with its folders `{id, role: inbox \| sent \| drafts \| archive \| junk \| trash, name, unread, total}` |
| `GET /boxes/:box/threads?folder=&q=&before=` | 50 conversations a page, newest first: `{id, subject, from: [{name, address}], snippet, receivedAt, unread, hasAttachments, count, messageIds}` |
| `GET /boxes/:box/threads/:thread` | the conversation's messages, each `{id, from, to, cc, date, subject, html (cleaned), text, attachments: [{id, name, type, size, inline}], unread, hasOutsidePictures}`; marks them read unless `?peek=1` |
| `POST /boxes/:box/messages/flags` | `{ids, read?: bool}` |
| `POST /boxes/:box/messages/move` | `{ids, to: archive \| inbox \| trash \| junk \| notjunk}`; junk and notjunk also set `$junk` and `$notjunk` to train the filter (S-13) |
| `POST /boxes/:box/messages/restore` | `{items: [{id, mailboxIds, junk, notjunk}]}` as a move answered them: Undo (added while building) |
| `POST /boxes/:box/trash/empty` | deletes everything in Trash |
| `GET /boxes/:box/messages/:id/attachments/:att` | streams the attachment: in place only for kinds `files.ContentMatches` passes, else as a download under its own name |
| `GET /boxes/:box/messages/:id/raw` | the original message as `.eml`, for "Download message" |
| `GET /unread` | `{total, boxes: [{id, unread}]}` for the tab's badge |
| `GET /prefs`, `PUT /prefs` | `{level}` and trusted senders |

- Search (`q`) is JMAP `Email/query` with a text filter, plus `from:`, `to:`, `subject:` and `has:attachment` when typed; Stalwart's Postgres search store does the work (S-8).
- HTML is cleaned in Go with an allow-list (bluemonday's UGC policy plus tables and inline styles limited to colour, font and spacing); outside pictures are replaced by a placeholder unless the caller asked with `?pictures=1` or the sender is trusted; `cid:` pictures attached to the message are rewritten to the attachment route.
- Trash keeps mail 30 days (Stalwart's auto-expunge), like Spam.
- Live updates: a delivery event for an account sends the WebSocket event `mail.changed {boxId, unread}` to the person, and from stage 5 to everybody who may open that shared inbox; the web refetches the open folder and the badge; screens also refetch on focus and every 5 minutes.
- Notifications: on a delivery event that is not spam, the person's level decides: `all` notifies, `inside` notifies when the sender's address is on one of the organization's verified domains, `none` never; the desktop and phone notification says "Mail from Ravi Kumar: Quarterly plan" and opens the conversation; it is not added to the bell's list.
  One notification per conversation per 5 minutes, so a burst of replies buzzes once.

UI (`web/src/features/mail/`):

- Nav: "Mail" in `Sidebar.tsx` after Chat, with the `Mail` icon, the unread badge and a `go.mail` shortcut, shown only when the person has a mailbox.
- Phone: when the person has a mailbox, `BottomNav.tsx` shows Mail in place of Settings, and Settings moves into the drawer menu where Organization already is; without a mailbox the bar is as today.
  **Decided here (owner can change):** six tabs is the most that fit at 360 pixels, Settings is the tab people open least, and it stays one tap away in the drawer.
- Routes: `/mail` (the Inbox of the person's own mailbox), `/mail/:box/:folder`, `/mail/:box/:folder/:thread`.
- Phone layout (designed first): a folder picker at the top, the list full width (sender, subject, snippet, time, a paper-clip and a dot for unread), tapping opens the conversation full screen with a back arrow; actions in a bar at the bottom: Archive, Trash, Report spam, More (Mark unread, Move, Download message); swiping a row left archives it, with Undo for 10 seconds.
- Laptop layout: folders on the left, the list in the middle, the conversation on the right; keyboard: J and K move, Enter opens, E archives, # trashes, Shift+I and Shift+U mark read and unread, / searches, all in the shortcuts sheet.
- A conversation shows each message collapsed to one line except the newest and unread ones; HTML in a sandboxed `iframe` that sizes to its content, with "Show pictures" and "Always show pictures from this sender" when outside pictures were held back.
- Attachments as `AttachmentChip`s, opening in `ImageLightbox`, `PdfViewer` or the media players when shown in place, otherwise downloading with the risky-download warning.
- Empty states: Inbox "No mail yet." ; a search "Nothing matches."; Spam "No spam. Spam is deleted after 30 days."; Trash "Trash is empty. Mail in the trash is deleted after 30 days."
- Settings, Notifications gains "Mail": All new mail, Mail from inside the organization, None.
- What's new gains an area `mail` and an entry.

Settled while building (22 December 2026):

- A mailbox in the routes is TeamUp's mailbox id; `mailbox.Open(ctx, org, caller, mailbox, purpose)` answers it with its engine account, or 404, and `mailbox.Openable` lists them.
- `GET /boxes` answers `{boxes: [{id, kind, name, address, folders}]}`, the folders always in the order Inbox, Sent, Drafts, Archive, Spam, Trash, with `unread` and `total` counting conversations; folders a mail app made are not listed in v1.
- `GET /boxes/:box/threads` answers `{threads, next}`; `next` is null on the last page and otherwise goes back as `?before=`.
- A folder pages by time: `next` is `t:<the last row's second>~<the conversations of that second already shown>`, and the next page is what arrived up to that second less what was shown, so moving or deleting a row between pages neither repeats nor skips a conversation.
- A search pages after the last row's message (`a:<id>`); when that message has gone the route answers 409 "The list changed. Start again from the top.", and the screen reads the list again from the top.
- In a conversation, `count`, `unread`, `from` and the messages shown leave out what is in Spam and Trash, unless that is where the person is looking (`?folder=`); a message's `from` is one person, `to` and `cc` lists, and `folder` its role.
- `GET /boxes/:box/threads/:thread` answers `{id, boxId, subject, messages}`, oldest first, each message's `unread` as it was before this opening marked it read.
- Flags and moves take `ids` (messages) or `threadIds` (whole conversations) with `from`, the folder the person is looking at, which narrows a conversation to its messages there; flags answer `{changed}`, moves `{moved, restore}`, empty trash `{deleted}`, each counting what the engine changed, a message already gone being skipped rather than failing the rest.
- A move never touches a message in Sent or Drafts, however it is named, so archiving, trashing or reporting a conversation leaves the person's own replies and drafts where they are, without `$junk`.
- A move takes a message out of the folders it leaves (Inbox, Archive, Spam, Trash) and puts it in the one it goes to, so a folder a mail app also filed it in is kept.
- The screens send `threadIds` and `from` for every conversation action.
- Sent and Drafts offer no Archive, Move to trash, Report spam or Move to in their screens, since a move never touches the person's own mail there; Archive is offered in the Inbox only.
- An attachment's id is its JMAP part id; pictures shown in the body through `cid:` are not listed again as attachments.
- An attachment that downloads is sent as `application/octet-stream` with `Content-Security-Policy: sandbox`, and every one with `X-Content-Type-Options: nosniff`.
- `PUT /prefs` takes `{level?, trustedSenders?, trustSender?}`: `trustedSenders` replaces the list, `trustSender` adds one sender (the button "Always show pictures from this sender"); either way a person keeps at most 1,000.
- An outside picture held back is replaced by an empty `<span data-outside-picture>`, its address left out of the HTML entirely; pictures with no address a mail can mean (relative, `data:`) are dropped, and `srcset` and `background` attributes always.
- The live update and the notification follow the engine's `message-ingest.ham` and `message-ingest.spam` events; a message in Junk or Trash never notifies, whatever the event said.
- The notification's `Tag` is one per conversation, and its data also carries `kind` and `url` (`/mail/<box>/inbox/<thread>`), as chat's do; the 5 quiet minutes are kept in the server's memory.
- A row names its messages (`messageIds`, oldest first, the ones counted in that folder), so the screens act on a row without opening it first.
- Each attachment says `inline`: whether the attachment route shows it in place (its kind is shown in place and its first bytes are what its name says), so the screens never try a thumbnail of bytes the server only downloads.
- Empty folders also say "Nothing sent yet." (Sent), "No drafts." (Drafts) and "Nothing archived." (Archive).
- A move answers, for each message it moved, the folders it was in and whether it carried `$junk` and `$notjunk` (`restore`); Undo sends that back to `POST /boxes/:box/messages/restore {items}`, which puts every message back exactly, keywords included, whatever folder the move started from; Undo is offered only for what moved.
- Trash has an "Empty trash" button, which asks first.
- The shortcut to Mail is `g e`, because `g m` was already taken.
- Shift+letter shortcuts (Shift+I, Shift+U) act as single keys, and no shortcut fires while the person is typing.
- "Download message" downloads the newest message of the conversation only.
- J and K move a cursor over the list (`data-cursor`) while no conversation is open, and open the next or the previous conversation while one is.
- Archive is the account's mailbox with the role `archive`; when there is none, a top-level folder named Archive (any case) that a mail app made is given the role, and only failing that does TeamUp make one; when neither works, the mailbox is read without Archive rather than not at all.
- A sender counts as inside the organization for notifications, and a trusted sender's pictures show, only when the engine vouches for the sender: the topmost Authentication-Results header, which the engine adds, says `dmarc=pass` for the From address's domain, or the message never came over SMTP from outside (no Received and no Authentication-Results header: handed in by an account of this server).
- A message says `senderVerified`, and "Always show pictures from this sender" is offered only when it is true.
- A message's `date` is when it arrived, as the list shows it; `sentAt` is the date its sender's mail put on it.
- A message's `folder` is the one the person is looking at when it is in several, then Inbox, Archive, Sent, Drafts, Spam, Trash in that order.
- Each arrival in a batch of the engine's events is handled with its own deadline, `mail.changed` is sent before the notification is worked out, and the arrival is found among the account's newest 500 messages.
- A message that arrives while its conversation is open is marked read by being shown.
- A search while looking at Spam or Trash searches that folder; elsewhere a search looks everywhere but Spam and Trash.
- The message frame's document says `<meta name="referrer" content="no-referrer">`, so a picture shown in it does not tell its server where TeamUp is.
- Turning mailboxes off trusts the engine's measure of what each mailbox holds, and brings `mail_usage` up to it, instead of also refusing on the hourly figure, which could be older than a delete.

### Acceptance criteria

Backend (`internal/webmail`):

- MR-1 `GET /boxes` lists the caller's own mailbox with its six folders and counts; another member's mailbox is never listed and its routes answer 404.
- MR-2 A delivered message appears first in the Inbox list with sender, subject, snippet and unread; opening the conversation marks it read in IMAP too, and `?peek=1` does not.
- MR-3 A message marked read in IMAP shows read in TeamUp on the next list.
- MR-4 A conversation of three messages, one a reply from outside, comes back as one thread in date order.
- MR-5 HTML with a script, an `onerror` attribute, a form, a `javascript:` link and an outside picture comes back without the first four and with the picture held back; with `?pictures=1` the picture's address is kept; a `cid:` picture points at the attachment route.
- MR-6 An attachment named `photo.png` whose bytes are a PNG is served in place; one named `photo.png` whose bytes are not is served as a download; a `.html` attachment always downloads.
- MR-7 Moving to junk sets `$junk` and moves to Junk; notjunk moves to Inbox and sets `$notjunk`.
- MR-8 Search by a word in the body, by `from:`, and by `has:attachment` finds the right messages.
- MR-9 A delivery event sends `mail.changed` to the owner's WebSocket with the new unread count, and nothing to anybody else.
- MR-10 With level `inside`, mail from a verified domain notifies and mail from outside does not; with `all` both do; with `none` neither; spam never does; three messages in one conversation within 5 minutes notify once; the notification is not in `GET /api/notifications`.
- MR-11 `GET /unread` counts unread conversations in the Inbox only, not in Spam.
- MR-12 With Stalwart stopped, mail routes answer 503 with "Mail is not reachable just now. Try again in a minute.", and the rest of TeamUp works.

UI (`meetings.y-mail-read.spec.ts`):

- MR-13 A delivered message shows in the Inbox with an unread dot and the tab's badge; opening it clears both; phone and dark screenshots.
- MR-14 On a phone the bottom bar shows Mail instead of Settings for a person with a mailbox, Settings is in the drawer, and a person without a mailbox sees the bar unchanged.
- MR-15 An HTML message with an outside picture shows "Show pictures"; pressing it shows the picture.
- MR-16 Archive, Trash and Report spam move the conversation, with Undo for 10 seconds.
- MR-17 Search finds a message by a word in its body.
- MR-18 A message arriving while the Inbox is open appears without a reload.
- MR-19 Keyboard: J, K, Enter and E work on a laptop and are in the shortcuts sheet.

---

## 4. Writing mail in TeamUp (stage 4)

### Design

No migration.

| Route | What |
| --- | --- |
| `POST /api/mail/boxes/:box/drafts` | `{to, cc, bcc, subject, html, inReplyTo?, forwardOf?, attachments: [blobId], driveLinks: [itemId]}`; saves into Drafts, answers its id |
| `PUT /api/mail/boxes/:box/drafts/:id` | replaces it (autosave every 5 seconds while typing, and on leaving) |
| `POST /api/mail/boxes/:box/uploads` | streams one attachment (up to the attachment limit) to Stalwart's JMAP upload; answers `{blobId, name, size, type}` |
| `POST /api/mail/boxes/:box/drafts/:id/send` | checks, submits, moves to Sent |
| `GET /api/mail/contacts?q=` | addresses for the To field: members of the organization by name, then addresses the person sent to or received from recently |

- Sending checks, in order, refusing in words: at least one recipient, every address valid ("ravi@example is not a complete address."), at most 100 recipients, attachments within the limit ("Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead." with a button that does it), today's sends under the cap ("You have sent 500 messages today, the most allowed. You can send again from 14:20.").
- From: the person's main address; a person with old addresses or (stage 5) shared inboxes may choose another they may send as.
- Reply quotes the message below a line "On 19 Dec 2026, at 14:03, Ravi Kumar wrote:", sets `In-Reply-To` and `References`; Reply all leaves out the person's own addresses; Forward includes the attachments.
- A Drive file too big to attach, or chosen as a link, is added as a link to the Drive item; a recipient inside the organization opens it if they may, and the composer warns when a recipient is outside: "People outside your organization cannot open Drive links."
  **Decided here (owner can change):** Drive links never work outside the organization (Drive's own rule 10), so the warning is the answer rather than a public link.
- "Attach from Drive" copies the chosen file's bytes into the mail as an attachment (counted once, in the mailbox, when sent).
- A signature per person on Settings, Mail, plain text, added below new messages and above quoted text.
- Uploading an attachment runs `files.ContentMatches` on its first bytes and refuses a file whose bytes are not what its name says, as chat does.

UI:

- Compose opens as a full screen on a phone (To, Cc and Bcc behind "Cc/Bcc", Subject, the body, attachments, Send at the top right) and as a panel at the bottom right on a laptop that can be expanded; several can be open at once on a laptop.
- The body is a small editor: bold, italic, lists, links, quote; pasting HTML keeps only those.
- Address chips with the person's name for members; an outside address shows as typed.
- The panel and the phone page are titled "New message", "Reply" or "Forward" by what is being written, and the dialog and the heading carry that same name.
- Drafts autosave with "Saved" beside Send; closing keeps the draft; Discard asks first.
- Sent shows "Sent." with View.

Settled while building (23 December 2026):

- The routes and their shapes are in `internal/webmail/API-stage4.md`; besides the table above there are `GET /boxes/:box/compose` (what a new message, reply, reply to all or forward starts with), `GET` and `DELETE /boxes/:box/drafts/:id`, `POST /boxes/:box/uploads/drive` (Attach from Drive) and `GET`/`PUT /signature`.
- Mail in the engine never changes once made, so saving a draft makes a new message in Drafts and deletes the old one: the draft's id changes with every save, and the answer carries the new one.
- `attachments` are objects `{blobId, name, type, size}` as the upload routes answer them, not bare blob ids, because a blob in the engine has no name or type of its own.
- To, Cc and Bcc are sent as addresses as typed ("Ravi Kumar <ravi@example.com>") or as `{name, address}`; a draft keeps an incomplete address as typed, and only sending checks them.
- A forward sends only the attachments the composer lists: the compose start offers the original's, the person may take any off, and the server adds none (changed after review on 23 December; it used to add them back).
- `forwardOf` must name a message of the mailbox; the draft keeps it in a header of its own (`X-TeamUp-Forward-Of`), which is never on what is sent, so a forward opens again as one.
- Every attachment's blob must be the mailbox's own (an upload into it, a copy from Drive, or a part of one of its messages), checked with JMAP `Blob/lookup`; anything else answers 404 "An attachment was not found. Attach it again.".
- The answer to every save carries the attachments under the new draft's own blob ids, and the composer takes them for its next save, because a draft's part blobs go when that draft is replaced.
- Drive links go below the body as a list of links to `<TeamUp's address>/drive/f/<id>`, each named after the file; nothing is shared by sending a link.
- The draft says `outsideRecipients` when it holds a Drive link and somebody it goes to is not on one of the organization's verified domains; the compose start also gives the domains, so the composer warns before saving.
- The send checks, in order: the From (403 "You cannot send from <address>."), at least one recipient ("Add at least one recipient."), complete addresses, at most 100 people, attachments within the limit (413, naming the largest), and the daily cap (429); the From is also checked when a draft is saved.
- What goes is a fresh copy of the draft dated now, with a Message-ID of TeamUp's on the sender's domain; it is moved from Drafts to Sent by the submission's `onSuccessUpdateEmail`, and the draft is deleted afterwards.
- The daily cap counts `mail_sends` of the mailbox in the 24 hours before now; the time it names is when the send that holds the cap turns 24 hours old, in the sender's time zone.
- A send takes its place under the cap first (counted and recorded with the mailbox's row locked, so two sends at once cannot both take the last place), and gives it back only when the engine definitely refused; when the engine did not answer, whether it sent is not known and the place stays taken.
- From the moment of submitting, the send goes on even if the person's request ends (the tab closed, the connection dropped).
- When the engine took the message but moving it to Sent failed, it counts as sent: the copy is kept and moved again.
- After a send the original is marked `$answered` (a reply) or `$forwarded` (a forward), as mail apps do.
- A reply goes to the Reply-To the sender asked for, when there is one, instead of their From; replying to one's own message ignores it.
- References carries at most 20 Message-IDs: the conversation's first and its newest 19.
- Subjects and names are written into headers with every control character and line or paragraph separator made a space.
- Writing opens the mailbox for a purpose of its own (`mailbox.PurposeSend`), so a grant that only lets somebody read (stage 5, stage 8) never lets them send.
- An upload may take up to 30 minutes; uploads and copies from Drive are limited to 300 an hour per person, and sends to 120 an hour, below the daily cap.
- The composer saves every 5 seconds while it has no attachments and at most every 30 seconds with them, on leaving the body and on closing, and only when something changed, because each save writes the whole message again; leaving the page saves with a keepalive request and asks first while anything is unsaved.
- An uploaded blob that no draft holds is the engine's to expire; the composer saves soon after an upload, after which the attachment lives in the draft.
- An attachment that is too big is refused on upload as well as on sending, with the same sentence, so the composer can offer a Drive link at once.
- An attachment's upload streams to the engine and is exempt from the server's 2 MB cap on request bodies, capped instead at the organization's attachment limit; one whose first bytes are not what its name says is refused with 422 and chat's sentence ("report.pdf is not really a PDF document, so it was not added.").
- The signature is plain text kept on the engine's identities of the person's mailbox (`textSignature`), set on every address so whichever one sends carries it; there is no table of TeamUp's own, and `GET /prefs` also carries it (empty while the engine is away, so the other choices still answer).
- The To field offers members of the organization whose name has a word, or whose address, starting with what was typed, then complete addresses from the person's newest 300 messages that contain it, leaving out Spam, drafts and their own addresses; at most 10.

### Acceptance criteria

Backend (`internal/webmail`):

- MW-1 Sending a new message delivers it to an outside address (Mailpit as the relay in tests) from the person's main address, DKIM-signed, and it is in Sent.
- MW-2 A reply carries `In-Reply-To` and `References`, joins the conversation in the sender's and the recipient's mailboxes, and Reply all leaves the sender's own address out.
- MW-3 Forward includes the original's attachments.
- MW-4 26 MB of attachments is refused with the sentence; 25 MB is sent.
- MW-5 With a cap of 3, the fourth message sent from TeamUp in 24 hours is refused with the time it can send again, and nothing is submitted.
- MW-6 A From address the person may not send as is refused with 403, and Stalwart refuses it over SMTP too.
- MW-7 A draft saved and changed is one draft, in Drafts, readable over IMAP; sending removes it from Drafts.
- MW-8 A Drive link to a file the recipient may open opens for them; the warning flag is set when a recipient is outside.
- MW-9 An attachment named `.pdf` whose bytes are not a PDF is refused on upload with the mismatch sentence.
- MW-10 `GET /contacts?q=as` finds the member Asha Patel first, then recent outside addresses.

UI (`meetings.y-mail-write.spec.ts`):

- MW-11 Compose on a phone is full screen; writing, adding an attachment and sending puts it in Sent and in the recipient's Inbox; phone and dark screenshots.
- MW-12 Closing a half-written message keeps it in Drafts, and opening it continues it.
- MW-13 Attaching a file over the limit offers "Send as a Drive link", which replaces it with a link.
- MW-14 Reply quotes the message and sends; the conversation shows both.

---

## 5. Shared inboxes, aliases and team addresses (stage 5)

### Design

Migration `0090_mail_shared`:

```sql
CREATE TABLE mail_inbox_grants (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,  -- a shared inbox
    user_id       UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id       UUID REFERENCES teams(id) ON DELETE CASCADE,
    role          VARCHAR(10) NOT NULL CHECK (role IN ('read', 'reply')),
    granted_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((user_id IS NULL) <> (team_id IS NULL))
);
CREATE UNIQUE INDEX mail_grant_user ON mail_inbox_grants(mailbox_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX mail_grant_team ON mail_inbox_grants(mailbox_id, team_id) WHERE team_id IS NOT NULL;

-- Who handled or replied to a conversation in a shared inbox.
CREATE TABLE mail_handled (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    thread_id     VARCHAR(64) NOT NULL,           -- JMAP thread id
    state         VARCHAR(10) NOT NULL CHECK (state IN ('replied', 'handled')),
    by_user       UUID REFERENCES users(id) ON DELETE SET NULL,
    at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (mailbox_id, thread_id, state, at)
);

-- Who switched on notifications for a shared inbox.
CREATE TABLE mail_inbox_watchers (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (mailbox_id, user_id)
);

-- Aliases to several people, and team addresses.
CREATE TABLE mail_lists (
    address_id    UUID PRIMARY KEY REFERENCES mail_addresses(id) ON DELETE CASCADE,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    team_id       UUID REFERENCES teams(id) ON DELETE SET NULL,   -- team addresses
    engine_id     VARCHAR(64)                     -- the engine's id of the list, once made (owner decision 6)
);
CREATE TABLE mail_list_people (
    address_id    UUID NOT NULL REFERENCES mail_lists(address_id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (address_id, user_id)
);
```

Shared inbox:

- Made by `mail.manage` with an address and a name ("Orders"), as a `shared` mailbox in Stalwart with no credentials (S-5).
- Grants to people or teams, `read` (read, archive, mark, move) or `reply` (also reply and send as the shared address); a team grant follows the team's direct members and manager at the time, as Drive's team folders do.
- It appears in `GET /api/mail/boxes` for everybody it is granted to, below their own mailbox, with its unread count.
- Each conversation shows who replied ("Replied by Asha Patel, 14:05") or who marked it handled ("Handled by Ravi Kumar"), from `mail_handled`; "Mark handled" is a button for anybody with access; replies sent as the shared address go to its Sent and record `replied`.
- Notifications: nobody, until a person switches on "Notify me about new mail here" in that inbox, which puts them in `mail_inbox_watchers`; their level (all, inside, none) applies.
- Counts against nobody's quota, only the organization's total.
- Not in mail apps in v1 (see Not in v1).

Alias:

- An alias to one person is an extra address on their account; to several people it is a Stalwart `MailingList` whose recipients are their main addresses, kept in step when a main address changes.

Team address:

- Made by `mail.manage` for a team, with an address ("sales@"); a `MailingList` whose recipients are the team's direct members and manager, recomputed through the outbox whenever the team's membership or manager changes (an `internal/org` hook) and every hour.
- A deleted team's address becomes reserved and stops delivering ("This address is no longer in use" as a refusal at SMTP).
- Mail to a team address arrives in each member's own Inbox, with the team address in To.

`noreply@`: mail to it now gets the automatic reply from stage 1, through a Sieve vacation script Stalwart runs for that account.

Routes, under `/api/mail/admin`, needing `mail.manage`: `GET/POST /shared`, `PATCH/DELETE /shared/:id`, `PUT /shared/:id/grants` (`[{userId \| teamId, role}]`), `GET/POST /aliases`, `PUT/DELETE /aliases/:id`, `GET/POST /team-addresses`, `DELETE /team-addresses/:id`.
Under `/api/mail`: `POST /boxes/:box/threads/:thread/handled`, `PUT /boxes/:box/watch` (`{on}`).

Audit rows: `mail.shared_made`, `mail.shared_grants_changed`, `mail.alias_changed`, `mail.team_address_changed`.

UI:

- Organization, Mail gains "Shared inboxes", "Aliases" and "Team addresses" cards, each a list with Add and Edit; the grant editor is Drive's share dialog's people-and-teams picker with Read or "Read and reply".
- In Mail, shared inboxes are listed under the person's own mailbox in the folder column (on a phone, in the box picker at the top); a shared conversation shows its handled line and "Mark handled".
- The From picker in compose offers shared inboxes the person may reply as.

### Acceptance criteria

Backend (`internal/mailbox`, `internal/webmail`, `internal/org`):

- MS-1 A shared inbox granted to team Sales as `read` is listed for every Sales member and opens; a member who leaves Sales loses it at once; a non-member gets 404.
- MS-2 A `read` grant cannot send as the shared address (403); a `reply` grant can, and the reply is in the shared inbox's Sent and recorded as replied by that person.
- MS-3 "Mark handled" records the person and the time, visible to everybody with access.
- MS-4 A shared inbox notifies nobody until a person watches it, then that person by their level.
- MS-5 Mail in a shared inbox adds to nobody's usage and to the organization's total.
- MS-6 An alias to two people delivers one copy to each Inbox; changing one person's main address keeps the alias delivering to them.
- MS-7 A team address delivers to the team's direct members and manager; adding a member makes the next message reach them; removing one stops it.
- MS-8 Deleting a team makes its address refuse mail and stay reserved.
- MS-9 Mail to `noreply@` gets the automatic reply once.
- MS-10 IMAP for a person with a shared inbox grant does not show the shared inbox.
- MS-11 Without `mail.manage`, every admin route answers 403.

UI (`meetings.y-mail-shared.spec.ts`):

- MS-12 The administrator makes `orders@` and grants a team "Read and reply"; a member sees Orders under their mailbox, replies as orders@, and the conversation shows "Replied by"; phone and dark screenshots.
- MS-13 "Notify me about new mail here" switches on and a new message notifies.
- MS-14 A team address and an alias can be made and edited from Organization, Mail.

Settled while building (23 December 2026):

- The routes and their shapes are in `internal/webmail/API-stage5.md`.
- A shared inbox is a mailbox of kind `shared`; `mailbox.Open` opens it for anybody a grant reaches, by name or through a team they are a direct member or the manager of while it is not deleted, read on every request; for `PurposeSend` it needs a `reply` grant and otherwise answers 403 "You can read Orders but not reply from it.", and to anybody else 404.
- A `read` grant reads, marks, archives and moves mail, to Trash too, but never deletes it for good: emptying a shared inbox's Trash (`PurposeDelete`) needs the `reply` grant, and otherwise answers 403 "You can read Orders but not delete from it."; the screen offers "Empty trash" only with it, and says "Read only" in the inbox (owner's decision, 24 December 2026).
- A shared inbox the engine cannot read is left out of `GET /boxes` and `GET /unread`, with a line in the log, so it never hides its people's other mail.
- A person may hold a grant without a mailbox of their own (somebody who joined after mailboxes were turned on): the shared inbox is then their only box.
- `GET /boxes` lists every box with `unread`, the unread conversations of its Inbox; shared ones also say `role` and `watching`.
- A message from a shared address is always written in that inbox, into its Drafts and Sent: the person's own mailbox never sends as a shared address, whatever grant they hold. A new message started while looking at a shared inbox the person may reply from is that inbox's from the start; choosing another address as the From moves the message to that address's box (the draft saved so far is deleted, and attachments are taken off first); an answer stays in the box of the message it answers. Somebody who may only read, and has no mailbox of their own, is offered no Compose.
- Mail from a shared inbox goes out under the inbox's name ("Orders"), not the writer's.
- A reply sent from a shared inbox records "replied"; "Mark handled" records "handled"; a conversation shows the newest of them, the time in the reader's own time zone; a person whose account is gone is "a former member".
- Every person a shared inbox's grants reach gets `mail.changed`; only those of them who watch it are notified, each by their level; a watcher who loses their grant is no longer told, though their row stays until the grant comes back or the inbox is removed.
- The tab's badge counts the person's own mailbox only; a shared inbox's unread count shows beside it in Mail.
- Renaming a shared inbox (`PATCH /shared/:id`, audit `mail.shared_changed`) changes its name, and the outbox describes its account in the engine by it; removing it (`DELETE /shared/:id`, audit `mail.shared_removed`) deletes its account and mail in the engine and keeps its address reserved, so it is given to somebody else only through Release.
- Making an alias, a team address or a shared inbox applies it to the engine before answering (the outbox is run at once, and keeps any part the engine did not take for its retries), so mail sent the moment after is delivered.

---

## 6. Mail and the rest of TeamUp (stage 6)

### Design

Migration `0091_mail_links`:

```sql
-- A task made from a mail remembers where it came from.
CREATE TABLE task_mail_sources (
    task_id       UUID PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    email_id      VARCHAR(64) NOT NULL,       -- JMAP id
    message_id    TEXT NOT NULL,              -- the Message-ID header, which survives moves
    subject       TEXT NOT NULL,
    from_address  VARCHAR(320) NOT NULL,
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE mail_out_of_office (
    user_id       UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    source        VARCHAR(10) NOT NULL CHECK (source IN ('manual', 'leave')),
    leave_id      UUID,
    starts_on     DATE NOT NULL,
    ends_on       DATE NOT NULL,
    subject       VARCHAR(200) NOT NULL,
    body          TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

- **Make a task**: "Make a task" on a message opens the task form with the subject as title, the sender and a link back as the description's first line, and the message's text below; the task keeps `task_mail_sources`, and the task page shows "From mail: <subject>", which opens the message for anybody who may open that mailbox and says "From a mail you cannot open" to anybody else.
  Attachments are not copied unless ticked; ticked ones become task attachments owned by the person (a copy, as Save to Drive does).
- **Share into a conversation**: "Share to chat" picks channels or people (the forward picker) and posts a message with a card: sender, subject, date and the first 300 characters of text, plus the attachments ticked, copied as chat files counted against the sharer; the card never links into the mailbox, because the readers may not be able to open it.
  **Decided here (owner can change):** a copy rather than a live link, for the same reason forwarding a chat message copies its files.
- **Save attachments to Drive**: "Save to Drive" on an attachment (or "Save all") picks a folder the person may edit and copies the bytes from Stalwart into a new Drive item owned by the person, checked against the quota like `drive.Save`; the mail keeps its attachment, so the bytes count twice, as ADR 0004 says for any copy.
- **Out-of-office**: Settings, Mail gains "Automatic reply" (on or off, from and to dates, subject, message).
  When leave is approved (`leave.Decide`) for a person with a mailbox, a `leave` out-of-office is made for its dates with "I am on leave until <last day>. I will reply when I am back." unless the person already has a manual one covering those dates; the person can change the words or turn it off; cancelling the leave removes it.
  TeamUp applies it as the account's JMAP `VacationResponse` (S-12) with `fromDate` and `toDate`, so Stalwart sends at most one reply per sender per 7 days and never to mailing lists or bulk mail.
  **Decided here (owner can change):** one automatic reply at a time per person; a leave that overlaps a manual one keeps the manual one.

Routes: `POST /api/mail/boxes/:box/messages/:id/task`, `POST /api/mail/boxes/:box/messages/:id/share`, `POST /api/mail/boxes/:box/messages/:id/attachments/save` (`{attachmentIds, folderId}`), `GET/PUT /api/mail/me/out-of-office`.

Settled while building (24 December 2026):

- Owner's decision (26 December 2026): a task made from a mail is ordinary task data. An API key or an MCP agent that may read tasks sees its description, which holds the mail's subject, sender and text; only the task's mail source (the mailbox and the conversation) is hidden from keys.
- The routes and their shapes are in `internal/webmail/API-stage6.md`.
- Make a task, Share to chat and Save to Drive open the mailbox for reading (`PurposeRead`): none of them sends, so a shared inbox's read grant is enough.
- The task's description's first line is always the server's, "From mail: <subject>, sent by <name> <address> on <2 January 2006 at 15:04 IST>", the date when the mail arrived in the maker's time zone (`users.timezone`, which the browser keeps; UTC, so said, when they have none), with the zone's name; the form holds only the words below it (the message's text unless the maker changes it), so the line cannot be edited away before the task is made.
- A ticked attachment goes onto the task in a comment of the maker's with no words, as Drive's "Attach to a task" does, because a task's files live on its comments.
- The task page's line comes from `GET /api/tasks/:id`'s `mailSource`, asked of mail through `tasks.MailSources`: for somebody who may open the mailbox, its subject and where the message is now (`mailboxId`, `folder`, `threadId`, read live from the engine); for anybody else only `canOpen: false`, not even the subject.
- The chat card is a message of kind `mail_card` whose `content` is the card's JSON, so no column is added; notifications, previews and search say "Mail: <subject>", never the JSON; search finds a card by its subject and excerpt (the JSON's keys are words of it too, which only finds a card by "subject" or "excerpt"); a card raises no mention, since its words are its sender's.
- A card cannot be edited or forwarded (chat now refuses to edit any message that is not somebody's words, events included); deleting it works as for any message.
- The excerpt is at most 300 characters before its "...", so at most 303; a stop or comma the cut ends on gives way to the dots.
- A share is all or nothing before anything is posted: every conversation and the storage for every copy are checked first; each conversation's card then goes with all its files or is taken back, and a failure part way answers `sharedTo`, where it already went (a save answers `saved`), so a retry does not post twice.
- A task from a mail is made quietly and its assignee told only once it is whole, with its source and files; its fields are checked as `POST /api/tasks` checks them, the check now in the tasks service for both.
- A stream of unknown size goes into the bucket in 16 MiB parts: without a part size minio-go plans for the largest object and holds about 528 MiB per call.
- "Save all" sends the attachments ten at a time, the most one call takes; Share and Make a task tick at most ten.
- Save to Drive streams the bytes from the engine straight into the bucket (`files.PutStored`), checks a file shown in place is what its name says, and records the item as `drive.Save` does, under a free name; "Save all" checks the storage for all of them first.
- The three routes share the `mail-upload` rate limit with mail uploads.
- The actions act on the newest message of the conversation, from the conversation's More menu, as "Download message" already does; the messages of a conversation have no menu of their own yet.
- One automatic reply at a time per person, and leave writes only a row it may own (coordinator's decision, 24 December 2026): a reply the person wrote, on or off, whatever its days, is never overwritten or removed by leave; the leave-made row follows the current or next approved leave (leave already over makes none, later leave does not displace it) and moves to the next when that leave is cancelled, changed or ends (the mailboxes' hourly pass); leave with no last day makes none; editing a leave-made reply's words keeps it `leave`, changing its days makes it `manual`; turning it off keeps the row and its words; somebody without a mailbox gets no row.
- The reply's days are the person's days: `fromDate` is midnight of the first day and `toDate` the last second of the last day in `users.timezone`, which the browser keeps, UTC when they have none; leave's own days are counted the same way.
- `GET /me/out-of-office` answers `source: null` for somebody who never had one; the message is at most 5000 characters.
- Approved leave cannot be cancelled by its taker once it has started (leave's existing rule); whoever approved it, or an administrator, can, and that removes the reply.

### Acceptance criteria

Backend (`internal/webmail`, `internal/tasks`, `internal/chat`, `internal/drive`, `internal/leave`):

- MI-1 Making a task from a message fills the title and description, records the source, and the task page's link opens the message for the maker and shows "From a mail you cannot open" for another member.
- MI-2 A ticked attachment becomes a task attachment counted against the maker.
- MI-3 Sharing into a channel posts a card with sender, subject, date and at most 300 characters, readable by every member of the channel, with the ticked attachments as chat files counted against the sharer.
- MI-4 Saving an attachment to a folder makes a Drive item with the same bytes owned by the saver, refused when it does not fit the quota, and refused for a folder the saver cannot edit.
- MI-5 Approving leave for 22 to 26 December makes an out-of-office for those dates; mail from outside on 23 December gets one reply, a second mail from the same sender the same day gets none, and mail on 27 December gets none.
- MI-6 Cancelling the leave removes the out-of-office; a manual one covering the dates is kept and not replaced.
- MI-7 A person can edit the leave-made wording, and the edit is what Stalwart sends.

UI (`meetings.y-mail-together.spec.ts`):

- MI-8 "Make a task" from a message makes the task and the task shows "From mail"; phone and dark screenshots.
- MI-9 "Share to chat" posts the card in the chosen channel.
- MI-10 "Save to Drive" puts the attachment in the chosen folder.
- MI-11 Settings, Mail shows the automatic reply made from approved leave, and turning it off works.

---

## 7. Calendar invitations by mail (stage 7)

### Design

Migration `0092_mail_invitations`:

```sql
-- An invitation that arrived by mail and was put on somebody's calendar.
CREATE TABLE mail_calendar_invites (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    ical_uid       TEXT NOT NULL,
    sequence       INT NOT NULL DEFAULT 0,
    organizer      VARCHAR(320) NOT NULL,
    event_id       UUID,                 -- the calendar event made for it
    response       VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative')),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, ical_uid)
);

-- Replies from outside guests to a TeamUp meeting.
ALTER TABLE call_guest_invites ADD COLUMN response VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative'));
ALTER TABLE call_guest_invites ADD COLUMN responded_at TIMESTAMPTZ;
ALTER TABLE meeting_series_guest_invites ADD COLUMN response VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative'));
ALTER TABLE meeting_series_guest_invites ADD COLUMN responded_at TIMESTAMPTZ;
```

- **Invitations from outside**: a delivery event for a message with a `text/calendar` part (`METHOD:REQUEST`) puts the event on the recipient's TeamUp calendar as "Invited" (busy time counts it once accepted), with the organizer, the place or the link, and Accept, Maybe and Decline in the message and on the calendar event.
  Answering sends the iMIP `REPLY` from the person's own address and records the response; a later `REQUEST` with a higher `SEQUENCE` moves the event; a `CANCEL` removes it.
- **Invitations to outside guests**, for an organization with mailboxes on: `InviteGuests` sends the invitation from the organizer's own address through Stalwart (as the organizer's account), with `ORGANIZER` the organizer's address, rather than from `noreply@`; a guest's Accept or Decline arrives in the organizer's mailbox as an iMIP `REPLY`, which TeamUp reads on delivery and records on the guest's row, and the meeting's guest list shows "Accepted", "Declined" or "No answer yet".
  The reply message stays in the organizer's mailbox.
- Organizations without mailboxes keep today's guest invitations through `internal/mail`, unchanged.

Settled while building (26 December 2026; the review's decisions the same day):

- The routes and shapes are in `internal/webmail/API-stage7.md`: a message's `invite`, `POST /api/mail/invites/:id/answer`, the calendar's items with source `mail`, and the guest list's `response` and `respondedAt`.
- The invitation's row is the calendar event: `mail_calendar_invites` keeps the title, the place, the description, the times, whether it lasts whole days, the zone it repeats in, its `RRULE`, the last start its rule gives (`repeat_until`), at most 500 `EXDATE`s, the mailbox it arrived in and the address it was sent to, the `SEQUENCE` it first came with, and when a `CANCEL` took it off; the spec's `event_id` is left out, as there is no other event for it to point at.
- The calendar shows each invitation as an item with source `mail`, state words "Invited", "Accepted", "Maybe" and "Declined"; only an accepted one counts in availability and in a meeting's conflicts ("busy once accepted" read strictly: Maybe does not take the time).
- Whom an invitation is trusted from (coordinator's decision after review): a `REQUEST` or a `CANCEL` counts only when the message's From, or its Sender for a delegate, is the invitation's `ORGANIZER` and the engine vouches for the sender: the message never came from outside (a person of the same server), or the engine's topmost Authentication-Results says `dmarc=pass` for the From domain, or `dkim=pass` for a signing domain of the same organizational domain (by the public suffix list). A first `REQUEST` that fails this shows its card with "We could not check that this invitation is from <organizer>." and goes on nobody's calendar, with no buttons; a later `REQUEST` or `CANCEL` that fails it changes nothing. A guest's `REPLY` follows the same rule for its sender.
  The test engine scores mail from outside by real DNS, which no test domain has, so it can vouch only for its own accounts: the tests' organizers and guests who must be trusted are people of the same server sending through the engine as their account (`mailtest.SubmitAs`, `submitAs` in the e2e support), and the forged cases are delivered over SMTP from outside.
- Repeats (coordinator's decision after review): `teambition/rrule-go` is no longer used by TeamUp (it stays an indirect dependency of `go-ical`, whose `RecurrenceSet` TeamUp never calls). TeamUp's own `internal/icalrule` reads `FREQ=DAILY`, `WEEKLY`, `MONTHLY` and `YEARLY` with `INTERVAL`, `COUNT`, `UNTIL`, `BYDAY` (with an ordinal for `MONTHLY` and `YEARLY`, the latter only with `BYMONTH`), `BYMONTHDAY`, `BYMONTH` and `WKST`; any other part, an `INTERVAL` over 1000, a `COUNT` over 10000, or a start before 1900 or after 2200 keeps the event as one occurrence, and its card says "This event repeats in a way TeamUp does not show; only its first time is on your calendar." Every expansion has a budget of 20000 steps and 500 results (200 a calendar read), skips whole periods long before the window by arithmetic, and recovers from a panic; the rule is checked when it arrives and again when it is read.
- A repeating invitation is read only while its rule can still reach the window (`repeat_until`, or no end); one occurrence moved on its own (a `VEVENT` with a `RECURRENCE-ID`) is not shown in v1, and a `CANCEL` of one occurrence becomes an `EXDATE`.
- An event of whole days is kept as its dates (midnight UTC) and placed on its person's own clock when read (their time zone in TeamUp, UTC when they set none), shown in the calendar's all-day row and as one chip a day in the month, never as a 24-hour block; its `EXDATE`s match by date. A person reading somebody else's calendar sees that person's days.
- Time zones: a `TZID` that is an IANA name is used as it is; a Windows name is read through the whole CLDR `windowsZones` table (`internal/webmail/windows_zones.go`, generated once from the table Go itself carries); a zone known only by its `VTIMEZONE` becomes the zone of that table whose January and July offsets are the `VTIMEZONE`'s standard and daylight ones, so a repeating event keeps its daylight saving, and a fixed offset only when none matches.
- Text values (`SUMMARY`, `LOCATION`, `DESCRIPTION`) are read leniently, as calendars show them: a comma or semicolon nobody escaped stays part of the text.
- A calendar with no `METHOD` is not an invitation (no calendar entry, no buttons; its file stays an ordinary attachment), and an `ORGANIZER` that is not exactly one address makes the whole calendar no invitation, so a `REPLY` is never written to a list somebody else chose.
- `SEQUENCE`: a higher one replaces what is kept; an equal one refreshes the details; a lower one changes nothing; after a `CANCEL`, only a higher one brings the event back. The row is locked while it is compared (and a first version that loses the insert to another goes again as an update), so two deliveries at once never leave the older. A new time with a higher `SEQUENCE` clears the person's answer, which was to the old time, as Google Calendar does.
- The card on an older message says "A newer version of this invitation came since." and shows the invitation as it now is; the card on the message that changed it says "Updated.", or "Updated. The time changed, so your earlier answer was cleared." A guest's `REPLY` card says who answered and how, with no buttons.
- Never answered from: spam (the engine's `message-ingest.spam`, or `$junk`), a message in Junk or Trash, and a message whose top Authentication-Results header says `dmarc=fail`; their cards carry no buttons and name no invitation.
- Shared inboxes: an invitation to a shared inbox (`orders@`) is put on nobody's calendar, and its card shows the event without Accept, Maybe and Decline; a guest's `REPLY` is only ever matched in a person's own mailbox.
- Answering: the `REPLY` goes from the address the invitation was sent to when it is one of the mailbox's, otherwise its main address; it names only that attendee, with the same `UID` and `SEQUENCE`; a double quote in a name becomes an apostrophe, as a parameter cannot carry one; its subject is "Accepted: ", "Tentative: " or "Declined: " and the title; it is kept in Sent.
- The daily cap counts both a `REPLY` and a guest's invitation from the organizer's address, as they are messages from the person's address; a `REPLY` at the cap is refused with the cap's sentence. A guest's invitation goes as before, through noreply@ or the setup wizard's mail server, only when the organizer's address definitely did not send it (the cap, a refusal by the engine; `mail.ErrNotSent`); when the engine's answer was lost it is not sent again, so a guest never gets it twice.
- A guest's invitation from the organizer's address is from the organizer's name alone ("Olga Organizer", not "Olga Organizer via Acme"), with no Reply-To, and `ORGANIZER` is the organizer's main mail address; the meeting's `UID` stays `<meeting id>@<TeamUp's host>` (the series' id for a recurring meeting) whichever way it goes.
- A guest's `REPLY` is recorded when its sender is vouched for, the `UID` is one of those of a meeting or series the mailbox's owner organizes in their organization, the `REPLY`'s `ORGANIZER` is one of the mailbox's addresses, and its `ATTENDEE` is the address the message came from and one invited to the meeting; anything else changes nothing; the reply stays in the organizer's mailbox.
- `GuestLink.mailConfigured` is also true when the organizer can send from their own address.
- The guest list's `response` is the stored word (`accepted`, `declined`, `tentative`), shown as "Accepted", "Declined", "Maybe" or "No answer yet".
- A panic while handling new mail (any stage's) is recovered and logged for that one message, and the others go on.
- `github.com/emersion/go-ical` is pinned at `v0.0.0-20261223184706-a50ced66ec10`: its newest commits are hardening, and an older pin brings back a panic a message can reach.
- A plain-text message follows the app's theme in its frame; HTML mail stays on white paper, as stage 3 settled.

### Acceptance criteria

Backend (`internal/webmail`, `internal/calendar`, `internal/calls`):

- MC-1 A `REQUEST` from outside makes a calendar event for the recipient; Accept sends a `REPLY` with `PARTSTAT=ACCEPTED` from the recipient's address and marks the event accepted.
- MC-2 An updated `REQUEST` with a higher `SEQUENCE` moves the event; a lower one is ignored; a `CANCEL` removes it.
- MC-3 With mailboxes on, inviting a guest to a TeamUp meeting sends the invitation from the organizer's address with `ORGANIZER` set to it, DKIM-signed.
- MC-4 The guest's `REPLY` with `PARTSTAT=DECLINED` marks the guest declined on the meeting; a reply naming an unknown `UID` changes nothing.
- MC-5 For an organization without mailboxes, guest invitations go as today (Mailpit receives them from the wizard's settings).

UI (`meetings.y-mail-invites.spec.ts`):

- MC-6 An invitation in the Inbox shows Accept, Maybe and Decline; Accept puts it on the calendar; phone and dark screenshots.
- MC-7 A meeting's guest list shows a guest's answer after their reply arrives.

### Invitations list everyone

Owner decisions of 27 December 2026, built on branch `mail-invite-guest-list`.

- Invitations still go from the organizer's own address, as above, and the fallback through noreply@ or the setup wizard's mail server is unchanged.
- Every guest's invitation, its changes and its cancellation name everybody taking part as `ATTENDEE` lines with `CN` names, in this order: the organizer, the members of the organization invited, then the guests in the order they were invited.
- The organizer is `ORGANIZER` and also an `ATTENDEE` with `PARTSTAT=ACCEPTED`, `RSVP=FALSE`, as Google Calendar writes its own invitations (`ROLE=REQ-PARTICIPANT;PARTSTAT=ACCEPTED` on the organizer's address, seen in a Google-generated `invite.ics`, https://codeberg.org/Benjamin_Loison/Thunderbird/issues/140); RFC 5546 section 2.1.3 allows it.
- A member is listed only by an address safe to show to somebody outside (`mail.ShareableAddressSQL`): their work address; else their TeamUp email when they never had a personal mailbox, as it is then never a recovery email (stage 9).
- A member who had a mailbox and has no work address now (a closed or a leaver's mailbox, or mailboxes turned off) is named in the email's words and left out of the calendar part, so their personal (recovery) email is never passed on.
- Nobody deactivated or deleted is listed anywhere, nor on the guest page.
- A member's line is `PARTSTAT=NEEDS-ACTION`, `RSVP=FALSE`, as members answer in TeamUp and not by mail.
- The organizer is named by the same rule whichever way the invitation goes: with a work address, `ORGANIZER` and Reply-To are that address even when the setup wizard's mail server sends it (the engine not wired, or the daily cap), so one meeting's `UID` never names two addresses for its organizer; only when they have no such address is it their TeamUp email.
- A guest is listed by their address (TeamUp keeps no name for them) with `PARTSTAT` from their recorded answer (`ACCEPTED`, `DECLINED`, `TENTATIVE`, else `NEEDS-ACTION`) and `RSVP=TRUE`, the reader's own line included.
- Every line is `CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT`, and an address appears once; a guest invited at the organizer's own address leaves the organizer's line as it is.
- A name is one parameter value: a double quote becomes an apostrophe and any control character (a tab, a line break, DEL) a space.
- The calendar part always names everybody.
- The words of the email (text and HTML) list the people on the "Invited" rows, one person a line (the text with a hanging indent), so a name with a comma reads as one person: "You", then the members by name and the other guests by address, at most 20 besides the reader, then "and N more" (dimmed in the HTML).
- With nobody but the reader to list (alone, or the list hidden), the "Invited" row is left out, as "Invited: You" reads like a status.
- An update opens with one line ("Olga from Acme has changed this meeting. The new details are below."), not a banner and a lead saying the same; only a cancellation keeps its red banner.
- A whole series cancelled says "From" and the first meeting that was to come, not "Next" and the last one made.
- Long addresses wrap on a phone, in the list and in the footer.
- A recurring meeting's invitation carries the same list on the series' event and on every moved occurrence, and so do one occurrence's change or cancellation and the whole series' cancellation; the members are those invited to the occurrence the email is about.
- The guest page lists who is invited and who is in one to a line, for the same reason.

**A new time asks again** (the coordinator's decision of 28 December, replacing decision 4 below, as RFC 5546 section 2.1.4, Google Calendar, Outlook and TeamUp's own intake of invitations, `takeRequestOnce`, do):

- A new start or end of a meeting clears every guest's answer, in the edit's transaction, and its update says `NEEDS-ACTION`; a new name keeps them.
- For a recurring meeting, a new time or rule for all of it clears the series' answers.
- One occurrence moved on its own keeps the series' answers, and its `VEVENT` asks every guest again (`NEEDS-ACTION`), in its own email and in every later email about the series.
- A guest's `REPLY` for one occurrence (with `RECURRENCE-ID`) is not taken as their answer to the whole series and changes nothing; TeamUp keeps one answer per series.

**Hide guest list**, one choice per meeting, off by default (migration `0096_hide_guest_list`: `hide_guest_list` on `calls`, and on `meeting_series` for a recurring meeting, whose guests belong to the series):

- On, each guest's invitation names only the organizer and that guest, in the calendar part and in the words, as every invitation did before.
- On, the guest page (`GET /api/guest/:token`) names and counts nobody invited; it still lists who is in while the meeting is on, as joining shows them anyway.
- The organizer and the members of the meeting always see every guest and their answers in TeamUp (`GET /api/calls/:id/guest-link`, which only they can read).
- Only the organizer or an administrator changes it, from the Guests section of the meeting (`PUT /api/calls/:id/guest-list`), or in the Schedule dialog: for a new meeting it is saved before anybody is emailed; for an edit it goes with the edit (`PATCH /api/meetings/:id`, `hideGuestList`) and is saved in the edit's transaction, before any guest is told of a new time or name, for the meeting, the whole series, or "this and the following".
- A recurring meeting's choice is the series', set from any occurrence whatever the scope (the dialog says so), and carried on when "this and the following" make a new series.
- Turning it on after invitations went out (the coordinator's decision of 28 December, replacing decision 5 below) sends each guest already emailed one quiet update: the same `UID`, `SEQUENCE` one higher, the organizer and that guest alone, and the words "has made the guest list private. Nothing else has changed.", so their calendars drop the others; an edit that also moves or renames the meeting sends only that update, already private.
- Turning it off sends nothing; the guest page names everybody at once, and the next email about the meeting does.
- Inviting somebody new does not send the guests already invited an update; the Guests section says so.

**A guest's answer is sent to nobody else** (item 3 of the owner's decisions):

- When a guest's `REPLY` is recorded, TeamUp does not send an updated `REQUEST` to the other participants; the answer rides on the next message that goes anyway (an invitation to somebody new, a change, a cancellation), whose `ATTENDEE` lines carry every answer known then.
- Reasons: RFC 5546 section 2.1.4 increments `SEQUENCE` only for significant changes (`DTSTART`, `DTEND`, `DURATION`, `DUE`, `RRULE`, `RDATE`, `EXDATE`, `STATUS`), never on a `REPLY`, and section 3.2.2.2 makes an `ATTENDEE`-status update from the organizer optional; https://www.rfc-editor.org/rfc/rfc5546.
- Every such update is a new email in every other guest's inbox, so one per answer would mail everybody once for each guest; real organizers do not: Google Calendar emails only the organizer when a guest responds (https://support.google.com/calendar/answer/16713792), and Microsoft 365 shows responses only to attendees in the same tenant, never to external ones (https://support.microsoft.com/office/attendees-can-see-others-responses-to-a-meeting-invitation-f51437e5-352c-4223-b7d8-7020cd71f3c8).
- So outside guests see the others' answers as of the last message they were sent, which is what Google and Outlook guests from outside see too.

Decisions for the owner (made here, the owner can change them):

1. Members are listed as `NEEDS-ACTION` (awaiting), because TeamUp has no accept or decline for members; `ACCEPTED` would read better on a guest's calendar but would claim an answer nobody gave.
2. Hide guest list hides the members' names from guests too, in the email's words and on the guest page, not only the other guests, as Google's "See guest list" does (https://support.google.com/calendar/answer/13839531) and Outlook's "Hide attendee list".
3. With the list shown, the guest page is as before (members by name, guests counted); it does not list the other guests' addresses.
4. Replaced on 28 December by the coordinator ("A new time asks again" above): a new time now clears the answers. It was: the answer is kept and the guest's calendar decides.
5. Replaced on 28 December by the coordinator: turning Hide guest list on now sends the guests already invited a quiet update. Inviting a new guest still sends the others nothing.
6. An organizer with no address safe to show (they had a mailbox, and mailboxes were turned off) is still named by their TeamUp email, as an invitation needs an `ORGANIZER` to answer to and it is then where they sign in; a member in that case is left out of the calendar part.
7. An occurrence's own answer is not kept (decided with item 4 of the review): a guest's calendar may hold one, but TeamUp shows the series' answer and asks again for an occurrence moved on its own.

---

## 8. Audited access and leavers (stage 8)

### Design

Migration `0093_mail_access`:

```sql
CREATE TABLE mail_access_sessions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    actor_id      UUID NOT NULL REFERENCES users(id),
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id),
    reason        TEXT NOT NULL CHECK (length(reason) >= 10),
    started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ends_at       TIMESTAMPTZ NOT NULL
);

-- Audit rows about mail access can be added, never changed or deleted.
CREATE FUNCTION mail_audit_append_only() RETURNS trigger AS $$
BEGIN
    IF OLD.resource_type = 'mail_access' THEN
        RAISE EXCEPTION 'mail access audit rows cannot be changed or deleted';
    END IF;
    RETURN OLD;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER mail_audit_append_only BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION mail_audit_append_only();

ALTER TABLE mailboxes ADD COLUMN leaver_mode VARCHAR(10) CHECK (leaver_mode IN ('forward', 'keep', 'close'));
ALTER TABLE mailboxes ADD COLUMN leaver_receiver UUID REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE mailboxes ADD COLUMN leaver_forward_until TIMESTAMPTZ;

```

`PermMailAccess = "mail.access"`: "Read somebody else's mail", "Open another person's mailbox read-only, for a legal hold or an investigation. Every opening is recorded and cannot be deleted."
**Decided here (owner can change):** it is not given to the admin role by the migration, only to whoever the owner ticks it for, because it is the most sensitive power in TeamUp; the owner role already has `*`.

Audited access:

- Organization, Mail, "Read a mailbox" (shown to `mail.access`): pick the person, type a reason (at least 10 characters), choose how long (1 hour to 7 days), confirm "Opening Asha Patel's mail is recorded permanently with your reason. Asha is not told.".
- That makes an access session and an audit row `mail_access.opened` (actor, mailbox, reason, until).
- During the session the mailbox shows in the actor's Mail as "Asha Patel (read-only)" with a red band "You are reading Asha Patel's mail. This is recorded."; every conversation opened writes `mail_access.read` with its subject and id; every attachment downloaded writes `mail_access.downloaded`.
- Read-only: no sending, moving, flagging or deleting; opening does not mark anything read (`peek`).
- Spam is not shown.
- The audit list on the same screen shows every access session and what was read, newest first, to `mail.access` holders and the owner.
- Nothing tells the person.
- Because those rows cannot be deleted, deleting an organization that has any fails in the database; closing such an organization is a job for the server's operator, done deliberately.

Leavers:

- The deactivate dialog gains, for a person with a mailbox, "Their mail", with three choices:
  - "Forward new mail to <manager> for 30 days, with an automatic reply, then keep it read-only for them" (the default, with the manager found as for Drive's hand-over);
  - "Keep receiving, read-only for <person>" (no forward, no automatic reply);
  - "Stop receiving" (new mail is refused with "This address is no longer in use.").
- Forward: a Sieve script on the account (S-12, including the `managed` vacation) redirects a copy of each new message to the receiver's main address and sends the automatic reply "Asha Patel no longer works at Cognecto. Your message has been passed to Ravi Kumar." once per sender; after 30 days a sweep removes the script, sets mode `keep`, and the mailbox stays read-only for the receiver.
- Read-only for the receiver: the mailbox appears in their Mail as "Asha Patel (left)" like a shared inbox with a `read` grant; this is not audited access (the administrator chose it at deactivation, which is audited as `mail.leaver_mode`).
- The address stays reserved in every case; the mailbox counts in the organization's total, not against the receiver.
  **Decided here (owner can change):** the receiver does not pay for the leaver's mail, unlike Drive files, because the mail is not moved into the receiver's mailbox and cannot be trimmed by them.

Settled while building (26 December 2026; the coordinator's decisions the same day):

- The routes and shapes are in `internal/webmail/API-stage8.md`: `/api/mail/access` (open, end, people, the log in two shapes), the boxes of kind `access` and `left`, the handover's `mail`, and `DELETE /api/users/:id?mail=&mailTo=`.
- The append-only trigger returns `NEW` for an `UPDATE` and `OLD` for a `DELETE` of any other row: the spec's `RETURN OLD` for both would have silently turned every `UPDATE` of any other audit row into a no-op. `TestOtherAuditRowsUnaffected` checks an update really takes effect.
- Audited access goes through `mailbox.Open` like every other reader: an active `mail_access_sessions` row (by the service's clock, so tests can move it) opens the mailbox as kind `access`; anything but reading (`PurposeRead`) is refused there with 403. Two purposes were added to tell the writes apart: `PurposeChange` (flags, moves, restore, Mark handled), which a read grant and a leaver's receiver keep, and `PurposeCopy` (Make a task, Share to chat, Save to Drive).
- Make a task, Share to chat and Save to Drive are refused during audited access rather than audited, as each would carry a copy of the mail outside the record; downloading the raw message is allowed and audited like an attachment (its `.eml` name is the `attachment`). A search is recorded too, as `mail_access.searched` with the query: what was looked for says as much as what was read. A task's "From a mail" line does not open the mail for the actor.
- Every `mail_access` row names the session as its `resource_id`, so the audit list groups what was done by opening; the opening's new value also carries the person's `userId`. Ending a session early is `POST /api/mail/access/:id/end`, audited as `mail_access.ended`.
- A mailbox reached two ways (a leaver's receiver who also opens it for audited access) is reached the unaudited way.
- During audited access the Archive folder is never made (the folders are read as the engine has them), so the session changes nothing in the account.
- Nothing in the app deletes an organization, and nothing deletes a person for good (deactivation is a soft delete); should a route ever hit the trigger, `httpx.Error` answers 409 with "This holds a permanent record of reading somebody's mail, which cannot be changed or deleted. Ask the server's operator." rather than 500.
- The forward is one Sieve script of the account (`teamup-leaver`): `redirect :copy` to the receiver's main address and `vacation :days 30` with the subject "<name> no longer works at <organization>", both skipped for spam (see "Found while building stage 8"). It replaces the leaver's own out-of-office while it runs; under keep and close their own out-of-office is turned off, so a leaver never answers "back on Monday".
- A leaver's account has no per-person limit in the engine any more (`maxDiskQuota` removed), since what it stores counts against nobody; otherwise the old limit would refuse their mail once it filled.
- The default (no `?mail`) forwards to the receiver when they have a mailbox, and otherwise keeps, so a deactivation through an old screen or for a person whose manager has no mailbox never fails; an explicit `mail=forward` to somebody without one is refused. `DeactivateUser` without the members screen (no actor) keeps the mailbox receiving, read by nobody, as before stage 8.
- The second choice reads "Keep receiving, read-only for <receiver>": the mailbox is read-only for the receiver, the leaver cannot sign in.
- Closing adds the leaver's live addresses to the RCPT script that refuses retired team addresses; releasing such an address stops the refusal (Release now always tells the engine).
- The receiver's live updates and notifications for a leaver's mailbox are not wired: they see new mail in "(left)" when they open it.

Changed after review (26 December 2026; the owner's decisions the same day, and the review's fixes):

- **Owner's decision: a receiver's reading is recorded.** The receiver keeps read-only access to a leaver's mailbox, as above, but every page they list, every search page, every conversation they open and every download goes into the same permanent, append-only trail as audited access (`resource_type` `mail_access`, the receiver as actor, the leaver's mailbox as `resource_id`, `"left": true` in the value), without the red band. This replaces "this is not audited access" above. The coordinator added: what the receiver changes there (marks, moves, putting back) is recorded as `mail_access.changed`, and what they copy out (a task, a chat card, Save to Drive) as `mail_access.copied`. The log on Organization, Mail shows these as "<receiver> read <leaver>'s mail (left)".
- **Owner's decision: the owner's mailbox is never opened through audited access**, by anyone: `POST /api/mail/access` for the owner answers 403 "The owner's mailbox cannot be opened this way.", the people offered leave the owner out, and a session somehow on it does not open it.
- Every page listed during audited access is recorded as `mail_access.listed` (folder, cursor, the conversations and their subjects), and every page of a search as `mail_access.searched` (query, folder, cursor, what it showed), whatever cursor the client sends; the same page shown again to the same person within 10 minutes (a reload) adds no row. Snippets stay in the list, as the auditor needs them to choose, and the record makes them visible.
- mail.access is read again on every request that opens a mailbox (from the session, whose permissions are read from the roles on every request). Somebody who no longer holds it has every running session of theirs ended at once, recorded as `mail_access.ended` with the reason "permission removed". The owner and every holder of mail.access may end anybody's session (`mail_access.ended` records who ended it and whose session it was); the screens offer End now on the red band and on the log.
- A conversation read again by the same person within 10 minutes (in the same session, or the same leaver's mailbox) adds no row; the pictures a message carries (`cid:`) are counted with the read, not recorded as downloads; pictures from outside never load during audited access (they would tell the sender), and the screens do not offer them; the screens do not reload a recorded mailbox by themselves.
- The audit list reads only the audit rows (which cannot change), not `mail_access_sessions`; it shows the newest 50 entries, each with its newest 100 actions and how many more there are. A session row cannot be changed after it is made except to end it sooner (a trigger refuses the rest).
- When the receiver of a leaver's mail leaves too, every mailbox left to them goes on to whoever receives theirs: forward keeps the days it has left (or becomes keep when the new receiver has no mailbox), keep stays keep; with nobody to receive (they stop receiving), those mailboxes are kept, read by nobody. Each move is recorded as `mail.leaver_mode` with `passedOnFrom`.
- The deactivate dialog offers forward only for a receiver with a mailbox; for anybody else it shows, and sends, keep, and says why.
- A mailbox opened for audited access or left to the person is not their own: with none of their own they still have no contacts and no mail settings, and its correspondents are never offered as contacts.
- "Manage mail" is in the Mail area of the Roles screen, next to "Read somebody else's mail".

### Acceptance criteria

Backend (`internal/mailbox`, `internal/org`, `internal/audit`):

- ML-1 Without `mail.access`, opening another person's mailbox answers 403, including for a holder of `mail.manage`.
- ML-2 Opening needs a reason of at least 10 characters and writes `mail_access.opened`; reading a conversation writes `mail_access.read`; downloading writes `mail_access.downloaded`.
- ML-3 `UPDATE` and `DELETE` of a `mail_access` audit row fail in the database, even as the table's owner role; other audit rows are unaffected.
- ML-4 During a session nothing is marked read, sending and moving answer 403, and Junk is not listed.
- ML-5 After the session ends the mailbox answers 404 to the actor.
- ML-6 Deactivating with the default forwards a new message to the manager, sends the leaver's automatic reply once per sender, and the manager can read the mailbox read-only.
- ML-7 After 30 days (time moved in the test) forwarding and the automatic reply stop and the manager can still read.
- ML-8 "Stop receiving" makes Stalwart refuse new mail to the address with the sentence; the address stays reserved.
- ML-9 The leaver's mail counts in the organization's total and not in the receiver's usage.
- ML-10 Migration 0093 gives `mail.access` to no admin role.

UI (`meetings.y-mail-access.spec.ts`):

- ML-11 A holder of `mail.access` opens a mailbox with a reason, sees the red band, and the audit list shows the opening and each conversation read; phone and dark screenshots.
- ML-12 The deactivate dialog shows "Their mail" with the manager chosen; confirming the default makes the mailbox appear for the manager as "(left)".

---

## 9. Signing in with the work address (stage 9)

Owner decisions of 27 December 2026: with mailboxes on, a person who has a mailbox of their own signs in with their work address, and their personal email is only where password reset links go.

### Design

Who signs in with what:

- A person's **sign-in address** is the main address of their own active personal mailbox while their organization has mailboxes on, and their `users.email` otherwise.
  It is worked out on every read from TeamUp's mail tables (one SQL expression, `mail.WorkAddressSQL`), never copied, so turning mailboxes on or off, a new main address and a closed mailbox move it at once with nothing to keep in step.
- `users.email` does not change: it is the person's **personal email**, from stage 9 also called their **recovery email**, and it is where the welcome, password reset links, the password-changed message and the notices below go.
  Reset links never go to the work mailbox, so getting back in never depends on TeamUp's own mail server.
- Organizations without mailboxes, people with no personal mailbox of their own (a shared inbox they read is not one), and guests (who have no account) sign in exactly as before.
- Deactivated people cannot sign in with either address; stage 8's leaver behaviour is unchanged.

Signing in:

- The address typed is looked up first as a live main or old address of an active personal mailbox (addresses are kept lower case and unique on the server), then as somebody's `users.email`.
- A person who types their personal email, or an old work address of theirs, with the right password, is refused with 401 "Sign in with asha.patel@example.com." and the address in `signInWith`.
- Every other failure (no such address, a wrong password with either address) answers 401 "invalid credentials" in the same time, as today, so the sentence names the work address only to somebody who already proved they know the password, and an address alone still says nothing about whether an account exists.
- Wrong passwords are counted against the account, whichever of its addresses was typed, as well as against the address typed, so switching addresses does not double the guesses.
- The login and `/api/auth/me` user object gains `signInEmail` and `recoveryEditable`; `email` stays the personal email.
- Forgot password takes either address; the link goes to the personal email, and the reset page names the sign-in address.

Adding a member with mailboxes on:

- The Add member dialog asks for a name and a **personal email**, and shows a **Work address** that `POST /api/mail/new-member-address` proposes from the name with the organization's pattern on the primary domain, numbered past every live or reserved address and past every other person's sign-in email, as the turn-on preview does; the administrator can edit it before saving.
- `POST /api/users` with `workLocalPart` makes the account, the mailbox and the main address in one transaction; a clash answers 409 with "<address> is taken by <name>." under the field, and no account is made.
- The personal email may not be an address on TeamUp Mail (on one of the organization's proved mail domains, or any live or reserved address on the server), because it is the way back in: "Enter their personal email, not an address on TeamUp Mail.".
- The welcome goes to the personal email: the account is ready, sign in with <work address>, and a set-password link (a password reset link that works once for 7 days) instead of the password; the temporary password is still shown once to the administrator, as today, to pass on if the link is missed.

Turning mailboxes on and off, and new addresses:

- Turning mailboxes on switches everybody who gets a mailbox, the owner included, to their work address at once.
  Each is sent a notice at their personal email, "Sign in to <organization> with <work address>", saying the password is the same and reset links still go to the personal email.
- Turning mailboxes off moves everybody back to their personal email, with the notice "Sign in to <organization> with <personal email>".
- A new main address (the administrator's Edit on the people list) moves sign-in to it at once, with the same notice as turning on; the old address keeps delivering, and signing in with it names the new one.
- Each switch writes `user.sign_in_changed` for the person, with the old and new address and the reason (`mailboxes_on`, `mailboxes_off`, `address_changed`), in the transaction of the change.
- Notices are sent after the change has committed, one by one in the background, through TeamUp's own mail as every other message; a notice that fails is logged and changes nothing.

**Decided here (owner can change):** sessions in progress carry on.
A session is bound to the person's id, not to an address, and their password does not change, so nothing a session proves has changed; signing everybody out at once would drop people out of calls and lose unsent work for no security gain, and the notice says what to type next time.
API keys and the MCP server sign in by key, bound to the person, and carry on too; sign-in with Google, Microsoft or another provider is not registered in v1 (see `internal/auth/routes.go`), so there is nothing to move there.

Uniqueness:

- A work address is never another person's sign-in email: the proposal and the turn-on preview number past one, and an edited one is refused as taken by that person.
- A person whose personal email is on the primary domain keeps its local part as their work address when it is free, so an organization that already used the domain elsewhere keeps people's addresses.
  Their work address and personal email are then the same address, and they sign in with it as before.
- A personal email cannot become a work address afterwards: new members' personal emails, and recovery emails, are refused when they are on TeamUp Mail.

The owner can never be locked out:

- Turning mailboxes on is refused, in the preview's list of what is missing, while the owner's personal email is on one of the organization's proved mail domains: "a personal email for the owner outside example.com".
  Their recovery email is then outside TeamUp Mail before anybody depends on it.
- Settings, Profile offers "Change recovery email" to everybody who signs in with a work address, and to the owner while the organization has a proved mail domain (so the owner can meet the rule above before turning on).

Changing the recovery email (there was no way to change an email before stage 9):

- It needs the current password, counted against the same wrong-password limit as signing in.
- The new email may not be on TeamUp Mail, nor another person's email in the organization.
- It takes effect only when the link sent to the new email is opened (`/confirm-email#token=...`, once, for 24 hours, only the newest link works), and the old email is told it changed; nothing else (password, sessions) changes.
- `user.recovery_email_changed` records the old and new email.

Migration `0094_recovery_email_changes`:

```sql
CREATE TABLE recovery_email_changes (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    new_email   VARCHAR(255) NOT NULL,
    token_hash  BYTEA NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

TeamUp's own messages:

- The meeting minutes, the one message TeamUp sends a member about their work, go to the work address of a person who has one, and to `users.email` for everybody else.
- The welcome, reset links, the password-changed message, the sign-in notices and the recovery messages go to the personal email; the guest invitations of stage 7 already use the organizer's own address.

Settled while building (27 December 2026):

- A work address is never anybody's email in any organization on the server, not only the organization's own: otherwise the address would sign in as two people. Refusing one that belongs to another organization says "<address> is taken." without the name.
- Somebody whose personal email equals the work address they get (it was on the domain already) is not switched, not told and not audited: nothing about their sign-in changes. They are the case the owner rule exists for, so for the owner turning on waits.
- The welcome falls back to the welcome of before (with the password) when no set-password link can be made; the members screen still shows the temporary password once, and its CSV names the address they sign in with.
- An API key can reach neither recovery route; both have rate limits (10 changes an hour per person, 60 link openings an hour per address).
- The header and the sidebar show the sign-in address under the person's name.
- Found while building: a failed sign-in showed "missing refresh token", because the page tried to refresh a session first and showed that refusal instead; it now shows "Wrong email or password.".
- The browser tests sign in with the address the refusal names, as a person would, so every mail spec that turns mailboxes on keeps working.

Changed after review (27 December 2026; the owner's decisions the same day, and the review's fixes):

- **Owner's decision: everybody whose email is on TeamUp Mail gives an outside recovery email before turning on**, as the owner does: on one of the organization's proved mail domains, or any live or reserved address on the server. Turning on lists each such person ("a recovery email outside TeamUp Mail for <name>") and is refused until they have one; they change it themselves, or an administrator asks for it with Recovery email on their row under Members, and either way they confirm by the link. They still keep that local part as their work address. This replaces "their work address and personal email are then the same address" above.
- **Owner's decision: a confirmed recovery change ends every other session of that person**; the one the link was opened in, when it is theirs, stays.
- **Owner's decision: the administrator sees who could not be told** where they sign in now: the Mailboxes card lists everybody whose latest notice could not be sent, with the address to tell them.
- No mail address of any kind (a shared inbox, an alias, a team address, a reserved address given away) is ever anybody's email, and nobody's email is ever a live TeamUp Mail address, whatever their organization's mail setting (adding a member, the CSV import, the setup wizard, a recovery change); otherwise one person's reset links would reach another's mailbox, or one address would sign in as two people.
- Asking for a new recovery email tells the old one at once, with the new one masked and a link that stops the change; once it is made, the old one is told again, still masked. Reset links (the welcome's too) die when the recovery email changes, and recovery links die when the password changes or is reset.
- Somebody without a mailbox signs in with their email, so changing it moves their sign-in address, and the screens and messages say so; for 30 days the old one, with the right password, names the new one, as an old work address does, and is nobody's work address meanwhile.
- A locked account answers every sign-in as a wrong password does, in the same time and without counting: counting guesses at a work address against the personal email's own counter would have told a guesser which two belong together. The address typed keeps its own count, as an unknown address does. This changes what a locked person sees: even with the right password, the sign-in page says "Wrong email or password." (the server's "invalid credentials") until the 15 minutes are over, rather than "too many wrong passwords".
- Giving somebody the owner role while mailboxes are on is refused while their email is on TeamUp Mail.
- TeamUp's own messages say "on TeamUp" in every subject and "sign in to TeamUp with" in every notice, and keep each paragraph on one line; the welcome without a link names the sign-in address.

### Acceptance criteria

Backend (`internal/auth`, `internal/mailbox`, `internal/org`, `internal/notetaker`, `internal/apikeys`):

- MI-1 With mailboxes on, the proposal for a new member gives the pattern's address on the primary domain; adding them with an edited local part makes their mailbox with that address; an address taken answers 409 "... is taken by ..." and makes no account.
- MI-2 The welcome of a member added with mailboxes on goes to their personal email, names the work address and carries a set-password link that works once.
- MI-3 A person with a mailbox signs in with their work address; their personal email with the right password answers "Sign in with <work address>."; a wrong password with either, and an unknown address, all answer the same "invalid credentials".
- MI-4 Forgot password with the work address or the personal email sends the link to the personal email only, and the link's check names the work address.
- MI-5 The minutes go to the work address of a person with a mailbox and to the email of a person without one.
- MI-6 Turning on switches everybody given a mailbox, the owner included, to the work address, sends each a notice at the personal email, writes `user.sign_in_changed` for each, and a session from before keeps working.
- MI-7 Turning off moves sign-in back to the personal email with a notice; a new main address moves it to the new one with a notice, and the old address with the right password names the new one.
- MI-8 Without mailboxes, and for a person without a personal mailbox, sign-in and reset are as before; a deactivated person cannot sign in with either address.
- MI-9 A personal email on TeamUp Mail is refused for a new member; a work address equal to another person's email is never proposed and is refused when typed; turning on is refused while the owner's personal email is on a proved mail domain.
- MI-10 Changing the recovery email needs the current password, takes effect only from the link sent to the new email, tells the old email, refuses an address on TeamUp Mail and another person's email, and is audited.
- MI-11 Only a person who signs in with a work address, or the owner of an organization with a proved mail domain, may change their recovery email.
- MI-12 An API key made before turning on keeps working after it.

UI (`meetings.y-mail-signin.spec.ts`):

- MI-13 With mailboxes on, Add member shows "Personal email" and a "Work address" filled from the name; the member added shows their work address in the list, and the dialog after says where the welcome went and which address they sign in with.
- MI-14 Signing in with the personal email shows "Sign in with <work address>." and "Use <work address>" fills it in, and signing in then works; phone and dark screenshots.
- MI-15 Settings, Profile shows the sign-in address and the recovery email, and "Change recovery email" sends the link; opening the link shows "Recovery email changed".

---

## 10. Bringing mail in and taking it out (stage 10)

Owner's intent (27 December 2026): people coming from another workspace bring their mail into TeamUp, and people leaving take it out; nothing is locked in.
Stage 10 copies old mail from Google (Gmail and Google Workspace), Microsoft 365, any other IMAP server, or a file (.mbox, .eml, a Google Takeout archive) into a TeamUp mailbox, and lets a person download their own mail and an administrator export chosen mailboxes as files.
It is useful alone: an organization that moves its MX to TeamUp no longer leaves its history behind in the old provider, and one that leaves TeamUp takes every message with it.
Status: approved by the owner on 27 December 2026, with all fifteen decisions below settled as recommended; ready-for-agent, with building to start after the open mail work is finished.
Two more decisions were added on 30 December 2026, while slice 10g was built (decisions 16 and 17).

### Facts this section relies on

Read on 27 December 2026 from each vendor's own pages; `G:` stands for `https://support.google.com/`, `K:` for `https://knowledge.workspace.google.com/admin/`, `L:` for `https://learn.microsoft.com/en-us/`.
The builder checks each again before relying on it, as for the Stalwart facts; a fact that turns out wrong changes this section before code is written.

| # | Fact | Source |
| --- | --- | --- |
| E-1 | Since 14 March 2025 every Google Account (Workspace and personal) must use OAuth for IMAP, SMTP and POP; legacy passwords no longer work, "with the exception of app passwords". | K:sync/transition-from-less-secure-apps-to-oauth (updated 2026-12-17) |
| E-2 | An app password needs 2-Step Verification; it is not offered when 2-Step Verification uses only security keys, with Advanced Protection, or on some work accounts (the organization's policy); it is revoked when the account's password changes. | G:accounts/answer/185833 |
| E-3 | `https://mail.google.com/` (any use of IMAP, SMTP or POP) is a restricted scope; an app outside the user's own organization that asks for it needs verification and an annual third-party security assessment (CASA, a Letter of Validation every 12 months). | G:cloud/answer/13464325, G:cloud/answer/13465431, G:cloud/answer/13463816 |
| E-4 | Verification is not needed for an app whose project is owned by the Workspace organization with its consent screen set to Internal, for personal use by the project's creator, or for fewer than 100 users who click through the "unverified app" screen (a lifetime cap of 100 new users that cannot be reset); in Testing status a user's authorization, refresh token included, expires 7 days after consent. | G:cloud/answer/13464323, G:cloud/answer/7454865, G:cloud/answer/15549945 |
| E-5 | Domain-wide delegation lets a super administrator authorize a service account's client ID for chosen scopes, after which the app reaches every user's data "without requiring their consent"; changes can take up to 24 hours. For IMAP over domain-wide delegation Google names the scope `https://www.googleapis.com/auth/gmail.imap_admin`, usable only that way, which shows every label and message. The pages do not say whether delegation in the customer's own project needs verification; it uses no consent screen. | K:apps/control-api-access-with-domain-wide-delegation (updated 2026-12-17), https://developers.google.com/workspace/gmail/imap/xoauth2-protocol |
| E-6 | XOAUTH2 is `base64("user=" USER "\x01auth=Bearer " TOKEN "\x01\x01")` sent as `AUTHENTICATE XOAUTH2 <base64>`; a refused token answers a base64 JSON challenge, then `NO`. Microsoft uses the same format. | https://developers.google.com/workspace/gmail/imap/xoauth2-protocol, L:exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth |
| E-7 | Gmail over IMAP treats labels as folders; system folders carry RFC 6154 attributes (`\All` for "[Gmail]/All Mail", `\Sent`, `\Drafts`, `\Junk`, `\Trash`, `\Flagged`, `\Important`) under a `\Noselect` "[Gmail]" (or "[Google Mail]") parent; `X-GM-EXT-1` adds `X-GM-MSGID` (a message's 64-bit id), `X-GM-THRID` and `X-GM-LABELS` to FETCH. | https://developers.google.com/workspace/gmail/imap/imap-extensions |
| E-8 | Gmail allows 2,500 MB of IMAP download and 500 MB of IMAP upload per account per day, across all of the account's IMAP clients, and the limits may change without notice. Stalwart's own migration docs give the same 2,500 MB a rolling 24 hours for the Gmail API route. | K:gmail/gmail-bandwidth-limits, https://stalw.art/docs/migration/sources/google-workspace/ |
| E-9 | The Gmail API allows 6,000 quota units a minute per user per project; `messages.get` in `raw` format costs 60, so about 100 whole messages a minute per person. | https://developers.google.com/workspace/gmail/api/reference/quota |
| E-10 | Takeout's Gmail download keeps each message's labels in an `X-Gmail-Labels` header; an archive expires in about 7 days and can be downloaded 5 times; archives over the chosen size are split; Workspace administrators can stop users downloading their data. | G:accounts/answer/3024190, G:mail/answer/10016932 |
| E-11 | Basic authentication for IMAP and POP is disabled in every Exchange Online tenant and cannot be turned back on, which also ends app passwords there; SMTP AUTH Basic is still available with a retirement announced. Outlook.com personal accounts lost Basic authentication on 16 September 2024. | L:exchange/clients-and-mobile-in-exchange-online/deprecation-of-basic-authentication-exchange-online (updated 2026-07-16), https://support.microsoft.com/en-us/office/modern-authentication-methods-now-needed-to-continue-syncing-outlook-email-in-non-microsoft-email-apps-c5d65390-9676-4763-b41f-d7986499a90d |
| E-12 | IMAP to Exchange Online with OAuth takes the delegated scope `https://outlook.office.com/IMAP.AccessAsUser.All`, or the application permission `IMAP.AccessAsApp` with tenant admin consent, a service principal registered in Exchange (`New-ServicePrincipal`) and `Add-MailboxPermission ... FullAccess` on every mailbox, with the token scope `https://outlook.office365.com/.default`. | L:exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth (updated 2025-10-17) |
| E-13 | Microsoft Graph returns a message's whole MIME at `GET /users/{id}/messages/{id}/$value`. | L:graph/outlook-get-mime-message (updated 2025-08-06) |
| E-14 | Graph's Outlook limits apply per app and mailbox: 10,000 requests in 10 minutes and 4 at once; a throttled request is answered 429 with `Retry-After`. | L:graph/throttling-limits |
| E-15 | Exchange Online's default largest message is 35 MB sent and 36 MB received, raised by an administrator to at most 150 MB; a user mailbox holds 50 to 100 GB depending on the plan. | L:office365/servicedescriptions/exchange-online-service-description/exchange-online-limits (updated 2026-11-23) |
| E-16 | A single-tenant app registration is used only in its own tenant; publisher verification is "primarily for developers who build multitenant apps"; by default users may consent to apps for permissions that do not need an administrator, and application permissions always need admin consent. | L:entra/identity-platform/publisher-verification-overview (updated 2026-12-05), L:entra/identity/enterprise-apps/configure-user-consent (updated 2026-12-07) |
| E-17 | Stalwart's JMAP limits default to a 50 MB largest upload, 4 requests at once, 10 MB a request and 500 objects a `/set`; a stored message may be 75 MB (`maxMessageSize`) and one attachment 50 MB. From v1.3.2 an upload that declares more than `maxUploadSize` is refused before its body is read. | https://stalw.art/docs/email/jmap/limits/, https://stalw.art/docs/ref/object/jmap/, https://stalw.art/docs/email/mailboxes/limits/, https://github.com/stalwartlabs/stalwart/releases |
| E-18 | User Sieve scripts "run when a message is delivered", once per recipient after the SMTP stages and the spam filter; the docs say nothing about JMAP `Email/import` or IMAP `APPEND` running Sieve, the spam filter or the vacation reply. | https://stalw.art/docs/sieve/ |
| E-19 | Stalwart's migration tool is Vandelay, a separate program (`vandelay migrate`, `serve`, `tui`; AGPL-3.0 or the Enterprise licence; v2.0.3 of 18 December 2026), run by an operator: it discovers a source's accounts, provisions them on Stalwart, copies mail, calendars and contacts into a local archive and writes the archive to the target over JMAP. Its sources include IMAP, Google Workspace (service account with domain-wide delegation, Gmail API or IMAP), Microsoft 365 (Graph with application permissions such as `Mail.Read`), Google Takeout and Maildir. | https://stalw.art/docs/migration/, https://stalw.art/docs/migration/reference/cli/, https://github.com/stalwartlabs/vandelay |
| E-20 | v1.3.0 and v1.3.1 were withdrawn ("Please upgrade to v1.3.2"); v1.3.2 came out on 21 December 2026. | https://github.com/stalwartlabs/stalwart/releases |
| E-21 | RFC 4155's mbox is informational and prescribes no escaping of body lines starting "From "; implementations differ (mboxo, mboxrd). | https://www.rfc-editor.org/rfc/rfc4155 |
| E-22 | imapsync's lessons: it identifies a message by its Message-ID and Received headers by default; rerunning is incremental and makes no duplicates; with Gmail one message with three labels lands in three folders unless cross-folder duplicates are skipped, and "[Gmail]/All Mail" is best read last or alone; Office 365 throttles ("Suggested Backoff Time") and drops the connection after 10 errors; about 340 KB/s per transfer is a fair average, and parallel runs are added one by one while the total rate still rises. | https://imapsync.lamiral.info/, https://imapsync.lamiral.info/FAQ.d/FAQ.Gmail.txt, FAQ.Duplicates.txt, FAQ.Office365.txt, FAQ.Massive.txt |

Not confirmed, and each proven by a stage 10 fact test against the pinned engine (IE-1) before the code depending on it is written:

- that JMAP `Email/import` runs no Sieve script (so no leaver forward, no out-of-office reply, no `teamup-retired` refusal), no spam filter and no webhook `message-ingest` event, and so sends no notification;
- that `Email/import` keeps the `receivedAt` it is given and the keywords, and that one imported message can sit in several folders (`mailboxIds`) at once;
- that `Email/import` answers `overQuota` when the account is full, and that the recovery administrator's uploads are bound by `maxUploadSize`;
- that Google accepts `gmail.imap_admin` from a delegated service account over IMAP and lists "[Gmail]/All Mail" with `X-GM-LABELS` (tried at the first real install, since CI cannot reach Google).

### What it does

- **Bring my mail** (Settings, Mail): a person with a mailbox copies their own old mail in, from Gmail or Google Workspace with an app password, from any other IMAP server with its password, or from a file they upload.
- **Bring mail from Google or Microsoft** (Organization, Mail, for `mail.manage`): an administrator connects the organization's old Google Workspace or Microsoft 365 once, matches people to their old addresses, and copies everybody's mail at once.
- Every import runs in the background on the server, survives restarts and deploys, shows its progress, can be paused by the provider's limits and resumes by itself, can be cancelled, and ends with a report.
- **Catch up** copies only what arrived since, for the days between the copy and the MX change.
- **Download my mail** (Settings, Mail): a person downloads their own mailbox as a zip of one .mbox per folder.
- **Export mailboxes** (Organization, Mail, for `mail.access`): an administrator exports chosen mailboxes, with a reason, recorded in the same permanent trail as audited access; the owner may export every mailbox when the organization leaves TeamUp.
- Calendars and contacts are not copied in stage 10 (see "Not in stage 10").

### Design

#### Who builds the copy: TeamUp, not Vandelay

Stalwart ships a migration tool, Vandelay (E-19), which already reads Google Workspace, Microsoft 365, Takeout and IMAP.
**Owner decision 1 (27 December 2026):** TeamUp writes its own importer in Go and does not run Vandelay, for four reasons.

- Vandelay is an operator's tool for moving a whole server: it discovers and provisions accounts itself, while in TeamUp the tables are the truth for who has which mailbox and Stalwart is told (see "Identity"); two provisioners would fight.
- It is driven from a command line or its own web screen, not by an API an application calls per person, so a person's "Bring my mail" with progress and a report would mean scripting a CLI and parsing its output, across a tool that ships a release every week or two.
- It copies into a local archive first and writes the archive afterwards, which needs as much disk as the mail; the production server has a small disk and keeps everything in the bucket.
- A Go importer is tested in CI against a fake IMAP server and the real engine, like every other stage; Vandelay would be a second program nobody's tests cover.

Vandelay stays the documented fallback for an operator moving a very large organization (hundreds of GB) by hand, outside TeamUp's screens, after making the mailboxes in TeamUp (`docs/DEPLOYMENT.md` gains a short "Very large migrations" note); it writes over JMAP as TeamUp does.

#### Sources

| Source | Who | How TeamUp reads it | What the old side must allow |
| --- | --- | --- | --- |
| Gmail or Google Workspace, app password | the person, for their own mailbox | IMAP to `imap.gmail.com:993` with the address and a 16-character app password | 2-Step Verification on, app passwords not blocked (E-2) |
| Any other IMAP server (Zoho, Yahoo, a hosting company's cPanel mail, an old self-hosted server) | the person, or an administrator who knows the passwords | IMAP over TLS with the address and password (or an app password) | IMAP on, a password that works over IMAP |
| Google Workspace, whole organization | an administrator (`mail.manage`) | IMAP to `imap.gmail.com:993` with XOAUTH2, a token minted for each person from the organization's own service account with domain-wide delegation (E-5, E-6) | a super administrator makes the service account in the organization's own Google Cloud project and authorizes it |
| Microsoft 365, whole organization | an administrator (`mail.manage`) | Microsoft Graph with application permissions (E-13, E-14), a token from the organization's own single-tenant app registration | a Global or Privileged Role Administrator registers the app and grants admin consent |
| A file | the person, for their own mailbox | an upload into the bucket, read from there | none: Google Takeout's archive (E-10), Thunderbird's or Apple Mail's .mbox, a folder of .eml files in a .zip |

Why these and not others:

- **IMAP, not the Gmail API, for Google.** The 2,500 MB a day applies on both routes (E-8), IMAP reads whole messages without the API's 60 units each (E-9), the same IMAP reader serves every other provider, and "[Gmail]/All Mail" with `X-GM-LABELS` gives each message once with all its labels (E-7).
- **Graph, not IMAP, for Microsoft's whole-organization copy.** IMAP with an application permission needs Exchange PowerShell to register a service principal and grant it each mailbox (E-12), which a small organization's administrator rarely has; Graph needs only the Entra admin center, gives the MIME as it is (E-13), and its delta queries give a resumable cursor per folder.
- **No "Sign in with Google" or "Sign in with Microsoft" to bring one's own mail in stage 10.** A Google OAuth client of Cognecto's own asking for `https://mail.google.com/` for anybody's Gmail needs Google's verification and a yearly paid security assessment (E-3); without it, it is limited to 100 people in its whole life and tokens die after 7 days in Testing (E-4).
  A Microsoft equivalent is a multi-tenant app that each customer's administrator must still consent to (E-16).
  The app password, the whole-organization connections and Takeout cover the cases without any of that; a verified sign-in can come later (owner decision 2).
- **No app password for Microsoft 365 or Outlook.com**: they no longer exist for IMAP (E-11); a Microsoft person brings their mail through the organization's connection, or through a file.
- **No PST.**
  Outlook's own export is PST, a proprietary format; reading it means a third-party library (there is an Apache-2.0 Go reader, `github.com/mooijtech/go-pst`, of uncertain upkeep) on untrusted multi-GB files.
  The Microsoft connection reads the same mail directly, so PST waits until somebody needs it (owner decision 13).

The whole-organization connections are the customer's own: their Google Cloud project, their Entra tenant, their key.
So Cognecto, the vendor, verifies nothing with Google or Microsoft for stage 10: an Internal or delegated app inside the customer's own organization is outside Google's verification (E-4, E-5), and a single-tenant app inside its own tenant is outside Microsoft's publisher verification (E-16).
Whether Google demands anything of a delegated service account that asks for `gmail.imap_admin` is not stated on its pages (E-5); the first real install proves it, and the setup guide says what to do if Google refuses.

#### How a message is written

Every source ends in the same writer, in `internal/mailimport`, which calls `internal/mailhost`'s existing `Upload` and `ImportEmail` (stage 7) as the recovery administrator for the target account:

1. Read one message from the source as a stream, refusing it once it passes 50,000,000 bytes (the engine's largest upload, E-17), without holding more than that one message in memory.
   Found while building (29 December 2026, IE-3): the engine does not apply that limit to its recovery administrator, who holds `unlimitedUploads`, so this refusal is TeamUp's own and is the only thing that bounds what an import writes.
2. Work out its key (see "Duplicates"); if the target mailbox already has that key, add any new folders to the existing message (`Email/set` patch of `mailboxIds`) and count it as a duplicate.
3. Otherwise upload it and `Email/import` it with `receivedAt` from the source (IMAP `INTERNALDATE`, Graph `receivedDateTime`, the mbox "From " line, or the `Date` header when nothing else has one), the folders it maps to, and its keywords (`$seen`, `$flagged`, `$answered`, `$draft`), always with `$teamup-imported` (`mailhost.KeywordImported`) besides.
4. Record the key and the engine's email id in `mail_import_keys`, and advance the source cursor, in one transaction after the engine answered.

A crash between 3 and 4 leaves a message written but not recorded.
So the key is first recorded as pending (no email id) before the upload, and on the next pass a pending key is settled by looking among the account's messages with that exact `receivedAt` (an `Email/query` with `after` and `before` one second apart) for one whose `Message-ID` and size match; found, it is recorded, otherwise it is written.
`FindByMessageID` of stage 3 is not used for it, because it reads only the newest messages and imported mail is old.
Imported mail is never delivered: it does not pass the spam filter, Sieve, the leaver forward, the out-of-office reply or the notification path (IE-1 proves it); it threads with the mail already there by its headers, as the engine threads everything.
Imported mail is never vouched for, whatever headers it carries: the engine took it from nobody, so a file could carry a message with no Received header that would otherwise pass as handed in by an account of this server; `$teamup-imported` makes `senderVerified` refuse it, so it never shows a colleague's picture, never counts as inside for notifications and never moves anything on the calendar ("Sender pictures and BIMI").

#### Folders and labels

- Gmail (app password or the organization's connection): TeamUp reads "[Gmail]/All Mail" (found by its `\All` attribute, never by name, since the name is translated) with `X-GM-LABELS` and the flags, so each message is read once.
  - `\Inbox` goes to Inbox; `\Sent` to Sent; `\Draft` to Drafts; a message with none of those goes to Archive, which is how Gmail's "archived" looks.
  - `\Starred` becomes `$flagged`; `\Important` and the category labels (Promotions, Social, Updates, Forums) are dropped.
  - Every user label becomes a folder of the same name under a top folder "Imported from Gmail" (nested by "/"), and the message is in each of them as well, one message in several folders (`mailboxIds`), so labels cost no extra bytes.
  - Spam ("[Gmail]/Spam", `\Junk`) is never imported; Trash (`\Trash`, not in All Mail) only when the person ticks "Also bring Trash" (owner decision 4).
- Microsoft 365: the folders with well-known names map to their roles (inbox, sentitems, drafts, archive, deleteditems when ticked); junkemail is skipped; every other folder becomes a folder of the same name under "Imported from Microsoft".
  `isRead` gives `$seen`, a flag gives `$flagged`.
  Online archive mailboxes are not reachable through Graph's mail routes and are not copied; the report says so when the mailbox has one, and the checklist points at moving archive items back first.
- Other IMAP: folders with RFC 6154 attributes, or the usual names (INBOX, Sent, Sent Items, Drafts, Archive, Trash, Junk, Spam), map to roles; everything else becomes a folder under "Imported from <host>"; IMAP flags map to keywords.
  The same message in two folders (a provider that copies) becomes one message in both, through its key.
- Files: a Takeout .mbox maps `X-Gmail-Labels` as Gmail's IMAP labels above (Inbox, Sent, Drafts, Archived, Starred, Opened and Unread for read state; Spam skipped; Trash when ticked), and the `X-Gmail-Labels` and `X-GM-THRID` headers are taken off before writing so the message matches what IMAP would have brought; any other .mbox becomes one folder named after the file under "Imported files", every message read (an mbox keeps no reliable flags); a .zip of .eml files becomes folders as its directories are named; a .zip made by TeamUp's own export (it carries `manifest.json`, see Export) is read with its manifest, every part of it when it is split, so folders, flags and dates come back exactly.
  Both of Gmail's sources go through one mapping of labels to folders (`internal/mailimport/gmaillabels.go`, slice 10g): each sorts its own names of Gmail's labels (`\Inbox` over IMAP, `Inbox` in Takeout) and the same labels give the same folders, tested side by side.
  In a file too, Junk and Spam are never brought and Trash only when ticked (owner decision 4): by each message's folders in a manifest, and by the names of the .mbox files and directories (the usual names, as for other IMAP) in a .zip without one.
- Folders TeamUp makes are ordinary mailboxes of the account, so mail apps see them at once over IMAP.
  TeamUp's own screens list only the six standard folders in v1 (stage 3); stage 10 adds an "Other folders" group under them, listing every other folder of the account by name with its counts, read and moved out of like Archive, and not made, renamed or deleted in TeamUp (owner decision 3).

#### Duplicates

- The key of a message is SHA-256 of its `Message-ID` (trimmed, without angle brackets, lower case), a zero byte and its `Date` header as written, when it has a `Message-ID`; otherwise SHA-256 of the whole message after the header block, with the `X-Gmail-*` and `X-GM-*` headers removed.
  Message-ID alone is not enough (some senders reuse one, as imapsync found, E-22), and the bytes alone are not enough (Takeout adds headers IMAP does not, E-10).
- Keys are kept per target mailbox in `mail_import_keys` for as long as the mailbox exists, so importing the same source twice, Takeout and then IMAP, or a catch-up, adds nothing twice.
- Only the hash and the engine's id are kept, never the Message-ID itself, so TeamUp still keeps no copy of mail (ADR 0005): the key cannot be read back into an address or a subject.
- Mail that reached TeamUp normally and is also in the old account (somebody copied, or mail arrived in both during the MX change) is caught too: before the copy starts, the writer adds the keys of the mailbox's existing messages, read from the engine (`messageId` and the `Date` header only).

#### Running in the background

- An import is a row in `mail_imports` with its state, its counts and a cursor per source folder in `mail_import_folders` (IMAP `UIDVALIDITY` and the highest UID written; Graph's delta link; a file's byte offset or zip entry).
- A worker in the Go server, started next to the outbox worker, takes one import at a time with a lease (`lease_until`, renewed every 30 seconds), so a restart or a deploy stops it mid-message and the next start picks it up at its cursor; no message is lost and none is written twice (see the writer).
- At most 2 imports run at once on the server, with one connection each, because the production server has 2 vCPUs and calls come first; the setting is the server's `TEAMUP_MAIL_IMPORT_WORKERS`.
  A deploy during an import is safe (it resumes), so imports never hold up the deploy window.
- An IMAP `UIDVALIDITY` that changes means the old cursor is worthless: that folder is read again from the start, and the keys keep it from duplicating.
- Provider limits pause rather than fail:
  - Gmail: an import stops reading from one Google account at 2,400 MB in a rolling 24 hours (under the 2,500 MB, E-8, leaving room for the person's own phone), shows "Paused by Google's daily limit, continues at 14:05", and resumes then; Gmail's own "bandwidth exceeded" answer also pauses it for 24 hours.
  - Gmail gives that answer at sign-in too, once the person's own devices used the limit up; it pauses the import the same way and is never shown as a refused app password, which only Google's `[AUTHENTICATIONFAILED]` (or an account that still needs an app password) is.
    Any other refusal at sign-in, such as too many connections at once, is tried again with the backoff.
  - The window is kept per Google account, so dots, a `+tag` and googlemail.com in a Gmail address name the same account.
  - Every start signs in to the old server, so the start screen, counting included, allows 10 sign-ins an hour per person and 10 per old address, and each count that signs in is audited as `mail.import_counted`.
  - Microsoft: 4 requests at once at most per mailbox (E-14); a 429 waits for `Retry-After`, and ten throttled answers in a row pause the import for an hour.
  - Other IMAP: a dropped connection retries with backoff (30 seconds doubling to 30 minutes); 20 failures in a row with no message written in between fail the import with the last error, and Resume tries again.
  - Other IMAP: a server that goes silent for 5 minutes, in either direction, counts as a dropped connection (every read and write carries that deadline, so a slow copy that keeps moving is not cut short); the lease is not renewed past it.
- A wrong password or a revoked token fails the import at once with "Google refused the app password; make a new one and Resume." and keeps its cursor; the person or administrator types a new one and presses Resume.
- Cancel stops the worker at the next message; what was written stays, and the report says so (deleting imported mail is the person's to do, with the "Imported from" folders making it easy).
- The person whose mailbox it is gets a TeamUp notification when an import into their mailbox finishes or needs them, whoever started it.

#### Size, quota and the oversized

- Before an IMAP or Graph import starts, TeamUp counts the messages, and over IMAP their sizes, in the folders it will read (IMAP `RFC822.SIZE`; Graph gives each folder's `totalItemCount` but no message sizes, so a Microsoft estimate is a count only), and shows "About 4,210 messages, 3.1 GB; Asha has 6.4 GB free." to whoever starts it.
  A file shows its own size.
- Imported mail counts against the person's quota like any mail (ADR 0004, "Mail and the quota"); when the estimate is larger than what is free, the start screen says so and offers to go on (it stops when full) or, to an administrator, a link to raise the quota.
- When the engine refuses a message because the mailbox is full, the import pauses as "Stopped: Asha's storage is full" with what is left, and Resume carries on once there is room.
- A message over 50,000,000 bytes is not written; the report lists it (folder, date, size and the first 80 characters of its subject) so the person can save its attachments from the old account by hand (owner decision 6).
  The engine's largest upload is not raised for imports, because the same limit guards every upload of the composer too.
- A message the engine refuses as malformed is listed the same way and the import goes on.

#### The report

- At the end: messages found, written, already there (duplicates), skipped as too large, skipped as unreadable, and per folder the same counts, with the time taken.
- The list of problem messages (subject's first 80 characters, date, size, folder, reason) is shown only to the mailbox's own person, never to the administrator who started a bulk import, who sees counts only; it is deleted 30 days after the import ends.
  That list is the one place stage 10 keeps words from people's mail, so it is short, theirs only, and dated.

#### Catch up and the move

- **Catch up** on a finished import reads each source folder again from its cursor, with the same credentials, and writes what is new; it is offered for 30 days after the import ends, after which the stored credentials are deleted (see Security).
- The coming checklist on the admin screen (Organization, Mail, "Moving to TeamUp Mail"), each step with a live check where TeamUp can make one:
  1. Make everybody's mailbox in TeamUp and check every DNS row but MX is green (stages 1 and 2).
  2. Keep the old provider's subscription running for the whole move and a month after; nothing in the old account is deleted by TeamUp.
  3. Connect the old Google Workspace or Microsoft 365 (or tell each person to use Bring my mail), match people to their old addresses, and start the copy; for a large Gmail mailbox, a Takeout file first and IMAP after is faster than IMAP alone (Takeout is not bound by the daily 2,500 MB).
  4. When every copy says Done (or "Done with problems"), lower the MX record's TTL a day before the switch.
  5. Switch MX to the mail host name; mail starts arriving in TeamUp within the old TTL.
  6. Press **Catch up all** after the old TTL has passed (TeamUp suggests 24 hours after the switch), to bring what arrived at the old provider during the copy and the switch; the keys keep the overlap from doubling.
  7. Ask people to change their phones and mail apps to TeamUp (app passwords, stage 2).
  8. After a month, cancel the old subscription; the connection's secret is removed from TeamUp (Organization, Mail, "Remove connection"), and the setup guide says how to delete the service account or app registration on the old side.
- The leaving checklist (Organization, Mail, "Leaving TeamUp Mail", shown to the owner):
  1. Set up mailboxes at the new provider and make the move there as their guide says; keep TeamUp Mail on through it.
  2. Export every mailbox (below), or let the new provider copy over IMAP: each person can make an app password for the new provider's importer, since TeamUp's IMAP is standard (stage 2).
  3. Lower the TTL, switch MX away, wait the old TTL plus a day, then export again (or let the new provider catch up), so mail that arrived during the switch goes too.
  4. Turn mailboxes off only after the new provider has everything; turning off is refused while mailboxes hold mail (stage 2), and the owner deletes mail deliberately.

#### Export

- **Format: a .zip holding one .mbox per folder, plus `manifest.json`.**
  - .mbox is what Thunderbird, Apple Mail, Google Takeout and Stalwart's own Vandelay read and write, so a person can open their mail anywhere without TeamUp, and an administrator can hand one file per folder to a lawyer.
  - A zip of .eml files (one per message) was weighed and not chosen: a mailbox of 50,000 messages becomes 50,000 files, which some tools import slowly or not at all, and folder structure survives only as directory names.
  - Each message is written unchanged after its "From " line (mboxrd quoting, E-21: a body line that begins with any number of ">" and then "From " gets one more ">"), so its bytes, DKIM signatures included, are as received.
  - Flags and dates, which .mbox cannot hold reliably, go into `manifest.json`: for each message its file and offset (of its first copy), its `Message-ID`, `receivedAt` and keywords, and every folder it is in; a message in several folders is written in each folder's .mbox, and the manifest says they are one.
  - The manifest is `{"version": 1, "mailbox": "<address>", "exportedAt", "messages": [{"file", "offset", "messageId", "receivedAt", "keywords", "folders"}]}`; the download is named `<address>-mail-<date>.zip`.
  - A manifest is at most 64 MiB, about 400,000 messages, the same cap the importer reads with (owner decision of 30 December 2026).
    A manifest that would pass it is split by whole messages into `manifest.json`, `manifest-2.json`, `manifest-3.json` and on, each within the cap and each a whole manifest of its own messages with `"part"` (its number) and `"parts"` (how many) besides; every message is in exactly one part.
    A manifest in one piece names no parts, as before.
    The importer reads every part, and refuses a split manifest with a part missing, extra or numbered out of place, at most 4 parts and 256 MiB in all (about 1,600,000 messages, past the 1,000,000 a file may hold).
    A mailbox too large for that is still exported whole, since the .mbox files are what a person leaving takes; only bringing it back into TeamUp as one file is refused.
  - The engine's derived keywords (`$hasattachment`, `$hasnoattachment`) are left out, as the engine sets them again; every other keyword is kept.
  - A person keeps one download: asking again deletes the last.
  - A folder is listed by ids before its messages are read, and listed again if it changes meanwhile, so no message is skipped.
  - Folder names keep their nesting as `Archive/2024.mbox`, with characters that are not safe in file names replaced.
- **Download my mail** (Settings, Mail): the person's own mailbox, all folders but Spam, or chosen folders; never a shared inbox or a leaver's mailbox they read (those are the organization's, exported by an administrator).
  Recorded as `mail.exported` (an ordinary audit row: it is their own mail).
- **Export mailboxes** (Organization, Mail): needs `mail.access`, the most sensitive power in TeamUp, because an export is reading every message at once and carrying it away; `mail.manage` is not enough (owner decision 8).
  - Pick the people (or shared inboxes, or leavers' mailboxes), type a reason of at least 10 characters, confirm "Exporting Asha Patel's mail is recorded permanently with your reason. Asha is not told." (owner decision 9).
  - Spam is left out; Trash is included (a legal hold wants what was deleted and not yet emptied).
  - Recorded in the stage 8 trail, which nobody can change or delete: `mail_access.exported` when asked (actor, one row for each mailbox, reason), `mail_access.export_downloaded` on every download and `mail_access.export_deleted` when somebody removes the file, `resource_type` `mail_access`.
  - The owner's mailbox is never exported by anybody else, as it is never opened through audited access (stage 8 owner decision).
  - **Everything, to leave TeamUp**: the owner alone may export every mailbox of the organization in one go, with a reason, recorded as above for each mailbox.
- **Delivery**: the export is built in the background by the same worker (one export at a time on the server), streamed straight into the bucket under `mail-exports/<org id>/<export id>.zip` with a multipart upload, never on the server's disk.
  - When it is ready the requester gets a notification and a Download button on the screen they asked from; the download is a short-lived presigned link handed out per press after sign-in, only to the requester, and each press is recorded.
  - It is not put in Drive, because a Drive file can be shared, moved and copied out of the record, and it would count against somebody's quota.
  - The file is deleted 7 days after it is ready, or at once with Delete; the row stays with its size and dates (owner decision 10).
  - The bucket key is under a prefix the generic `/api/files/*` routes refuse, as `mail/` is.

#### What the organization's administrator sets up (not Cognecto)

Shown as a step-by-step guide on the connection screen, with a Test button that tries one person's mailbox and says what is wrong in words.

Google Workspace (a super administrator):

1. In the Google Cloud console, make a project owned by the organization, and in it a service account; make a JSON key for it.
   An organization made after 2024 may have the policy that refuses service account keys on by default; the guide says how to allow it for this one project.
2. In the Google Admin console, Security, Access and data control, API controls, Manage domain-wide delegation: add the service account's client ID with the scope `https://www.googleapis.com/auth/gmail.imap_admin`; it can take up to 24 hours to take effect (E-5).
3. Check IMAP is allowed for the users (Apps, Google Workspace, Gmail, End user access).
4. Upload the JSON key to TeamUp and give the administrator's address the delegation should act through for the test.

Microsoft 365 (a Global or Privileged Role Administrator):

1. In the Entra admin center, App registrations, New registration, "Accounts in this organizational directory only", no redirect URI.
2. API permissions: Microsoft Graph, Application permissions, `Mail.Read` only (TeamUp matches people by address, so it never lists the directory); remove `User.Read`; Grant admin consent.
3. Certificates and secrets: a client secret (up to two years); copy the tenant id, the application id and the secret into TeamUp.
4. Optional, recommended: limit the app to the mailboxes being moved with an application access policy or Exchange's RBAC for Applications, so the secret cannot read anybody else's mail; the guide gives the two commands.

A person with an app password needs nothing from anybody: Google Account, Security, 2-Step Verification on, App passwords, make one named "TeamUp".

### Data model

Stage 10's tables, below as one script, were built as five migrations after 0094 (stage 9), 0095 (sender pictures and BIMI) and 0096 (hide guest list): `0097_mail_import`, `0098_mail_import_gmail_window`, `0099_mail_import_connections`, `0100_mail_export` and `0101_mail_import_state_changed` (numbers as renumbered on 1 January 2027; see "Stages"):

```sql
CREATE TABLE mail_import_connections (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    provider      VARCHAR(20) NOT NULL CHECK (provider IN ('google_workspace', 'microsoft_365')),
    label         VARCHAR(100) NOT NULL,
    secret        BYTEA NOT NULL,           -- secretbox: the JSON key, or tenant, client id and secret
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    checked_at    TIMESTAMPTZ,
    check_error   TEXT
);

CREATE TABLE mail_imports (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id      UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    started_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    source          VARCHAR(20) NOT NULL CHECK (source IN ('gmail_password', 'imap', 'google_workspace', 'microsoft_365', 'file')),
    connection_id   UUID REFERENCES mail_import_connections(id) ON DELETE SET NULL,
    source_address  VARCHAR(255),           -- the old address; never typed by the person for a connection
    imap_host       VARCHAR(255),
    imap_port       INT,
    secret          BYTEA,                  -- secretbox: the password; NULL once deleted
    upload_key      TEXT,                   -- the staged file in the bucket; NULL once deleted
    options         JSONB NOT NULL DEFAULT '{}',   -- {"trash": false, "markRead": false}
    state           VARCHAR(20) NOT NULL DEFAULT 'queued'
                    CHECK (state IN ('queued', 'running', 'paused', 'needs_you', 'done', 'cancelled', 'failed')),
    state_reason    TEXT,                   -- the sentence shown
    resume_at       TIMESTAMPTZ,
    lease_until     TIMESTAMPTZ,
    estimate_count  INT,
    estimate_bytes  BIGINT,
    found           INT NOT NULL DEFAULT 0,
    written         INT NOT NULL DEFAULT 0,
    duplicates      INT NOT NULL DEFAULT 0,
    too_large       INT NOT NULL DEFAULT 0,
    unreadable      INT NOT NULL DEFAULT 0,
    bytes_written   BIGINT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at     TIMESTAMPTZ,
    catch_up_until  TIMESTAMPTZ
);
CREATE INDEX mail_imports_work ON mail_imports (state, resume_at) WHERE state IN ('queued', 'running', 'paused');
-- Migration 0101 (slice 10g): when the state last changed, for the sweep of
-- the passwords of failed and stuck imports (owner decision of 30 December 2026).
ALTER TABLE mail_imports ADD COLUMN state_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

CREATE TABLE mail_import_folders (
    import_id     UUID NOT NULL REFERENCES mail_imports(id) ON DELETE CASCADE,
    source_name   TEXT NOT NULL,
    target_ids    TEXT[] NOT NULL,          -- the engine's mailbox ids it maps to
    validity      BIGINT,                   -- IMAP UIDVALIDITY
    last_uid      BIGINT,
    delta_link    TEXT,                     -- Graph
    file_offset   BIGINT,                   -- an mbox, or the zip entry index
    found         INT NOT NULL DEFAULT 0,
    written       INT NOT NULL DEFAULT 0,
    PRIMARY KEY (import_id, source_name)
);

CREATE TABLE mail_import_keys (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    key           BYTEA NOT NULL,           -- SHA-256, see "Duplicates"
    email_id      TEXT,                     -- NULL while pending, see "How a message is written"
    PRIMARY KEY (mailbox_id, key)
);

CREATE TABLE mail_import_problems (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    import_id     UUID NOT NULL REFERENCES mail_imports(id) ON DELETE CASCADE,
    reason        VARCHAR(20) NOT NULL CHECK (reason IN ('too_large', 'unreadable', 'refused')),
    folder        TEXT NOT NULL,
    received_at   TIMESTAMPTZ,
    size          BIGINT,
    subject       VARCHAR(80),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE mail_exports (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    requested_by  UUID NOT NULL REFERENCES users(id),
    kind          VARCHAR(10) NOT NULL CHECK (kind IN ('own', 'admin', 'all')),
    mailbox_ids   UUID[] NOT NULL,
    folders       TEXT[],                   -- NULL is every folder but Spam
    reason        TEXT CHECK (kind = 'own' OR length(reason) >= 10),
    state         VARCHAR(10) NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'ready', 'failed', 'deleted')),
    object_key    TEXT,
    size          BIGINT,
    messages      INT,
    lease_until   TIMESTAMPTZ,
    lease_token   UUID,                     -- whose lease it is; only that worker settles the export
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ready_at      TIMESTAMPTZ,
    expires_at    TIMESTAMPTZ
);
```

- A file to import is staged with the existing resumable multipart upload of `internal/files` (PR #172), under a new category `mail_import` kept out of `allowedCategories`, at `mail-import/<org id>/<import id>/<name>`; it counts against nobody, and it is deleted when its import ends or 7 days after upload, whichever is first.
  An upload still going, or finished and not yet taken by an import, is kept the same 7 days, not the 24 hours of other uploads; the import takes it in the same transaction that makes the import's row.
  An import that failed after storage did not answer 20 times in a row keeps its file for Resume until those 7 days; one that failed because the file is not mail deletes it at once.
- `mail_import_keys` and `mail_imports` rows go when the mailbox goes; the problems go 30 days after their import ends, by the daily sweep that also deletes expired exports and stored credentials.
- No mail body, address, subject (except the 80 characters of a problem, as above) or Message-ID is stored by TeamUp, so ADR 0005 holds: the tables are facts about copies, not copies.

### API

All under `/api/mail`, in a new `internal/mailimport` package that uses `internal/mailbox.Open` for every mailbox it writes to or reads from, with a new purpose `PurposeImport` (write mail in: the mailbox's own person, or `mail.manage` for any personal mailbox of the organization; never a shared inbox or a leaver's mailbox in stage 10) and `PurposeExport` (the own person, or an active `mail.access` export).

| Route | Who | What |
| --- | --- | --- |
| `GET /import/connections` | `mail.manage` | the organization's connections, never their secrets |
| `POST /import/connections` | `mail.manage` | `{provider, label, key}` (Google: the JSON key file; Microsoft: `{tenantId, clientId, clientSecret}`); stored encrypted; audited `mail.import_connection_added` |
| `POST /import/connections/:id/test` | `mail.manage` | `{address}`: signs in as that old address and lists its folders and size, or answers the error in words; audited `mail.import_connection_tested` with the old address |
| `DELETE /import/connections/:id` | `mail.manage` | deletes the secret; running imports through it go to `needs_you`; audited |
| `POST /imports` | the person, or `mail.manage` | `{mailboxId, source, ...}`: for `gmail_password` and `imap` the address, host, port and password; for a connection `connectionId` and `sourceAddress` (`mail.manage` only; into the administrator's own mailbox only from one of their own addresses, their sign-in email or an address their mailbox has or had, since reading somebody else's mail needs `mail.access`, owner decision 8); for `file` the finished upload's id; `options`; answers the import with its estimate; 409 while a live import (queued, running, paused or needing somebody) copies the same old address from the same source into the same mailbox |
| `POST /imports/bulk` | `mail.manage` | `{connectionId, people: [{userId, sourceAddress}], options}`: one import per person, all queued in one transaction or none (a person refused queues nobody); the default match is the person's main address, then their old addresses, then their personal email, edited on the screen; nobody is signed in to at the start, so each run counts its old mailbox first, and when that is more than the mailbox has room for the administrator who started it is notified (owner decision 7) |
| `GET /imports` | the person; `mail.manage` sees all | the imports into the caller's mailbox; for `mail.manage` every import of the organization, with counts and state only |
| `GET /imports/:id` | as above | the import, its folders and counts |
| `GET /imports/:id/problems` | the mailbox's own person only | the problem list |
| `POST /imports/:id/cancel`, `/resume`, `/catch-up` | whoever may see it | as named; Resume takes `{password}` when the old one failed, or `{connectionId}` (`mail.manage`, a connection of the same provider) for a copy whose connection was removed |
| `POST /imports/uploads`, `.../parts`, `.../complete` | the person | the resumable upload of a file, as Drive's large uploads |
| `POST /exports` | the person for `own`; `mail.access` for `admin`; the owner for `all` | `{kind, mailboxIds, folders, reason}`; answers the queued export |
| `GET /exports` | the requester | their exports, newest first |
| `GET /exports/:id/download` | the requester | 302 to a presigned link valid for 10 minutes; recorded |
| `DELETE /exports/:id` | the requester, or `mail.access` for an admin export | deletes the file now |

Live progress goes over the existing WebSocket as `mail.import {id, state, found, written}` to the mailbox's person and whoever started it, at most once every 2 seconds; `mail.export {id, state}` to the requester.

### Screens

- **Settings, Mail, "Bring my old mail"** (a person with a mailbox):
  - Three tiles: "Gmail or Google Workspace", "Another mail service (IMAP)", "Upload a file".
  - Gmail: the old address and the app password, with a two-line how-to and a link to Google's app password page; Other: address, server, port (993 filled in), password, with presets for Zoho, Yahoo, Outlook.com (which says "Outlook.com needs your organization's Microsoft connection or a file") and "Other"; File: drop a .mbox, .zip or .eml, with "From Gmail? Google Takeout gives a .zip; upload it as it is." and the upload's own progress bar.
  - "Also bring Trash" and "Mark everything as read" checkboxes, both off.
  - After the estimate: "About 4,210 messages, 3.1 GB. You have 6.4 GB free." and Start.
  - Each import below as a card: source, a progress bar of written over found, the state sentence ("Copying, 1,204 of 4,210", "Paused by Google's daily limit, continues at 14:05", "Needs you: Google refused the app password"), Cancel, Resume, Catch up, and at the end the report with "Show 3 messages not copied".
- **Organization, Mail, "Bring mail from Google or Microsoft"** (`mail.manage`):
  - Connections: add one with the guide above and Test; each shows when it was last checked.
  - "Copy mail for people": a table of the organization's people with mailboxes, each with an old address field filled by the default match and a tick; "Start for 12 people".
  - The bulk progress: one row per person with their state and counts (never subjects), "Resume all" (through the organization's connection of the same provider when a copy's own was removed), "Catch up all", "Cancel all".
  - The coming checklist, as above, with each step's tick or live check.
- **Settings, Mail, "Download my mail"**: folders to include (all but Spam ticked), "Prepare download", then the ready file with its size, Download and Delete, and "Deleted on 3 January".
- **Organization, Mail, "Export mailboxes"** (`mail.access`): people and boxes picker, reason, confirm with the sentence; the list of exports with state, size, Download, Delete; the owner sees "Export every mailbox" and the leaving checklist.
- The mailbox's folder column gains "Other folders" (owner decision 3), collapsed by default on the phone.
- Phone first, as every mail screen; light and dark; nothing scrolls sideways at 375 pixels.

### Security and privacy

- **Credentials**: passwords, app passwords, JSON keys and client secrets are encrypted with `internal/secretbox` before they reach the database, never logged, never sent back to a browser (the screens show "Saved" and the last four characters of an app password only).
  A person's password is deleted when its import is cancelled, when the 30-day catch-up window after Done ends, or 30 days after an import that failed or needs them last changed (owner decision of 30 December 2026); a connection's secret stays until an administrator removes it, and the screen reminds them 30 days after the last import through it ended.
  Once a stuck import's password is deleted, Resume asks for a new one, as after a refused password.
- **Who may read what from the old side**: a connection can read every mailbox of the old organization, so only `mail.manage` uses it, only to write into the TeamUp mailbox it is matched to, and nobody sees the old mail through TeamUp other than in that mailbox (an administrator sees counts only).
  A person can never choose the old address for a connection import; they type their own credentials instead.
  Every bulk import names the old address in its audit row (`mail.import_started`, with `source`, `sourceAddress`, `mailboxId`), so matching Asha to Ravi's old mailbox by mistake is visible and can be cancelled.
- **The person is told** by a TeamUp notification when an administrator starts copying into their mailbox and when it ends; copying in shows them nothing new about anybody.
- **Outbound connections**: a typed IMAP host is dialled through `internal/safedial`, which refuses private and loopback addresses unless `TEAMUP_OUTBOUND_ALLOW` lists them (tests use that), only over TLS (993 implicit, or 143 with STARTTLS required), with the certificate checked against the host name; a self-signed server is refused with words, not trusted.
  Google's and Microsoft's hosts are fixed in code.
- **Untrusted input**: imported messages are shown exactly as received mail is (clean HTML, sandboxed, pictures from outside not loaded); a file is parsed as a stream with limits: 50,000,000 bytes a message, 1,000,000 messages and 50 GB a file, a .zip's entries checked against their declared sizes and a compression ratio of 100 to 1, each entry and all of them together (a zip bomb stops with "This file is not a mail archive TeamUp can read."); a .zip's central directory at most 256 MB and 1,065,536 entries, read from its end record before it is parsed; `manifest.json` at most 64 MiB (about 400,000 messages), and a split manifest at most 4 parts of that size and 256 MiB in all (see Export), each decoded as a stream, with at most 64 folders and 32 keywords a message; at most 10,000 folders a file, their names without control characters, "." or "..";
  a file past 1,000,000 messages stops with "This file holds more than 1,000,000 messages, the most TeamUp reads from one file; split it and upload the parts."; nothing in a file is executed or opened as anything but mail.
- **Viruses**: imported attachments get the same download rules and warnings as every mail attachment; from stage 11, the writer scans each message before it is written, because `Email/import` passes no milter, and an infected one is skipped and listed with reason `infected` (section 11, "Imports"); mail imported before stage 11 is not scanned again (owner decision 5 of 30 December).
- **Imported mail never acts**: no forward, no automatic reply, no calendar intake (stage 7 reads only arrivals), no task or notification per message (IE-1, IE-5).
- **Export of others** is audited access by another name: `mail.access`, a reason, the append-only trail, the owner's mailbox excluded, the file only to the requester, expiring; Make a task and the rest are not involved.
- **Audit rows**: `mail.import_connection_added`, `mail.import_connection_removed`, `mail.import_started`, `mail.import_cancelled`, `mail.import_finished` (counts), `mail.exported` (own) and `mail.export_downloaded` (own, each press of Download), and in the permanent trail `mail_access.exported` and `mail_access.export_downloaded`.

### Limits

| Limit | Default | Why |
| --- | --- | --- |
| Imports running at once on the server | 2 (`TEAMUP_MAIL_IMPORT_WORKERS`) | 2 vCPUs, calls first; more queue, in the order started |
| Connections to one source per import | 1 | Gmail counts every client against one daily limit; Microsoft allows 4 requests at once (E-14), TeamUp uses up to 4 for Graph |
| Gmail download per old account | 2,400 MB per rolling 24 hours | under Google's 2,500 MB (E-8), leaving the person's own devices room |
| One message | 50,000,000 bytes | the engine's largest upload (E-17); over it is listed, not written |
| One uploaded file | 50 GB, 1,000,000 messages | Takeout's largest archive part is 50 GB (E-10) |
| Staged file kept | until its import ends, at most 7 days | it is a copy of mail outside the engine |
| Catch up offered | 30 days after Done | then the stored password is deleted |
| Password of a failed or stuck import | 30 days after the import last changed | owner decision of 30 December 2026 |
| One manifest part | 64 MiB, about 400,000 messages; at most 4 parts, 256 MiB in all | owner decision of 30 December 2026; an export splits a larger manifest |
| Problem list kept | 30 days after the import ends | |
| Exports running at once on the server | 1 | building a zip reads every message |
| One export | no size limit; the bucket's multipart upload takes up to 5 TB | |
| Export file kept | 7 days after ready | owner decision 10 |
| Export downloads | unlimited within the 7 days, each recorded | |

What this means in time, stated on the start screen: Gmail through IMAP moves at most about 2.4 GB a day per person, so a 10 GB Gmail mailbox takes 4 to 5 days unless it comes as a Takeout file first; Microsoft through Graph and other IMAP servers are bound by their own throttles, usually a few GB an hour per mailbox (E-22 suggests about 1.2 GB an hour for one IMAP transfer).

### Not in stage 10

- Calendars and contacts: TeamUp's calendar and the mail contacts are TeamUp's own and have no CalDAV or CardDAV in v1, and copying Google Calendar or Outlook events into TeamUp's calendar is a calendar feature (recurrence, attendees, rooms) with its own spec; it comes later, after this stage, as "Bring your calendar" (owner decision 12).
- Signing in with Google or Microsoft to bring one's own mail (needs Cognecto's verified apps; owner decision 2).
- PST files (owner decision 13).
- Importing into shared inboxes or leavers' mailboxes (a shared inbox's old mail is imported by making it and connecting its old address the same way in a later change, if asked).
- Deleting imported mail as a batch ("undo this import"); the "Imported from" folders make it a few clicks in a mail app.
- Microsoft online archive mailboxes and public folders.

### Acceptance criteria

Backend (`internal/mailimport`, `internal/mailhost`, `internal/mailbox`):

- IE-1 Facts against the pinned engine: `Email/import` runs no Sieve script, no out-of-office reply, no spam filter and no webhook event, keeps `receivedAt` and keywords, and files one message in several folders.
- IE-2 to IE-4 Facts: a full account refuses `Email/import`, an upload over 50,000,000 bytes is refused, and an `Email/query` on an exact `receivedAt` finds a message.
- IE-5 Imported mail sends no notification, moves no unread badge and puts no invitation on a calendar.
- IE-6 An import from another IMAP server copies every folder with roles mapped, flags as keywords and dates as `receivedAt`, the rest under "Imported from <host>".
- IE-7 Gmail's All Mail is read once and its labels become folders holding the same message; archived mail goes to Archive; Starred is flagged; Spam never comes; Trash only when ticked.
- IE-8 Running an import again writes nothing; the same message in two source folders is one message in two folders; mail already in the mailbox counts as a duplicate.
- IE-9 An import stopped mid-way (a restart, a lost lease, a crash between writing and recording) finishes with exact counts and no message twice.
- IE-10 A changed `UIDVALIDITY` reads the folder again without duplicates.
- IE-11 Catch up writes only what is new; after 30 days it is refused and the stored password is gone.
- IE-12 Gmail's daily limit pauses the import with the time it continues, and it continues then.
- IE-13 A refused password stops the import with the sentence, and Resume with a new one continues from where it was.
- IE-14 A message over 50,000,000 bytes, or one the engine refuses, is listed for the person and the rest is copied.
- IE-15 The estimate is shown before the start; a full mailbox pauses the import and Resume continues after the quota is raised.
- IE-16 Cancel stops at the next message, keeps what was written and deletes the password.
- IE-17 A Takeout .mbox, a plain .mbox, a .zip of .eml files and TeamUp's own export are each read as the design says; a zip bomb and an oversized file are refused; the staged file is deleted afterwards.
- IE-18 The Google Workspace connection mints a token for the old address with `gmail.imap_admin` and signs in with XOAUTH2; a refused token stops the import with the sentence.
- IE-19 The Microsoft 365 connection reads folders by well-known name, pages with delta, takes each message's MIME, skips Junk and waits out a 429's `Retry-After`.
- IE-20 A person imports only into their own mailbox; `mail.manage` into any personal mailbox and through a connection; a shared inbox is refused; the problem list is the person's only; secrets are stored encrypted and never answered; every start is audited with the old address.
- IE-21 A typed IMAP host on a private address, one without TLS and one with a certificate that does not match are refused.
- IE-22 Download my mail gives a zip of one .mbox per folder (Spam left out) with every message's bytes unchanged and `manifest.json` holding its folders, keywords and date; only the requester can download it; it is deleted after 7 days.
- IE-23 Exporting another person's mail needs `mail.access` and a reason, writes `mail_access.exported` and `mail_access.export_downloaded` rows that cannot be changed, refuses the owner's mailbox, and only the owner may export every mailbox.
- IE-24 A mailbox exported and imported into another mailbox has the same messages in the same folders with the same flags and dates.

UI (`meetings.y-mail-import.spec.ts`, `meetings.y-mail-export.spec.ts`):

- IE-25 Bring my old mail from another IMAP server shows the estimate, the progress and the report with the messages not copied; phone and dark screenshots.
- IE-26 Uploading a Takeout .zip shows the upload's progress, then the import's, then Done, and the labels are in Other folders.
- IE-27 An administrator adds a connection, tests it, matches people and starts a bulk copy, and sees counts only.
- IE-28 A refused password shows "Needs you" with the sentence, and Resume with a new one carries on.
- IE-29 Download my mail prepares the file, downloads it and deletes it.
- IE-30 An administrator with `mail.access` exports a mailbox with a reason and sees it in the log; without it the card is not shown.
- IE-31 The folder column shows "Other folders" with imported folders, which open and whose mail can be moved to Archive; phone and dark screenshots.

### What the owner must approve or set up

- Nothing with Google or Microsoft for Cognecto itself: stage 10 needs no OAuth app of Cognecto's, no verification and no security assessment.
- For the owner's own move of cognecto.com from Google Workspace (Rollout, step 4): the Google Workspace steps under "What the organization's administrator sets up", done by the owner as cognecto.com's super administrator, or each volunteer's app password.
- Stalwart moves to v1.3.2 before stage 10 is built, since v1.3.1 was withdrawn (E-20); that is the monthly bump of owner decision 4 of 20 December, runs the whole mail suite, and is its own PR, already in flight, not part of stage 10.
- The decisions below, all settled on 27 December 2026.

### Owner decisions (27 December 2026)

The owner accepted every recommendation as written; each is now a decision of the owner, numbered as the rest of this section cites it.

1. **Who builds the copy.** Decided: TeamUp's own importer in Go, with Stalwart's Vandelay documented only as an operator's fallback for very large moves, for the reasons under "Who builds the copy".
2. **Sources in stage 10.** Decided: Gmail and Workspace by app password, any IMAP server by password, Google Workspace by the organization's own delegated service account, Microsoft 365 by the organization's own Graph app, and files (.mbox, Takeout .zip, .eml); "Sign in with Google or Microsoft" to bring one's own mail later, only if customers ask, because it needs Cognecto's verified apps and Google's yearly assessment.
3. **Imported folders and labels in TeamUp's screens.** Decided: yes, an "Other folders" group listing every non-standard folder for reading and moving out of, in this stage; without it imported labels are visible only in mail apps.
4. **Spam and Trash.** Decided: Spam is never imported; Trash only when ticked (off by default), since imported Trash is emptied 30 days later like any Trash.
5. **Read and flagged state.** Decided: kept exactly, with an optional "Mark everything as read" off by default, even though an old Gmail with thousands unread brings its unread count along.
6. **Messages over 50 MB.** Decided: not copied, listed in the person's report with subject, date and size; the engine's largest upload is not raised.
7. **Quota.** Decided: imported mail counts against the person's quota like all mail; the start screen warns with the estimate and the import stops when full, resumable after the quota is raised.
8. **Permission to export somebody else's mail.** Decided: `mail.access` with a reason, in the same permanent trail as audited access, the owner's mailbox never exported by others, and "Export every mailbox" for the owner alone; `mail.manage` is not enough.
9. **Is the person told when their mail is exported by an administrator?** Decided: no, as with audited reading (stage 8), because the main uses (legal hold, investigation) need it unannounced; the record is permanent instead.
10. **Delivering an export.** Decided: a download inside TeamUp, only to the requester, each download recorded, the file deleted 7 days after it is ready; not Drive.
    For a legal hold that must keep the file longer, the requester downloads it and keeps it under their own hold.
11. **Export format.** Decided: a .zip of one .mbox per folder with `manifest.json` for flags and dates, rather than a zip of .eml files.
12. **Calendars and contacts.** Decided: not in stage 10; a later "Bring your calendar" spec.
13. **PST.** Decided: not accepted; Microsoft mail comes through the Microsoft connection, or as .mbox from Thunderbird.
14. **Bulk import permission.** Decided: `mail.manage` (no new permission key), with every bulk import audited with the old address, the person notified, and the administrator shown counts only.
15. **Credentials kept.** Decided: a person's password deleted at Cancel or 30 days after Done; a connection's secret kept until removed, with a reminder 30 days after its last import.
    Extended on 30 December 2026, decision 16 below.

### Owner decisions (30 December 2026)

16. **Credentials of a stuck import.** Decided: a saved password of an import that failed or needs the person is deleted 30 days after that import last changed (`state_changed_at`, migration 0101), so a copy nobody returns to does not keep a password for ever; Resume then takes a new one.
17. **The manifest's cap.** Decided: an import file's `manifest.json` stays capped at 64 MiB (about 400,000 messages); TeamUp's own export splits a larger manifest into `manifest.json`, `manifest-2.json` and on, each within the cap and naming its part and the number of parts, and the importer reads every part (see Export).

### Size and order of work

Size L (about 2,500 lines of production code, tests not counted), in six PRs into `mail`, each test-first and passing `make check`:

1. **10a, the writer and the worker**: `internal/mailimport` with the writer, keys, cursors, leases, the report and problems, its migration, the fact tests (IE-1 to IE-4), and the "Other folders" group; source: other IMAP with a password, tried against the fake IMAP server (M); its migration takes the next free number.
2. **10b, Gmail over IMAP**: All Mail with `X-GM-LABELS`, the label mapping, the daily limit and pauses; app password from the person (S).
3. **10c, files**: the staged upload, mbox (mboxrd), Takeout's labels, .zip of .eml, the limits on files (M).
4. **10d, the organization's connections**: Google Workspace (service account, JWT, XOAUTH2) and Microsoft 365 (client credentials, Graph folders, delta, `$value`, throttling), the bulk screen, the coming checklist (M).
5. **10e, Download my mail**: the export worker, mbox writer, manifest, the bucket, the download (S).
6. **10f, admin export**: `mail.access`, the permanent trail, "Export every mailbox", the leaving checklist (S).

10a comes first because every source ends in it; 10b and 10c can then be built in parallel; 10d needs 10b's IMAP and 10a; 10e needs nothing but 10a's worker; 10f needs 10e and stage 8.

---

## 11. Virus scanning (stage 11)

Owner's intent (19 and 20 December 2026, settled on 30 December 2026): every attachment and file that enters or leaves TeamUp from now on is scanned by ClamAV, and mail is not offered to any customer before it is.
Stage 11 runs ClamAV in its own container, puts it in front of the mail engine for everything that passes through SMTP, and has Go scan everything else (imports, the composer's attachments, chat, task, meeting and Drive files, and pictures) before anybody else can reach it.
It is useful alone: an organization that never turns Mail on still has every chat, meeting and Drive upload scanned.
Status: written on 30 December 2026 with the owner's five decisions below; the owner settled its seven open questions on 31 December 2026.

### Facts this section relies on

Read on 30 December 2026 from each project's own pages and from TeamUp's code on `mail` at 811cbde8.
`C:` stands for `https://docs.clamav.net/`, `T:` for `https://raw.githubusercontent.com/Cisco-Talos/clamav/main/etc/`, and `D:` for `https://stalw.art/docs/` as above.
The ClamAV sample configuration files were read on the `main` branch, not on the 1.4.7 tag; the builder checks each default again against the pinned image, as for the other facts.
A fact that turns out wrong changes this section before code is written.

| # | Fact | Source |
| --- | --- | --- |
| V-1 | The newest release is ClamAV 1.5.5, published with 1.4.7 on 18 November 2026 as security patches; 1.4 is the Long Term Support release, supported until 15 August 2027, with signature downloads allowed until 15 August 2028. | https://github.com/Cisco-Talos/clamav/releases, https://blog.clamav.net/, C:faq/faq-eol.html |
| V-2 | The official image is `clamav/clamav`; a `<version>` tag is "preloaded with signature databases", a `<version>_base` tag has none; the container runs `clamd` and `freshclam` by default, and `clamav-milter` only with `CLAMAV_NO_MILTERD=false`; `CLAMAV_NO_FRESHCLAMD=true` stops `freshclam`; signatures live in `/var/lib/clamav`, and without a volume there every new container downloads the whole set again; `clamd` listens on TCP 3310 and the milter on 7357. `clamav/clamav:1.4.7_base` is the index `sha256:6a9f4d117ac4a9714276effa0ef72e9569c70960c3c97a290d891832f02685c7` (read with `docker buildx imagetools inspect` on 30 December 2026). | C:manual/Installing/Docker.html, https://hub.docker.com/r/clamav/clamav/tags |
| V-3 | Memory: "Minimum: 3 GiB, Preferred: 4 GiB" for the container; ClamAV "uses upwards of 1.2 GiB of RAM simply to load the signature definitions" and "upwards of 2.4 GiB of RAM for a short period each day" while it loads new ones; `ConcurrentDatabaseReload` defaults to yes, and with it set to no "`clamd` will block any new scans until reload is complete". | C:manual/Installing/Docker.html, T:clamd.conf.sample |
| V-4 | `freshclam`'s `TestDatabases` defaults to yes, and "This feature uses a lot of RAM" (it loads a new database to test it before `clamd` reloads). | T:freshclam.conf.sample |
| V-5 | `clamd`'s limits default to `StreamMaxLength` 100M, `MaxScanSize` 400M, `MaxFileSize` 100M, `MaxRecursion` 17, `MaxFiles` 10000 and `MaxScanTime` 120000 ms; "Technical design limitations prevent ClamAV from scanning files greater than 2 GB"; `AlertExceedsMax` and `AlertEncrypted`, `AlertEncryptedArchive` and `AlertEncryptedDoc` default to no; with `AlertExceedsMax` yes, files past a limit are "flagged with the virus name starting with "Heuristics.Limits.Exceeded""; for `clamscan`, files past the size limit are "skipped and assumed clean". | T:clamd.conf.sample, C:manual/Usage/Scanning.html |
| V-6 | The `clamd` protocol: `zINSTREAM\0`, then chunks each led by "a 4-byte unsigned length in network byte order", ended by a zero-length chunk; past `StreamMaxLength` "clamd will reply with INSTREAM size limit exceeded and close the connection"; answers read `stream: OK` or `stream: <name> FOUND`; `PING` answers `PONG`; `VERSION` "prints the ClamAV program and database version" (the docs give no example of its format). | C:manual/Usage/ClamdProtocol.html, https://linux.die.net/man/8/clamd |
| V-7 | "`clamd` does not currently protect or authenticate traffic coming over the TCP socket." | C:manual/Usage/Scanning.html |
| V-8 | `clamav-milter`: `ClamdSocket` is mandatory; `OnClean` defaults to Accept, `OnInfected` to Quarantine and `OnFail` to Defer, which returns "a temporary failure message (4xx)" on "no scanners available, network timeouts" and the like; Reject answers 5xx; `RejectMsg` replaces `%v` with the virus name; `AddHeader` defaults to no; `MaxFileSize` defaults to 25M and must be "lower or equal than StreamMaxLength". | T:clamav-milter.conf.sample |
| V-9 | `freshclam` checks 12 times a day by default, but the image's `FRESHCLAM_CHECKS` defaults to once a day; a 429 means "you are rate limited", a 403 that you are blocked; users on "Amazon AWS, Google Cloud Computing, ... will most likely be rate limited"; FreshClam and cvdupdate are "the two supported methods", and `freshclam.conf` has `PrivateMirror`. | T:freshclam.conf.sample, C:manual/Installing/Docker.html, C:faq/faq-freshclam.html |
| V-10 | The signature files were 85 MiB (`main.cvd`), 22 MiB (`daily.cvd`) and 275 KiB (`bytecode.cvd`) in December 2025. | https://blog.clamav.net/2025/12/clamav-signature-retirement.html |
| V-11 | `clamd` loads its signatures from `DatabaseDirectory`, so a directory holding one file of TeamUp's own is a whole database; `sigtool --md5` makes an `.hdb` hash signature, but "hash-based signatures shall not be used for text files", which the EICAR string is. | C:manual/Signatures.html, C:manual/Signatures/HashSignatures.html |
| V-12 | Stalwart's `MtaMilter` object: `host`, `port` (default 11332), `useTls`, `allowInvalidCerts`, `enable` (an expression, default true), `stages` (default `{"data": true}`), `connectTimeout` and `commandTimeout` (30000), `dataTimeout` (60000), `tempFailOnError` (default true), `protocolVersion` (default `v6`). | D:ref/object/mta-milter/ |
| V-13 | With `tempFailOnError` on, a milter that cannot be reached, times out or errs is answered "451 4.3.5 Unable to accept message at this time."; with it off, "the milter is skipped and the message is accepted without it". | D:mta/filter/milter/ |
| V-14 | Milters "run for every SMTP session, including authenticated submissions, and for messages submitted over JMAP"; a JMAP `EmailSubmission` is handed "to its own SMTP submission pipeline, inside the server. Everything that applies to SMTP submission therefore applies to JMAP as well", milters included. | D:mta/filter/, D:email/jmap/mail/ |
| V-15 | `Email/import` checks "the same message limits as messages received over SMTP"; the docs say nothing of milters or MTA hooks on `Email/import` or on IMAP `APPEND`. | D:email/jmap/mail/, D:email/imap/ |
| V-16 | MTA hooks (an HTTP call per stage) also answer 451 on error with `tempFailOnError`, run after the milters at DATA, and can accept, reject, discard or quarantine (`X-Quarantine: true`). | D:mta/filter/mtahooks/ |
| V-17 | At DATA the engine applies its size and header limits before any milter. | D:mta/inbound/data/ |
| V-18 | Every upload is finished through `files.Service.VerifyContent`: the generic record and multipart routes (`RecordAttachment`, which `CompleteMultipart`, mail-to-chat and Drive-to-chat also call), meeting files at send (`calls/meeting_files.go`), Drive's `CompleteUpload` (`drive/uploads.go`) and Save to Drive from mail (`drive/mail.go`). | `internal/files/files.go`, `internal/files/multipart.go`, `internal/calls/meeting_files.go`, `internal/drive/uploads.go`, `internal/drive/mail.go`, `internal/webmail/together.go`, `internal/drive/send.go` |
| V-19 | `GenerateDownloadURL` checks the caller's access to the key's parent and refuses a deleted or removed file, but does not ask for an `attachments` row: an object in the bucket that was never recorded can be downloaded by anybody with access to its channel or task who knows its key (the key's 12 random hex characters are known only to the uploader until the file is posted). | `internal/files/files.go` (`GenerateDownloadURL`, `validateObjectAccess`, `buildObjectKey`) |
| V-20 | Avatars, the organization's logo, call backgrounds and call pictures arrive as request bodies to Go of at most 2 MB (`/users/:id/avatar`, branding, call backgrounds and pictures), not through the files service. | `internal/org/routes.go`, `internal/org/branding.go`, `internal/org/call_backgrounds.go`, `internal/org/call_pictures.go` |
| V-21 | The composer's attachments stream through Go into the engine (`webmail.Upload`, `AttachFromDrive`); TeamUp's screens send with `EmailSubmission/set` (`mailhost.Submit`), and TeamUp's own messages with `mailhost.Send`; stage 10 writes with `Upload` and `Email/import` (`mailimport`'s `importOne`). | `internal/webmail/uploads.go`, `internal/mailhost/writing.go`, `internal/mailhost/mail.go`, `internal/mailimport/writer.go` |
| V-22 | The engine's largest message is 36 MiB (`x:Email.maxMessageSize`, set by `Apply`); an import writes at most 50,000,000 bytes a message (`mailimport.MaxMessageBytes`); a file upload may be up to 5 GiB (`TEAMUP_MAX_UPLOAD_BYTES`). | `internal/mailhost/apply.go`, `internal/mailimport/writer.go`, `cmd/teamup/main.go` |

Not confirmed when this section was written, and each proven by a stage 11 fact test (AV-1 to AV-4) against the pinned engine and the pinned ClamAV before the code depending on it is written, except the reload time, which is measured at the first install.
Stage 11a ran them on 31 December 2026; what each found is written after it, and in V-23 to V-31 below:

- that a JMAP `EmailSubmission` of a message carrying the EICAR string is refused by the milter, and what `EmailSubmission/set` answers for it (V-14 says it passes the milter; the error and its words are not documented);
  **Found (AV-2):** refused; `notCreated` with `type` `forbiddenToSend` and `description` "Server rejected DATA: 550 5.7.1 Message refused: it carries a virus (<name>).", and the draft stays (V-27).
- that an `Email/import` of the same message is taken without any milter (V-15 says nothing), which is why Go scans imports itself;
  **Found (AV-3):** taken, byte for byte, without `X-Virus-Scanned`, even with the milter's `enable` true for everything (V-29).
- that the engine's webhook (S-11) carries an event when a milter rejects a message, with the milter's reply text, so TeamUp can count what the milter blocked;
  **Found (AV-1): only in part.** The engine posts `milter.action-reply-code`, naming the milter object, but without the reply text, the recipient or the sender (V-28); see "Data model" for what that changes.
- that `clamd` starts from the image with `CLAMAV_NO_FRESHCLAMD=true` and only TeamUp's one-line test database, and finds the EICAR string in a plain file, in a .zip and in a base64 attachment of a message;
  **Found (AV-4): not as written.** The image's start script downloads the whole official database whenever `/var/lib/clamav` has no `main.cvd`, whatever `CLAMAV_NO_FRESHCLAMD` says, and cannot start on a read-only database directory (V-25); the test container therefore runs `clamd` and the milter with a command of its own (see "How the tests run ClamAV").
  So started, `clamd` loads the one signature alone and finds the string in all three, named `TeamUp.Test.EICAR.UNOFFICIAL`, not `TeamUp.Test.EICAR` (V-23).
- the exact format of the `VERSION` answer (believed to be `ClamAV 1.4.7/<database version>/<date>`), from which TeamUp reads the signature version and date;
  **Found (AV-4):** `ClamAV 1.4.7/28210/Sun Dec 13 06:26:32 2026` with the official database, the date in C's `ctime` form in the container's UTC; but only `ClamAV 1.4.7` with the test database alone, which has no version or date (V-24).
- that the engine drops an uploaded blob no message refers to, so an attachment refused after its bytes reached the engine leaves nothing behind;
  **Found (AV-4):** yes, once the upload's time to live has passed: `x:Jmap` `uploadTtl`, an hour, fixed when the blob is uploaded; an `AccountMaintenance` purge does not drop it sooner (V-31).
- how long a reload of the full database blocks scans on the production server with `ConcurrentDatabaseReload no` (measured at the first install, not in CI).

Found by the fact tests and while building 11a (31 December 2026), against `clamav/clamav:1.4.7_base` at the digest above and the pinned engine:

| # | Fact | Source |
| --- | --- | --- |
| V-23 | `clamd` adds `.UNOFFICIAL` to the name of every signature that is not from ClamAV's own signed databases, in every answer and so in the milter's refusal: the test signature `TeamUp.Test.EICAR` is reported as `TeamUp.Test.EICAR.UNOFFICIAL`, and every sentence and count in this section and in the test contract that names the test signature names it so. | AV-4, AV-1 |
| V-24 | `VERSION` answers `ClamAV 1.4.7/28210/Sun Dec 13 06:26:32 2026` with the official database (read from the preloaded `clamav/clamav:1.4.7` image), and `ClamAV 1.4.7` alone with no official database loaded, as in the tests; the date is C's `ctime` form in the container's time zone, UTC in the image (`TZ=Etc/UTC`). | AV-4, `virusscan.ParseVersion` |
| V-25 | The image's start script (`/init`): changes the owner of `/var/lib/clamav` (refused on a read-only mount, which stops it); downloads the whole official database when `main.cvd` is missing, whatever `CLAMAV_NO_FRESHCLAMD` says; waits for `clamd`'s local socket (`/tmp/clamd.sock` or `/run/clamav/clamd.sock`) before it starts the milter, so `clamd.conf` keeps `LocalSocket /tmp/clamd.sock` beside `TCPSocket 3310`; and starts `freshclam` with `--checks` from `FRESHCLAM_CHECKS` (default 1), which overrides `Checks` in `freshclam.conf`, so production sets `FRESHCLAM_CHECKS=4` too. With the official database, `clamd` used about 950 MiB after loading. | the image's `/init` and `clamdcheck.sh`, read 31 December 2026 |
| V-26 | With the milter in front, a message carrying EICAR is answered at DATA on port 25 and on 465 with `550 5.7.1 Message refused: it carries a virus (TeamUp.Test.EICAR.UNOFFICIAL).`; a clean one is delivered with `X-Virus-Scanned: clamav-milter 1.4.7 at <host>`. | AV-1, AV-2 |
| V-27 | `EmailSubmission/set` of a draft carrying EICAR answers `notCreated` with `type` `forbiddenToSend` and `description` `Server rejected DATA: 550 5.7.1 Message refused: it carries a virus (TeamUp.Test.EICAR.UNOFFICIAL).`; the draft stays where it was. Seen by hand, for 11b to prove in AV-13: with the milter unreachable the same call answers `forbiddenToSend` too, with `Server rejected DATA: 451 4.3.5 Unable to accept message at this time.`, so the code after "Server rejected DATA:" tells a virus from a scanner that is down. | AV-2 |
| V-28 | A milter's refusal posts `milter.action-reply-code`, whose data is `spanId`, `queueId`, `name` ("MtaMilter with id <id>"), `elapsed` (on CI exactly these four; on a laptop also the listener, local port and remote address); it holds no reply text, signature, recipient or sender. The same span's `smtp.rcpt-to` (posted for every recipient of every session) and `smtp.mail-from` name them; a JMAP submission's refusal posts the same events without a listener. | AV-1 (`TestFactMilterRejectEvent`, which listens for every event) |
| V-29 | `Email/import` passes no milter, even one whose `enable` is true for everything: the message is kept byte for byte, without `X-Virus-Scanned`. | AV-3 |
| V-30 | With the milter's address pointing at a closed port, port 25 answers `451 4.3.5 Unable to accept message at this time.`, as V-13 says, and delivers once the milter answers again. | AV-4 |
| V-31 | An upload no message refers to stays for `x:Jmap` `uploadTtl` (3,600,000 ms, an hour), fixed when it is uploaded; then a download answers 404 and `Email/import` `blobNotFound`. An `AccountMaintenance` purge does not drop it sooner; the bytes themselves go at the engine's daily blob cleanup (`x:DataRetention` `blobCleanupSchedule`, 04:00). The `MtaMilter` object reads back with `connectTimeout` 30000 by default, as V-12 says, and its `enable` takes an expression such as `sender_domain == 'example.org'`, which the fact tests use to keep the milter to their own mail. | AV-4, AV-1 |

### What it does

- **Mail from outside** is scanned by `clamav-milter` at the engine's DATA stage; a message carrying a virus is refused at SMTP with `550 5.7.1` naming the virus, so the sending server tells its sender, and nothing reaches the mailbox.
- **Mail going out** from mail apps over 587 and 465, from TeamUp's screens and from TeamUp's own messages passes the same milter (V-14); the composer also scans each attachment as it is added, so a person hears at once which file carries what.
- **Imports** (stage 10) scan every message before it is written; an infected one is skipped and listed in the person's report with the virus's name.
- **Files**: chat and task attachments, meeting files, Drive uploads (simple and multipart), Save to Drive from mail, mail attachments shared to chat, avatars, the logo, call backgrounds, call pictures, field-work photos and BIMI logos are scanned after their bytes land and before anybody else can reach them; an infected file is refused with "<file> carries a virus (<name>) and was not added.", and its bytes are deleted.
- **When the scanner is down**, mail from outside waits at the sender's server (451, retried), uploads are refused with words, and holders of `mail.manage` are told once it has been down 10 minutes.
- **Organization, Mail, "Virus scanning"** shows whether the scanner answers, its signature version and date, and how many items it blocked in the last 30 days, by where they came from.
- Mail already in mailboxes and files already stored are not scanned again (owner decision 5 of 30 December, and decision 3 of 31 December for files).

### Design

#### The scanner

- One container, `clamav`, from `clamav/clamav:1.4.7_base@sha256:6a9f4d117ac4a9714276effa0ef72e9569c70960c3c97a290d891832f02685c7` (V-1, V-2), pinned like every other image in `docker-compose.prod.yml`; it runs `clamd`, `freshclam` and `clamav-milter` (`CLAMAV_NO_MILTERD=false`).
  - 1.4 rather than 1.5: 1.4 is the LTS line with fixes until August 2027 (V-1), and the monthly bump that moves Stalwart (owner decision 4 of 20 December) moves ClamAV to the newest 1.4 patch in the same PR.
  - `_base` rather than the preloaded tag: production's signatures come from the volume `clamav-db` at `/var/lib/clamav`, filled once by `freshclam` at the first start and updated by it after (V-2), and the test setup mounts its own one-line database instead; a preloaded image would carry 110 MB of stale signatures nobody uses.
- Its own compose profile, `clamav`, separate from `mail`, because it also scans chat and Drive on a server that never turns Mail on; production sets `COMPOSE_PROFILES=mail,clamav` once it is on t3.large (owner decision 4 of 30 December).
- Its own network, `clamav`, shared only with `app` and `stalwart`, and no published port, because `clamd`'s TCP socket has no authentication and accepts `SHUTDOWN` and `RELOAD` from anybody who reaches it (V-7).
  The compose file has no separate worker service; the Go server is `teamup`.
  The network is not `internal`, because `freshclam` fetches signatures from the official mirror.
- Memory limit 3 GiB, which is the official minimum (V-3), with a 1.5 GiB reservation:
  - `ConcurrentDatabaseReload no`, so a reload never holds two databases at once (V-3); scans wait during it instead, see "Timeouts".
  - `freshclam`'s `TestDatabases` stays yes, because a broken download that `clamd` cannot load would otherwise leave it without signatures; its test load is the reason the limit is 3 GiB and not 2 (V-4).
- Configuration files of TeamUp's own, `scripts/clamav/clamd.conf`, `clamav-milter.conf` and `freshclam.conf`, given to the container as compose `configs` (as Stalwart's `config.json` is):
  - `clamd.conf`: `TCPSocket 3310` (and `LocalSocket /tmp/clamd.sock`, which the image's start script waits for, V-25), `StreamMaxLength 260M`, `MaxFileSize 260M`, `MaxScanSize 1024M`, `MaxRecursion 17`, `MaxFiles 10000`, `MaxScanTime 120000`, `AlertExceedsMax no`, `AlertEncrypted no`, `AlertEncryptedArchive no`, `AlertEncryptedDoc no`, `ConcurrentDatabaseReload no`, `MaxThreads 4`, `ReadTimeout 180`.
    `StreamMaxLength` is above both the 50,000,000 bytes of an import and the 256 MiB TeamUp scans of a file (see "Too large or encrypted"), so no stream TeamUp sends is cut short.
  - `clamav-milter.conf`: `MilterSocket inet:7357`, `ClamdSocket tcp:127.0.0.1:3310`, `OnClean Accept`, `OnInfected Reject`, `OnFail Defer`, `RejectMsg "Message refused: it carries a virus (%v)."`, `AddHeader Replace`, `MaxFileSize 40M`, `ReadTimeout 180`.
    `OnInfected` is changed from its default Quarantine (V-8), because TeamUp has no quarantine to show anybody; `MaxFileSize` is raised from its default 25M (V-8), which is below the engine's 36 MiB largest message (V-22) and would let a large message through unscanned.
  - `freshclam.conf`: `Checks 4` (every 6 hours), the official mirror, `TestDatabases yes`; see owner decision 5 of 31 December.
    The service also sets `FRESHCLAM_CHECKS=4`, because the image's start script passes its own `--checks`, which wins over the file (V-25).
- `freshclam` from an AWS address may be rate limited (V-9); a 429 or a 403 shows on the admin card as "Signatures could not be updated since <date>", and signatures more than 3 days old alert like a stopped scanner (see "When the scanner is down").
  **Built in 11d:** TeamUp cannot see `freshclam`'s answers (they stay in the container's log), so the card says how old the signatures are instead, "Signatures are 4 days old" in red past 3 days, which is what a refused download leads to.
  A private mirror (`cvdupdate`, `PrivateMirror`) is the documented answer if it keeps happening, and is not built now.

#### Which path is scanned where

| Path | Scanned by | When | Infected | Scanner down |
| --- | --- | --- | --- | --- |
| Mail from outside (port 25) | `clamav-milter` through the engine's `MtaMilter` | DATA, before the engine answers | `550 5.7.1 Message refused: it carries a virus (<name>).` | `451 4.3.5`, the sender's server retries (owner decision 1 of 30 December) |
| Mail apps sending (587, 465) | the same milter | DATA | the same 550, which the app shows | 451 from the milter (V-13) or 4xx from `clamav-milter` (`OnFail Defer`, V-8) |
| TeamUp's screens sending, TeamUp's own messages, stage 7's invitations | the same milter, through `EmailSubmission` (V-14, proven by AV-2) | at `EmailSubmission/set` | refused; the draft stays, with "Not sent: <attachment> carries a virus (<name>)." | refused; the draft stays, with "Not sent: TeamUp cannot check mail for viruses right now. Your message is in Drafts; try again in a few minutes." |
| The composer's attachments (upload, from Drive) | Go, `INSTREAM`, while the bytes stream to the engine | as each is added | refused at once, naming the file and the virus | refused at once, with words |
| Imports (stage 10) | Go, `INSTREAM` of the whole message | before `Upload` | skipped, listed with reason `infected` and the virus's name | the import pauses and continues by itself |
| Chat, task, meeting and Drive files, Save to Drive, mail to chat | Go, `INSTREAM` read from the bucket | at the one finishing check every path already passes (V-18) | refused, bytes deleted, no row | refused with words, the bytes kept for a retry until the upload's usual sweep |
| Avatars, the logo, call backgrounds and pictures | Go, `INSTREAM` of the body in memory | before anything is saved | refused | refused |
| Exports (stage 10), call recordings, Drive zips | not scanned | | | |

- Exports are built from mail already in the engine, recordings by the server itself, and Drive's zips from files already scanned; none is an upload.
- Mail already in mailboxes is not scanned again, and neither is an export of it (owner decision 5 of 30 December); but an attachment of such mail copied into Drive or chat is a new file there and is scanned then, like any other.
- The milter's `enable` is left at true, so it covers every listener and JMAP; the docs' example limits it to `listener == 'smtp'`, which would leave mail apps and TeamUp's screens unscanned against owner decision 3 of 30 December.
- `Apply` writes the `MtaMilter` object (V-12) when `TEAMUP_CLAMAV_MILTER` is set (`clamav:7357` in production): `stages {"data": true}`, `tempFailOnError true`, `connectTimeout 10000`, `commandTimeout 30000`, `dataTimeout 180000`, and removes it when the setting is empty.
  **Built in 11b:** Apply keeps the one milter at the declared host and port, patching what differs, and makes it when there is none, before it removes every other `x:MtaMilter`, so a failure between leaves a milter too many rather than none; with the setting empty it removes them all, so a milter made by hand does not survive an Apply (every 10 minutes).
  The server refuses to start with `TEAMUP_CLAMAV_MILTER` or `TEAMUP_CLAMD_ADDR` set to anything but a host and port, and warns when the milter is set without `TEAMUP_CLAMD_ADDR`.
  `enable` reads back as `{"match": {}, "else": "true"}`.
- **Built in 11b, sending:** `EmailSubmission/set`'s `forbiddenToSend` is read by its description: `Server rejected DATA: 550 5.7.1 Message refused: it carries a virus (<name>).` is 422 `INFECTED` with "Not sent: <attachment> carries a virus (<name>)."; `Server rejected DATA: 451 4.3.5` is 503 `SCANNER_UNAVAILABLE` with "Not sent: TeamUp cannot check mail for viruses right now. ..." (proven by AV-13, which settles V-27's "seen by hand").
  The engine gives the same `451 4.3.5 Unable to accept message at this time.` when the milter answers but `clamd` behind it does not (clamav-milter's `OnFail Defer`, a temporary failure at the end of the body; AV-13 proves it with a milter of the test's own that defers every message).
  Stalwart answers `451 4.3.5` for other temporary failures too, so it is taken for the virus scanner only on a server that has `TEAMUP_CLAMAV_MILTER` set; elsewhere it is the engine's ordinary refusal.
  The milter does not say which part carries the virus: after the refusal Go scans the draft's attachments and names the one it finds the virus in; when it finds none (the virus is in the message's own text, or the scanner cannot tell) the sentence is "Not sent: this message carries a virus (<name>).".
  Either way the draft stays, the copy made for sending is deleted, and the place under the daily cap is given back.
  Answering a meeting invitation (stage 7) passes the same milter and is refused in the same words.
  11b writes no `virus_blocks` row for a refused send: that is a `mail_out` the engine's webhook also reports, and 11d decides how `mail_out` is counted, so it is not counted twice.

#### Why Go scans imports and the composer itself

- `Email/import` passes no milter (V-15, proven by AV-3), so stage 10's writer must scan before it writes; there is no other place.
- The composer's attachments would be caught at sending by the milter, but then the person learns only that the whole message was refused; scanning as each file is added names the file at the moment they can do something about it.
  The bytes already stream through Go (V-21), so Go tees them into `clamd` at the same time, adding no wait beyond the scan's own; a refused file's blob is left unreferenced in the engine, which drops it (proven by AV-4).
  **Built in 11b:** not a tee. A tee would hold one of the 4 scan slots for as long as the person's upload takes, so Go copies each attachment to a local file first (`virusscan.Spool`, at most the organization's attachment limit), scans that, and only a clean file goes on to the engine; a refused file never reaches the engine at all, so no blob is left to wait out its hour (V-31).
  Attach from Drive does the same with the Drive file's bytes, which is what catches a file stored in Drive before stage 11.
  On the screen a refused file keeps its chip, its sentence in place of it, with Remove; one refused while the scanner did not answer also has Retry, which sends the same file (or Drive file) again; a refused chip is never saved into the draft, weighed in its size, or counted as a file that keeps a message from being blank.
- A forward or a reply that keeps an old message's attachments is not scanned again by Go; the milter catches it at sending.

#### `internal/virusscan`

A small package with no dependency on the rest of TeamUp:

- `Scanner` is an interface, `Scan(ctx, r io.Reader, size int64) (Verdict, error)`, `Ping(ctx) error` and `Version(ctx) (Version, error)`; `Version` is `{Engine, Database string, Published time.Time}` read from `VERSION` (V-6, V-24), and `ParseVersion` reads it.
- `Verdict` is `{Clean bool, Signature string, NotScanned bool}`: `Clean` when the scanner looked and found nothing, `Signature` (and `Infected()`) when it found something, `NotScanned` from `Off` alone.
  `Mark()` is the file's `scan` column after the verdict: `MarkClean` (`clean`), `MarkOff` (`off`), or empty for an infected file, which is never stored; `MarkTooLarge` (`too_large`) is the caller's, for a file it did not send to the scanner for its size.
- `Clamd` is the real one: a TCP client to `TEAMUP_CLAMD_ADDR` speaking `zINSTREAM`, `zPING` and `zVERSION` (V-6), in 256 KiB chunks, one connection per scan, at most 4 scans at once from one process (a semaphore matching `MaxThreads`).
  A stream ends whole only when its reader answers `io.EOF` itself, at exactly `size` bytes when `size` is known (not -1); any other read error, or a source shorter or longer than `size`, leaves the stream unfinished, so `clamd` never answers for part of a file as if it were the whole.
- `New(addr)` is `Clamd` with the defaults (`DefaultOptions()`), or `Off` for an empty address; `Enabled` says which.
- Errors are typed, and none is ever clean:
  - `ErrUnavailable`: cannot connect, the 3-minute timeout, an answer it does not understand; the scanner is down, and the monitor counts it so; callers answer 503 `SCANNER_UNAVAILABLE`.
  - The caller's own cancellation or deadline is wrapped beside `ErrUnavailable` (`errors.Is(err, context.Canceled)` or `context.DeadlineExceeded`), so a caller checks it first: it is not the scanner being down, and is not counted so.
  - `ErrTooLarge`: `INSTREAM size limit exceeded` (past `StreamMaxLength`) or past `Spool`'s cap; not the scanner being down either, and not counted so; nothing was scanned.
    A stored file that reaches it is kept marked `too_large`, as a file over `TEAMUP_VIRUS_SCAN_MAX_BYTES` is (owner decision 1 of 31 December); configuration refuses a `TEAMUP_VIRUS_SCAN_MAX_BYTES` above `StreamMaxLength` (260M), so it means a `clamd` set lower than TeamUp.
    A body Go holds whole (a picture of at most 2 MB) that reaches it is refused for its size, "<file> is too large to check for viruses.", never kept.
    The mail paths (the composer, imports) refuse it as 11b built them.
  - `ErrUnreadable`: the stream could not be read whole (the caller's source failed, or held other than its stated size); the scanner is not to blame; callers answer 400 "The file could not be read. Try uploading it again." and keep nothing; the mail screens keep their own words for it, "The file did not arrive whole. Try again." (decided 31 December 2026, in review of 11b), and a Drive file that breaks off on its way out of the bucket is a server error (500), since the person did nothing wrong.
    A stored upload's checked copy that cannot be read back whole after it was measured is storage trouble instead, retried with words of its own (see "Files: what is recorded is a checked copy").
- `virusscantest` holds `Fake`, a scanner that answers clean, `FOUND <name>` for any stream containing the EICAR string, or `ErrUnavailable` on demand, with counts of what it was given, for unit tests that do not need a container; and `EICAR()`, which builds the test string at run time from two halves, so the literal string is never committed and no developer's own antivirus deletes a file of the repo.
- With `TEAMUP_CLAMD_ADDR` empty, `virusscan.Off` is used: every scan answers `NotScanned`, and `Ping` and `Version` `ErrOff`, which is how a server without the `clamav` profile runs, and how it ran before stage 11.

#### Timeouts

- Connect within 5 seconds; then the scan may take up to 3 minutes, because with `ConcurrentDatabaseReload no` `clamd` holds new scans until a reload is done (V-3); a person uploading sees "Checking for viruses" on the file's row meanwhile.
- The engine's `dataTimeout` and the milter's `ReadTimeout` are 3 minutes for the same reason; a remote SMTP server waits up to 10 minutes for the answer to DATA (RFC 5321, section 4.5.3.2.6), so a reload never turns into a refusal.
- How long a reload actually takes on t3.large is measured at the first install; if it is longer than a minute, `Checks` is lowered rather than the timeouts raised.
- `Scan`'s reader is local and fast, a file or memory, never a network stream: a scan holds one of the four turns, and a `clamd` thread, for as long as its reader takes, so a slow browser would hold the scanner for everybody (decided 31 December 2026, in review of 11a).
- **Built in 11b:** the copies go to `TEAMUP_SCAN_SPOOL_DIR`, which production sets to the volume `scan-spool` at `/var/lib/teamup/scan-spool` (the image makes that directory, owned by the server's user), because the app's `/tmp` is a tmpfs counted against the container's memory; at most 4 attachments are copied at once (`webmail.DefaultSpools`), and more wait their turn, for as long as their request lasts (decided 31 December 2026, in review of 11b).
  A caller whose bytes arrive over the network (the composer's attachments as they stream from the browser, a picture's request body) copies them first, with `virusscan.Spool(dir, r, limit)`, which writes them to a local file up to a cap (`ErrTooLarge` past it) and answers it rewound, and scans that; `Close` removes it.
  Files already in the bucket are read through the internal endpoint on the compose network, which counts as local.
  The app's `/tmp` is a tmpfs in production (the container is read-only), so a spool there is memory: a picture of 2 MB is fine there, and a caller spooling anything large gives a directory on a volume.

#### Files: after the bytes land, before anybody else can reach them

- Every finishing path already calls one check after the bytes are in the bucket and before a row anybody else can see is written (V-18): Drive's `drive_uploads`, the multipart `multipart_uploads`, a meeting file's row before it is sent (`message_id` NULL) and a chat or task object before its `attachments` row are all states only the uploader can reach.
  Stage 11 adds the scan to that check, renamed `files.Service.CheckStored` (content, then viruses), so no path can finish without it; Go reads the object from the bucket through the internal endpoint and streams it to `clamd`.
- One gap is closed with it: `GenerateDownloadURL` now asks for a live `attachments` row for a `chat`, `tasks` or `exports` key, so an object that was never recorded, such as one whose scan is still running or was refused, cannot be downloaded by somebody who learns its key (V-19).
- Clean: the row is written as today, with `scan` set to `clean`.
- Infected: the bytes are deleted, no row is written, the upload record is dropped, and the caller gets 422 with "<file> carries a virus (<name>) and was not added." (`apperrors.CodeInfected`); the web shows it in the file's row and as a toast; a blocked item is counted (see "Data model").
- Scanner unavailable: 503 with "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."; the bytes stay where they are for a retry of the same completion, and the existing sweeps (24 hours, or 7 days for a mail import's file) remove them if nobody retries (owner decision 2 of 31 December).
- Pictures (V-20) are scanned from the body Go already holds, before they are decoded or saved: avatars, the logo, call backgrounds and call pictures, and since the 11c review (coordinator's decision of 31 December) a field-work check-in's photo and a domain's uploaded BIMI logo, all counted under `picture`.
  The bytes are taken out of the data URL (base64), its length checked, and then scanned, before anything sniffs, parses or decodes them.

#### Files: what is recorded is a checked copy

Found in review of 11c (31 December 2026), and decided by the coordinator (option a):

- A presigned PUT stays valid for its whole life (15 minutes for chat, task, meeting and Drive uploads) and signs only the length, so whoever was given one can put other bytes of the same length under its key at any time, after any check of it; S3 cannot take a URL back.
  Recording that key would serve, forward and copy whatever was put last, marked clean.
- So the key a browser was given (the staging key) is never recorded.
  `CheckStored` copies it inside the bucket (`ComposeObject`, which copies in parts past the 5 GiB a single copy takes) to a key of its own in the same folder, `<random 20 characters>-<the staging key's name>`, which nobody was ever given a URL for, and checks that copy: its size is the one measured (other bytes put meanwhile are refused, 400 "The file could not be read. Try uploading it again.", nothing kept), it really is what its name says, and it carries no virus.
  The caller records the copy's key and deletes the staging key once its record is written.
- Every completion records a checked copy: a chat or task file (`/files/record`), a multipart upload (`/files/multipart/:id/complete`, which records through the same code), a Drive upload simple and in parts (the `drive_items` row), a meeting file at send (its `call_message_files` row is pointed at the copy, with its mark, as soon as it is checked, so a send that fails later does not check it again), Save to Drive from mail and a mail shared to chat (their bytes were written by Go under a key nobody had a URL for; they are checked the same way, for one way through).
  Copies made by Go from a recorded file (forward, Drive to chat, a conversation's file saved into Drive) are under keys nobody had a URL for, and keep the mark of what they copy.
- A retry after a 503 is idempotent: the staging key is kept on every moment's trouble, and its copy deleted, so the same completion copies and checks again; a meeting file's row already pointing at its checked copy is sent without checking it again.
- The staging key is never downloadable: `/files/download-url` hands out only a key an `attachments` row holds, meeting files and Drive files are reached only through their rows.
  A browser that puts bytes under its old URL after the record writes an object nobody can reach (wasted space until a sweep of the bucket exists, see "Found" below); recording that key again is a new upload, checked from the start.
- A key a row already holds is a recorded file: recording it again is its uploader refreshing the row's words, without a copy, a check or a scan (so recording in a loop cannot hold the scanner's turns), and anybody else gets 403 with nothing touched; no refusal ever deletes a key a row holds.
- A staging key recorded twice, again after an answer that was lost or twice at the same moment, is one row, charged once (second review of 11c, without a migration): the row holding a checked copy of it is found by the copy's key (the same folder and name after 20 characters), before anything is copied and again inside the transaction that writes the row, under an advisory lock on the staging key; bytes put under the staging key since are thrown away.
  A Drive upload completed twice answers the item the first made, since the item takes the upload's id.
  A commit that fails deletes its copy only if no row holds it.
- A copy of a staging key with nothing under it is 400 "that upload is not in storage"; a copy or a content check that storage could not answer is the retried 503 with words of its own.
- A multipart upload assembled by a completion that could not finish reports every part uploaded, and giving it up deletes its object unless a row holds it.
- Save to Drive of a conversation's file keeps the source key's extension in the copy's key, whatever the file is called now, so a renamed text file is never shown in place as a PDF.

#### Timeouts of the requests that finish an upload

- `/files/record`, `/files/multipart/:id/complete`, `/drive/uploads/:id/complete`, a meeting's send (member and guest), and mail's share, make a task and Save to Drive lift the server's 30-second write deadline to 4 minutes (`httpx.LongWrite(httpx.ScanDeadline)`), as mail's upload does, since a scan may take the scanner's 3 minutes; nginx waits 300 seconds for an answer.
  `LongWrite` also gives the request's context a deadline 15 seconds before its write deadline, so a request that waits longer (for a scanner turn, or scanning several files in a row) stops in time to answer 503 `SCANNER_UNAVAILABLE` with the sentence, which the page retries, rather than the proxy answering 504.
- Pictures, check-in photos and BIMI logos keep the server's 30 seconds; their scan gives up after 20 seconds (`files.BodyScanTimeout`) with the same 503.
- While the scanner does not answer, the page asks for the same completion again after 5, 15 and 30 seconds (`finishWhileScannerDown`), rather than sending the file again under a new key, and then shows the sentence.
  A copy that could not be read back from storage is the same code, `SCANNER_UNAVAILABLE`, with words of its own, "<file> could not be checked just now. Try again in a moment.", so it is retried the same way.

Built so in 11c (31 December 2026), where the build settled what the bullets above left open:

- The error codes are `INFECTED` and `SCANNER_UNAVAILABLE`, in capitals as `FILE_MISMATCH` and `QUOTA_EXCEEDED` already are; each answer carries `code`, `error` (the sentence) and `filename`.
  A 503 with `SCANNER_UNAVAILABLE` keeps its sentence, though every other 5xx answers a generic one.
- The download guard covers every key `/files/download-url` hands out but a recording's, not only `chat`, `tasks` and `exports`: an `avatars` key can be uploaded through `/files/upload-url` too, and a recording is the calls service's, which keeps its own rows.
  Meeting files and Drive files were already reached only through their own rows (`message_id` set, a `drive_items` row), so they needed no change.
- A copy keeps the mark of the file it copies and is not scanned again: a chat file forwarded, a Drive file sent into chat or onto a task, a conversation's file saved into Drive (owner decision 3 of 31 December, so a file from before stage 11 stays NULL wherever it is copied).
  `AttachmentRecord.Copy` and `Mark` say so from Go only; a client's request cannot.
  A mail's attachment shared into chat or saved into Drive is new bytes and is scanned.
- A scan that gives no verdict is never clean: the caller's own cancellation is that; `virusscan.ErrTooLarge` (only possible if `clamd`'s `StreamMaxLength` is set below `TEAMUP_VIRUS_SCAN_MAX_BYTES`) stores the file `too_large`, as the limit does; the checked copy, already measured at its size, not read whole from the bucket is storage trouble, retried with words of its own; anything else is the 503 above.
- A retry after a 503 finds the same state: a multipart upload already assembled is found whole under its staging key (before assembly nothing is there), and a Drive upload in parts loses its `multipart_id` once assembled (the foreign key sets it NULL), so its retry reads the one object.
  The multipart sweep removes an assembled object of an upload nobody finished, unless an `attachments` row holds it.
- A refused picture is named "That picture" ("That photo" for a check-in, "That logo" for a BIMI logo), since none of the requests carries a file name: "That picture carries a virus (<name>) and was not added."
- **Found:** a single-PUT chat or task upload that is never recorded (the page closed, or a 503 nobody retried) has no sweep: the hourly sweep deletes `attachments` rows without a message, and an object with no row is never listed.
  Since 11c such bytes reach nobody (the guard above), so this is wasted space, not exposure; a sweep of the bucket by prefix and age is left for later.
  **Built in 11d:** a daily sweep (`files.Service.SweepUnheldObjects`, in a goroutine of its own, since it lists the bucket) lists `org-<id>/chat/`, `tasks/`, `meetings/` and `drive/` of every organization and finds, checking 500 keys at a time, each object older than 24 hours (`files.UnheldKept`) that no row names: `attachments` (`object_key` and `thumbnail_key`, which migration 0103 indexes), `drive_items`, `drive_uploads`, `call_message_files`, `multipart_uploads`, `mail_imports.upload_key`, `mail_exports` and `call_recordings` (`files.UnheldHolders`; a test reads the schema and fails on a column named like an object key that is neither a holder nor named as something else).
  That includes a staging key put again after its file was recorded, since the row holds the checked copy.
  Recordings, avatars (a user's old `avatar_url` can name one), mail imports (kept 7 days, swept by their own rows), exports and the engine's `mail/` are never listed; an object with no date is skipped.
  **Decided in review of 11d (coordinator):** what it does with them is `TEAMUP_SWEEP_UNHELD`: `off`; `log`, the default, which names each object with its size and date and touches nothing; or `move`, which copies each to `trash/<its key>`, removes the original, names it, and deletes what has been in `trash/` for 30 days.
  A database restored from a copy would make every file recorded after the copy look unheld, so nothing is deleted at once, and a run that would move more than 1000 objects, or more than 10% of what it listed, moves nothing and warns; a list or holder query that fails moves nothing either.
  Nothing hands out a `trash/` key: the download guard wants `org-<id>/` first, and meeting and Drive files are reached only through their rows.

#### Too large or encrypted

**Owner decision 1 of 31 December:** pass and mark.

- A file over 256 MiB (`TEAMUP_VIRUS_SCAN_MAX_BYTES`) is not sent to `clamd`; it is kept with `scan` `too_large`, and the existing risky-download warning (PR #237) says "This file was too large to check for viruses." above its Download button.
  ClamAV cannot scan past 2 GB at all (V-5), files may be 5 GiB (V-22), and a 2-vCPU server cannot spend minutes per upload; nearly every document, picture and installer people send is far below 256 MiB.
- Mail never reaches that size: the engine's largest message is 36 MiB and an import's 50,000,000 bytes (V-22), both inside every limit above.
- Encrypted archives and documents, and content past `clamd`'s inner limits (`MaxScanSize`, `MaxRecursion`, `MaxFiles`), are passed as `clamd` scans what it can see; `AlertEncrypted*` and `AlertExceedsMax` stay no.
  **This differs from the agreed direction:** they cannot be marked for mail, because `clamd`'s `Alert*` settings are one setting for every client, and with them on `clamav-milter` would reject every encrypted .zip and every message past a limit as infected (`Heuristics.Encrypted.*`, `Heuristics.Limits.Exceeded.*`, V-5, V-8), with no way to accept and mark instead.
  Marking them in mail needs Stalwart's MTA hooks (V-16) calling Go instead of `clamav-milter`, which then decides per result; that is the second choice under owner decision 1 of 31 December.
- A file whose scan stopped at an inner limit is therefore stored as `clean`, as `clamd` answered; the mark is for what TeamUp itself did not send to the scanner.

#### When the scanner is down

- A monitor in the Go server (one instance at a time, under a Postgres advisory lock) sends `PING` and `VERSION` to `clamd` and opens the milter's port every 30 seconds, and every scan that answers `ErrUnavailable` also counts; it keeps `virus_scanner_state`.
- Down for 10 minutes: every holder of `mail.manage` (as `mailsetup`'s `mailAdmins` finds them, which includes roles with `*`) gets one notification, "Virus scanning has stopped", body "Mail from outside is waiting at the senders' servers and uploads are refused until it answers again. Down since 14:05.", opening Organization, Mail (owner decision 1 of 30 December).
  Once it answers again, one more, "Virus scanning is working again", so nobody wonders.
  One outage notifies once, however long it lasts.
- Signatures more than 3 days old (from `VERSION`'s date) notify the same people once, "Virus signatures are out of date", because a scanner with old signatures passes new viruses while looking healthy.
- Mail from outside waits at the sender's server, which retries for days (451 from the engine or 4xx from the milter, V-8, V-13); a short outage loses nothing and tells nobody outside.
- Mail apps get a 4xx and say the message could not be sent; TeamUp's screens keep the draft and say so (table above).
- Imports pause as "Paused: TeamUp cannot check mail for viruses right now; continues by itself.", tried again with the import's backoff, and never write a message unscanned.
- Uploads are refused with words (owner decision 2 of 31 December).
- **Built in 11d:** `virusscan.Monitor` (`RunOnce` and `Run`) looks every 30 seconds: `PING` and `VERSION` within 10 seconds, then opens the milter's port within 10 seconds, and writes `virus_scanner_state` at every look, so `checked_at` is never more than about 40 seconds old while the server runs.
  "Down" is clamd not answering, or the milter not answering on a server that has one; `down_since` is the first look that found it so.
  The notices are decided under `pg_advisory_xact_lock` (waited for at most 5 seconds, `lock_timeout`) in the transaction that writes the row, and sent after it commits, so each is sent once, whatever happens to the sending; a look is written only when it is newer than the one stored, since every server on the database shares the one scanner, and a whole look is bounded by twice the monitor's turn.
  An organization that cannot be told is logged and passed over, never sent the notice again with everybody else.
  "Virus scanning is working again" is sent only after a "has stopped", to whoever holds `mail.manage` then, with "It was down from 14:05 to 15:10."; an outage shorter than 10 minutes tells nobody either way.
  "Virus signatures are out of date" goes once per stale run, and again after signatures have been fresh in between; a `VERSION` without a date (the test signature alone) is never stale.
  Every organization's holders of `mail.manage` are told, since the scanner is the server's, each in the organization's own time zone (its owner's); kind `mail.virus_scanning`, opening `/admin?tab=mail`.
  Everything scans through `Monitor.Scanner()`, which makes the monitor look at once (at most every 5 seconds) when a scan answers `ErrUnavailable` other than for the caller's own cancellation; that is how "every scan that answers ErrUnavailable also counts".
  The same loop deletes `virus_blocks` rows over a year old once a day (`PruneBlocks`).

#### Mail on needs the scanner

- "Turn on mailboxes" (stage 2) is disabled, with "Virus scanning must be working first." as its description, unless `TEAMUP_CLAMAV_MILTER` and `TEAMUP_CLAMD_ADDR` are set and the monitor last saw both answer.
  So no organization's mail runs unscanned on a server that has the profile off, and the production server moves to t3.large before the scanner can be on (owner decision 4 of 30 December).
- An organization that already has mailboxes on when the scanner later stops keeps them on; mail waits and the administrators are told, as above.
- The `test.cognecto.com` trial is the owner's own, before any customer, so the owner may switch the requirement off there with `TEAMUP_MAIL_REQUIRE_SCANNER=false` until the server is resized; the setting does not exist on the setup screen, only in `.env`, and the card says "Virus scanning is off on this server." in red.
- **Built in 11b:** `POST /api/mail/admin/mailboxes/turn-on` answers 409 with the sentence before anything else is checked (`mailsetup.ScannerNeeded`), and the needs list the card and the preview show ends with the sentence itself, which the card says as a sentence of its own after "Needs: ...".
  "Last saw both answer" is `virus_scanner_state.answering` and `milter_answering`, both true, with `checked_at` less than 2 minutes old (`mailsetup.ScannerSeenWithin`): a monitor that stopped looking says nothing of now; no row, or an older one, is "not seen", so until 11d's monitor writes the row a server with the requirement on cannot turn mailboxes on.
  **For 11d:** the monitor must write `checked_at` at least every minute (it looks every 30 seconds), or turning mailboxes on is refused while everything answers.
  The browser tests' server runs with `TEAMUP_MAIL_REQUIRE_SCANNER=false` for that reason, and with no milter at all: Apply would put one in front of the shared test engine for all its mail, over the milters the Go tests scope to their own, and no browser test of 11b needs it (the composer's scan is Go's); 11d's monitor also needs an address of the milter it can reach, since the engine's (`<prefix>-clamav:7357`) cannot be opened from the server under test, on the machine itself.
  **Built in 11d:** the monitor opens `TEAMUP_CLAMAV_MILTER_CHECK`, the milter as this server reaches it, or `TEAMUP_CLAMAV_MILTER` when it is empty, as in production, where the app and the engine share the `clamav` network; the server refuses to start with it set without `TEAMUP_CLAMAV_MILTER`, or set to anything but a host and port.
  The test services set `TEAMUP_TEST_CLAMAV_MILTER_CHECK` to the milter's published port (`127.0.0.1:55479` in CI), which `TestMonitorSeesTheTestScanner` opens.
  The browser tests' server keeps `TEAMUP_MAIL_REQUIRE_SCANNER=false`: turning mailboxes on needs `TEAMUP_CLAMAV_MILTER` set, and with it Apply puts an unscoped milter in front of the test engine the Go tests share, whose tests deliver mail carrying the test virus "before the milter was configured" (Save to Drive, forwarding, AV-8 and AV-13) and would have it refused; the monitor still looks at clamd there, so the card shows it working.

#### Imports

- The writer (stage 10, "How a message is written") scans the raw message before step 3's `Upload`, after its key shows it is not already in the mailbox, so a duplicate costs no scan.
- Infected: not written, counted in `mail_imports.infected`, and listed in `mail_import_problems` with reason `infected` and the signature's name; the report says "Not copied: it carries a virus (<name>)."; the key is not recorded, so a later import of the same source finds it again and skips it again.
- A Takeout or .mbox file is not scanned whole: each message in it is, as it is read, which also keeps a 50 GB file from ever reaching `clamd`.
- **Built in 11b:** each blocked message also writes a `virus_blocks` row, `mail_import`; while the scanner does not answer, the import is paused with the sentence and tried again every minute (`mailimport.ScannerRetry`; a failed scan costs only a refused connection), never failed for it: the waits are not counted among the import's failures (decided 31 December 2026, in review of 11b), and nobody is notified, since only the operator can act and the monitor tells them.

#### The admin card

Organization, Mail, "Virus scanning" (`mail.manage`), also shown when Mail is off, since it covers chat and Drive:

- State: "Working", "Not answering since 14:05", or "Off on this server"; the engine and signature version and the signatures' date, with "Signatures are 4 days old" in red past 3 days.
- Blocked in the last 30 days, by where it came from: Mail from outside (`mail_in`), Mail sent (`mail_out` and `compose` together), Imports (`mail_import`), Chat and tasks (`chat` and `tasks` together), Meetings (`meeting`), Drive (`drive`), Pictures (`picture`); seven counts from the nine sources, each a count only, never a file name, a subject or a person.
- Phone first, light and dark, as every screen.
- **Built in 11d:** `GET /api/mail/virus-scanning` is mounted outside `/mail/admin`, so it answers on a server without the mail engine too; it adds `mailScanned` (the milter is set), and the card then says "Mail is not scanned on this server: no virus scanner is in front of the mail engine." when it is not.
  "Working" is what "Turn on mailboxes" asks for, less the milter on a server without one: a look under 2 minutes old that saw both answer.
  With no look under 2 minutes old it says "Not checked since 14:05" (`checkedAt`, `notChecked`) rather than "Not answering"; a server without clamd says "Off on this server"; times are in the organization's time zone (`timeZone`, its owner's), as the alerts' are.
  With no official signatures loaded (`VERSION` gives the engine alone, as with the test signature, V-24) the card says "None of ClamAV's own signatures are loaded, so there is no signature version or date to show." in place of "Signatures <version>, <date>".
  The card is the last on Organization, Mail, and on a server without the engine it is under "TeamUp Mail is not installed on this server."

### Data model

Migration `0102_virus_scanning` (the next free number on `mail` after 0101; a stage that merges first takes it and this one the next):

```sql
-- One row for the server: what the monitor last saw.
CREATE TABLE virus_scanner_state (
    id                 BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    checked_at         TIMESTAMPTZ,
    answering          BOOLEAN NOT NULL DEFAULT FALSE,
    milter_answering   BOOLEAN NOT NULL DEFAULT FALSE,
    down_since         TIMESTAMPTZ,
    told_down_at       TIMESTAMPTZ,          -- the 10-minute notice of this outage
    engine_version     VARCHAR(40),
    database_version   VARCHAR(40),
    database_date      TIMESTAMPTZ,
    told_stale_at      TIMESTAMPTZ
);

-- A count of what was blocked, never what it was: no name, subject or person.
-- The signature is NULL for mail the milter refused (V-28).
CREATE TABLE virus_blocks (
    id          BIGSERIAL PRIMARY KEY,
    org_id      UUID REFERENCES organizations(id) ON DELETE CASCADE,
    source      VARCHAR(20) NOT NULL CHECK (source IN
                ('mail_in', 'mail_out', 'mail_import', 'compose', 'chat', 'tasks', 'meeting', 'drive', 'picture')),
    signature   VARCHAR(200),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX virus_blocks_org_time ON virus_blocks (org_id, created_at);

-- What the scanner said of a stored file. NULL is a file from before stage 11.
ALTER TABLE attachments ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));
ALTER TABLE drive_items ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));
ALTER TABLE call_message_files ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));

ALTER TABLE mail_imports ADD COLUMN infected INT NOT NULL DEFAULT 0;
ALTER TABLE mail_import_problems DROP CONSTRAINT mail_import_problems_reason_check;
ALTER TABLE mail_import_problems ADD CONSTRAINT mail_import_problems_reason_check
    CHECK (reason IN ('too_large', 'unreadable', 'refused', 'infected'));
ALTER TABLE mail_import_problems ADD COLUMN signature VARCHAR(200);
```

- `virus_blocks` rows older than a year go in the daily sweep; the card reads 30 days.
- `mail_in` and `mail_out` rows come from the engine's webhook event for a milter rejection, matched to the organization by the recipient's or the sender's domain (proven by AV-1; if the engine sends no such event, those two counts are left off the card, which says "Mail refused at the server is not counted").
  **Found by AV-1 (V-28):** the event, `milter.action-reply-code`, carries neither the reply nor any address, so such a row has no signature (the column is nullable for it in migration 0102), and the organization can only be found through the same span's `smtp.rcpt-to` and `smtp.mail-from` events, which the engine posts for every recipient of every session.
  Stage 11d chooses between listening for those (a post for every message the server handles, kept only long enough to match a refusal's span) and leaving the two counts off the card with the sentence above; 11a builds neither.
  **Built in 11d: the listening.** While `TEAMUP_CLAMAV_MILTER` is set, Apply adds `smtp.mail-from`, `smtp.rcpt-to` and `milter.action-reply-code` to the webhook's events (`mailhost.MilterEvents`), and takes them away with the milter.
  The server keeps each session's sender and at most 100 recipients in memory for 15 minutes, at most 20,000 sessions (the least recently seen go first) and 2,000 refusals waiting for their addresses, and writes nothing of them but the count; the counts assume one server receives the webhook, which posts to one address: a refusal whose sender is on an organization's proved domain is one `mail_out` of it (mail apps, TeamUp's screens, TeamUp's own messages), otherwise each organization with a recipient counts one `mail_in`; a refusal posted before its session's addresses is counted once a recipient has come, or by its sender alone a minute later, and one transaction's refusal once.
  A message from outside that only claims an organization's domain as its sender is counted as that organization's `mail_out`, since the events do not say which listener took it (V-28); 11b's refused sends from TeamUp's screens are counted here, once, as `mail_out`.
  The cost is one post a second at most (the webhook's `throttle`) carrying every session's addresses, which is small beside the mail itself; leaving the counts off would have left the card without the one source most viruses come from.
- `scan` `off` is a file stored while the server has no scanner; the download warning says "This file was not checked for viruses." for `off` and "This file was too large to check for viruses." for `too_large`.
  **Owner decision of 31 December 2026:** NULL, a file stored before stage 11, shows no "not checked" warning; only the files TeamUp itself could not scan (`too_large`, `off`) do.
  The line is above Download in Drive's previews and the picture, PDF, audio and video viewers (`data-testid="virus-unscanned"`), and in the risky-download question when the file is also a program or a script.
- Rows from before stage 11 keep NULL and are not scanned (owner decision 5 of 30 December, extended to files; owner decision 3 of 31 December).

### API

| Route | Who | What |
| --- | --- | --- |
| `GET /api/mail/virus-scanning` | `mail.manage` | `{state, since, engineVersion, databaseVersion, databaseDate, blocked: {mail_in, mail_out, mail_import, compose, chat, tasks, meeting, drive, picture}}` for the last 30 days |

Every route that finishes an upload answers 422 with code `INFECTED` and the sentence, or 503 with code `SCANNER_UNAVAILABLE` and the sentence; the web shows each in place.
**Built in 11b:** the codes are `apperrors.CodeInfected` (`"INFECTED"`) and `apperrors.CodeScannerUnavailable` (`"SCANNER_UNAVAILABLE"`), spelt like `FILE_MISMATCH`; `httpx.Error` sends `code`, `filename` and `signature` with them, and passes the 503's sentence through rather than the fallback it gives every other server error.
Every file a page is told about carries `scan` (`clean`, `too_large`, `off`, or null): attachments, Drive items, meeting files and conversation files.
The WebSocket gains nothing: the card is read when opened, and the alerts are notifications.

### Not in stage 11

- Scanning mail already in mailboxes, files already stored, or exports (owner decision 5 of 30 December, and decision 3 of 31 December for files).
- A quarantine: infected mail is refused at SMTP and an infected file never stored, so nothing waits for an administrator to release it.
- A private signature mirror; added only if `freshclam` keeps being refused from the server's address.
- Third-party signature feeds (Sanesecurity and others), scanning of links in mail, and sandboxing of attachments.
- Marks for encrypted or over-limit content inside mail (owner decision 1 of 31 December, second choice).

### Acceptance criteria

Facts (`internal/mailhost`, `internal/virusscan`, against the pinned engine and ClamAV):

- AV-1 A message carrying the EICAR string sent to the engine on port 25 is refused at DATA with 550 naming the signature; a clean one is delivered with `clamav-milter`'s header; the webhook's event for the rejection is recorded (or its absence, which changes the counts as the data model says).
- AV-2 The same message submitted over 465 and through JMAP `EmailSubmission/set` is refused; what `EmailSubmission/set` answers is recorded and turned into the sentence.
- AV-3 The same message written with `Upload` and `Email/import` is taken, unscanned.
- AV-4 With the milter's address pointing at a closed port, mail on port 25 is answered `451 4.3.5`; a refused attachment's blob is gone from the engine afterwards; `clamd` started with only the test database answers `PONG`, a `VERSION` TeamUp parses, and `FOUND` for EICAR in a plain file, a .zip and a base64 attachment.

Backend:

- AV-5 `virusscan.Clamd` streams `INSTREAM` in chunks and reads `OK` and `FOUND <name>`; `PING`, `VERSION`; a closed port, a timeout, `INSTREAM size limit exceeded` and a garbled answer are each `ErrUnavailable`, never clean; no more than 4 scans run at once.
- AV-6 `Apply` writes the `MtaMilter` object with the settings above when `TEAMUP_CLAMAV_MILTER` is set and removes it when it is empty; the milter's `enable` is true.
- AV-7 A chat or task file carrying EICAR, through the single upload and through multipart, is refused with the sentence naming it and the virus, its object is gone from MinIO, no row is written, and one `virus_blocks` row has the source and signature only; a clean one is recorded with `scan` `clean`.
- AV-8 A Drive upload, simple and multipart, a meeting file at send, Save to Drive from mail and a mail attachment shared to chat are each refused the same way when they carry EICAR.
- AV-9 An avatar, a logo, a call background and a call picture carrying EICAR are refused and nothing is saved.
- AV-10 A key that was uploaded but never recorded cannot be downloaded through `/files/download-url`, by its uploader or anybody else, while recorded files, forwarded files and removed files behave as before.
- AV-11 With the scanner unavailable, every finishing path answers 503 with the sentence and keeps the bytes; the same completion retried once the scanner answers finishes.
- AV-12 A file over `TEAMUP_VIRUS_SCAN_MAX_BYTES` is stored with `scan` `too_large` without being sent to the scanner; with the scanner off, files are stored with `scan` `off`.
- AV-13 The composer refuses an attachment carrying EICAR, uploaded or from Drive, naming the file and the virus; a forward keeping an infected attachment is refused at sending and stays a draft with the sentence; with the milter unreachable, sending is refused and the draft kept.
- AV-14 An import of a source with an infected message among clean ones writes the clean ones, counts `infected` 1 and lists it with reason `infected` and the signature; with the scanner unavailable the import pauses with the sentence and finishes once it answers, writing nothing unscanned.
- AV-15 The monitor notifies every holder of `mail.manage` once after 10 minutes down (not at 9), once when it answers again, and once when signatures are more than 3 days old; a second instance sends nothing twice.
- AV-16 "Turn on mailboxes" is refused while the scanner is not configured or not answering, unless `TEAMUP_MAIL_REQUIRE_SCANNER=false`.
- AV-17 `GET /api/mail/virus-scanning` answers the state, versions, date and counts to `mail.manage`, 403 to anybody else, and holds no file name, subject or person.
- AV-18 Files and mail stored before stage 11 are not scanned: no scan runs on reading, downloading, forwarding or exporting them, and their `scan` stays NULL.

UI (`meetings.y-virus-scan.spec.ts`):

- AV-19 A file carrying EICAR dropped into a chat and into Drive shows "<file> carries a virus (<name>) and was not added." in place, and nothing is posted or listed.
- AV-20 An attachment carrying EICAR added in the composer is refused with the sentence, and the message can still be sent without it.
- AV-21 The admin card shows Working, the versions and the date, and the counts rising after AV-19 and AV-20; phone and dark screenshots.
- AV-22 A file stored with `scan` `too_large` shows "This file was too large to check for viruses." above Download.

### Owner decisions on virus scanning (30 December 2026)

1. **Scanner down.** Decided: mail from outside waits (the engine answers 451 and the sending server retries); holders of `mail.manage` are told once it has been down 10 minutes.
2. **One scanner for everything.** Decided: the same scanner scans chat files, meeting files and Drive uploads; an infected upload is refused with a clear message naming the virus.
   Covered here, from the code (V-18, V-20): chat and task attachments (single and multipart), meeting files, Drive (simple and multipart), Save to Drive from mail, mail attachments shared to chat, avatars, the logo, call backgrounds and call pictures; not covered, as they are not uploads: call recordings, stage 10's exports and Drive's zips.
3. **Outgoing mail.** Decided: scanned too, from mail apps over 587 and 465 and from TeamUp's own screens.
4. **Server size.** Decided: production moves from t3.medium (4 GB) to t3.large (8 GB) before any customer turns Mail on, at the owner's go at the time.
5. **What is not scanned again.** Decided: mail already in mailboxes is not re-scanned; only new mail and new imports are.

### Owner decisions (31 December 2026)

The owner accepted every recommendation as written on 31 December 2026; each is now a decision of the owner, cited in this section as "owner decision N of 31 December".

1. **Encrypted and over-limit content.** Decided: pass; mark only files over 256 MiB (and files stored while the scanner is off), with the risky-download warning; encrypted content passes unmarked, because `clamav-milter` cannot accept and mark it (see "Too large or encrypted").
   Second choice: replace `clamav-milter` with Stalwart's MTA hooks calling Go, which can mark encrypted mail with a header and the screens a warning, at the price of inbound mail depending on the TeamUp server being up (a deploy would 451 mail for its seconds) and the whole message travelling as JSON to Go.
   Third choice: block encrypted archives and documents outright (`AlertEncrypted* yes`), which stops some malware and some honest password-protected files.
2. **Uploads while the scanner is down.** Decided: refuse with words, as the table says, so nothing unscanned is ever stored once scanning is on.
   The other choice is to store the file as `off` and let it be downloaded with the warning; it keeps people working through an outage but lets a virus in while it lasts.
3. **Files already stored.** Decided: not scanned, as mail is not (owner decision 5 of 30 December), because a full pass over the bucket would compete with calls on 2 vCPUs for hours and the files were already shared.
   A one-off background pass can be added later if the owner wants it.
4. **The scan limit for files.** Decided: 256 MiB (`TEAMUP_VIRUS_SCAN_MAX_BYTES`), larger files stored and marked.
5. **How often signatures are fetched.** Decided: every 6 hours (`Checks 4`), because each new database blocks scans while `clamd` reloads it (V-3) and an AWS address risks rate limiting (V-9); ClamAV's default is every 2 hours.
6. **Infected mail from outside.** Decided: refused at SMTP with the virus's name, so the sender hears of it and the recipient never does; the other choice, accepting it into a quarantine an administrator can release, needs a quarantine and screens this stage does not build.
7. **The trial before the resize.** Decided: the `test.cognecto.com` trial may run with `TEAMUP_MAIL_REQUIRE_SCANNER=false` until the server is t3.large, as owner decision 3 of 20 December already allows; every customer needs the scanner.

### What the owner must approve or set up

- The resize to t3.large (owner decision 4 of 30 December), and then `COMPOSE_PROFILES=mail,clamav`, `TEAMUP_CLAMD_ADDR=clamav:3310` and `TEAMUP_CLAMAV_MILTER=clamav:7357` in `.env`.

### How the tests run ClamAV

- No test downloads the real signatures: they are about 110 MB (V-10), CI runners share cloud addresses that `freshclam`'s mirror rate limits (V-9), and the tests need only one signature.
- `scripts/clamav/test-db/teamup-test.ndb` holds one body signature, `TeamUp.Test.EICAR`, matching the EICAR string (an `.ndb`, since hash signatures are not for text, V-11); AV-4 proves `clamd` loads it alone and finds the string in a file, a .zip and a message.
- **Locally**: `scripts/test-services.sh up` starts `<prefix>-clamav` through `scripts/clamav/test-clamav.sh`, from the same pinned image, with the test database mounted read-only at `/var/lib/clamav` and the production configuration files unchanged (`DatabaseDirectory` is already `/var/lib/clamav`), on the services' network, with `clamd` published on `+78` and the milter on `+79`.
  Built in 11a (V-25): the container runs `clamd` and then `clamav-milter` with a command of its own instead of the image's start script, which would download the official database and cannot start on a read-only database directory; `CLAMAV_NO_FRESHCLAMD` and `CLAMAV_NO_MILTERD` are then not needed, as nothing starts `freshclam`.
- **The milter is not given to the test engine for good.** `scripts/stalwart/test-engine.sh` is unchanged: a test that wants the milter in front of the engine makes the `MtaMilter` object inside `mailtest.WithServerSettings`, which removes it afterwards, at the address `TEAMUP_TEST_CLAMAV_MILTER` names (`<prefix>-clamav:7357`, or `clamav:7357` in CI).
  Built so in 11a because a milter for the whole engine would be removed by every `Apply` without `TEAMUP_CLAMAV_MILTER` (AV-6), and a test pointing it at a closed port (AV-4, AV-13) would refuse other packages' mail at the same moment; the fact tests also scope its `enable` to their own sender domains (V-31), except AV-3, which needs it on for everything for a few seconds.
- **CI**: the Go job's step "Start the mail engine and Mailpit" starts the ClamAV container first, on `mailnet`, through the same script, which waits for `PONG` and the milter's port; the job's `env:` gains `TEAMUP_TEST_CLAMD` (the published `clamd` port, `127.0.0.1:55478`) and `TEAMUP_TEST_CLAMAV_MILTER` (`clamav:7357`); the browser-test job uses `scripts/test-services.sh up`, as now.
  `clamd` with one signature loads in a second or two and uses tens of MB, so neither job waits or needs a larger runner.
- A test that needs `clamd` calls `virusscantest.Clamd(t)`, which skips when `TEAMUP_TEST_CLAMD` is unset (and CI's guard turns that into a failure); tests that only need a verdict use `virusscantest.Fake`.
  `Fake` answers `TeamUp.Test.EICAR.UNOFFICIAL` (`virusscantest.Signature`), as the real `clamd` does (V-23), for the string as it is, in a stored .zip, behind a PNG header and in a base64 attachment.
- With the test database alone, `VERSION` has no database version or date (V-24), so a browser test of the admin card (AV-21) sees the engine version only; 11d shows that case in words of its own rather than an empty "Signatures" line.
- Server-wide engine settings (the milter's address, for AV-4's closed port) are changed only inside `mailtest.WithServerSettings`, as every other one.

### Size and order of work

Size M (about 1,200 lines of production code, tests not counted), in four PRs into `mail`, each test-first and passing `make check`:

1. **11a, the scanner**: the container, its configuration, the test database, test services and CI, `internal/virusscan` with `Fake`, the fact tests AV-1 to AV-4 and AV-5, migration 0102 (S).
2. **11b, mail**: `Apply`'s milter (AV-6), the composer and sending (AV-13, AV-20), imports (AV-14), "Turn on mailboxes" (AV-16) (S).
3. **11c, files**: `CheckStored` on every path, the download guard, pictures, the `scan` mark and its warning (AV-7 to AV-12, AV-18, AV-19, AV-22) (M).
4. **11d, watching it**: the monitor, the alerts, the counts and the admin card (AV-15, AV-17, AV-21) (S).

11a comes first; 11b and 11c can then be built in parallel; 11d needs the counts both write.

---

## Sender pictures and BIMI

The owner asked on 27 December 2026 that mail from the organization show its logo, and mail from a person their own picture.
Inside TeamUp's own Mail screens TeamUp can do both, for everybody who reads there.
In other people's inboxes the only standard is BIMI, and it shows one logo per sending domain, never a person's photo.
So this section has two parts: sender pictures in TeamUp Mail, and an optional BIMI logo for the primary domain.

### Facts this section relies on

Read on 27 December 2026.

| # | Fact | Source |
| --- | --- | --- |
| B-1 | BIMI's assertion record is a TXT record at `<selector>._bimi.<domain>`, the selector `default` unless the mail names another; `v=BIMI1` must be its first tag, written exactly so (receivers fix no spelling or capitals); `l=` is the logo's address, HTTPS only; `a=` is optional, empty or one HTTPS address of the evidence document (the certificate); an empty `l=` and `a=` together is an explicit "no". | draft-brand-indicators-for-message-identification-15 (31 October 2026), sections 4.3 and 4.4, https://datatracker.ietf.org/doc/html/draft-brand-indicators-for-message-identification-15 |
| B-2 | The domain owner must have a DMARC policy of quarantine or reject on both the organizational domain and the From domain; quarantine must not have a pct below 100; a subdomain policy, if published, must not be none; a receiver does no BIMI when DMARC did not pass, when the policy is none, when sp is none, or when quarantine has pct below 100. | the same draft, sections 1, 2 and 7.1 |
| B-3 | The indicator must be SVG or SVGZ; the draft defers the SVG's own rules to the SVG Tiny PS document, and evidence documents (VMC, CMC) to separate documents. | the same draft, sections 3.4, 3.5, 4.3.2 and 7.6 |
| B-4 | SVG Tiny Portable/Secure: the root `<svg>` has `xmlns="http://www.w3.org/2000/svg"`, `version="1.2"` and `baseProfile="tiny-ps"`; one non-empty `<title>` as a child of `<svg>` (64 characters or fewer, "should"); `<desc>` optional but not empty; no `<image>`, `<switch>`, multimedia, interactivity, linking, scripting or animation; at most 32 kilobytes uncompressed ("should not exceed"); at least two colours; x and y on the root "are not permitted" (section 6.2, and the schema has none). | draft-svg-tiny-ps-abrotman-13 (31 October 2026), sections 2.1 to 2.4, 6.2 and 7, https://datatracker.ietf.org/doc/draft-svg-tiny-ps-abrotman/ ; -12 (1 May 2026) read in full at https://datatracker.ietf.org/doc/html/draft-svg-tiny-ps-abrotman-12 |
| B-5 | The BIMI Group's guide asks for a square aspect ratio, a centred image on a solid background, at most 32 KB, `baseProfile="tiny-ps"` and `version="1.2"`, a `<title>` reflecting the company name, no x or y on the root, no external links or references other than the XML namespaces, and no scripts, animation or interactive elements. | BIMI Group, "Creating BIMI SVG Logo Files" (10 August 2020), https://bimigroup.org/creating-bimi-svg-logo-files/ |
| B-6 | Apple, Google, Yahoo Inc. (Yahoo and AOL), Fastmail, Comcast, Zoho and others support BIMI; Microsoft does not. | BIMI Group, "Where is my BIMI logo displayed?" (last updated May 2025), https://bimigroup.org/bimi-infographic/ |
| B-7 | Gmail shows a logo only with a certificate: a VMC (with the checkmark) or a CMC (without it); Apple Mail documents only a VMC (macOS 13, iOS 16 and later), and whether it takes a CMC is not confirmed; Yahoo and AOL show a logo without a certificate for senders with a good reputation; Fastmail shows it conditionally, with DMARC at enforcement. | Red Sift, "VMC vs CMC" (modified 30 September 2026, providers reviewed 30 July 2026), https://redsift.com/pulse-platform/ondmarc/vmc-vs-cmc |
| B-9 | Google asks for DMARC with p=quarantine or p=reject and "The percent option (pct) must be set to 100", for either policy, and says a logo can take up to 48 hours to show after the record is added; it does not mention sp=. | Google Workspace Admin Help, "Set up BIMI" (last updated 17 December 2026), https://knowledge.workspace.google.com/admin/security/set-up-bimi |
| B-10 | Found on the test engine (Stalwart v1.3.2, slot 4, 28 December 2026): the authserv-id the engine stamps on its Authentication-Results is its `x:SystemSettings.defaultHostname`, which Apply sets to MAIL_HOSTNAME once the primary domain is in the engine; before that it is the container's own host name, so for those few minutes no message from outside is vouched for, which fails safe. | tried by hand: `mail.e2e.test; spf=none ...` after setting it, `31bfa1f0f48a; spf=none ...` before |
| B-8 | A VMC is for a registered trademark or government mark; a CMC is for a mark in prior use (a year of use) or a modified registered mark; both are bought from a certificate authority. | draft-brand-indicators-for-message-identification-15, sections 3.5.1 and 3.5.2 |

### Sender pictures in TeamUp Mail

- The server decides who a sender is, from TeamUp's own tables, in `mailbox.Senders`; the list and the conversation get it on each sender in the answers they already have (`from` on a row, `from` on a message), as `picture` (a URL of this server) and `organization` (true or absent).
  There is no second source: the screens draw what the server says and look nothing up themselves.
- A colleague is an address of the caller's own organization in `mail_addresses` (main, old, removed, or an alias to their one mailbox) whose mailbox is a person's; their `picture` is their stored TeamUp picture, and only when it is this server's own address for it (`/api/users/<their id>/avatar?v=...`), never a URL somebody typed.
- The organization is: `noreply@` on any of its proved domains (whether TeamUp's own messages come from it yet or not), a shared inbox's address, a team address, an alias to several people, and the noreply mailbox.
- Everybody else, including a person of another organization on the same server, gets neither, and shows initials; the lookup only ever reads the caller's own organization, so nothing about another organization's people can leak.
- Only a sender the engine vouches for (`senderVerified`) gets a picture or the logo; a message from outside that only claims a colleague's or noreply@'s address keeps its initials, so a forged From cannot borrow a familiar face.
  The engine vouches only for a message with exactly one From address, and then only by its own verdict, the topmost Authentication-Results whose authserv-id is the mail host's name (MAIL_HOSTNAME), saying dmarc=pass or aligned dkim=pass for the From domain; or because the message has neither a Received nor an Authentication-Results header, as when an account of this server handed it in, and was not brought in from elsewhere (stage 10's `$teamup-imported`).
  A header below the topmost, or stamped with any other name, is whatever the sender wrote; this changed stage 3's rule, which read the topmost header whatever its name, for notifications, trusted pictures and invitations too.
  A person can still put a headerless message into their own mailbox with a mail app (IMAP APPEND); it fools only them.
  In a list row, only the first sender is looked at, the one whose picture the row shows, and only when every message of theirs in the row is vouched for; only those messages' headers are read.
- In a conversation, a message that claims an address TeamUp knows (a colleague's or the organization's) without the engine vouching for it says so above its text: "Could not confirm this came from Asha Patel."; the list says nothing either way and keeps the initials.
- When TeamUp cannot read who the senders are, the list and the conversation still open, with initials, and the log says why.
- Nothing is fetched from outside: no Gravatar, no favicons, no remote pictures, in line with stage 3's rule on outside pictures.
- The same rules apply in a shared inbox, a leaver's mailbox and during audited access; a picture is only ever this server's, so showing one tells nobody outside that the mail was read, and audited access records no more than before.
- The list shows the picture of the row's first sender, the one the row names first, at 36 pixels; the conversation shows each message's sender at 32 pixels, as before.
  The organization's logo sits in a white disc with a border, since logos are drawn for a light background, drawn as large as its shape allows inside the circle, so a wide wordmark keeps nearly the whole width; while the organization has no logo, TeamUp's own mark (the app's icon) stands in.
- A colleague whose stored picture is an address elsewhere (one typed in, or brought from another service) shows initials in Mail, though other screens show that picture: fetching it would be fetching from outside, and TeamUp's picture route serves only pictures it stores; uploading the picture in Settings makes it show in Mail too.
- **Decided here (owner can change):** TeamUp's own messages count as the organization's when they come from `noreply@` (stage 1); while they still go through the setup wizard's SMTP account, its From address is not looked at, because that address can be anybody's (even an administrator's own Gmail) and reading it means opening the stored SMTP secret on every list.

### BIMI: the logo in recipients' inboxes

- Organization, Mail gains an optional card, "Brand logo in inboxes (BIMI)", for holders of `mail.manage`, under Sending.
  It shows every proved domain, each with its own logo, so an organization with several brands gives each its own.
- The administrator uploads an SVG file; the server checks it against B-4 and B-5 and refuses, with one sentence saying what is wrong, a file that: is over 32 KB; is not SVG it can read; has a DOCTYPE or entities; has a top element other than `<svg>` in the SVG namespace; lacks `baseProfile="tiny-ps"` or `version="1.2"`; has x or y on the root; is not square by its viewBox (or, without one, its width and height); lacks exactly one non-empty `<title>` right inside `<svg>`; contains a script, an event handler (`on...`), a picture (`<image>`), a link (`<a>`), animation, `<foreignObject>` or another element the profile leaves out; refers to anything outside the file (an `href` not starting with `#`, a `url(...)` that is not `#...`, a style sheet's `@import`, an `<?xml-stylesheet?>`); or contains an editor's own elements outside `<metadata>`.
  The check is an allowlist: only the profile's elements, each with only the profile's attributes, and inside `<metadata>` only RDF, Dublin Core and Creative Commons, with no attribute but RDF's own; every attribute value is checked for what it could load, and an escape (a backslash), `image-set()`, `src()`, `expression()`, a script address, or a `url()` other than `url(#id)` is refused.
  Two things outside the schema are taken because design programs write them: a style sheet (`<style>` or `style=`) with none of those and no `@` rule at all, read whole however CDATA or comments split it, and an `href` (or `xlink:href`) to `#id` on `<use>` and gradients.
  A UTF-8 byte order mark first is dropped; UTF-16 is refused.
  TeamUp does not check "at least two colours", a "should" of the draft that only a renderer can judge.
- The logo is kept in the database, in `mail_bimi` beside its domain (migration `0095_mail_bimi`), since it is at most 32 KB, tied to the pair of the domain and its organization so it can belong to no other; the same migration lets `mail_dns_checks` hold a `bimi` row and `advice` and `note` columns, because the BIMI row's advice depends on DMARC as well as on its own record, and a "still spreading" note on which DNS servers answered, so neither can be worked out again from what was found.
- It is served at `<TeamUp's address>/bimi/<domain>.svg` (TEAMUP_BASE_URL), to anybody with no session, as `image/svg+xml` with `Cache-Control: public, max-age=3600`, an ETag, `nosniff` and a sandboxing Content-Security-Policy, as it is a document of TeamUp's own origin; a domain with no logo, removed or not proved answers 404 with `Cache-Control: no-store`, and a query string changes nothing.
  The server keeps each logo it served in memory for ten minutes (a miss for thirty seconds, and at most 2,048 names), forgotten at once when the logo or the domain changes, so the public address does not read the database on every fetch.
- The card shows the record to add, `default._bimi.<domain>` TXT `v=BIMI1; l=<that address>; a=<certificate address or nothing>`, with Copy buttons, and takes the HTTPS address of a VMC or CMC certificate (PEM) the organization bought; TeamUp does not buy or make certificates.
- The BIMI row is checked with the domain's other records (Check again, the daily recheck, "still spreading" from the first real install) once a logo is set, and shown on the card rather than among the records every domain needs: it is OK when there is one BIMI record, its `l=` is exactly the served address and its `a=` exactly the certificate entered (or empty with none), and DMARC is as B-2 asks, on the domain and on its organizational domain (found with the public suffix list); otherwise it says which of these is wrong and what to change.
  A TeamUp address that is not HTTPS turns the row red with that reason, since receivers fetch the logo only over HTTPS.
- The daily recheck's notice for it reads "The BIMI record for example.com has stopped working, so your logo may no longer show in recipients' inboxes."
- The card says plainly: Yahoo, AOL and Fastmail can show the logo with this record alone, once DMARC is at quarantine or reject; Gmail also needs a VMC or a CMC, and Apple Mail a VMC, which the organization buys from a certificate authority; receivers keep their own copy, so a new or replaced logo can take a while to show (Google says up to 48 hours, B-9); no standard shows each person's own photo in other people's inboxes.
- DMARC is asked for at pct=100 (when a pct is given) for reject as for quarantine: the draft asks it of quarantine only, Google of both (B-9), and TeamUp asks the stricter.
- Removing a logo removes its certificate address with it, and the dialog says so.
- Routes, under `/api/mail/admin`, needing `mail.manage`: `PUT /domains/:id/bimi` `{svg?, certificateUrl}` (svg left out keeps the logo there; the first save needs one) and `DELETE /domains/:id/bimi`; each domain in `GET /domains` carries `bimi: {logoUrl, previewUrl, certificateUrl, recordName, recordValue, bytes, updatedAt, check}` or null.
  `GET /bimi/:domain.svg` and `HEAD` are outside `/api`.
- Audit rows: `mail.bimi_changed` (the domain, the logo's hash and size, the certificate address) and `mail.bimi_removed`.

### Acceptance criteria

Backend (`internal/webmail`, `internal/mailsetup`):

- SP-1 A message from a colleague's main or old address shows their TeamUp picture; a colleague with no picture, or whose stored picture is not this server's own address, shows none.
- SP-2 `noreply@` any proved domain of the organization, a shared inbox, a team address and an alias to several people show as the organization.
- SP-3 A person of another organization on the same server, and `noreply@` another organization's domain, show as nobody, and the other organization learns nothing of this one's people.
- SP-4 An outside sender, and an unknown address on the organization's own domain, show as nobody.
- SP-5 A message from outside that only claims a colleague's or noreply@'s address shows as nobody; the colleague's own message, handed in by their account, shows their picture.
- SP-6 The list's row and the conversation both carry the picture; recipients carry none.
- SP-9 Only the topmost Authentication-Results stamped with the mail host's name vouches: a pass below the engine's own fail, or stamped by another name, or a name that only starts like it, does not; one header without the other does not; mail brought in from elsewhere does not; DMARC pass and aligned DKIM for a colleague's domain do; a message claiming a known address unvouched is marked so in the conversation, and a row says nothing.
- SP-10 A message with two From addresses vouches for neither, in the list and the conversation.
- SP-11 When the lookup of who senders are fails, the list and the conversation still open, with initials and no warning.
- BI-1 A logo made as the profile says is taken, with or without the XML declaration, and square by width and height alone.
- BI-2 A script, an event handler, a picture, an outside reference (in `href`, `url()`, a style or a style sheet), a link, animation, `<foreignObject>`, a wrong or missing profile, a version other than 1.2, a logo that is not square or has no size, x or y on the root, a missing, empty, nested or doubled title, a file over 32 KB, a DOCTYPE, a style sheet instruction, an editor's element, and anything that is not SVG are each refused with 400 and one sentence naming what is wrong.
- BI-3 Uploading needs `mail.manage` and a proved domain, and the first save a logo; the domain then shows the logo's address and the record to add; each change writes one audit row.
- BI-4 A certificate address that is not HTTPS is refused; one that is goes into the record's `a=`.
- BI-5 The logo is served with no session as `image/svg+xml`, cacheable, sandboxed, with an ETag that answers 304; a domain in capitals finds it; a domain with no logo, or removed, answers 404; removing the logo removes its check and writes an audit row.
- BI-6 Against fake DNS, the BIMI check is OK, missing or wrong for: a record pointing elsewhere, without the certificate or naming an old one, two records, a record whose first tag is not `v=BIMI1`, and a TeamUp address without HTTPS; a timeout is `error`; a record some servers have is still spreading.
- BI-7 The check needs DMARC at quarantine (pct=100) or reject: p=none, quarantine at pct=50, no DMARC, a subdomain whose organization says sp=none, and a strong subdomain under a weak organizational domain each turn it red and say why; the stored row keeps its advice.
- BI-8 Without a logo there is no BIMI row; with one, Check again runs and stores it, and the screen finds it with the logo, not among the records every domain needs.
- BI-9 The recheck's notice for a BIMI record speaks of the logo, not of spam.
- BI-13 The served logo is kept in memory (a change behind TeamUp's back is not seen) and a change through TeamUp is served at once, without its byte order mark; a 404 is never kept; a query string changes nothing.
- BI-14 Another organization's administrator gets 404 for PUT and DELETE of this organization's logo, by the domain's id.
- BI-15 A BIMI record still spreading is stored with its note, and the screen shows it later.
- BI-16 Behind the security headers every answer gets, the logo keeps its own sandboxing policy.
- BI-17 Inside `<metadata>` an XHTML script, a picture with onerror, a style sheet, a link, an SVG script, an event handler and a script address are refused; outside it, an element or attribute outside the profile, an editor's attribute, an href on an element that takes none, an escaped url or import, an import by a string, any other @ rule, image-set(), src(), an import split by CDATA or a comment, and a url split by a CSS comment are refused; RDF metadata and a plain style sheet are taken.

UI (`meetings.y-mail-senders.spec.ts`, vitest in `senders.test.ts` and `admin/bimi.test.ts`):

- SP-7 A colleague's message shows their picture in the list and the conversation, and mail from outside its initials, on a laptop and on a phone, light and dark, with no layout problem at 360 pixels.
- SP-8 The screens never draw a picture that is not this server's, whatever they are told, and draw the organization with its logo or TeamUp's mark.
- BI-10 The administrator uploads a good logo, sees it previewed, the record with Copy buttons and its check, and enters a certificate address that goes into `a=`.
- BI-11 A logo with x and y on its root is refused with the server's sentence.
- BI-12 The logo is served to anybody with no session; removing it, after asking, makes its address answer 404; laptop, phone, light and dark screenshots.

### Decided here (owner can change)

1. Pictures are decided on the server, from TeamUp's own tables, and carried on the senders the read routes already answer, rather than worked out in the browser from the directory, which knows no mail addresses and would have to learn everybody's.
2. Only senders the engine vouches for get a picture or the logo, so a forged From never borrows a colleague's face.
3. TeamUp's own messages count as the organization's only from `noreply@`, not from the setup wizard's SMTP From address (see above).
4. An alias to several people counts as the organization; an alias to one person is that person.
5. A list row shows its first sender's picture, as the row names them first.
6. The logo is kept in the database, not in the files bucket: it is at most 32 KB and is served on every receiver's fetch.
7. The logo is served for an hour of caching at a fixed address (`/bimi/<domain>.svg`), so changing it never needs a DNS change; receivers may keep the old one a while.
8. The BIMI card shows every proved domain (the coordinator's change of 28 December 2026).
9. A TeamUp address that is not HTTPS shows the BIMI row red ("Not right") rather than amber, as nothing but serving TeamUp over HTTPS fixes it.
10. The BIMI row's notice in the daily recheck is sent like the other records', since a logo that stops showing is worth knowing about.
11. "At least two colours" (B-4) is not checked.
12. The card's words say Apple Mail needs a VMC (not "a VMC or CMC"), following B-7.
13. The migration is `0095_mail_bimi` (the next free number on `mail` when it merged, 0088 before the renumbering of 31 December 2026 and 0093 before that of 1 January 2027); stage 10 took the numbers after it, 0097 to 0101, as "Stages" says.
14. The SVG allowlist also takes `<style>`, `style=` and `xlink:href` to `#id`, which the profile's schema leaves out, because design programs write them; each is checked so it can load nothing.
15. DMARC's pct=100 is asked of reject as well as quarantine, as Google asks.
16. Stage 3's rule changes with this section: only the topmost Authentication-Results stamped with the mail host's name vouches for a sender, for notifications, trusted pictures and invitations as for pictures.
17. A colleague whose stored picture lives elsewhere shows initials in Mail rather than TeamUp fetching it.
18. A wide organization logo is a wordmark: the header and the sidebar show it without writing the name again beside it.

---

## How the tests run Stalwart

No Go test that needs Stalwart is ever skipped in CI, because CI fails any run with a skipped test; so Stalwart is a test service like Postgres, MinIO and LiveKit.

- **Locally**: `scripts/test-services.sh up` starts `<prefix>-stalwart` from the same pinned image as production, through `scripts/stalwart/test-engine.sh`, with a test `config.json` (from the template `scripts/stalwart/test-config.json`) whose data store is the database `stalwart_test` on the test Postgres (made by the script when missing), and whose engine account's secret is `stalwart-test`.
  From stage 2 its blobs are in the MinIO test bucket (`teamup-files-test`) under `mail/`, as production keeps them in the Drive bucket, with the bucket's keys in the container's environment; the script makes the bucket when missing, and makes again a container from before that has no keys.
- **One sender**: every test connects from the one machine, so the test configuration switches off the engine's own "Sender IP throttle" (5 connections a second from one address); every other limit stays as in production.
- **Spam verdicts**: the engine's filter scores mail by the sender's real DNS, so the test configuration adds one header rule: a message carrying `X-Teamup-Test: spam` scores 50 and lands in Junk, one carrying `X-Teamup-Test: ham` scores -50 and lands in the Inbox (`mailtest.Msg.Verdict`); everything else in the filter is as in production.
  Its ports are on the slot's base, next to the others in `web/e2e/test-services.env`: `+70` HTTP (8080), `+71` SMTP (25), `+72` submission (587), `+73` submission over TLS (465), `+74` IMAP over TLS (993); its certificate is the engine's own self-signed one, which only the test helpers trust.
- **Every remote delivery goes to Mailpit**: the test configuration's only outbound route is a relay to the Mailpit container, so no test mail ever leaves the machine, and tests read what was sent from Mailpit's API.
- **Its webhook** is not in its configuration (webhooks live in the data store): the server under test makes its own with `Apply`, posting to `http://host.docker.internal:$E2E_PORT/internal/mail/events` as LiveKit's does, and `internal/mailhost`'s event tests make one for `TEAMUP_TEST_STALWART_HOOK_PORT` (`+75`) inside `WithServerSettings`.
- **DNS**: `internal/mailsetup/dnstest` is an in-process DNS server (on `github.com/miekg/dns`) that Go tests fill with records; `cmd/fakedns` wraps it for the browser tests on `+76` (DNS) and `+77` (an HTTP API the specs use to set records), and the server under test gets `TEAMUP_MAIL_DNS_SERVERS=127.0.0.1:<+76>`; `web/e2e/run.sh` starts it for the length of the run.
- **Environment** for `go test`: `TEAMUP_TEST_STALWART_URL`, `TEAMUP_TEST_STALWART_SECRET`, `TEAMUP_TEST_STALWART_SMTP`, `TEAMUP_TEST_STALWART_SUBMISSION` (the 465 port), `TEAMUP_TEST_STALWART_IMAP`, `TEAMUP_TEST_STALWART_HOOK_PORT`, and, found needed while building, `TEAMUP_TEST_STALWART_RELAY` (Mailpit as the engine's container reaches it), `TEAMUP_TEST_STALWART_ROUTE` (the engine's outbound route to Mailpit, `test-mailpit`), `TEAMUP_TEST_MAILPIT_API` and `TEAMUP_TEST_MAILPIT_SMTP`; a test that needs Stalwart calls `mailtest.Engine(t)`, which skips when they are unset (and CI's guard turns that into a failure).
- **CI**: the Go job's step "Start the mail engine and Mailpit" makes the `stalwart_test` database with `psql`, starts Mailpit and Stalwart on a network of their own with ports published on the runner (a container on the host network cannot bind port 25 as Stalwart's unprivileged user), and runs `scripts/stalwart/test-engine.sh`, which waits for `GET /healthz/ready`, routes all outbound mail to Mailpit, keeps blobs in the MinIO the job started (reached through the host), adds the spam verdict rule and opens 587; the job's `env:` gains the variables above.
  The browser-test job uses `scripts/test-services.sh up`, which already starts everything.
- **Isolation**: every test makes its own domain (`t<random>.test`) and its own accounts and deletes them in `t.Cleanup`, so packages run in parallel against one Stalwart.
  Settings that belong to the whole server (the throttle, the largest message, the Junk purge period, the relay route, the webhook) are changed only inside `mailtest.WithServerSettings(t, func())`, which holds a Postgres advisory lock for the duration and puts the settings back afterwards, so two packages never change them at once.

## Stages

Each stage is its own PR into the long-lived branch `mail`, test-first, passing `make check`, with its own What's new entry where people see a change; `mail` reaches `main` once every stage is on it (owner decision 7), and ships from there with Mail off until the owner turns it on.
Migration numbers follow the stage order; a stage that merges out of order takes the next free number.
Mail's migrations were renumbered on 26 December 2026 when `main` was merged into `mail`: `main` took 0074 to 0079 (feeds and API keys) and may already be in production, so stages 1 to 6 moved from 0074-0078 to 0080-0084, and stages 7 and 8 took 0085 and 0086.
They were renumbered again on 31 December 2026 when `main` was merged into `mail` a second time: `main` took 0080 to 0084 (message search by conversation, self chat, channels open by organization, task views and task search) and is in production, so mail's sixteen migrations, 0080 to 0096 with 0092 never used, moved in their order to 0085 to 0100 under the same names.
Stage 11d's `0097_attachments_thumbnail_key`, merged into `mail` after that, became 0101.
On 1 January 2027 `main` took 0085 and 0086 (channel name slugs and hidden conversations), so mail's migrations moved up by two again, in their order and under the same names, to 0087 to 0103.
A server that already ran mail's old numbers is moved by hand with `scripts/mail-renumber-vm.sql`.
Sizes as for Drive: S under 500 lines of production code, M 500 to 1,500, L over 1,500, tests not counted.

| Stage | What | Migration | Size | Depends on |
| --- | --- | --- | --- | --- |
| 1 | The engine (compose, test services, `mailhost`, `Apply`, outbox), mail domains, TXT proof, DNS checks, port-25 test, relay, daily recheck, `noreply@` for TeamUp's own messages, `mail.manage` | 0087 | L | |
| 2 | Turning mailboxes on, address pattern, addresses and reserved addresses, app passwords and mail apps, the MX step, mail in the quota, limits, spam, leavers' safe default | 0088 | L | 1 |
| 3 | Reading in TeamUp: Mail tab, folders, conversations, clean HTML, attachments, search, unread badge, live updates, notifications | 0089 | L | 2 |
| 4 | Writing in TeamUp: compose, reply, forward, drafts, attachments and Drive links, signature, the daily cap | none | M | 3 |
| 5 | Shared inboxes with grants and "handled by", aliases to several people, team addresses, `noreply@`'s automatic reply | 0090 | L | 3 (4 for replying as) |
| 6 | Task from mail, share to chat, save attachments to Drive, out-of-office by hand and from approved leave | 0091 | M | 3 |
| 7 | Calendar invitations in from outside, out from the organizer's address, guests' answers recorded | 0092 | M | 4 |
| 8 | Audited access with `mail.access` and an undeletable audit, the leaver choices | 0093 | M | 3 (5 for read-only views) |
| 9 | Signing in with the work address, the personal email as the recovery email, notices, the Add member work address | 0094 | M | 2 |
| 10 | Bringing mail in (Gmail by app password, other IMAP, Google Workspace and Microsoft 365 connections, Takeout and .mbox files) and taking it out (.mbox zip for oneself, audited export for `mail.access`), catch up, the coming and leaving checklists | 0097 to 0101 | L | 2 (3 for Other folders, 8 for admin export) |
| 11 | Virus scanning with ClamAV: the container, `clamav-milter` for SMTP and JMAP sending, Go's scan of imports, the composer, chat, meeting, Drive and picture uploads, the alert, the admin card | 0102 | M | 4 (10 for imports) |

Why this order:

- Stage 1 changes nothing about where mail goes, so it is safe on a live domain, and it proves the hardest outside parts (port 25 or a relay, SPF, DKIM, reputation) before any person depends on them.
- Stage 2 gives an organization working mail with the least TeamUp code, through mail apps people already have; receiving, IMAP, quotas and spam are proven before screens are built on them.
  Its leaver default (keep receiving, nobody reads) is safe until stage 8.
- Stage 3 before stage 4, because reading on the phone is the most-used part and is useful while people still write in a mail app; writing has its own checks (the cap, sizes, sending as).
- Stage 5 after the screens, because a shared inbox is read only in TeamUp's screens.
- Stages 6 and 7 are the reasons Mail is inside TeamUp rather than beside it, and need the screens; they can be built in parallel once 4 is merged.
- Stage 8 last, because until it ships nobody can read another person's mail at all, which is the safe default, and leavers' mail is kept.
- Stage 10 after the others, because bringing old mail in is only worth it once people can live in TeamUp Mail, and its admin export is stage 8's power carried further; it is needed before cognecto.com moves (Rollout, step 4).
- Stage 11 last, because it needs the 8 GB server and every path it scans (the composer of stage 4, the imports of stage 10) to exist; it is required before any customer turns mailboxes on.

## Rollout

**Owner decision (20 December 2026):** TeamUp Mail is tried first on the subdomain `test.cognecto.com`, not on cognecto.com.

**Owner decision 7 (20 December 2026):** there is no trial per stage and no trial server.
Every stage is built on the long-lived branch `mail`; once all of them are there, `mail` is merged into `main` and deployed (with Mail off, as every deploy), and only then does the `test.cognecto.com` trial start, on the production server, with every stage at once.

- cognecto.com's DNS is at Wix (`ns12.wixdns.net`, `ns13.wixdns.net`), and its MX stays on Google Workspace throughout the trial; nobody's existing mail moves.
- `teamup.cognecto.com` is a CNAME to the EC2 host, and a name that is a CNAME cannot carry other records (MX, TXT), so the trial uses its own subdomain.
- The mail server's host name is `mail.cognecto.com`, an A record (not a CNAME, because an MX target must not be one) to the Elastic IP 13.207.85.73; it serves the trial and later domains alike, and the reverse DNS of the Elastic IP is set to it.
- The trial's records are added in Wix: the TXT proof `_teamup-verify.test.cognecto.com`, MX `test.cognecto.com` to `10 mail.cognecto.com.`, SPF on `test.cognecto.com`, the DKIM keys Stalwart makes under `<selector>._domainkey.test.cognecto.com`, and DMARC on `_dmarc.test.cognecto.com`.
- Trial addresses look like `himanshu@test.cognecto.com`; the trial runs with the owner and a few volunteers, with every stage on from its first day.

Moving cognecto.com later, once the trial has proved itself:

1. Add cognecto.com as a second mail domain in the same organization and prove it with its TXT record; set its SPF (keeping Google's include while Google still sends), DKIM and DMARC records until every check but MX is green.
2. Make cognecto.com the primary domain and give people their cognecto.com addresses (their `test.cognecto.com` addresses stay, as old addresses, delivering).
3. Lower the MX record's TTL a day before; switch cognecto.com's MX from Google to `mail.cognecto.com`; watch the DMARC reports.
4. Keep the Google Workspace subscription for a month as the fallback, and bring the old mail across with stage 10's coming checklist (copy, switch MX, then Catch up).

## Infrastructure the owner must approve

Nothing here is done by a stage's PR: each is an action on AWS, DNS or the server that the owner approves before the stage that needs it is turned on in production.
The code ships with Mail off, so every stage can merge and deploy before any of this happens.

1. **Outbound port 25.**
   AWS blocks outbound port 25 on EC2 until the account asks for it to be lifted, with the "Request to remove email sending limitations" form.
   The request names the Elastic IP (13.207.85.73) and the reverse DNS name (`mail.cognecto.com`), and states the use: one organization's own staff mail, no bulk sending.
   AWS can refuse; until it is lifted, the port-25 test says blocked and the trial uses a relay (point 4).
2. **Reverse DNS (PTR) for the Elastic IP**, today `ec2-13-207-85-73.ap-south-1.compute.amazonaws.com`, set to `mail.cognecto.com` with "Update reverse DNS" on the Elastic IP (it needs the A record first, and may come with the port-25 request).
   Large receivers treat mail from an address whose PTR does not match its greeting name as likely spam.
3. **Security group**: inbound TCP 25, 465, 587 and 993 from anywhere.
   143, 110, 995 and 4190 stay closed; no v1 mail app needs them.
   443 stays nginx's; Stalwart's web port is not published.
   Docker's published ports bypass ufw, so the security group is the real gate.
4. **A relay, if port 25 stays blocked**: Amazon SES in ap-south-1 (an account, `test.cognecto.com` verified there, SMTP credentials, and a production-access request, since SES starts in a sandbox that sends only to verified addresses) or Postmark (an account and a server token).
   Inbound mail never goes through the relay, and AWS does not block inbound port 25.
5. **Server size**: none needed for stages 1 to 10 without ClamAV.
   Stalwart runs with a 768 MB limit and its caches set to fit (S-16), inside the about 2.4 GB free; the trial's few mailboxes use far less.
   ClamAV needs at least 1.2 GiB to hold its signatures and up to 2.4 GiB while it loads new ones; ClamAV's own guidance is 3 GiB minimum and 4 GiB preferred for its container (section 11, V-3), which does not fit beside calls with no swap.
   Stage 11 sets the container's limit to 3 GiB with `ConcurrentDatabaseReload no`.
   **Owner decision 4 of 30 December 2026:** production moves from t3.medium (4 GB) to t3.large (8 GB, about double the price) before any customer turns Mail on, at the owner's go at the time; the `clamav` compose profile is switched on after the resize.
6. **The certificate for `mail.cognecto.com`**: certbot issues it next to `teamup.cognecto.com` (`docs/DEPLOYMENT.md`, step 6), and its renewal hook also copies it to where Stalwart reads it and asks Stalwart to reload.
7. **DNS records in Wix**: the A record `mail.cognecto.com`, and the five trial records listed under Rollout; the setup screen shows the exact values with a live check for each.
   A 2048-bit RSA DKIM key is longer than 255 characters, so it is entered as one value Wix splits; the DKIM check reads it back, so a wrong split shows red rather than failing quietly.
8. **`.env` and the profile**: `COMPOSE_PROFILES=mail` and the four new settings, added on the server when the owner turns the engine on.

## Settled after the first real install (27 December 2026)

The first install on an internet-facing test server (Stalwart 1.3.1, a newly registered domain) found five things the tests could not.

1. A Google Calendar invitation from Gmail, DMARC passing, went to Junk at 6.7 points: 3 for `SEM_URIBL_FRESH15`, because its links named the recipient's own newly registered domain, and 3 for `RCPT_IN_SUBJECT`, because Google puts the guest's address in the subject.
   The engine skips its link checks for its own domains and for its `trusted-domains` list, but it looks a link up by its registrable domain, which for a subdomain such as `test.example.com` is not one of its own.
   Apply now adds the registrable domain of every domain in the engine, and of the mail host name, to `trusted-domains` (it never removes entries: the list is the engine's too), and sets `RCPT_IN_SUBJECT` to 1 point, a hint and never a verdict alone.
   The engine reads its lookup lists only when told to reload them (`ReloadLookupStores`); `ReloadSettings` leaves them as they were.
   So Apply reloads them after adding to the list, and once each time TeamUp starts, so that an entry added earlier counts too; no restart is needed.
   This was the second retest's finding: the entry was listed, but the engine was still using the old list.
2. Every DNS blocklist answered "blocked" because the engine asked them through a public resolver.
   The engine now asks its own recursive resolver, the `unbound` service in the `mail` profile on a small network of its own; Apply points the engine at it over UDP and TCP, so the engine also validates DNSSEC (docs/DEPLOYMENT.md, "The engine's DNS resolver").
   Once the blocklists answered, Google's own sending address scored `RBL_SENDERSCORE_REPUT_0` or `_1` (3.5 to 4 points).
   SenderScore gives a reputation from 0 to 100, which the engine turns into points band by band, and the shared addresses of large providers get low scores, so that one list decided the fate of every Gmail message.
   Apply switches that list (`STWT_RBL_SENDERSCORE_REPUT_IP`) off.
   The engine already ships SenderScore's other list off.
   Spamhaus, Barracuda, SpamCop, Mailspike, DNSWL, SURBL, URIBL and SEM stay on.
3. An invitation that arrived as spam was never read for the calendar, so after Move to Inbox its card said "Invited" with no answer buttons.
   When the mailbox's owner moves a message out of Spam into the Inbox, with Not spam or Move to Inbox, it is no longer spam (Move to Inbox there now also sets `$notjunk` and clears `$junk`), and an invitation in it goes through the same intake as a fresh arrival, with every check of stage 7; one the engine cannot vouch for still goes on nobody's calendar.
4. "Turn on mailboxes" is disabled, with what it needs as its description, until the server would accept it.
5. Right after records are added, some caches keep the earlier "not found" for the zone's negative TTL, so rows flipped between Working and Not found.
   A record the first server lacks or has wrong is asked of each server alone; if any has it as expected, the row is OK with the note "Seen by some DNS servers, still spreading; check again in a few minutes.", and no failing run starts.
   Ownership is proved the same way: a server that has the record is proof it exists.

## Decided here (owner can change)

1. Stalwart's metadata lives in its own database, `stalwart`, on TeamUp's Postgres server, not in TeamUp's schema; TeamUp reads it only through the API.
2. TeamUp keeps no copy of mail; its screens read through Go over JMAP (ADR 0005).
3. The ownership TXT record sits on `_teamup-verify.<domain>`.
4. A full mailbox refuses new mail rather than accepting it over quota.
5. Shared inboxes and leavers' mailboxes count against nobody, only the organization's total.
6. The daily cap is for the organization, not per person, and counts messages, not recipients.
7. The notification default is "Mail from inside the organization", and new mail does not go into the bell's list.
8. On a phone with a mailbox, Mail replaces Settings in the bottom bar; Settings moves to the drawer.
9. Mailboxes cannot be turned off in one click once they hold mail.
10. A leaver's mailbox keeps receiving until stage 8 gives the administrator the choice.
11. Shared inboxes are in TeamUp's screens only, not in mail apps, in v1.
12. Drive links in mail work only inside the organization; the composer warns about outside recipients.
13. Sharing a mail into chat posts a copy, not a link into the mailbox.
14. One automatic reply per person at a time; a manual one wins over one made from leave.
15. `mail.access` is given to no role by the migration.
16. The receiver of a leaver's mailbox does not pay for its bytes.
17. Joining by domain ships with single sign-on, not here.
18. Stage 10's importer is TeamUp's own Go code, not Stalwart's Vandelay; the owner made this decision 1 of stage 10 on 27 December 2026 (section 10, "Owner decisions (27 December 2026)").

## Owner decisions (20 December 2026)

Decisions 6 and 7 were given with stage 2.

1. The trial runs on `test.cognecto.com`; cognecto.com's MX stays on Google until the trial has proved itself, and moving it is adding a second domain and switching its MX (see Rollout).
2. The owner approved this spec, and with it these points from "Decided here": the daily cap is for the organization, not per person (6); a full mailbox refuses new mail (4); on a phone Mail replaces Settings in the bottom bar (8); TeamUp keeps no copy of mail, so ADR 0005 is accepted (2).
3. ClamAV is not part of the trial: the `test.cognecto.com` trial runs with the attachment rules every stage has, ClamAV comes later through `clamav-milter` as its own small stage, and it is required before any customer turns mailboxes on, on a server with 8 GB.
   That stage is stage 11 (section 11), specified on 30 December 2026 with the owner's decisions 1 to 5 of that day: mail from outside waits while the scanner is down, the same scanner scans chat, meeting and Drive uploads, outgoing mail is scanned too, the server moves to t3.large before any customer turns Mail on, and mail already in mailboxes is not scanned again.
4. Stalwart is pinned to one minor version and moved to the newest minor in a monthly PR that runs the whole mail suite (S-1, S-19).
   The engine choice (ADR 0002) is reopened only if a release breaks TeamUp twice.
5. The trial is the owner plus two or three volunteers, each using a mail app and the TeamUp screens, for at least two weeks before cognecto.com moves (from owner decision 7, for all the stages together rather than per stage).
6. Each mailbox's Stalwart account is named after the person's real address, so no extra internal `m-<uuid>@<domain>` address receives mail; TeamUp keeps the engine's id as its link, a changed address keeps the old one as an alias, and a new address is checked against shared inboxes, aliases, team addresses and reserved addresses (see "Identity").
7. Rollout: no trial per stage and no trial server; all stages are built on `mail`, `mail` is merged into `main` and deployed, and only then does the `test.cognecto.com` trial start (see Rollout).

## Open questions for the owner

None remain: the owner settled the last two on 20 December 2026 (owner decisions 4 and 5).

Stage 10's fifteen decisions were settled by the owner on 27 December 2026, each as recommended (section 10, "Owner decisions (27 December 2026)"), and two more on 30 December 2026 ("Owner decisions (30 December 2026)"); none remain open.

Stage 11's seven questions were settled by the owner on 31 December 2026, each as recommended (section 11, "Owner decisions (31 December 2026)"); none remain open.
