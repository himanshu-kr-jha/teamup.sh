# Feeds: events from your tools in TeamUp

This guide is for organization admins, channel admins and DevOps people.
It shows how to send events from Tekton, Harbor, GitLab, GitHub, Bitbucket, deploy scripts and any other tool into TeamUp, and how to test all of it before you go live.

Every `curl` command, teamup-notify call, sample replay, script and payload here was sent to a real TeamUp server exactly as it is written, and the cards described next to each are the cards it produced.
A browser test, `web/e2e/meetings.y-feedsguide.spec.ts`, runs them again on every change, so they stay true.
The settings you paste into Tekton, Harbor, GitLab, GitHub, Bitbucket, Jenkins and Argo CD themselves were not tried against running copies of those tools, so check them against the documentation of the version you run.

Contents:

1. [What feeds are](#1-what-feeds-are)
2. [Creating a feed in TeamUp](#2-creating-a-feed-in-teamup)
3. [Recipes](#3-recipes)
4. [Filters and personal feeds](#4-filters-and-personal-feeds)
5. [Test it before going live](#5-test-it-before-going-live)
6. [Troubleshooting](#6-troubleshooting)
7. [Security](#7-security)

## 1. What feeds are

A feed joins one source of events to one destination in TeamUp.
Each event becomes a card: a build, an image, a deploy, a pull request, or a plain message.
Every card names its project, so one channel such as `#devteam` can carry many projects.

![A channel with deploy, image and build cards](images/feeds/channel-cards.png)

### Sources

| Source | What it is | How events arrive |
| --- | --- | --- |
| Webhook | Tekton, Harbor, deploy scripts, `curl`, or anything that can send a web request | The tool posts to the feed's own secret URL |
| GitLab | Merge requests, pipelines and pushes | A GitLab project or group webhook posts to the feed's URL, with a secret token |
| GitHub | Pull requests, checks and pushes to the default branch | The organization's GitHub connection, no URL to paste |
| Bitbucket | Pull requests, builds and pushes to the main branch | The organization's Bitbucket connection, no URL to paste |

A webhook feed understands three kinds of body:

- CloudEvents, in binary mode (`Ce-*` headers, as Tekton sends) or structured mode (as Harbor sends).
- Harbor's own default payload format.
- A simple JSON for scripts, described in [3.1](#31-curl-and-the-simple-json).

### Destinations

- A channel: a public channel, a private (group) channel or an announcement channel.
  Direct messages cannot receive a feed.
- A person: they get a read-only conversation named after the feed.
- A team: every member of the team gets their own read-only conversation named after the feed.

One feed can post to several of these at once, up to 20: say a deploy feed into `#deploys`, into `#oncall` for failures only, and to the Platform team.
Each destination can have filters of its own on top of the feed's, and destinations can be added and removed later while the feed keeps its address.
See [Managing where a feed posts](#managing-where-a-feed-posts).

### Who can create which feed

| Who | What they can make | Where |
| --- | --- | --- |
| Organization admin (the "Administer every channel" permission) | A feed to any channel, any person or any team, from any source, any repository | Organization, Feeds, or a channel's Settings, Feeds |
| Channel admin (the channel's owner or one of its admins) | A feed to that channel, from any source, any repository of the connected account | The channel's Settings, Feeds |
| Any member | A feed to themselves, at most 10 | Settings, Profile, My feeds |

Whoever may manage a feed may edit it, send a test, read its last events, add a destination, replace its URL and delete it.
An organization admin manages every feed.
Anybody else manages a feed when they could have made every one of its destinations: each is themselves, or a channel they own or administer.
So a feed an organization admin made for another person is that person's to manage too, and a channel's admins manage a feed that posts only to their channels.

Adding a destination follows the table above: a channel admin may add their own channels and themselves, and only an organization admin may add another person or a team.
A destination may be removed, and its filters changed, by whoever manages the feed, by the admins of a destination channel for their own channel, and by a person for themselves.
A feed always keeps at least one destination: to stop it altogether, delete it.
A personal feed posts only to its maker and takes no other destination.

A channel's Feeds tab lists every feed that posts there, those that also post elsewhere included.
For a feed they do not manage, a channel admin sees where else it posts, but not its address, and may only remove their own channel or change its filters.
A private channel is named only to its members and to organization admins; anybody else sees "a private channel".

Anybody else is told the feed does not exist.
Every create, change, URL replacement, delete, and every destination added, changed or removed is written to the audit log.

### What reaches phones

Only failures and rollbacks notify people.
That is any event whose status is `failure` (such as `build.failed`, `deploy.failed`, `scan.failed`), and every `rollback.*` event.
They ring the bell and every device of each member of the conversation, except members who set that channel's notifications to none.
Everything else only posts its card.

A Harbor scan that finished and found High or Critical vulnerabilities is an amber warning card.
It notifies nobody: only a scan that failed to run is a failure.
A test event never notifies anybody.

### One thread per change

Events about the same change are gathered in one thread, from build to image to deploy to rollback.
The first event of a change starts the thread, and its card carries a badge that follows the change: built, scanned, deployed, rolled back, failed, merged or closed.
Later events of the change are replies in that thread.

![A change's thread: build, image, scan, deploy and rollback](images/feeds/change-thread.png)

TeamUp joins events on, in order:

1. The same pull request or merge request.
2. The same commit (7 to 64 hexadecimal characters; a short commit matches its full one).
   An image tag or a version that looks like a commit counts as one.
3. The same project and version (`v1.4.2` and `1.4.2` are the same).
   A rollback joins the thread of the version it took back, which is its `previous`.

Threads gather across feeds: a Tekton build, a Harbor push and a deploy script's report land in one thread when they post to the same channel.
A thread stays open for 14 days after its last event; a later event starts a new one.
A failure or a rollback holds the badge until that same step succeeds again, or a later step succeeds.
In a person's or a team's feed conversation, threads are read-only like the rest of it.

### Filters

A feed posts the events you choose.
On top of that, filters can narrow it to failures only, some environments, some projects and some branches.
See [section 4](#4-filters-and-personal-feeds).

## 2. Creating a feed in TeamUp

### Where

- For a channel: open the channel, click Channel settings (the gear in its header), then the Feeds tab.
  Only the channel's admins and organization admins see this tab.
- For anywhere: Organization, then the Feeds tab.
  It lists every feed of the organization and is for organization admins.
- For yourself: Settings, then Profile, then My feeds.

![The Feeds tab of a channel](images/feeds/feeds-tab.png)

### Steps

1. Click New feed.
2. Name: shown as the sender of its messages, such as `Tekton` or `Production deploys`.
3. Receives from: Webhook, GitLab, GitHub or Bitbucket.
   For GitHub and Bitbucket, also choose the repository, or every repository.
4. Posts to: one place or several.
   From a channel's settings the channel is already chosen, and you can add others under Also posts to; from My feeds it posts to you only.
   Pick the kind (a channel, a person or a team), then which one, as many times as you need; click the cross on a chosen place to drop it.
5. Project: optional.
   It is shown on events that name no project of their own.
6. Tekton Dashboard: optional, webhook feeds only.
   Its address, such as `https://tekton.example.com`, gives a link to the run on Tekton events that carry no link.
7. Events: Everything, or the events you want, by group (Builds, Tasks, Images, Deploys, Code, Other events).
   "Any other event" covers every event name TeamUp has no meaning for, such as `db.migrated`.
8. Only some events: optional filters, see [section 4](#4-filters-and-personal-feeds).
9. Who may send to it, for webhook feeds:
   - Anyone with the address: the URL is the only secret.
     This is what Tekton needs, as it cannot add a header.
   - A header: the sender must also send a header with a secret TeamUp makes.
     The header is `Authorization` unless you name another.
   - A signature: the sender signs each body with HMAC-SHA256 under a key TeamUp makes.

   A GitLab feed always checks the secret token GitLab sends, and GitHub and Bitbucket feeds are signed by their connection.
10. Click Create feed.

![The new feed form](images/feeds/new-feed-form.png)

TeamUp then shows the feed's address, and its secret when it has one, once.
Copy them now: TeamUp keeps only a hash of the token, so nobody can show it again.
The dialog also has ready-to-paste setup for teamup-notify, Tekton, Harbor and curl, already filled in with this feed's address.

![The new feed's address and its setup snippets](images/feeds/new-feed-ready.png)

### Managing a feed

Each feed in the list shows its source, project, filters, the last four characters of its address, how many events it takes, when the last one arrived, and how many failed this week.
Its buttons:

- Edit: change the name, project, events, filters and how it is verified.
  Changing the verification makes a new secret, shown once.
- Add destination: post somewhere else too; see below.
- Send test: posts a test card, "Test event", whatever the feed's events and filters are.
  It notifies nobody.
- Last events: the newest 50 events, with their state, refreshed every few seconds while open.
  See [6.3](#63-last-events-states).
- Replace URL: gives the feed a new address.
  The old one stops working at once, so give the new one to whatever sends to it.
  GitHub and Bitbucket feeds have no address, so they have no such button.
- Delete: the feed stops receiving and its address stops working.
  Messages it already posted stay where they are.

### Managing where a feed posts

Under Posts to, each feed lists its destinations, one line each, with that destination's own filters.

- Add destination: choose a channel, a person or a team, and optionally filters for it alone.
  The feed's address and secret stay as they are, so nothing that sends to it changes.
  The new place gets events from then on; earlier events are not posted there.
- Filters: change the filters of that destination only.
- Remove: stop posting there.
  Messages already posted stay.
  Removing a person or a team archives the conversation with the feed of each person it no longer reaches; anyone the feed still reaches another way, as a person or through another of its teams, keeps theirs.
  An archived conversation opens again the next time the feed posts to that person.
  There is no Remove on a feed's only destination.
  A feed left posting only to the person who made it becomes their personal feed and counts towards their 10; when they have 10 already, the removal is refused.

A destination that is gone (its channel was archived or deleted, its person left, its team was deleted) stays on the list in amber with the reason, and nothing is posted there.
Every other destination carries on.
If the channel is unarchived, or the person comes back, it posts again from the next event.

## 3. Recipes

### Before you start

Make a feed first, as in section 2, and keep its address and secret at hand.
The examples below read them from two shell variables, so you can paste them as they are:

```bash
export FEED_URL='https://teamup.example.com/api/hooks/tuf_paste-the-rest-of-your-address'
export FEED_SECRET='paste-the-secret-if-the-feed-has-one'
```

To replay the sample payloads TeamUp's own tests use (they are in `internal/feeds/testdata` of a TeamUp checkout), define this helper in `bash`.
It posts a sample's body with the headers its tool sends, and needs `jq` and `curl`:

<!-- verify {"prelude": true} -->
```bash
send_sample() { # send_sample FILE [extra curl options]
  local file=$1 headers=() line
  shift
  while IFS= read -r line; do headers+=(-H "$line"); done < <(
    jq -r '.headers | to_entries[] | select(.key != "X-Gitlab-Token") | "\(.key): \(.value)"' "$file")
  jq -c .body "$file" | curl -sS -X POST "$FEED_URL" "${headers[@]}" "$@" --data-binary @-
  echo
}
```

Each sample is a real event's shape, so it is the quickest way to see each tool's cards before the tool itself is set up.
A sample sent twice to one feed is a duplicate the second time: the answer says `"duplicate":true` and nothing is posted again.

A feed answers every accepted event with `202 Accepted` and a body such as:

```json
{"duplicate":false,"id":"7b0c5f8e-2a3d-4c1b-9e6f-0d8a7b6c5e4f","state":"pending"}
```

`pending` means it is queued and is posted within a second or two.
`skipped` means it was received but the feed does not post it: an event it does not choose, or one its filters drop.

### 3.1 curl and the simple JSON

Anything that can send a web request can post the simple JSON.
Only `event` is required.

<!-- verify {"feed": "deploys", "expect": [["deploy.done", "Deployed 1.4.2 to production"]]} -->
```bash
curl -sS -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' \
  --data-binary '{
    "event": "deploy.done",
    "project": "billing-api",
    "version": "1.4.2",
    "previous": "1.4.1",
    "environment": "production",
    "server": "vm-3",
    "commit": "a1b2c3d",
    "durationSeconds": 130,
    "text": "Deployed in 2m 10s"
  }'
```

This posts a green deploy card, "billing-api: Deployed 1.4.2 to production", with the server, the versions, the commit and the time it took.

The fields:

| Field | Type | What it is |
| --- | --- | --- |
| `event` | string, required | 1 to 100 of `a-z`, `0-9`, `.`, `-` and `_`; upper case is made lower case |
| `project` | string | The project; without it, the feed's own project |
| `status` | string | `success`, `failure`, `running`, `pending`, `cancelled`, `warning` or `info`; also `ok`, `passed`, `failed`, `error`, `canceled`, `aborted`, `started`, `in_progress`, `queued`, `booked`. Without it, the event's own status |
| `title` | string | The headline, up to 200 characters; without it, one made from the event |
| `text` | string | Details, plain text, up to 2000 characters; line breaks are kept |
| `url` | string | A link, `http` or `https` only; anything else is dropped |
| `version` | string | The version built or deployed |
| `previous` | string | The version before it; for a rollback, the version taken back |
| `environment` | string | Such as `production` |
| `server` | string | Which server |
| `commit` | string | The commit, up to 64 characters |
| `branch` | string | The branch, up to 200 characters |
| `durationSeconds` | number | How long it took; a string holding a number works too |
| `occurredAt` (or `time`) | string | When it happened, RFC 3339 such as `2026-12-24T14:30:00Z`; without it, when TeamUp received it |
| `deliveryId` | string | Makes a retry safe: a second event with the same id to the same feed is a duplicate and is not posted again |

Short text fields (`project`, `version`, `previous`, `environment`, `server`) are cut at 120 characters.
A number where a string is expected is written out, so `"version": 2` is `2`.
Unknown fields are ignored.
Instead of `deliveryId` you can send the `Idempotency-Key` or `X-Delivery-Id` header.
Without any of them every request posts, even an identical one.
Ids are remembered for 30 days.

Events with a meaning of their own, and the card each draws:

| Events | Card | Status when none is sent |
| --- | --- | --- |
| `build.queued`, `build.started`, `build.running`, `build.done`, `build.failed`, `build.cancelled` | Build | pending, running, running, success, failure, cancelled |
| `task.queued`, `task.started`, `task.running`, `task.done`, `task.failed`, `task.cancelled` | Build (one task) | as for builds |
| `image.pushed`, `image.pulled`, `image.deleted` | Image | success, info, info |
| `scan.done`, `scan.failed`, `scan.stopped` | Image with its scan | success, failure, cancelled |
| `replication.done`, `replication.failed`, `quota.warning`, `quota.exceeded`, `retention.done` | Image | success, failure, warning, warning, info |
| `deploy.booked`, `deploy.started`, `deploy.done`, `deploy.failed` | Deploy | pending, running, success, failure |
| `rollback.done`, `rollback.failed` | Deploy, in the rollback colour, and always notifies | success, failure |

Any other name is a plain card with its title and text, such as `db.migrated` or `backup.done`.
Its status comes from its last part: `.failed`, `.failure` and `.error` are failures, `.done`, `.succeeded` and `.success` are successes, `.started` is running, and anything else is info.
Pick the event that matches the outcome, such as `build.failed` rather than `build.done` with a failure status: the status sets the colour and whether phones ring, but the headline comes from the event.

<!-- verify {"feed": "deploys", "expect": [["db.migrated", "Applied 3 migrations"]]} -->
```bash
curl -sS -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: billing-api-migration-0074' \
  --data-binary '{"event":"db.migrated","project":"billing-api","title":"Applied 3 migrations","text":"0072_invoices\n0073_reminders\n0074_indexes"}'
```

This posts a plain card, "billing-api: Applied 3 migrations", with the three lines as its text.

#### With a header

If the feed asks for a header, send it with the secret TeamUp showed.
This feed was made with the header named `X-Feed-Token`:

<!-- verify {"feed": "header", "expect": [["deploy.started", "Deploy started 1.4.2 to staging"]]} -->
```bash
curl -sS -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' \
  -H "X-Feed-Token: $FEED_SECRET" \
  --data-binary '{"event":"deploy.started","project":"billing-api","version":"1.4.2","environment":"staging"}'
```

A feed made with the default header name expects `Authorization: <secret>` instead, with nothing before the secret.

#### With a signature

If the feed asks for a signature, sign the exact bytes you send with HMAC-SHA256 under the signing key, and send it as `X-TeamUp-Signature: sha256=<hex>`.
TeamUp also accepts the same thing in `X-Hub-Signature-256`, which some tools already send.

<!-- verify {"feed": "signed", "expect": [["deploy.done", "Deployed 2.0.0 to production"]]} -->
```bash
body='{"event":"deploy.done","project":"payments","version":"2.0.0","environment":"production"}'
sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac "$FEED_SECRET" | sed 's/^.* //')
curl -sS -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' \
  -H "X-TeamUp-Signature: sha256=$sig" \
  --data-binary "$body"
```

Sign the body exactly as it goes out: a changed space or a trailing newline is a different body, and the feed answers `401`.
`openssl dgst -hmac` puts the key in the command's arguments, where other users of the machine can see it with `ps`.
On a shared machine, use teamup-notify (3.2), which signs without that, or sign in your own language.
The same in Python 3, with nothing to install:

<!-- verify {"feed": "signed", "lang": "python", "expect": [["deploy.done", "Deployed 2.0.1 to production"]]} -->
```python
import hashlib, hmac, json, os, urllib.request

body = json.dumps({"event": "deploy.done", "project": "payments", "version": "2.0.1", "environment": "production"}).encode()
sig = hmac.new(os.environ["FEED_SECRET"].encode(), body, hashlib.sha256).hexdigest()
req = urllib.request.Request(os.environ["FEED_URL"], data=body, method="POST", headers={
    "Content-Type": "application/json",
    "X-TeamUp-Signature": "sha256=" + sig,
})
print(urllib.request.urlopen(req).read().decode())
```

### 3.2 teamup-notify, from a VM or a deploy script

`teamup-notify` is one POSIX `sh` file that sends the simple JSON.
It needs only `curl`, and `openssl` when it signs.
It keeps the address and the key out of every command line, signs without exposing the key, sends a delivery id so its own retries never post twice, and retries three times on no answer, `429` and `5xx`.

Every TeamUp server hands it out at `/teamup-notify`.
Set `TEAMUP_URL` to your TeamUp's address, then download it:

<!-- verify {"feed": "deploys", "expect": [], "check": "teamup-notify-download"} -->
```bash
export TEAMUP_URL=https://teamup.example.com
curl -fsSL "$TEAMUP_URL/teamup-notify" -o teamup-notify
sh teamup-notify --help | head -n 1
```

It prints `usage: teamup-notify EVENT [options]`.
Then install it:

```bash
sudo install -m 755 teamup-notify /usr/local/bin/teamup-notify
```

Put the feed's settings in `/etc/teamup-notify.env`, mode 600, owned by the user that runs your scripts.
It is `KEY=VALUE` lines, read and never run:

<!-- verify {"config": true} -->
```bash
TEAMUP_NOTIFY_URL=https://teamup.example.com/api/hooks/tuf_paste-the-rest-of-your-address
TEAMUP_NOTIFY_PROJECT=billing-api
TEAMUP_NOTIFY_ENVIRONMENT=production
#TEAMUP_NOTIFY_SECRET=tus_the-signing-key        # when the feed asks for a signature
#TEAMUP_NOTIFY_HEADER=X-Feed-Token: tuh_the-value # when the feed asks for a header
```

Then, at the end of a deploy or rollback script, and in its failure path:

<!-- verify {"feed": "deploys", "notify": true, "expect": [["deploy.booked", "Deploy booked 1.5.0 to production"], ["deploy.started", "Deploy started 1.5.0 to production"], ["deploy.failed", "Deploy failed 1.5.0 to production"]]} -->
```bash
teamup-notify deploy.booked --version 1.5.0 --from 1.4.2 --text "Booked for 20:00 IST" --server vm-3
teamup-notify deploy.started --version 1.5.0 --from 1.4.2 --server vm-3
teamup-notify deploy.failed --version 1.5.0 --from 1.4.2 --text "migration 0075 failed" --server vm-3
```

<!-- verify {"feed": "deploys", "notify": true, "expect": [["rollback.done", "Rolled back to 1.4.1 in production"]]} -->
```bash
teamup-notify rollback.done --version 1.4.1 --from 1.4.2 --duration 48 \
  --text "Rolled back after a failed health check" --server vm-3
```

The first block posts a deploy booked, a deploy started and a red "Deploy failed 1.5.0 to production", which notifies the channel; they share one thread, as they share the version.
The second posts "Rolled back to 1.4.1 in production" in the thread of 1.4.2, the release it took back, and notifies the channel.

`teamup-notify` takes any event name, not only these: `teamup-notify backup.done --text "nightly backup, 12 GB"` posts a plain card.

| Option | Sent as | Default |
| --- | --- | --- |
| `EVENT` (first word) | `event` | required |
| `--project NAME` | `project` | `TEAMUP_NOTIFY_PROJECT` |
| `--status STATUS` | `status` | the event's own |
| `--version V` | `version` | |
| `--from V` | `previous` | |
| `--env NAME` | `environment` | `TEAMUP_NOTIFY_ENVIRONMENT` |
| `--server NAME` | `server` | the machine's `hostname` |
| `--title TEXT` | `title` | made from the event |
| `--text TEXT` | `text` | |
| `--link URL` | `url` | |
| `--commit SHA` | `commit` | |
| `--branch NAME` | `branch` | |
| `--duration SECONDS` | `durationSeconds` | |
| `--id ID` | `deliveryId` | a new random id per call |
| `--feed-url URL` | the address | `TEAMUP_NOTIFY_URL` |
| `--secret KEY` | signs the body | `TEAMUP_NOTIFY_SECRET` |
| `--header 'Name: value'` | a header the feed requires | `TEAMUP_NOTIFY_HEADER` |
| `--timeout SECONDS` | per attempt | 10 |
| `--dry-run` | prints the JSON, sends nothing | |
| `--quiet` | prints nothing on success | |

Settings come from the flags, then the environment, then the first config file that exists of `$TEAMUP_NOTIFY_CONFIG`, `/etc/teamup-notify.env` and `~/.config/teamup-notify.env`.
A flag holding the key, such as `--secret`, shows in `ps`, so keep keys in the file or the environment.
Pass the same `--id` again when your own script retries one report, so it is posted once.

Exit codes: 0 accepted (or already delivered), 2 usage, 3 not configured, 4 refused by the feed (it says why: 400, 401, 404 or 413), 5 could not deliver after three attempts.
A deploy script should not fail because a report could not be sent, so end the call with `|| true`.

A `systemd` service can report its own failure with `OnFailure=`:

```ini
# /etc/systemd/system/billing-api-deploy.service
[Unit]
Description=Deploy billing-api
OnFailure=teamup-notify-failed@%n.service

[Service]
Type=oneshot
ExecStart=/opt/billing-api/deploy.sh
```

```ini
# /etc/systemd/system/teamup-notify-failed@.service
[Unit]
Description=Tell TeamUp that %i failed

[Service]
Type=oneshot
ExecStart=/usr/local/bin/teamup-notify deploy.failed --text "%i failed; see journalctl -u %i"
```

### 3.3 Tekton

Tekton Pipelines reports every PipelineRun and TaskRun as a CloudEvent to one address, its sink.
Point the sink at a feed whose "Who may send to it" is Anyone with the address: Tekton cannot add a header or sign.

Newer Tekton Pipelines read the sink from the `config-events` ConfigMap:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: config-events
  namespace: tekton-pipelines
data:
  formats: tektonv1
  sink: https://teamup.example.com/api/hooks/tuf_paste-the-rest-of-your-address
```

Or patch it in place, as the feed's Tekton tab shows:

```bash
kubectl patch configmap config-events -n tekton-pipelines --type merge \
  -p "{\"data\":{\"sink\":\"$FEED_URL\"}}"
```

Older Tekton Pipelines, which have no `config-events`, read it from `default-cloud-events-sink` in `config-defaults`:

```bash
kubectl patch configmap config-defaults -n tekton-pipelines --type merge \
  -p "{\"data\":{\"default-cloud-events-sink\":\"$FEED_URL\"}}"
```

Tekton picks the change up without a restart.

What posts, with a feed's default events:

| Tekton reports | Event | Card |
| --- | --- | --- |
| A PipelineRun started | `build.started` | "build-and-push started" |
| A PipelineRun succeeded | `build.done` | "build-and-push passed", with the run, the time it took and the commit |
| A PipelineRun failed | `build.failed` | "build-and-push failed", red, notifies, with the failing task and step when Tekton names them |
| A PipelineRun cancelled or stopped | `build.cancelled` | "release cancelled" (Tekton reports these as failed; TeamUp tells them apart by the reason) |
| A TaskRun failed | `task.failed` | "unit-tests failed", red, notifies, with the failing step |

`build.running`, `build.queued` and the other `task.*` events are not chosen by default, so a busy cluster does not fill the channel; choose them in the feed's events if you want them.
Events of Tekton Triggers and other Tekton components are posted as plain cards under their own type, if the feed chooses "Any other event".

What TeamUp reads from a run, so you can make the cards say more:

| On the PipelineRun | Shown as |
| --- | --- |
| label `teamup.dev/project` | the project (else the feed's project, else `app.kubernetes.io/part-of`, else the pipeline's name) |
| annotation `teamup.dev/url` | the card's link (else Pipelines as Code's log link, else the feed's Tekton Dashboard) |
| param `revision`, `git-revision`, `commit`, `commit-sha`, `git-sha` or `sha` | the commit (Pipelines as Code's `sha` label first) |
| param `branch` or `git-branch` | the branch (Pipelines as Code's branch first) |
| param `version`, `image-tag` or `tag` | the version |

Give runs the commit and the version, and their build joins the image, the deploy and the rollback of that change in one thread.

To see these cards before your cluster is pointed at TeamUp, replay Tekton's samples with `send_sample` from [Before you start](#before-you-start):

<!-- verify {"feed": "tekton", "expect": [["build.done", "build-and-push passed"], ["build.failed", "build-and-push failed"], ["task.failed", "unit-tests failed"], ["build.cancelled", "release cancelled"]]} -->
```bash
send_sample internal/feeds/testdata/tekton-pipelinerun-successful.json
send_sample internal/feeds/testdata/tekton-pipelinerun-failed.json
send_sample internal/feeds/testdata/tekton-taskrun-failed.json
send_sample internal/feeds/testdata/tekton-pipelinerun-cancelled.json
```

#### From inside a pipeline instead

If you cannot change the cluster's sink, a pipeline can report itself from a `finally` task.
This one sends `build.done` or `build.failed` with the commit and the version, to the address kept in a Secret named `teamup-feed`:

```bash
kubectl create secret generic teamup-feed -n ci --from-literal=url="$FEED_URL"
```

<!-- verify {"feed": "sandbox", "run": "script", "vars": {"$(params.status)": "Failed", "$(params.revision)": "c0ffee1234567890c0ffee1234567890c0ffee12", "$(params.version)": "1.5.1", "$(context.pipelineRun.name)": "build-and-push-r2d2x"}, "expect": [["build.failed", "build-and-push failed"]]} -->
```yaml
  finally:
    - name: tell-teamup
      params:
        - name: status
          value: $(tasks.status)
        - name: revision
          value: $(params.revision)
        - name: version
          value: $(params.version)
      taskSpec:
        params:
          - name: status
          - name: revision
          - name: version
        steps:
          - name: post
            image: curlimages/curl:8.11.1
            env:
              - name: FEED_URL
                valueFrom:
                  secretKeyRef:
                    name: teamup-feed
                    key: url
            script: |
              #!/bin/sh
              case "$(params.status)" in
                Succeeded|Completed) event=build.done verb=passed ;;
                *) event=build.failed verb=failed ;;
              esac
              curl -sS -X POST "$FEED_URL" -H 'Content-Type: application/json' \
                --data-binary "{\"event\":\"$event\",\"project\":\"billing-api\",\"commit\":\"$(params.revision)\",\"version\":\"$(params.version)\",\"title\":\"build-and-push $verb\",\"deliveryId\":\"$(context.pipelineRun.name)\"}"
```

Tekton fills in the `$(...)` values before the script runs; `$(tasks.status)` is `Succeeded`, `Completed`, `Failed` or `None`.

### 3.4 Harbor

Harbor sends webhooks per project.
Make a webhook feed with "Who may send to it" set to A header, keeping the header name `Authorization`.

In Harbor:

1. Open the project, then Webhooks, then New webhook.
2. Name: `TeamUp`.
3. Notify type: `http`.
4. Payload format: `CloudEvents` (Harbor 2.8 and later; older Harbor sends its default format, which TeamUp reads too).
5. Event type: tick Artifact pushed, Artifact deleted, Scanning finished, Scanning failed, Replication status changed, Quota exceed, Quota near threshold, and Tag retention finished.
   Artifact pulled and Scanning stopped also arrive, but the feed does not post them unless you choose them.
6. Endpoint URL: the feed's address.
7. Auth Header: the secret TeamUp showed, as it is (`tuh_...`).
   Harbor sends it as the `Authorization` header.
8. Verify Remote Certificate: leave it on when TeamUp has a real certificate.
9. Click Add, then push an image to see it arrive.

What posts:

| Harbor reports | Event | Card |
| --- | --- | --- |
| Artifact pushed | `image.pushed` | "Image pushed library/billing-api:1.4.2", "Pushed by robot$ci-pusher" |
| Artifact deleted | `image.deleted` | "Image deleted ..." |
| Scanning finished | `scan.done` | "Scan finished", "12 vulnerabilities, 9 fixable", with counts by severity; amber when High or Critical, and it notifies nobody |
| Scanning failed | `scan.failed` | "Scan failed", red, notifies |
| Replication status changed | `replication.done` or `replication.failed` | "Replicated", "2 copied"; a failed one is red and notifies |
| Quota near threshold, Quota exceed | `quota.warning`, `quota.exceeded` | amber, with Harbor's details |
| Tag retention finished | `retention.done` | "Old tags cleaned up", "3 of 10 kept" (not posted by default) |

The project shown is the Harbor repository's name, such as `billing-api`.
An image tagged with a version or a commit joins that change's thread.

To try it first, replay Harbor's samples; this feed wants its header, so pass it:

<!-- verify {"feed": "harbor", "expect": [["image.pushed", "Image pushed library/billing-api:1.4.2"], ["scan.done", "Scan finished"]]} -->
```bash
send_sample internal/feeds/testdata/harbor-artifact-pushed.json -H "Authorization: $FEED_SECRET"
send_sample internal/feeds/testdata/harbor-scan-completed.json -H "Authorization: $FEED_SECRET"
```

The scan's card is amber: it found two High vulnerabilities.

Harbor's default payload format, sent by older Harbor or when Default is chosen, gives the same cards:

<!-- verify {"feed": "harbordefault", "expect": [["image.pushed", "Image pushed library/billing-api:1.4.2"]]} -->
```bash
send_sample internal/feeds/testdata/harbor-default-push.json
```

### 3.5 GitLab

Make a feed with Receives from set to GitLab.
TeamUp shows its URL and a secret token, with the GitLab steps filled in.

In GitLab:

1. Open the project, or a group to cover all its projects, then Settings, then Webhooks, then Add new webhook.
2. URL: the feed's address.
3. Secret token: the secret TeamUp showed (`tuh_...`).
   GitLab sends it in `X-Gitlab-Token`, and the feed refuses anything without it.
4. Trigger: tick Push events, Merge request events and Pipeline events.
   For push events you may limit them to the default branch; other branches are not posted anyway.
5. SSL verification: leave it on when TeamUp has a real certificate.
6. Click Add webhook, then Test, Merge request events, to see one arrive.

What posts, with a GitLab feed's default events:

| GitLab sends | Event | Card |
| --- | --- | --- |
| A merge request opened, reopened, marked ready | `pull.opened`, `pull.reopened`, `pull.ready` | "!12 Send invoice reminders", with its branches and reviewers |
| A reviewer asked for | `pull.review_requested` | the same, naming the reviewer |
| Approved | `pull.approved` | the same, the reviewer approved |
| Merged, closed | `pull.merged`, `pull.closed` | the same, in its final state |
| A pipeline started, passed, failed, cancelled | `build.started`, `build.done`, `build.failed`, `build.cancelled` | "Build and test failed", red, notifies, naming the failed stage and job |
| A push to the default branch | `push.done` | "Pushed 2 commits to main", with the first line of each commit (up to five) |

New commits on a merge request (`pull.updated`) and approvals withdrawn (`pull.reviewed`) are not chosen by default.
A merge request's events and its pipelines share one thread.
The project shown is the feed's project, else the GitLab project's name.

To try it first, replay GitLab's samples with the feed's secret token:

<!-- verify {"feed": "gitlab", "expect": [["pull.opened", "!12 Send invoice reminders"], ["build.failed", "Build and test failed"], ["pull.approved", "!12 Send invoice reminders"], ["push.done", "Pushed 2 commits to main"]]} -->
```bash
send_sample internal/feeds/testdata/gitlab-merge-request-opened.json -H "X-Gitlab-Token: $FEED_SECRET"
send_sample internal/feeds/testdata/gitlab-pipeline-failed.json -H "X-Gitlab-Token: $FEED_SECRET"
send_sample internal/feeds/testdata/gitlab-merge-request-approved.json -H "X-Gitlab-Token: $FEED_SECRET"
send_sample internal/feeds/testdata/gitlab-push.json -H "X-Gitlab-Token: $FEED_SECRET"
```

### 3.6 GitHub and Bitbucket

These come through the organization's connection, so there is no URL to paste.

1. An organization admin connects the account once: Organization, then Integrations, then Connect GitHub (a GitHub App installed on your account or organization) or Connect Bitbucket (a workspace).
   This is the same connection that links branches and pull requests to tasks.
2. Make a feed with Receives from set to GitHub or Bitbucket.
3. Choose the repository, or Every repository.
   Organization admins and channel admins can choose any repository of the connected account, private ones included.
   A member's own feed can follow one repository they can see: a public one, or one of a TeamUp project they were given access to.
4. Click Create feed.
   Send test shows it reaches the conversation.

What posts, with the default events:

| Happened | Event |
| --- | --- |
| Pull request opened, reopened, ready for review | `pull.opened`, `pull.reopened`, `pull.ready` |
| A review asked for | `pull.review_requested` |
| Approved, changes asked for | `pull.approved`, `pull.changes_requested` |
| Merged, closed without merging | `pull.merged`, `pull.closed` |
| GitHub checks finished on a commit (Bitbucket: a build status) | `build.done`, `build.failed` (red, notifies), `build.cancelled`; Bitbucket also `build.started` |
| A push to the default branch | `push.done` |

New commits on a pull request (`pull.updated`) are not chosen by default, and plain review comments are not posted.
Checks post in their pull request's thread, so a failing check on a pull request notifies the channel, like a failed Tekton build.
The project shown is the TeamUp project the repository belongs to, else the feed's project, else the repository's name.

A repository removed from the connection shows "no longer connected, so nothing arrives" on its feed.

### 3.7 Any other tool

Any tool that can run a command or send a web request can use the simple JSON or teamup-notify.
Map what the tool knows to the fields of [3.1](#31-curl-and-the-simple-json): its outcome to the event, its job or app to `project`, its commit, branch, version and environment to theirs, and its own link to `url`.

#### GitHub Actions

Keep the feed's address in a repository secret named `TEAMUP_FEED_URL`.
The step reports the job's outcome, even when an earlier step failed:

<!-- verify {"feed": "sandbox", "run": "run", "env": {"STATUS": "failure", "GITHUB_REPOSITORY": "acme/billing-api", "GITHUB_SHA": "5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f", "GITHUB_REF_NAME": "main", "GITHUB_SERVER_URL": "https://github.com", "GITHUB_RUN_ID": "123456789", "GITHUB_RUN_ATTEMPT": "1", "GITHUB_WORKFLOW": "CI"}, "expect": [["build.failed", "CI failed"]]} -->
```yaml
      - name: Tell TeamUp
        if: always()
        env:
          FEED_URL: ${{ secrets.TEAMUP_FEED_URL }}
          STATUS: ${{ job.status }}
        run: |
          case "$STATUS" in
            success) event=build.done; verb=passed ;;
            failure) event=build.failed; verb=failed ;;
            *) event=build.cancelled; verb=cancelled ;;
          esac
          jq -n --arg event "$event" --arg title "$GITHUB_WORKFLOW $verb" \
            --arg project "${GITHUB_REPOSITORY#*/}" --arg commit "$GITHUB_SHA" --arg branch "$GITHUB_REF_NAME" \
            --arg url "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID" \
            --arg id "gha-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT" \
            '{event: $event, title: $title, project: $project, commit: $commit, branch: $branch, url: $url, deliveryId: $id}' |
            curl -sS -X POST "$FEED_URL" -H 'Content-Type: application/json' --data-binary @-
```

`jq` builds the JSON, so a branch or a name with quotes in it cannot break it.
The values go through `env` and the shell's variables, never `${{ }}` inside the script, so nothing in them can run as a command.
If the repository is already connected to TeamUp, a GitHub feed (3.6) reports its checks without this step.

#### Jenkins

Install teamup-notify on the agents (3.2) and keep its settings in `/etc/teamup-notify.env`, or in a Jenkins credential passed as `TEAMUP_NOTIFY_URL`.
In a declarative `Jenkinsfile`:

<!-- verify {"feed": "sandbox", "notify": true, "run": "jenkins", "env": {"JOB_NAME": "billing-api", "GIT_COMMIT": "9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b", "GIT_BRANCH": "origin/main", "BUILD_URL": "https://jenkins.example.com/job/billing-api/42/", "BUILD_TAG": "jenkins-billing-api-42"}, "expect": [["build.done", "billing-api passed"], ["build.failed", "billing-api failed"]]} -->
```groovy
pipeline {
  agent any
  stages {
    stage('Build') {
      steps {
        sh 'make build'
      }
    }
  }
  post {
    success {
      sh 'teamup-notify build.done --project "$JOB_NAME" --title "$JOB_NAME passed" --commit "$GIT_COMMIT" --branch "${GIT_BRANCH#origin/}" --link "$BUILD_URL" --id "$BUILD_TAG-done" || true'
    }
    failure {
      sh 'teamup-notify build.failed --project "$JOB_NAME" --title "$JOB_NAME failed" --commit "$GIT_COMMIT" --branch "${GIT_BRANCH#origin/}" --link "$BUILD_URL" --id "$BUILD_TAG-failed" || true'
    }
  }
}
```

The commands are in single quotes, so the agent's shell, not Groovy, fills in the variables.

#### Argo CD

Argo CD Notifications can post the simple JSON as a webhook.
Put the feed's address in `argocd-notifications-secret`:

```bash
kubectl -n argocd patch secret argocd-notifications-secret --type merge \
  -p "{\"stringData\":{\"teamup-feed-url\":\"$FEED_URL\"}}"
```

Then add the service, two templates and two triggers to `argocd-notifications-cm`:

<!-- verify {"feed": "sandbox", "run": "body", "vars": {"{{.app.metadata.name}}": "billing-api", "{{.app.status.sync.revision}}": "5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f", "{{.app.spec.destination.namespace}}": "production", "{{.context.argocdUrl}}": "https://argocd.example.com", "{{.app.status.operationState.finishedAt}}": "2026-12-24T15:02:11Z", "{{.app.status.operationState.message}}": "one or more objects failed to apply"}, "expect": [["deploy.done", "Deployed to production"], ["deploy.failed", "Deploy failed to production"]]} -->
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: argocd-notifications-cm
  namespace: argocd
data:
  service.webhook.teamup: |
    url: $teamup-feed-url
    headers:
      - name: Content-Type
        value: application/json
  template.teamup-deployed: |
    webhook:
      teamup:
        method: POST
        body: |
          {"event": "deploy.done", "project": "{{.app.metadata.name}}", "commit": "{{.app.status.sync.revision}}", "environment": "{{.app.spec.destination.namespace}}", "url": "{{.context.argocdUrl}}/applications/{{.app.metadata.name}}", "deliveryId": "argocd-{{.app.metadata.name}}-{{.app.status.operationState.finishedAt}}-done"}
  template.teamup-sync-failed: |
    webhook:
      teamup:
        method: POST
        body: |
          {"event": "deploy.failed", "project": "{{.app.metadata.name}}", "commit": "{{.app.status.sync.revision}}", "environment": "{{.app.spec.destination.namespace}}", "text": "{{.app.status.operationState.message}}", "url": "{{.context.argocdUrl}}/applications/{{.app.metadata.name}}", "deliveryId": "argocd-{{.app.metadata.name}}-{{.app.status.operationState.finishedAt}}-failed"}
  trigger.on-teamup-deployed: |
    - when: app.status.operationState.phase in ['Succeeded'] and app.status.health.status == 'Healthy'
      oncePer: app.status.sync.revision
      send: [teamup-deployed]
  trigger.on-teamup-sync-failed: |
    - when: app.status.operationState.phase in ['Error', 'Failed']
      send: [teamup-sync-failed]
```

Subscribe each application with two annotations:

```yaml
metadata:
  annotations:
    notifications.argoproj.io/subscribe.on-teamup-deployed.teamup: ""
    notifications.argoproj.io/subscribe.on-teamup-sync-failed.teamup: ""
```

This posts "Deployed to production" for each healthy sync, in the thread of its commit, and a red "Deploy failed to production" with Argo CD's message when a sync fails.
The namespace stands for the environment here; write the environment's name instead if yours differ.

#### Any CloudEvents sender

Knative, Keptn and other tools that send CloudEvents can post to a webhook feed as they are.
The CloudEvent's type is the event, so a type TeamUp knows, such as `deploy.done`, draws its own card, and any other is a plain card, if the feed chooses "Any other event".
A `data` object is read like the simple JSON.
Without a `title` in it, the headline is the CloudEvent's `subject`, else its type, so send a title:

<!-- verify {"feed": "sandbox", "expect": [["deploy.done", "Deployed 1.4.2 to staging"]]} -->
```bash
curl -sS -X POST "$FEED_URL" \
  -H 'Content-Type: application/cloudevents+json' \
  --data-binary '{
    "specversion": "1.0",
    "id": "sync-billing-api-1.4.2",
    "source": "https://deployer.example.com",
    "type": "deploy.done",
    "time": "2026-12-24T14:31:05Z",
    "data": {"project": "billing-api", "version": "1.4.2", "environment": "staging", "title": "Deployed 1.4.2 to staging", "text": "Synced by the deployer"}
  }'
```

A CloudEvent needs `id`, `source` and `type`, and the same `source` and `id` twice is a duplicate.
Send one event per request: a batch (`application/cloudevents-batch+json`) is refused.

#### A shell function

For your own scripts without teamup-notify:

<!-- verify {"feed": "sandbox", "expect": [["backup.done", "Nightly backup done"]]} -->
```bash
tell_teamup() { # tell_teamup EVENT TITLE [TEXT]
  jq -n --arg event "$1" --arg title "$2" --arg text "${3:-}" --arg project billing-api \
    '{event: $event, title: $title, text: $text, project: $project}' |
    curl -sS --max-time 10 -X POST "$FEED_URL" -H 'Content-Type: application/json' --data-binary @- || true
}
tell_teamup backup.done "Nightly backup done" "12 GB in 4 minutes"
```

### 3.8 TeamUp's own deploys

`make deploy` (`scripts/deploy.sh`) can report each deploy of TeamUp itself to a feed: booked, done, rolled back and failed, with the reason.
Make a webhook feed for it, verified by Anyone with the address or A signature (a header is not supported here).
Then add its settings to `.deploy.env` in your checkout, on the machine you run `make deploy` from, not on the server:

```bash
TEAMUP_DEPLOY_NOTIFY_URL=https://teamup.example.com/api/hooks/tuf_paste-the-rest-of-your-address
#TEAMUP_DEPLOY_NOTIFY_SECRET=tus_the-signing-key  # when the feed asks for a signature
#TEAMUP_DEPLOY_NOTIFY_PROJECT=teamup             # the default
#TEAMUP_DEPLOY_NOTIFY_ENVIRONMENT=production     # the default
```

None of these may contain spaces.
The server's `.env` needs nothing: each deploy copies your `scripts/teamup-notify` and these settings to the server (`~/.teamup-deploy-notify.d/` and `~/.teamup-deploy-notify.env`, readable only by the deploy user), because only the server knows how its side ended.
A deploy without `TEAMUP_DEPLOY_NOTIFY_URL` removes them again.

| Event | When | Card |
| --- | --- | --- |
| `deploy.booked` | a deploy outside the deploy window was booked | "Deploy booked 7f17d79 to production", "Booked for 20:00 Asia/Kolkata" |
| `deploy.done` | the server side ended well | "Deployed 7f17d79 to production", with the commit's subject |
| `rollback.done` | `--ref` deployed an earlier commit of `main` | "Rolled back to 1d5b69c in production", notifies |
| `deploy.failed` | it failed, with why: people still in calls, the exit code, or the site not answering | red, notifies |

Nothing is posted while a deploy waits for calls to end, and nothing for `--check`.
A report that cannot be sent never fails or holds up a deploy.
See [BUILD-AND-DEPLOY.md](BUILD-AND-DEPLOY.md) for the rest of the deploy flow.

## 4. Filters and personal feeds

### Filters

In the feed's form, Only some events has four filters:

- Only failures: failures and alerts, which include rollbacks.
- Environments: such as `production, staging`, ignoring case.
- Projects: such as `billing-api, web`, ignoring case.
- Branches: such as `main, release/*`.
  `*` is any run of characters, `/` included, and `?` is one character; case matters.
  A pull request passes when its own branch, the branch it comes from or the branch it goes into matches, so `main` keeps the pull requests into `main` with their reviews and checks.

Every filter you fill in must pass; within one filter, any entry may match.
An event that does not name what a filter asks about does not pass it: with Environments set to `production`, an event with no environment is dropped.
Each filter takes up to 20 entries of up to 120 characters.
An event a filter drops is kept as skipped in Last events and posts nothing.
The test button's event is never filtered.

Each destination can have filters of its own, set with its Filters button under Posts to.
They apply after the feed's events and filters: an event reaches a destination only when it passes both.
So one feed can post everything to `#deploys` and only failures to `#oncall`.
An event that every destination leaves out is skipped; one that some leave out is posted to the rest.

Example: a feed with Only failures ticked and Environments set to `production` posts the first of these and skips the other two.

<!-- verify {"feed": "prodfailures", "expect": [["deploy.failed", "Deploy failed 1.4.3 to production"], ["deploy.failed", "Deploy failed 1.4.3 to staging", "skipped"], ["deploy.done", "Deployed 1.4.3 to production", "skipped"]]} -->
```bash
for body in \
  '{"event":"deploy.failed","project":"billing-api","version":"1.4.3","environment":"production"}' \
  '{"event":"deploy.failed","project":"billing-api","version":"1.4.3","environment":"staging"}' \
  '{"event":"deploy.done","project":"billing-api","version":"1.4.3","environment":"production"}'; do
  curl -sS -X POST "$FEED_URL" -H 'Content-Type: application/json' --data-binary "$body"
  echo
done
```

The first answer says `"state":"pending"` and the other two `"state":"skipped"`.

### Personal feeds

Anybody can follow events in a conversation of their own: Settings, Profile, My feeds, New feed.
Its events post to a read-only conversation named after the feed, which only that person reads.
Failures and rollbacks in it notify that person.

- Up to 10 feeds of your own; feeds an organization admin made for you are listed there too, and do not count.
- A webhook or GitLab feed of your own has its own address, exactly like a channel's.
- A GitHub or Bitbucket feed of your own follows one repository you can see: a public one, or one of a TeamUp project you were given access to (Projects, Request access).
  Only an organization admin's own feed may follow every repository, or a private one without that access.
  Access is checked when the feed is made, and again on every event.
  The same goes for a GitHub or Bitbucket feed an organization admin made for you: it follows your access, not the admin's.
  If you lose access, its events are skipped and not posted, and My feeds says "You no longer have access to this repository; nothing is posted."
  It posts again by itself when your access returns.

Example: your own feed of the nightly end-to-end runs, filtered to failures only.

<!-- verify {"feed": "personal", "expect": [["build.failed", "nightly-e2e failed"]]} -->
```bash
curl -sS -X POST "$FEED_URL" -H 'Content-Type: application/json' \
  --data-binary '{"event":"build.failed","project":"billing-api","title":"nightly-e2e failed","text":"3 of 412 tests failed","url":"https://ci.example.com/runs/88"}'
```

## 5. Test it before going live

Do this on a laptop or a test machine first, then on the real server.

### Run a TeamUp to test with

On a laptop, follow [ONBOARDING.md](ONBOARDING.md), section 2:

```bash
./setup.sh
./start.sh
```

Open the address it prints, usually http://localhost:8080, and create your organization in the setup wizard.
`TEAMUP_BASE_URL` in `.env` is the address TeamUp puts in front of every feed's URL, so set it to the address your tools will use.

On a test server, deploy as in [DEPLOYMENT.md](DEPLOYMENT.md), with its own domain and certificate.

### Fire each recipe

1. Make a channel such as `#feeds-test`.
2. In its Settings, Feeds, make one feed per tool: a webhook feed for scripts, one for Tekton, one for Harbor with A header, and a GitLab feed.
3. Click Send test on each, and check the test card appears in the channel.
4. Set `FEED_URL` and `FEED_SECRET` for one feed at a time, define `send_sample` ([Before you start](#before-you-start)), and run that tool's examples from section 3, from a TeamUp checkout.
5. Check each card appears as described, the failures ring your phone (install the app, or allow browser notifications), and the events of one change share a thread.
6. Open Last events on each feed: everything should be Delivered, or Not posted (skipped) where the guide says so.
7. Then point the real tool at the feed and make it do something real: run a pipeline, push an image, open a merge request.

### Reachability

The tool sends to TeamUp, so it must reach TeamUp's address:

- Tekton in a cluster, Harbor and GitLab must reach the feed's URL from where they run.
  `localhost` on your laptop is not reachable from them.
  For a test, run TeamUp on a machine they can reach, or expose your laptop through a tunnel and set `TEAMUP_BASE_URL` to the tunnel's address.
- A cloud GitLab (gitlab.com) or GitHub needs a public HTTPS address.
- Behind a firewall, allow `POST` to `/api/hooks/` from the tools' addresses.
- The hook path, `/api/hooks/<token>`, needs no sign-in: the token in it is the credential.
  It is public in the sense that anybody can try it, and it answers only to a feed's real token (and its header or signature, if it asks for one).

Check the address from the tool's own network:

<!-- verify {"feed": "sandbox", "expect": [["reachability.check", "reachability.check"]]} -->
```bash
curl -sS -o /dev/null -w '%{http_code}\n' -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' --data-binary '{"event":"reachability.check"}'
```

`202` means it is reachable and the address is right; `404` means it is reachable but the address is wrong or was replaced.
On a feed that chooses "Any other event" this posts a small plain card; on others it is skipped.
No answer at all is a network or firewall problem.

## 6. Troubleshooting

### 6.1 What the hook answers

| Status | Body | Why |
| --- | --- | --- |
| `202 Accepted` | `{"duplicate":false,"id":"...","state":"pending"}` | Received and queued; it posts in a second or two |
| `202 Accepted` | `{"duplicate":false,"id":"...","state":"skipped"}` | Received, but the feed does not choose this event or its filters drop it |
| `200 OK` | `{"duplicate":true,"id":"...","state":"..."}` | The same delivery id, CloudEvent id or GitLab event was received already; nothing posts again |
| `400 Bad Request` | `{"error":"the body is not JSON"}` | The body is not JSON |
| `400 Bad Request` | `{"error":"say which event this is: a CloudEvents type, or an event field"}` | No `event` field and not a CloudEvent, or an empty body |
| `400 Bad Request` | `{"error":"event is 1 to 100 of a-z, 0-9, dot, dash and underscore"}` | A bad event name |
| `400 Bad Request` | `{"error":"a CloudEvent needs a type"}`, `"a CloudEvent needs an id and a source"`, `"data_base64 is not base64"` | A CloudEvent missing what CloudEvents requires |
| `401 Unauthorized` | `{"error":"this feed needs its header or signature"}` | The header, GitLab's secret token or the signature is missing or wrong |
| `404 Not Found` | `{"error":"no feed has this address"}` | The token is wrong, was replaced, or its feed was deleted; or the feed is a GitHub or Bitbucket feed, which has no address |
| `413 Request Entity Too Large` | `{"error":"an event can be at most 2 MB"}` | The body is over 2 MB |
| `415 Unsupported Media Type` | `{"error":"send one event per request"}` | A CloudEvents batch |
| `429 Too Many Requests` | `{"error":"this feed is sending too many events; try again later"}`, with `Retry-After` | The feed's own limit, see 6.2 |
| `429 Too Many Requests` | `{"error":"that is too many at once; try again in ..."}`, with `Retry-After` | The limit per sending address, see 6.2 |
| `500` | `{"error":"The event could not be received."}` | Something on TeamUp's side; the server's log says what |

Checks happen in this order: size, the token, the header or signature, the feed's rate limit, then reading the body.
So a request with a wrong signature never uses up the feed's limit.

<!-- verify {"feed": "signed", "expect": [], "out": "401"} -->
```bash
curl -sS -o /dev/null -w '%{http_code}\n' -X POST "$FEED_URL" \
  -H 'Content-Type: application/json' -H 'X-TeamUp-Signature: sha256=00' \
  --data-binary '{"event":"deploy.done"}'
```

This prints `401`: the signature is wrong.

### 6.2 Rate limits

- Each feed takes up to 300 events a minute and 6000 an hour, wherever they come from.
- Each sending address may make up to 1200 requests a minute to all hooks together.

Past a limit the hook answers `429` with `Retry-After` in seconds.
`teamup-notify` waits and retries by itself; other senders should do the same.
A sender that hits these limits in normal work is sending events nobody reads: send fewer kinds, such as Tekton's `build.*` but not every `task.*`.

### 6.3 Last events states

| State | Shown as | Meaning |
| --- | --- | --- |
| `pending` | Waiting | Queued, or waiting for its next attempt; the error of the last attempt shows under it |
| `delivered` | Delivered | Posted everywhere the feed posts |
| `skipped` | Not posted (skipped) | The feed does not choose this event, or a filter dropped it |
| `failed` | Failed | Given up, with the reason |

A feed with several destinations delivers each event to each of them on its own, with its own attempts and its own errors.
Last events then lists, under each event, every destination with its state.
The event's own state sums them up: Waiting while any destination is, otherwise Failed if any failed, otherwise Delivered if any was posted, otherwise skipped.
Its error names the destination it came from, such as `#oncall: the channel was archived`.
A destination that keeps failing never holds the others back.

Reasons an event fails at once at a destination, without retrying:

- the channel was deleted
- the channel was archived
- the person is no longer active
- the team was deleted

Any other problem is retried, 10 seconds, 1 minute, 5 minutes, 15 minutes, 1 hour, 3 hours and 6 hours after each failed attempt.
After the eighth attempt at a destination it is failed there, with the last error as its reason.
A retry never posts a second copy where it already posted.
The feed's row says how many events failed in the last 7 days.
Events, and the delivery ids that keep out duplicates, are kept for 30 days.

### 6.4 Common problems

| Symptom | Look at |
| --- | --- |
| The tool says it sent, but nothing appears | Last events. Skipped means the event is not chosen or is filtered out; choose it under Events, or check the filters |
| `404` from a URL that used to work | Somebody replaced the URL or deleted the feed; copy the new one |
| `401` from Harbor | The Auth Header in Harbor must be the secret exactly, and the feed's header name `Authorization` |
| `401` from GitLab | The webhook's Secret token must be the feed's secret |
| `401` with a signature | Sign the exact bytes sent; no added newline; the key starts with `tus_` |
| Tekton sends nothing | `kubectl get cm config-events -n tekton-pipelines -o yaml` shows the sink; the controller's log says why a send failed; the cluster must reach TeamUp's address |
| A card shows the wrong project | The payload's `project` wins; without it the feed's project is used |
| Events of one change are in two threads | They share no pull request, commit, or project and version, or the first is over 14 days old |
| Nobody's phone rang | Only failures and rollbacks notify, and not people who set the channel's notifications to none |
| "Signed feeds need the server's auth secret" | The server's `TEAMUP_AUTH_SECRET` is not set or too short |

## 7. Security

- Treat a feed's URL as a password.
  Anybody holding it can post to the feed's destination.
  Keep it in your tools' secret stores (a Kubernetes Secret, a CI secret, `/etc/teamup-notify.env` with mode 600), never in a repository.
- TeamUp keeps only the token's SHA-256, shows it once, and shows only its last four characters afterwards.
  The secrets for a header are kept the same way; a signing key is kept sealed with the server's auth secret.
- If a URL leaks, click Replace URL: the old one stops working at once.
  For a leaked header value or signing key, Edit the feed and change how it is verified, then back, to get a new secret.
- Use A header or A signature wherever the tool can send one, so a leaked URL alone is not enough.
  Harbor can send a header, GitLab always sends its secret token, and teamup-notify, curl and your own scripts can sign.
  Tekton can send neither, so keep its URL inside the cluster's secrets.
- Everything a tool sends is shown as plain text, never as HTML.
  Links that are not `http` or `https` are dropped, and every field is cut to its length.
- The hook takes at most 2 MB per event, is rate limited, and checks the header or signature before anything else is read.
- Private repositories: a channel feed of a private GitHub, Bitbucket or GitLab repository shows its pull request titles, branches, authors, reviewers, check results and the first lines of commit messages to every member of the channel, even members who cannot open the repository.
  Whoever makes the feed decides that, so choose the channel with care.
  No code, diff, file or comment text is ever posted.
- A member's own code feed can only follow a repository they can see.
- Creating, changing, replacing the URL of and deleting a feed are written to the audit log, with who did it.
