# Feeds: one feed, several destinations, editable later

Status: built test first on branch `feeds-destinations` (25 December 2026).
Builds on [design.md](design.md), [design-stage-3.md](design-stage-3.md) and [design-stage-4.md](design-stage-4.md).
Migration number 0078.

## 0. The request

Owner, 25 December 2026: a feed posts to exactly one destination (a channel, a person or a team), fixed when it is made.
The owner wants one feed to deliver to several destinations, channels, people and teams mixed, and to add or remove destinations on an existing feed without its URL or token changing.

What stays: the feed is still the unit with one source, one address, one token, one set of events and one set of filters.
What changes: where it posts is a list of destinations, each with optional filters of its own, and each delivered on its own.

## 1. Tables

### 1.1 `feed_destinations`

```sql
CREATE TABLE feed_destinations (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    feed_id    UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    type       VARCHAR(10) NOT NULL CHECK (type IN ('channel', 'person', 'team')),
    channel_id UUID REFERENCES channels(id) ON DELETE CASCADE,
    user_id    UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id    UUID REFERENCES teams(id) ON DELETE CASCADE,
    filters    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (num_nonnulls(channel_id, user_id, team_id) = 1),
    CHECK ((type = 'channel') = (channel_id IS NOT NULL)),
    CHECK ((type = 'person') = (user_id IS NOT NULL)),
    CHECK ((type = 'team') = (team_id IS NOT NULL)),
    UNIQUE (feed_id, channel_id),
    UNIQUE (feed_id, user_id),
    UNIQUE (feed_id, team_id)
);
```

The target is one of three columns, each a real foreign key, rather than one untyped `target_id`.
So the database keeps a destination pointing at something that exists, and the three `UNIQUE` constraints are "unique per (feed, type, target)": NULLs are distinct, and only the column of the destination's type is set.
Indexes on `channel_id`, `user_id` and `team_id` (partial, `IS NOT NULL`) serve a channel's Feeds tab, My feeds and the access re-check.

### 1.2 `feed_deliveries`

One event to one destination: the unit that is claimed, retried and given up.

```sql
CREATE TABLE feed_deliveries (
    event_id        UUID NOT NULL REFERENCES feed_events(id) ON DELETE CASCADE,
    destination_id  UUID NOT NULL REFERENCES feed_destinations(id) ON DELETE CASCADE,
    feed_id         UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    state           VARCHAR(10) NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending', 'delivered', 'skipped', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at    TIMESTAMPTZ,
    PRIMARY KEY (event_id, destination_id)
);
CREATE INDEX idx_feed_deliveries_due ON feed_deliveries(next_attempt_at) WHERE state = 'pending';
CREATE INDEX idx_feed_deliveries_destination ON feed_deliveries(destination_id);
```

The primary key is the idempotency: an event is delivered to a destination once.
`received_at` is the event's, copied, so claiming keeps the order events came in without a join.

`feed_events` keeps its columns; its `state`, `attempts`, `last_error` and `delivered_at` become the summary of its deliveries (section 4.3), so the hook's answer, "Last events" and the failed count read as before.

## 2. Migration `0078_feed_destinations`

### 2.1 Up

1. Create both tables.
2. Every feed's destination becomes its one row in `feed_destinations`, with no filters of its own (the feed's filters stay on the feed), `created_by` and `created_at` the feed's.
3. Every event that was `pending`, `delivered` or `failed` gets its delivery to that destination, with the event's state, attempts, next attempt, last error, received and delivered times.
   So an event waiting for a retry at migration time is retried on the same schedule, and Last events shows each old event's destination.
   A `skipped` event was never to be delivered and gets none.
4. The feed's own columns `destination_type`, `channel_id`, `user_id` and `team_id` stay, with their checks, holding its first destination (section 2.3).

Behaviour is identical for every existing feed: one destination, the same messages (message ids are still made from the event and the conversation), the same retries, the same states.

### 2.2 Down

1. Each feed's own columns are set from its first destination (oldest, then lowest id) once more.
   Any other destinations are lost: the old schema cannot hold them.
2. A pending event keeps waiting: its `next_attempt_at` becomes its earliest pending delivery's.
3. Drop `feed_deliveries` and `feed_destinations`.

### 2.3 Expand now, contract later

The migration runs while the server before it still serves: with docker compose, `migrate` is its own service that finishes before the new `teamup` container replaces the old one, and Helm runs a pre-upgrade Job and then a rolling update of two replicas.
That old server reads and writes a feed's destination in the feed's own columns, so 0078 keeps them, and the new code keeps them holding the feed's first destination: Create writes them, and removing a destination moves them to the next (`syncFirst`).
What the old server does in that window, the new one mends before each round of delivery (`reconcile`, done again it does nothing):

- A feed it made has its destination only in its own columns: it gets its row in `feed_destinations`.
- An event it took (or committed after 0078 copied the deliveries) has no delivery: it gets one to each destination, its destination filters applied, under a lock on the event so two servers do it once.

An event the old worker posts and the new one then delivers too is posted once, as message ids come from the event and the conversation.

The next step, in a later release once no server before 0078 can be running: a migration that drops `feeds_personal_check`, `idx_feeds_personal`, `idx_feeds_channel`, `idx_feeds_user`, `idx_feeds_team` and the four columns, with `syncFirst` and the feed-columns half of `reconcile` removed in the same change.

`cmd/teamup/feeds_migrate_test.go` takes a feed with an event delivered and one pending through up, checks the rows, adds a second destination, goes down, and checks the first destination and the pending event are back.

## 3. Permissions

`Actor` is unchanged: an organization admin is `auth.PermChannelsAll`.

### 3.1 Managing a feed

A person may manage a feed (edit it, send a test, read its last events, replace its URL, delete it, add destinations) when they are an organization admin, or when they could have made every one of its destinations themselves: each is themselves as a person, or a channel they own or administer.
For a feed with one destination this is exactly the old rule.
A feed with a team, or with a channel or person the actor could not have chosen, is managed by organization admins only.

### 3.2 Adding a destination

Follows the rule for making a feed to that kind of destination, on a feed the actor may manage:

- an organization admin may add any channel, person or team;
- anybody else may add a channel they own or administer, or themselves.

A personal feed (made by a person for themselves) posts only to them: nobody adds to it, organization admins included.
The destination must be valid as for a new feed (a live channel of type public, group or announcement; an active person; a team that is not deleted), in the feed's organization, and not already on the feed (`400` on `destination`).
At most 20 destinations per feed.

### 3.3 Removing a destination, and its filters

Anybody who may manage the feed; the owner or an admin of that destination's channel, for their own channel; and the person of a person destination, for themselves.
A feed keeps at least one destination: removing the last is refused with "A feed posts somewhere: add another destination first, or delete the feed."
Changing a destination's own filters follows the same rule as removing it.
A feed left posting only to its maker becomes a personal feed, as one made that way is, and counts towards their 10; when they have 10 already, the removal is refused, so the cap cannot be gone round.

### 3.4 Seeing a feed

`GET /feeds/:id` answers whoever may manage the feed or may remove one of its destinations; anybody else gets 404.
A channel's Feeds tab (`GET /feeds?channelId=`) is for that channel's admins and organization admins as before, and lists every feed with a destination in that channel, including feeds that also post elsewhere.
Its other destinations are named only when the viewer may see them: people and teams are named to every member of the organization (they are in its directory); a public or announcement channel is named; a private (group) channel only to its members and organization admins, and to anybody else it is "a private channel" with no name or id.
A viewer who may not manage the feed sees no address, events, secrets or test button: only where it posts, and their own destination's actions.

### 3.5 The access re-check of personal code feeds

`noAccessColumn` moves to the destination: for each person destination of a GitHub or Bitbucket feed, whose person holds no role with `*` or `channels.all`, the repository must be public, or private with a live grant to its project; a feed of every repository never passes.
An event to such a destination is `skipped` there with "You no longer have access to this repository; nothing is posted.", and is still delivered to the feed's other destinations.
The feed JSON's `noAccess` is true when any of its person destinations has lost access, and each destination carries its own `noAccess`.
A team destination of such a feed is checked the same way for each member: a member who has lost access gets nothing through the team either.

### 3.6 Audit

`feed.destination_added`, `feed.destination_removed` and `feed.destination_updated` (its filters), `ResourceType` `"feed"`, `ResourceID` the feed, `Old` and `New` the destination as the API shows it, in the change's transaction.
No token, hash or secret is in a destination.

## 4. Delivery

### 4.1 Enqueue

In one transaction:

1. Insert the event as before (`ON CONFLICT (feed_id, delivery_id) DO NOTHING`: a repeat is still nothing).
2. Not chosen by the feed's events or filters: the event is `skipped`, no deliveries, as before.
3. Otherwise one delivery per destination the feed has now: `pending`, or `skipped` with "This destination's filters leave it out." when that destination's own filters do not pass the card.
   A test event passes every filter, the feed's and each destination's.
4. The event's state is the summary of its deliveries (section 4.3): `skipped` when every destination's filters leave it out.
   A feed with no destination left (only when every target was hard deleted, which TeamUp itself never does) fails the event with "the feed has no destination".

A destination's filters are the feed's filters' kind (`Filters`, validated by `cleanFilters`), applied after them: the feed's filters apply to every destination, and a destination's narrow it further.
Example: the feed takes every event; `#devteam` has no filters of its own and gets all of them; `#oncall` has failures only and production, and gets only production failures.

### 4.2 The worker

Claiming moves from events to deliveries, with the same lease, batch and order:

```sql
UPDATE feed_deliveries d
SET attempts = d.attempts + 1, next_attempt_at = NOW() + interval '2 minutes'
FROM feed_events e
WHERE e.id = d.event_id AND (d.event_id, d.destination_id) IN (
    SELECT event_id, destination_id FROM feed_deliveries
    WHERE state = 'pending' AND next_attempt_at <= NOW()
    ORDER BY received_at, event_id, destination_id
    LIMIT 20
    FOR UPDATE SKIP LOCKED)
RETURNING d.event_id, d.destination_id, e.feed_id, e.org_id, e.card, d.attempts, e.is_test, e.received_at
```

Delivering one: load the feed (gone: nothing to do), load the destination (gone: its deliveries went with it), then exactly what stage 1 did for that one destination: its conversations (a channel; a person's own conversation with the feed; each active team member's), posted with `MessageID(event, conversation)`, into the change's thread there (stage 3), with the alert when the card is an alert (failures and rollbacks).
The outcome is recorded on the delivery with the old rules: a gone destination fails at once ("the channel was archived"), a lost repository access skips, anything else retries on `10s, 1m, 5m, 15m, 1h, 3h, 6h` and gives up after the eighth attempt.
So a destination that keeps failing has its own retries and gives up on its own, and never holds back another destination or another event.

A person who is reached twice (as a person destination and as a member of a team destination) has one conversation with the feed; the second post has the same message id and is nothing, so they get one message and one alert.

### 4.3 The event's state

After each delivery is recorded the event is summarised, under `SELECT ... FOR UPDATE` on the event so two workers finishing two destinations at once do not race:

- `pending` while any delivery is pending;
- else `failed` when any delivery failed;
- else `delivered` when any was delivered;
- else `skipped` (every destination left it out, or a destination removed while it was waiting was its only one).

`attempts` is the most any delivery took, `last_error` the failing or waiting destinations' errors, each after its name ("#oncall: the channel was archived"; with one destination, the error alone, as before), and `delivered_at` set when it becomes delivered.
For a feed with one destination each of these is what it was before.

### 4.4 A destination that goes away

TeamUp deletes channels, teams and people softly, so the destination row stays and says why nothing is posted there: the feed JSON's `gone` ("the channel was archived", "the channel was deleted", "the person is no longer active", "the team was deleted"), worked out when the feed is read.
Its deliveries fail at once with that reason, as a single-destination feed's events did, and the feed's other destinations carry on.
If the channel is restored or the person reactivated, it posts again by itself.
A manager removes it with the destination's remove button; the feed's row shows it in amber.
A hard delete (an organization's) removes the destination row with its target.

### 4.5 Removing a destination

In one transaction: its deliveries go with it (cascade), each event that was waiting on it is summarised again, and the audit row is written.
After commit, the people the feed no longer reaches (their conversation exists, and no remaining person or team destination includes them) have their feed conversation archived, as deleting the feed does: `chat.ArchiveFeedInboxesOf(feedID, userIDs)`.
A conversation archived this way opens again if they are reached again later.

Adding a destination posts only events that arrive after it; events already queued keep the destinations they had.

## 5. API

All under `/api`, signed in.

| Method and path | Who | Request | Response |
| --- | --- | --- | --- |
| `GET /feed-destinations` | anybody signed in | | 200 `{"channels": [...], "people": [...], "teams": [...]}`: what the asker may add |
| `GET /feeds/:id/destinations` | may see the feed (3.4) | | 200 `{"destinations": FeedDestination[]}` |
| `POST /feeds/:id/destinations` | 3.2 | `{"type", "id", "filters"?}` | 201 `{"feed": Feed, "destination": FeedDestination}` |
| `PATCH /feeds/:id/destinations/:destinationId` | 3.3 | `{"filters"}` | 200 `{"feed": Feed, "destination": FeedDestination}` |
| `DELETE /feeds/:id/destinations/:destinationId` | 3.3 | | 204 |

`POST /feeds` takes `destination` (one, as before) or `destinations` (a list of `{"type", "id", "filters"?}`), not both.
Each destination is checked as in 3.2 against the maker; a feed is personal when its only destination is its maker.

```ts
export interface FeedDestinationEntry {
  id: string; // the destination's own id
  type: 'channel' | 'person' | 'team';
  targetId: string; // '' when hidden
  name: string; // '' when hidden
  hidden: boolean; // a private channel the viewer is not in
  filters: FeedFilters;
  gone: string; // why nothing is posted there; '' when it posts
  noAccess: boolean; // a person who can no longer see the code feed's repository
  canRemove: boolean; // this viewer may remove it and change its filters
  createdBy: { id: string; name: string } | null;
  createdAt: string;
}

// Feed gains:
destinations: FeedDestinationEntry[]; // oldest first
canManage: boolean; // this viewer may edit, test, read events, replace the URL, delete, add destinations
// Feed.destination stays: the first destination, {type, id, name}, for older callers.

// FeedEvent gains:
deliveries: Array<{
  destinationId: string;
  type: 'channel' | 'person' | 'team';
  name: string; // '' when hidden
  state: FeedEventState;
  attempts: number;
  lastError: string;
  deliveredAt: string | null;
}>;
```

## 6. Web

- `types.ts`, `api.ts`: the shapes and routes above.
- `FeedForm`: "Posts to" is a list.
  From a channel's Feeds tab it starts with that channel, which stays; from Organization, Feeds it starts empty.
  "Add" takes a kind (a channel, a person, a team, as `GET /feed-destinations` offers them) and one of them; each chosen one has a remove button.
  Personal feeds still show no picker.
  Editing a feed says its destinations are changed from the feed's row.
- `FeedFilterFields`: the filter fields, taken out of `FeedForm`, used by it and by the destination dialog.
- `DestinationDialog`: add a destination (kind, which one, its own filters), or change one's filters.
- `FeedManager` row: "Posts to", one line per destination with its name (or "A private channel"), its own filters, an amber note when it is gone or has lost access, and Filters and Remove buttons when `canRemove`; "Add destination" when `canManage` and the feed is not personal.
  In a channel's tab that channel is marked "This channel", and a feed the viewer may not manage shows only where it posts and that channel's own buttons, with "Only an organization admin can change the rest of this feed."
- `FeedEvents`: under each event, when it has more than one delivery, each destination and its state.
- Light and dark, 1280 and 390.

## 7. Tests

- `internal/feeds/destinations_test.go` (DB): the migration's shape seen through the service (an existing-style feed has one destination); create with a list; add later and the URL and token are unchanged; duplicates refused; permissions of 3.1 to 3.4 for an admin, a channel admin and a member; the last destination cannot go; removing archives the conversations of people no longer reached; audit rows.
- `internal/feeds/delivery_test.go` (DB): one event to two channels and a team, each delivered once; a destination's filters skip only there; a failing destination retries and gives up alone while the others are delivered; a gone destination fails alone; a person reached twice gets one message and one alert; one thread per change in each destination; the access re-check per person destination; the event's summary state.
- `cmd/teamup/feeds_migrate_test.go`: 0078 up and down with data.
- Vitest: `FeedsTab.test.tsx` and new `destinations.test.tsx` for the row, the form and the dialog.
- Playwright `meetings.y-feeddestinations.spec.ts`: one feed into two channels and a team, a filter on one destination, a destination added later with the URL unchanged, one removed; screenshots light and dark at 1280 and 390.
- `docs/FEEDS.md`: a verified example of one feed into two channels, one with a filter of its own.

## 8. Owner's answers (25 December 2026)

The owner kept every choice as built:

1. A feed is managed in full only by somebody who could have made all of its destinations; adding a team to a channel admin's feed makes it an organization admin's to manage, and the channel admin keeps their own channel's filters and remove button.
2. A personal feed stays single: nobody adds destinations to it, organization admins included; they make an organization feed instead.
3. The person of a person destination may remove themselves from a feed they do not manage, unless they are its last destination.
4. A destination that is gone (channel archived or deleted, person deactivated, team deleted) is kept and paused rather than removed: its events fail there at once as before, it is shown in amber with a remove button, and it posts again if its target comes back.
5. A destination added later receives only events that arrive after it; nothing already received is posted to it.
6. People and team names are shown to any channel admin looking at a feed in their channel; private channels are named only to their members.
7. At most 20 destinations per feed.
