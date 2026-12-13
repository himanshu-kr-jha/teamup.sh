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

**Joining by domain**:
The admin's setting, Off or Admin approval, for whether somebody signing in with an address on a verified domain may join the organization.
