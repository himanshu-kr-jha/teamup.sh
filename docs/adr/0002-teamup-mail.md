# 2. TeamUp Mail: opt-in for each organization, on an unmodified Stalwart behind its API

Date: 2026-12-13

Status: accepted

## Context

The owner wants TeamUp to grow into a self-hosted workspace suite in which an organization with its own domain gives its people addresses such as `x.patel@theirdomain.com` and shared addresses such as `orders@`, made inside TeamUp.
The full design is §4 of `.scratch/workspace-suite/proposal.md`; the terms are in `CONTEXT.md`.
Two of its decisions are hard to undo, because accounts, sign-in and the product's licence come to depend on them.

First, many customers already run Google Workspace or Microsoft 365 and use TeamUp only to coordinate.
A domain's mail goes to one place (its MX records), so making TeamUp the mail host for every organization would force those customers to move their mail.

Second, the mail engine (SMTP, IMAP and JMAP, spam filtering, DKIM, queues and retries) is hard and security-sensitive, so TeamUp bundles a proven one: Stalwart.
Stalwart is licensed under AGPL-3.0, with some features under its own paid enterprise licence, while TeamUp is sold under a closed, one-time licence.

## Decision

TeamUp Mail is opt-in for each organization.
An organization that turns it on gets mailboxes on its verified mail domains; one that does not keeps its mail wherever it is, with no change, and signs in with Google or Microsoft if it wants.
In both cases a person's TeamUp sign-in is their company address, wherever that company's mail lives, and password recovery goes to an address outside the mailbox.
Mail domains belong to an organization and are proved with a TXT record, so one server can later carry mail for several organizations without one claiming another's domain.

Stalwart runs unmodified, as its own container, and TeamUp drives it only through its API and configuration.
TeamUp never links Stalwart's code and never patches it; if a change to the engine is ever needed, it is either sent upstream or the choice of engine is reopened.
Every screen a person or an admin sees is TeamUp's, and Stalwart's own admin screens are not shown to customers.
If a feature TeamUp needs sits behind Stalwart's enterprise licence, buying that licence is decided then.

## Consequences

- TeamUp stays closed under its own licence, because two separate programs that talk over an API are not one combined work; the owner is to have a lawyer confirm this boundary, as for the earlier MIT question.
- Identity cannot assume a TeamUp mailbox: sign-in, invitations and recovery must work the same for an organization whose mail is on Google.
- An admin action that would change Stalwart's behaviour beyond its configuration has no place to go, which is deliberate.
- Moving an organization's mail onto TeamUp later (an import over IMAP) and hosting mail for many organizations on one server both stay possible without changing these decisions.
