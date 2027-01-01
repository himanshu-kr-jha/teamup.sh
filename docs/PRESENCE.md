# Presence: who is around

What a colleague's dot says (available, busy, away, on leave), how it reaches the people showing it, and why it is built this way.

## Why it changed

Until January 2027 every socket that opened or closed was announced to every socket in the organization, a person's second to fifth tab included.
Each announcement made every open tab read the whole organization's availability again two seconds later, and every tab also read it every 60 seconds.
The work grew with the square of the people.
In the December 2026 benchmark (`.scratch/small-server-benchmark/REPORT.md`) these reads were 75 to 80 % of all requests at 500 tabs, and 1000 tabs dropping at once did not recover within a minute on 1 or 2 CPUs.
Every socket also closes when its 15-minute access token expires, so every tab reconnected four times an hour and was announced offline and online each time.

## The design

### What is announced, and when

- A person is announced online when they become reachable: their first socket anywhere in the cluster, counted in the shared session registry in Redis.
- A person is announced offline only when their last socket anywhere has been gone for the grace period, 10 seconds (`websocket.DefaultOfflineGrace`).
  A reconnect at token expiry, a page reload or a short network blip comes back inside it and announces nothing.
  A reconnect to another replica is found by the session registry when the grace period ends.
- A second tab announces nothing.
  Marking somebody connected is one atomic Redis script (`presence.Service.Connect`) that says whether anything the others see changed.
- A process that is shutting down (`Hub.BeginShutdown`) announces nobody offline: its clients reconnect to whoever is next within seconds.
  It still records people whose last socket it held as offline at once, with no grace period, since it will not be there when one ends.
  Somebody who comes back is recorded and announced online by the next process; somebody who does not is already recorded offline, and the tabs showing them catch up at their next read (at most about six minutes).
- These are also announced, each as soon as it happens:
  a call starting or ending (`PATCH /api/presence`, or `presence.update` over the socket),
  a status somebody chooses (`PUT /api/presence/availability`),
  and any write to somebody's leave (added, changed, removed, approved, turned down), through `leave.Service.OnChange`.

### What an announcement carries

`presence.changed` carries the status to show, worked out by the server exactly as the availability list does (`presence.Service.DescribePresence`):

```json
{"userId": "…", "status": "busy", "note": "heads down", "until": null, "today": "2027-01-01"}
```

`status` is one of `available`, `busy`, `away` and `on_leave`, with the note and the return date that go with it.
Whether somebody is connected is not sent by itself, so somebody who chose "away" is not given away as being online.
Only when the status cannot be worked out (the database failing) does the frame fall back to a bare "online" or "offline", which the client reads as "ask again".

`today` is the date leave was judged on, the server's date.
"On leave today" depends on whose today, and for a few hours a day a company spans two dates.
A client whose own date is different does not trust the status and reads that one person again with its own date.

### Who is sent it

A tab tells the server which people it shows, over the socket:

```json
{"type": "presence.subscribe", "payload": {"userIds": ["…", "…"]}}
```

Each subscription replaces the last one, and is capped at 5000 ids.
The server keeps the set per socket and an index from each person to the sockets showing them.
A change goes only to the sockets subscribed to that person, inside the same organization, gathered over 300 ms (`websocket.DefaultPresenceBatchWindow`) into one frame with the latest change per person:

```json
{"type": "presence.batch", "payload": {"people": [{"userId": "…", "status": "away", "today": "2027-01-01"}]}}
```

Across replicas an announcement is published on the existing fan-out as an organization broadcast.
Each replica routes it to its own subscribed sockets, and replicas of the previous release deliver it to their own clients as before.
Every change that passes through a replica, its own or another's, drops that replica's cached availability list.

### Tabs that never subscribe

A tab opened before a deploy runs the previous release's code until it is reloaded, and it never subscribes.
A socket that has never sent `presence.subscribe` keeps receiving every change in its organization, one `presence.changed` frame each, exactly as before.
That client ignores the payload and reads `GET /api/presence/availability` again, which is now cached (see below), and the gating above means far fewer announcements reach it.
This is kept for one release; once every client subscribes, the organization broadcast to unsubscribed sockets can be removed from `Hub.deliverPresence`.

### Reading

- `POST /api/presence/availability/lookup` with `{"ids": [...], "today": "YYYY-MM-DD"}` answers for just the people named, at most 5000.
  It is what the web app reads.
- `GET /api/presence/availability` still answers for everybody, for older clients and the API.
- Both are served from one list per organization and date, built at most once per 1.5 seconds, with concurrent readers waiting for the one build in flight (`presence/cache.go`).
  Any change in the organization drops it, so what is reused is never older than the last change.

### The web app

`web/src/features/presence/presenceStore.ts` holds the status of the people shown, and `usePresence(ids)` is how a component says whom it shows:

- the conversation list, the open conversation's header, message authors, reactions, typists and thread replies (chat);
- task assignees on the board and the task page;
- the people listed in the organization's member and team pages;
- the people offered in the "start a call" dialog;
- yourself, in the header.

The store sends the union of those ids as the subscription (settled over 150 ms), reads the newly shown ones in one lookup, and puts each change straight in place.
It reads again only what it cannot trust: a frame from an older server (status "online" or "offline"), leave judged on another date, the people shown after a reconnect (spread over two seconds, because a restart reconnects every tab at once), and everybody shown every five minutes, give or take a minute, as a fallback.
A lookup answer never overwrites a change heard after it was asked.

## Where the code is

| Part | File |
|---|---|
| Announcing, grace period, subscriptions, batching | `internal/websocket/presence.go` |
| Connect script, describing one person | `internal/presence/live.go` |
| Cached list and lookup | `internal/presence/cache.go` |
| Lookup endpoint | `internal/presence/routes.go` |
| Leave change hook | `internal/leave/leave.go` (`OnChange`) |
| Wiring | `cmd/teamup/main.go` |
| Client store and hook | `web/src/features/presence/presenceStore.ts`, `usePresence.tsx` |
| Tests | `internal/websocket/presence_test.go`, `internal/presence/live_test.go`, `web/src/features/presence/presenceStore.test.ts`, `web/e2e/meetings.y-presencesubs.spec.ts` |
