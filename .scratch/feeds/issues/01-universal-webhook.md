# Stage 1: the universal webhook, and deploy reports

Status: ready-for-agent
Spec: ../spec.md

On its own this stage covers Tekton, Harbor, the VMs' deploys and rollbacks, and TeamUp's own deploys.

## Build

1. Tables: `feeds` (organization, name, source, destination channel, person or team, events chosen, token hash, created by), `feed_events` (the queue: payload, delivery id used once, attempts, delivered at), and the `bot` message kind.
2. `POST /api/hooks/<token>`: reads CloudEvents and the simple JSON of the spec; an optional required signature or header; a body size limit, a rate limit per feed, plain text only.
3. Delivery: an event becomes a bot message in the destination channel, a DM, or each member of a team; failures and rollbacks also notify on phones.
4. Web cards for build, image or scan, and deploy or rollback, with a status colour, project, version and link; a plain card for any other event.
5. A Feeds tab in channel settings: create, copy the URL, choose events, replace the token, send a test event, see the last events; organization admins and the channel's admins only; every change in the audit log.
6. `teamup-notify`, a dependency-free script for VMs, and `scripts/deploy.sh` reporting booked, done, failed and rolled back (no post while it waits for a call) to a feed named in `.deploy.env`.

## Done when

- A Tekton PipelineRun, a Harbor push and a `teamup-notify` call each appear in a channel as the right card, tested end to end against the real stack.
- A failed or rolled-back deploy notifies the channel's members on their phones; a successful one only posts.
- A wrong, replaced or missing token is refused; a repeated delivery posts once; an oversized or flooding sender is refused.
