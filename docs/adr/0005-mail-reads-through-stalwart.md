# 5. TeamUp Mail: TeamUp keeps no copy of mail, and its screens read through the Go server

Date: 2026-12-20

Status: proposed (accepted when the owner approves `.scratch/mail/spec.md`)

## Context

ADR 0002 put an unmodified Stalwart under TeamUp Mail, driven only through its API.
The proposal (§4) wants message metadata in TeamUp's Postgres and bodies and attachments in the same bucket as Drive, so the existing backups cover mail.
TeamUp's own mail screens, on the web and the phone, need to list, read, search and send mail for a person, for the shared inboxes they are granted, and for an administrator's audited access.

There were two ways to feed those screens.
TeamUp could keep its own copy of every message in its own tables, synced from Stalwart, and serve the screens from it.
Or the screens could read live from Stalwart, which speaks JMAP, a protocol made for web clients.

A copy has to be kept in step with everything mail apps change over IMAP (read flags, moves, deletes) all the time, stores every byte twice against a quota the person shares with Drive, and splits "where is this person's mail?" in two for backups and for a later restore.
Once screens, search and integrations are built on a copy, going back means rebuilding all of them.

Stalwart 1.x can keep its data in PostgreSQL and its blobs in S3 at the same time, so its own storage already lands where the proposal wants.

## Decision

TeamUp keeps no copy of mail.
Stalwart keeps its data in its own database, `stalwart`, on TeamUp's Postgres server, and its blobs in the Drive bucket under `mail/`; the nightly backup dumps both databases, and the bucket's versioning covers the blobs.
TeamUp's database holds only TeamUp's facts about mail: domains, addresses, mailboxes, who may open what, app password labels, usage figures, links from tasks and conversations, and audit rows.

TeamUp's screens read and send mail through the Go server, which talks JMAP to Stalwart over the compose network as one engine account that names the person's account in each request.
The browser never talks to Stalwart, and never sends raw JMAP: Go exposes typed `/api/mail` routes, decides who may open which mailbox in one place, cleans every HTML body, and writes the audit for administrators' access.
Stalwart's HTTP port is never published.

## Consequences

- One truth for every message: what a mail app does shows in TeamUp, and the other way round, with no sync to break.
- Mail counts once against the quota, as Stalwart measures it.
- TeamUp's mail screens stop working while Stalwart is down; the rest of TeamUp does not, and the screens say so.
- Search, threading and spam are Stalwart's, so their quality is Stalwart's; TeamUp cannot add its own index of mail without reopening this decision.
- Go holds an engine account that can act as any mail account; only `internal/mailhost` uses it, and only after `internal/mailbox` has said yes.
- Restoring one person's mailbox later means restoring the `stalwart` dump beside the live one and copying that account across over JMAP or IMAP, not filtering TeamUp's rows.
- Stalwart's schema is its own and changes with its versions; TeamUp never reads it with SQL.
