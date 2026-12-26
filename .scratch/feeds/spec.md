# Feeds: events from any tool into TeamUp

Status: planned, not started (owner decision 24 December 2026: build later)

## The problem

The team wants to hear in TeamUp when something happens in its delivery tools: a pull request opened, a build passed or failed, an image pushed or scanned, a deploy done, a rollback.
Those events come from many tools, not only GitHub and Bitbucket: Tekton runs the pipelines, Harbor holds the images, and scripts on the VMs deploy and roll back.
They should reach a channel (such as `#devteam`, with several projects in it), a person, or a team.

## What a feed is

A feed joins one source and a chosen set of its events to one destination.

- **Sources:** the universal incoming webhook (any tool), and the GitHub and Bitbucket connections TeamUp already has.
- **Destinations:** a channel, a person (a bot message and a notification), or a team (each member).
- **Events chosen:** everything, or a subset; later, filters such as failures only, production only, or some branches or projects.

## The universal incoming webhook

One secret URL per feed: `POST /api/hooks/<token>`.
It understands three kinds of payload.

1. **CloudEvents**, the standard most CI/CD tools already send.
   - Tekton: set the sink in the `config-events` ConfigMap to the feed's URL; every PipelineRun and TaskRun is reported.
   - Harbor: Project, Webhooks, add the endpoint with the CloudEvents payload format; image pushed, scan finished or failed, replication, quota.
   - Argo CD, Knative, Keptn and others through their own notification settings.
2. **Known formats**, told apart by their headers: GitHub, Bitbucket, GitLab and Harbor's default format, each with a card of its own.
3. **A simple JSON** for scripts, VMs and anything that can run `curl`:

```json
{
  "project": "billing-api",
  "event": "deploy.done",
  "status": "success",
  "version": "1.4.2",
  "previous": "1.4.1",
  "environment": "production",
  "text": "Deployed in 2m 10s",
  "url": "https://harbor.example.com/..."
}
```

Events with a meaning of their own: `build.started`, `build.done`, `build.failed`, `deploy.booked`, `deploy.started`, `deploy.done`, `deploy.failed`, `rollback.done`.
Any other event name is shown as a plain card with its text and link.

For the VMs a small dependency-free command, `teamup-notify`, wraps it, for example `teamup-notify rollback.done --version 1.4.1 --from 1.4.2`.
A deploy or rollback script calls it at its end and on failure, or a systemd `OnFailure=` hook does.
TeamUp's own `scripts/deploy.sh` uses it, because only the script knows a deploy was booked, failed or was a rollback; a failed deploy never starts the app, so the app cannot report it.

## How it looks

- Bot messages, a new `bot` kind of message, from a named source ("Tekton", "Harbor", "Deploys", "GitHub").
- Cards: build (pipeline, failing step, duration), image (name, tag, scan result), deploy or rollback (server, version, previous version, duration, result; a rollback in a colour of its own), pull request (CI badge, reviews, merge).
- Every card names its project, so one channel can carry many projects.
- Later, one thread per change: events that share a commit or version join one thread, PR to build to image to deploy, and the first message's status badge follows them.

## Safety and reliability

- Every URL holds its own secret token, stored hashed, replaceable, with a test button; a feed can also require a signature or a header, which Harbor and Tekton can send.
- Size and rate limits on the endpoint; text is plain text, never HTML.
- Events go into a queue and are retried; a delivery id is used once, so a repeat never posts twice.
- Creating, changing and deleting a feed is written to the audit log.

## Decisions

- **Who creates feeds:** organization admins, and the admins of the channel the feed posts to (owner, 24 December 2026).
- **What reaches phones:** failures and rollbacks send a notification; everything else only posts to its channel (owner, 24 December 2026).
- **Order:** the four stages below, starting with the universal webhook (owner, 24 December 2026).

- **Private repositories in a channel:** always show details; whoever creates the feed decides, and every member of the channel sees titles and branches, even without access to the repository (owner, 24 December 2026).
- **One thread per change:** the first message starts a thread and its status badge follows the change; later steps are replies (owner, 24 December 2026).
- **No "waiting for a call" post:** a deploy reports booked, done, failed and rolled back only (owner, 24 December 2026).

## What TeamUp already has

| Piece | Where | Use |
| --- | --- | --- |
| Channels, members, DMs, live updates | `internal/chat`, `internal/websocket` | Where feed messages appear |
| One-level threads | `messages.reply_to`, migration 0014 | One thread per change |
| A kind on every message (default `user`) | `messages.kind` | The new `bot` kind |
| In-app, browser and phone notifications | `internal/notifications` | Failures and rollbacks on phones |
| Muting a channel | `is_muted` | Quieting a busy feed channel |
| Teams | `teams` | Team destinations |
| GitHub and Bitbucket webhooks, signature checked; repositories and pull requests stored | `internal/integrations` (`onPullRequest`, `onCheckSuite`, `onPush`) | Pull request and CI events, already arriving |
| Who can see which repository | `internal/integrations/access.go` | Private repositories |
| Sealed secrets, rate limits, audit log | `internal/secretbox`, `internal/ratelimit`, `internal/audit` | Tokens, flood protection, who made which feed |

Nothing new to run: no separate service, queue system or database; it lives in the TeamUp app and its Postgres.
Nothing to install on Tekton or Harbor beyond pasting the feed's URL.

## Stages

1. [Universal webhook into channels, people and teams, and deploy reports](issues/01-universal-webhook.md)
2. [Cards for Tekton, Harbor, GitLab, and GitHub and Bitbucket into feeds](issues/02-tool-cards.md)
3. [One thread per change](issues/03-thread-per-change.md)
4. [Filters and personal feeds](issues/04-filters-and-personal-feeds.md)
