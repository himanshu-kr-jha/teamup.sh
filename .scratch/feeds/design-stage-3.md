# Feeds stage 3: one thread per change

Status: built on branch `feeds-s3`, on top of `feeds-s2` (25 December 2026).
Ticket: [issues/03-thread-per-change.md](issues/03-thread-per-change.md).
Stage 1's contract: [design.md](design.md); stage 2's: [design-stage-2.md](design-stage-2.md).
Everything they say still holds unless this file changes it.

Events that belong to one change (a pull request, a commit, a version) join one thread in each conversation they are posted to.
The first event's message is the thread's root; later events are its replies (`chat.BotPost.ReplyTo`).
Once the thread has a second event, the root's status badge follows the change: pending, built, scanned, deployed, rolled back or failed (and merged or closed for a pull request).
The badge is changed in place with `chat.UpdateBotCard`, which shows the change live wherever the message is open.

Threads are per conversation, across feeds: a GitHub feed's pull request, a Tekton feed's build, a Harbor feed's image and a Deploys feed's deploy, all into `#devteam`, are one thread there.
A team feed posts into each member's own conversation, so each has its own thread.

## 1. Which events join: thread keys

`ThreadKeys(card) []string` (`internal/feeds/thread.go`) gives an event's keys, in order of preference.
Two events join when they share a key; the first key of the new event that matches an open thread wins.

| Key | From | Example |
| --- | --- | --- |
| `pull:<provider>/<repository, lower case>#<number>` | a `code` block with a number and a repository | `pull:github/acme/billing-api#12` |
| `commit:<sha, lower case>` | `commit`, `code.mergeCommit`, and an image tag or a version that looks like a commit | `commit:9f2c4e1a...` |
| `version:<project, lower case>@<version>` | `project` and `version`, a leading `v` before a digit dropped | `version:billing-api@1.4.2` |

Rules:

- A commit is 7 to 64 hexadecimal characters.
  An image tag or a version counts as a commit only when it is 7 to 40 hexadecimal characters with at least one letter, so a build number such as `20261225` is not one.
- A short commit joins a full one that starts with it, and the other way round (a Tekton build of `9f2c4e1a...` and an image tagged `9f2c4e1`).
- A rollback joins the version it rolled back from: its only key is `version:<project>@<previous>`.
  Without `previous` it joins nothing, since joining the thread of the version it went back to would mark that older release rolled back.
- The test button's event, and an event with no key, joins nothing: it posts on its own, as before.

So, for one change:

| Event | Joins through |
| --- | --- |
| Pull request opened, review, approval, new commits, merged, closed | its `pull:` key; each adds its head commit, and the merge adds the merge commit |
| The pull request's CI (GitHub check suite, Bitbucket build status, GitLab pipeline) | its `pull:` key (stage 2 gives it the `code` block) |
| The push to the default branch that the merge made | `commit:` of the merge commit |
| A Tekton build of the head or merge commit | `commit:` |
| A Harbor image whose tag is that commit, or a version | `commit:` or `version:` |
| A scan of that image | the same tag |
| A deploy of that version | `version:` |
| A rollback from that version | `version:` of `previous` |

An event that joins adds all its keys to the thread, so the thread grows from the pull request to its commits to the version built from them.
A key belongs to one thread at a time in a conversation; one that another open thread already holds stays with that thread.

## 2. How long a change is open, and a deleted root

- A thread is open for joining while its last event is less than 14 days old (`threadWindow`); each event that joins it starts the 14 days again.
  After that the next event of the change starts a new thread.
- When an admin deletes the root message, the thread ends: the next event of the change starts a new thread, and the old replies stay under the deleted root's tombstone.
- Threads older than 30 days, as old as the delivery ids the queue remembers, are deleted by the worker's hourly sweep.

## 3. The badge

The root's stored card (`messages.card`, never `feed_events.card`) gains a `change` block once a second event joins:

```go
// Change is where the change a thread follows has got to: the root's badge.
type Change struct {
    Stage  string    `json:"stage"`  // pending, built, scanned, deployed, rolled_back, failed, merged, closed
    Status string    `json:"status"` // the badge's colour, one of the statuses
    Event  string    `json:"event"`  // the event that decided it
    Title  string    `json:"title"`  // that event's title, "build-and-push failed"
    At     time.Time `json:"at"`     // when that event happened
}
```

`ChangeOf(cards []Card) *Change` is a pure function of the thread's cards, root first, then its bot replies, deleted ones left out.
Each event is a move of one step, or no move:

| Events | Step | Stage | Rank |
| --- | --- | --- | --- |
| `build.queued`, `build.started`, `build.running` | `build:<pipeline name>` | pending | 1 |
| `build.done` | `build:<pipeline name>` | built | 1 |
| `build.failed`, `task.failed` | `build:<pipeline name>` | failed | 1 |
| `build.cancelled` | `build:<pipeline name>` | none (clears the step) | 1 |
| `image.pushed` | `image:<repository>` | built | 1 |
| `scan.done` | `scan:<repository>` | scanned (amber when High or Critical, as the card's status says) | 2 |
| `scan.failed` | `scan:<repository>` | failed | 2 |
| `scan.stopped` | `scan:<repository>` | none (clears the step) | 2 |
| `replication.failed` / `replication.done` | `replication` | failed / none | 2 |
| `deploy.booked`, `deploy.started` | `deploy:<environment>` | pending | 3 |
| `deploy.done` | `deploy:<environment>` | deployed | 3 |
| `deploy.failed`, `rollback.failed` | `deploy:<environment>` | failed | 3 |
| `rollback.done` | `deploy:<environment>` | rolled_back | 3 |
| `pull.merged` / `pull.closed` / `pull.reopened` | `pull` | merged / closed / pending | 0 |
| any other event whose status is a failure | `other:<event>` | failed | 0 |
| anything else (pull request opened, reviews, pushes, tasks that did not fail, quota, plain events) | none | | |

The pipeline name is `pipeline.name`, else the card's source; a `task.failed` uses its pipeline's name, so the pipeline passing on a re-run clears it.

What the badge shows, when steps disagree:

1. The events are read in the order they happened (`occurredAt`, then the order they arrived), so a retried old event does not move the badge back.
2. Each step remembers only its latest move, so a build that failed and then passed, or a deploy rolled back and deployed again, counts only as its latest.
3. A failure, or a rollback, stands until its own step moves again, or until a step of a higher rank succeeds after it: a failed build is overruled by a later deploy of the change, a failed deploy is not overruled by a later image, and a rollback in production stands until production is deployed again, whatever staging does.
   While one stands the badge is the most recent standing one: Failed or Rolled back.
4. Otherwise the badge is the most recent move's stage, among the latest move of each step.
5. A thread with no move at all keeps the root's own badge (`change` is not set).

A step that stopped without getting anywhere (a cancelled build, a stopped scan) clears its own failure and is never the badge itself.

Examples: Tekton fails and GitHub's CI passes for the same commit: Failed, until Tekton passes.
Built, scanned with High findings, deployed: Deployed (green).
Deployed, then rolled back: Rolled back (violet); deployed again: Deployed.

The badge is worked out again after every event joins, under the conversation's lock (section 4), and written only when it differs.

## 4. Posting, idempotency and concurrency

`worker.go`'s `post` calls `s.postInThread` (new, `thread.go`) for each conversation in place of `PostBotMessage`.
In one transaction:

1. `pg_advisory_xact_lock(hashtextextended('feed-thread:' || <conversation>, 0))`: one event of a conversation is placed at a time, across every replica, so two events of one change at once cannot both become roots.
2. If this event's message (`MessageID(event, conversation)`) already exists, a retry after a partial delivery: nothing is posted; its thread is the message's own (`reply_to`, or the message itself), and steps 5 and 6 are done again.
3. Otherwise: forget the keys of this conversation's ended or expired threads, find an open thread by the event's keys (section 1), and check its root message is there and not deleted; a missing or deleted root ends the thread (`ended_at`).
4. Post with `PostBotMessageTx`, in the same transaction, as a reply to the root, or as a new root (`ReplyTo` nil), while the lock is held.
5. Record: insert or touch the thread (`feed_threads`, unique on its root message), set `last_event_at`, add the event's keys (`ON CONFLICT DO NOTHING`).
6. A reply: read the thread's cards, work out the badge (section 3) and `UpdateBotCardTx` the root when it changed.
7. Commit, and only then show the message and the moved badge live and send any alert (the `announce` functions the two calls return).

The message, its thread and the badge are written together or not at all.
Posting on its own connection before recording the thread left a window where a root was there without its thread: had recording failed, the change's next event would have found no thread and started a second one (review of PR 255).
A failure anywhere rolls the transaction back, the message included, and the event is retried as before.
Step 2 still finds a message posted by an earlier attempt, for a post made outside a thread (a test event, or a card with no keys).
`UpdateBotCardTx` writes only when the card differs, so doing it again is harmless.

Alerts are unchanged: a reply that is a failure or a rollback notifies the conversation's members, bell and phones, like a root.
Its notification's link opens the reply's thread: `url` is `/chat/<channel>?message=<message>`, and `data.threadId` is the root.
The bell opens that link too, and a phone's notification opens it through the push worker, so either lands on the reply with its thread open.

## 5. Migration `0077_feed_threads`

```sql
-- One thread per change in each conversation: the first event's message is
-- the root, later events of the change are its replies.
CREATE TABLE IF NOT EXISTS feed_threads (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    channel_id      UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    root_message_id UUID NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_event_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Set when its root was found deleted: the change's next event starts a new thread.
    ended_at        TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_feed_threads_age ON feed_threads(last_event_at);

-- What joins a thread: pull:, commit: and version: keys. A key belongs to one
-- thread of a conversation at a time; an ended or expired thread's keys are
-- forgotten before a new thread takes them.
CREATE TABLE IF NOT EXISTS feed_thread_keys (
    thread_id  UUID NOT NULL REFERENCES feed_threads(id) ON DELETE CASCADE,
    channel_id UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    key        TEXT NOT NULL CHECK (char_length(key) BETWEEN 1 AND 300),
    PRIMARY KEY (thread_id, key),
    UNIQUE (channel_id, key)
);
```

The down migration drops both tables; the messages stay, threaded as they were, and the roots keep their last badge.
Stage 1's design mentioned an expression index on `messages ((card->>'changeKey'))`; a table of keys replaces it, because one change has several keys (its pull request, its commits, its version).

## 6. Chat (`internal/chat/bot.go`, additive)

```go
// UpdateBotCard replaces what a feed's message shows, and shows it live
// wherever the message is open. A message that is not a bot message, or was
// deleted, is left as it is: changed is false.
func (s *Service) UpdateBotCard(ctx context.Context, messageID uuid.UUID, card json.RawMessage) (changed bool, err error)
```

It broadcasts a new frame to the message's conversation, nobody excluded:

```go
TypeChatCard = "chat.card"
type ChatCardPayload struct {
    ChannelID string          `json:"channelId"`
    MessageID string          `json:"messageId"`
    Card      json.RawMessage `json:"card"`
}
```

A new frame, not a partial `chat.message`: clients read a partial `chat.message` as an edit of the text, and a badge moving is neither an edit nor new text.
The message's `content`, its plain summary, stays the first event's.

`feeds.Chat` gains `PostBotMessageTx` and `UpdateBotCardTx`: the same writes inside the caller's transaction, which return an `announce` function the caller calls after committing, so nothing is broadcast or notified for a transaction that is rolled back.
`PostBotMessage` and `UpdateBotCard` are those with the pool, announcing at once.
`PostBotMessage` adds `threadId` and the `?message=` link to an alert's data when it is a reply.

## 7. Web

- `shared/types/protocol.ts`: `'chat.card'`.
- `features/feeds/types.ts`: `FeedChange` and `FeedCardData.change`.
- `features/feeds/liveCard.ts`: `applyCardUpdate(message, card)` and `watchCardUpdates(on, patch)`, which patches a message wherever it is shown when a `chat.card` frame arrives.
- `features/feeds/cardView.ts`: with `change`, the badge's label and colour are the change's (Pending, Built, Scanned, Deployed, Rolled back in violet, Failed, Merged, Closed), and `latest` is the deciding event's title when it is not the root's own.
- `features/feeds/FeedCard.tsx`: `data-change` with the stage, and a "Latest: ..." line under the title.
- `features/chat/ChatPage.tsx`: `watchCardUpdates` beside the edit and delete handlers; in a person's feed conversation a thread opens (its replies are the change's later events) but has no reply box: "Later events of this change appear here."
- `features/chat/liveChanges.ts`: a `chat.card` frame marks cached threads stale, as an edit does.

## 8. Tests

- `thread_test.go`: `ThreadKeys` for every row of section 1, and `ChangeOf` for every rule of section 3.
- `thread_db_test.go` (DB): a pull request, its CI, a Tekton build of its commit, the image, its scan, the deploy and a rollback make one thread with the badge following; a short commit joins a full one; two conversations get a thread each; after 14 days, and after the root is deleted, a new thread starts; a reply that is a failure alerts with a link to its thread; a retry after a post that went through, and a retry after the badge failed to be written, post nothing twice and leave the badge right; 20 events of one change delivered at once by 4 workers make one root and 19 replies.
- `internal/chat/bot_test.go` (DB): `UpdateBotCard` writes and broadcasts `chat.card`, and leaves a person's or a deleted message alone.
- `cmd/teamup/feeds_migrate_test.go`: `0077` goes down and up.
- Vitest: `liveCard.test.ts`, `cardView.test.ts` (the change badge), `FeedCard.test.tsx` (the badge changes live), `liveChanges.test.ts`.
- Playwright `meetings.y-feeds.spec.ts`: a change's events into a channel make one thread whose root's badge moves live, without a reload, to Failed and then Deployed; screenshots in light and dark at 1280 and 390.
  The screenshots are `screens/thread-root-*`, `thread-open-*`, `thread-open-end-*` and `thread-feed-conversation-*`, and the stage 1 and 2 card screenshots now show their changes as threads.

## Owner's answers (25 December 2026)

All eight stand as built.

1. A change stays open for joining for 14 days after its last event.
2. When steps disagree the badge shows a failure or a rollback until that step moves again or a later stage of the change succeeds; otherwise the latest step (section 3).
3. A pull request's thread also shows Merged and Closed, besides the stages the ticket names, so a pull request closed without merging does not stay Pending.
4. A rollback joins the thread of the version it rolled back from, and a rollback that does not say which version that was joins none.
5. An image tag or a version of 7 to 40 hexadecimal characters with a letter in it is read as a commit, and a short commit joins the full one it starts.
6. Threads are per conversation and across feeds: every feed posting into one channel shares its threads there.
7. A root alone keeps its own badge; the change badge appears when the second event joins.
8. In a person's own feed conversation threads can be opened and read, and still not replied to.

Feed cards show their time in their own footer, also as built.
