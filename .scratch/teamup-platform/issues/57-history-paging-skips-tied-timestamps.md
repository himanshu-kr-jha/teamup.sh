# 57 — Channel history paging skips messages that share a timestamp

**What to build:** Make the `before` cursor page on a total order, so a run of messages sharing one `created_at` cannot be stepped over.

**Blocked by:** None — can start immediately

**Status:** open (partly done, see the 2026-12-13 audit below). Earlier note: the cursor is now (created_at, id) (commit f9b3088). Note the trigger is rarer than it first appears: created_at is set from Go per statement, so it needs two messages inside one microsecond AND a page boundary between them.

- [x] Page on a tuple (`created_at`, `id`) rather than `created_at` alone, or use a monotonic cursor
- [x] Add a test that seeds a run of messages with an identical timestamp and walks past it
- [ ] Reject a malformed `before` instead of silently ignoring it (see below)

**Type:** bug

## Evidence

`internal/chat/chat.go:1280`:

```sql
AND ($2::timestamptz IS NULL OR m.created_at < $2)
```

The client's next cursor is the `created_at` of the oldest message on the page it just received. Every message sharing that instant is `< $2`-false and is skipped — the whole tied run, not just the one already seen.

### Reproduction

`internal/hierarchyverify/escalation_test.go:TestGetMessagesPagingWithIdenticalTimestamps` — 60 messages in one channel, all with the same `created_at`, `limit=50`:

```
    60 messages sharing one timestamp: first page 50, second page 0 (10 expected)
    paging past a run of identical timestamps returned 0 messages, want 10
```

Ten messages are unreachable. Paging terminates cleanly and the client concludes it has reached the start of the channel.

### The ordinary path is fine

`TestGetMessagesPagingBackwards` — 140 messages, one second apart, `limit=50`:

```
    walked 3 pages and saw 140 of 140 messages
```

No duplicates, no gaps, terminates. So the claim that history pages backwards beyond 50 holds for real conversation; this ticket is about the tied-timestamp edge.

### When timestamps tie

`created_at` defaults to `now()` (`migrations/0001_initial_schema.up.sql`, `messages` table), which in Postgres is transaction start time — **constant for every row inserted in one transaction**. So any bulk write ties: a data import, a migration backfill, a future "paste a transcript" feature, seeded demo data. Live chat over the WebSocket writes one message per transaction at microsecond resolution, so it does not tie in practice today.

### Second, smaller defect in the same handler

`internal/chat/routes.go:489-494`:

```go
if b := c.Query("before"); b != "" {
    if parsed, err := time.Parse(time.RFC3339Nano, b); err == nil {
        before = &parsed
    }
}
```

A `before` that does not parse is discarded, and the endpoint returns the newest page instead. A client that formats its cursor wrong gets page 1 forever and its "load older" button never advances — with no error to point at. A 400 would say what happened.

## Comments

2026-12-13, audit: partly done.
GetMessages pages on `(m.created_at, m.id) < ($2, $4)` (internal/chat/chat.go:1486), the route reads `beforeId` (internal/chat/routes.go:510-515), and the web client sends it (web/src/features/chat/history.ts:39-41).
Test: TestPagingDoesNotSkipMessagesSharingATimestamp (internal/chat/history_index_test.go:81).
Still missing: a malformed `before` or `beforeId` is still silently ignored rather than answered with 400 (internal/chat/routes.go:503-515).

2026-12-13: Criteria in .scratch/backend-hardening-dec/spec.md section 10.

2026-12-13, built in the December backend hardening batch (section 10): a malformed `before`, a malformed `beforeId`, or a `beforeId` without a `before` answers 400.
