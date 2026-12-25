# Feeds stage 1: technical design

Status: settled for building (24 December 2026).
Spec: [spec.md](spec.md).
Ticket: [issues/01-universal-webhook.md](issues/01-universal-webhook.md).

Three builders work in parallel in separate worktrees: backend (Go), web, and scripts.
This document is the contract between them.
Where it names a table, a column, a route, a JSON field, a function or a file, that name is final.
A builder who finds the contract cannot work stops and asks the coordinator, and does not invent a different shape.

## 0. Shape of the whole thing

```
Tekton / Harbor / any CloudEvents sender / teamup-notify / curl
        |
        v
POST /api/hooks/:token        (public, token in the path, optional header or HMAC check)
        |  read: CloudEvents (binary or structured), simple JSON
        |  normalise to one Card
        v
feed_events (the queue)       UNIQUE (feed_id, delivery_id): a repeat is stored once
        |
        v
feeds worker                  claims due rows with FOR UPDATE SKIP LOCKED, retries with backoff
        |
        v
chat.PostBotMessage           kind 'bot', no user, card JSONB, idempotent message id
        |                     broadcast over the WebSocket like any message
        |                     alert (failure or rollback): bell and phone notification
        v
channel, or each person's own feed conversation (person, or each member of a team)
```

Nothing new to run: it is a package in the TeamUp binary and three tables in its Postgres.

## 1. Migration

The latest migration on `main` is `0073_drive_leaver_handover`.
This stage adds `migrations/0074_feeds.up.sql` and `migrations/0074_feeds.down.sql`.
If another migration lands on `main` first, the backend builder renumbers to the next free number and tells the coordinator; nothing else depends on the number.

### 1.1 Who wrote a bot message

`messages.user_id` becomes nullable, and a bot message has no user.
A bot user per organization was rejected: it would appear in member lists, member counts, people search, the licence count and every other `FROM users WHERE org_id` query, and each of those would need a filter forever.
A nullable author touches only the message queries in `internal/chat`, all in one package, and the database enforces which rows may have no author.

### 1.2 `0074_feeds.up.sql`

```sql
-- A feed joins one source and the events chosen from it to one destination:
-- a channel, a person, or each member of a team.
CREATE TABLE IF NOT EXISTS feeds (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id             UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    -- Also the name its messages are shown from: "Tekton", "Harbor", "Deploys".
    name               VARCHAR(80) NOT NULL,
    -- Only 'webhook' is created in stage 1; stage 2 adds GitHub and Bitbucket feeds.
    source             VARCHAR(20) NOT NULL DEFAULT 'webhook'
                       CHECK (source IN ('webhook', 'github', 'bitbucket', 'gitlab')),
    -- The project an event is shown under when it names none itself.
    project            VARCHAR(120) NOT NULL DEFAULT '',
    destination_type   VARCHAR(10) NOT NULL CHECK (destination_type IN ('channel', 'person', 'team')),
    channel_id         UUID REFERENCES channels(id) ON DELETE CASCADE,
    user_id            UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id            UUID REFERENCES teams(id) ON DELETE CASCADE,
    -- '{*}' is everything; otherwise names from the catalogue, and 'other'
    -- for any name the catalogue does not have.
    events             TEXT[] NOT NULL DEFAULT '{*}',
    -- sha256 of the token in the URL. Never the token itself.
    token_hash         BYTEA UNIQUE,
    -- The token's last four characters, so people can tell URLs apart.
    token_hint         VARCHAR(8) NOT NULL DEFAULT '',
    token_set_at       TIMESTAMPTZ,
    -- What else a request must carry: nothing, a header, or an HMAC signature.
    verify             VARCHAR(10) NOT NULL DEFAULT 'none' CHECK (verify IN ('none', 'header', 'hmac')),
    verify_header      VARCHAR(100) NOT NULL DEFAULT '',
    -- verify = 'header': sha256 of the header's value.
    header_value_hash  BYTEA,
    -- verify = 'hmac': the signing key, sealed with internal/secretbox (purpose "feeds").
    hmac_secret_sealed BYTEA,
    created_by         UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_event_at      TIMESTAMPTZ,
    CHECK (num_nonnulls(channel_id, user_id, team_id) = 1),
    CHECK ((destination_type = 'channel') = (channel_id IS NOT NULL)),
    CHECK ((destination_type = 'person') = (user_id IS NOT NULL)),
    CHECK ((destination_type = 'team') = (team_id IS NOT NULL)),
    CHECK (source <> 'webhook' OR token_hash IS NOT NULL),
    CHECK (verify <> 'header' OR (verify_header <> '' AND header_value_hash IS NOT NULL)),
    CHECK (verify <> 'hmac' OR hmac_secret_sealed IS NOT NULL),
    CHECK (cardinality(events) > 0)
);

CREATE INDEX IF NOT EXISTS idx_feeds_org ON feeds(org_id, created_at);
CREATE INDEX IF NOT EXISTS idx_feeds_channel ON feeds(channel_id) WHERE channel_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_user ON feeds(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_team ON feeds(team_id) WHERE team_id IS NOT NULL;

-- The queue, and the record of what each feed was sent. A delivery id is
-- stored once per feed, which is what makes a repeat post nothing.
CREATE TABLE IF NOT EXISTS feed_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    feed_id         UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    delivery_id     VARCHAR(200) NOT NULL,
    event_name      VARCHAR(100) NOT NULL,
    -- The normalised event as cards render it (section 5).
    card            JSONB NOT NULL,
    -- pending: to deliver. delivered: posted everywhere it goes.
    -- skipped: an event this feed does not post. failed: gave up.
    state           VARCHAR(10) NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending', 'delivered', 'skipped', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    -- When it is next due. Claiming a row moves this on by the lease, so a
    -- server that dies mid-delivery leaves it to be picked up again.
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    is_test         BOOLEAN NOT NULL DEFAULT FALSE,
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at    TIMESTAMPTZ,
    UNIQUE (feed_id, delivery_id)
);

CREATE INDEX IF NOT EXISTS idx_feed_events_due ON feed_events(next_attempt_at) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_feed_events_recent ON feed_events(feed_id, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_feed_events_age ON feed_events(received_at);

-- A person's own conversation with one feed: where a feed for a person, or
-- for a team, posts for that person. A channel of type 'feed' with that one
-- member. Written only by internal/chat.
CREATE TABLE IF NOT EXISTS feed_inboxes (
    feed_id    UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    channel_id UUID NOT NULL UNIQUE REFERENCES channels(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (feed_id, user_id)
);

-- Bot messages: no author, the name they are shown from, the feed they came
-- from, and the card they render as.
ALTER TABLE messages ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS feed_id UUID REFERENCES feeds(id) ON DELETE SET NULL;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS sender_name VARCHAR(80);
ALTER TABLE messages ADD COLUMN IF NOT EXISTS card JSONB;
ALTER TABLE messages ADD CONSTRAINT messages_bot_author_check
    CHECK ((kind = 'bot') = (user_id IS NULL));
ALTER TABLE messages ADD CONSTRAINT messages_bot_sender_check
    CHECK (kind <> 'bot' OR sender_name IS NOT NULL);
CREATE INDEX IF NOT EXISTS idx_messages_feed ON messages(feed_id) WHERE feed_id IS NOT NULL;
```

Notes:

- `channels.type` has no CHECK constraint, so the new type `'feed'` needs no DDL.
- `messages.feed_id` is `ON DELETE SET NULL`: deleting a feed keeps what it posted; the message keeps its `sender_name`.
- Channels and teams are soft-deleted (`deleted_at`), so the cascades rarely fire; the worker checks them (section 2.5).
- Stage 3 adds an expression index on `messages ((card->>'changeKey'))` when it needs one; stage 1 adds nothing for it.

### 1.3 `0074_feeds.down.sql`

```sql
DELETE FROM messages WHERE kind = 'bot';
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_bot_sender_check;
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_bot_author_check;
DROP INDEX IF EXISTS idx_messages_feed;
ALTER TABLE messages DROP COLUMN IF EXISTS card;
ALTER TABLE messages DROP COLUMN IF EXISTS sender_name;
ALTER TABLE messages DROP COLUMN IF EXISTS feed_id;
ALTER TABLE messages ALTER COLUMN user_id SET NOT NULL;
DROP TABLE IF EXISTS feed_inboxes;
DELETE FROM channels WHERE type = 'feed';
DROP TABLE IF EXISTS feed_events;
DROP TABLE IF EXISTS feeds;
```

## 2. Backend

### 2.1 Package layout

All new code is in `internal/feeds`, except the chat side of posting, which is in `internal/chat/bot.go`.

| File | What it holds |
| --- | --- |
| `internal/feeds/feeds.go` | `Service`, `Config`, `NewService`, `Feed`, management methods, permission check, audit |
| `internal/feeds/token.go` | token and secret generation, hashing, header and HMAC checks |
| `internal/feeds/card.go` | `Card` and its parts, the event catalogue, status rules, titles, summary text, change key |
| `internal/feeds/read.go` | `Read`: which kind of payload, and the dispatch to a reader |
| `internal/feeds/cloudevents.go` | binary and structured CloudEvents, and the generic CloudEvents reader |
| `internal/feeds/simple.go` | the simple JSON reader |
| `internal/feeds/tekton.go` | Tekton PipelineRun, TaskRun and CustomRun |
| `internal/feeds/harbor.go` | Harbor's CloudEvents types |
| `internal/feeds/receive.go` | `Receive`: one request to the hook, end to end until it is queued |
| `internal/feeds/worker.go` | `Run`, `Kick`, claiming, delivery, retries, the retention sweep |
| `internal/feeds/routes.go` | `RegisterRoutes`, `RegisterHook`, handlers, JSON shapes |
| `internal/feeds/testdata/*.json` | real-shaped payloads, also read by the Playwright spec (section 8.4) |
| `internal/chat/bot.go` | `BotPost`, `BotAlert`, `PostBotMessage`, `OpenFeedInbox`, `RenameFeedInboxes`, `ArchiveFeedInboxes` |

`internal/feeds` imports `internal/chat` for its types; `internal/chat` never imports `internal/feeds`.

### 2.2 Service API

```go
package feeds

type Config struct {
    // BaseURL is TeamUp's public address, for the URLs shown to people.
    BaseURL string
    // Secret is the server's auth secret, for sealing HMAC keys (secretbox purpose "feeds").
    Secret string
}

// Chat is what feeds needs from internal/chat; *chat.Service satisfies it.
type Chat interface {
    PostBotMessage(ctx context.Context, p chat.BotPost) (msg *chat.Message, created bool, err error)
    OpenFeedInbox(ctx context.Context, orgID, feedID, userID uuid.UUID, name string) (channelID uuid.UUID, err error)
    RenameFeedInboxes(ctx context.Context, feedID uuid.UUID, name string) error
    ArchiveFeedInboxes(ctx context.Context, feedID uuid.UUID) error
    IsChannelAdmin(ctx context.Context, channelID, userID uuid.UUID) bool
}

// Limiter is *ratelimit.Limiter.
type Limiter interface {
    Allow(ctx context.Context, name, who string, limit ratelimit.Limit) (bool, time.Duration)
}

// Actor is who is asking. OrgAdmin is auth.PermChannelsAll ("Administer every channel").
type Actor struct {
    OrgID, UserID uuid.UUID
    OrgAdmin      bool
}

func NewService(db *pgxpool.Pool, chat Chat, cfg Config) (*Service, error)
func (s *Service) SetLogger(l zerolog.Logger)
func (s *Service) SetLimiter(l Limiter) // without one, nothing is limited per feed

// Management (section 3.2). Every one checks may-manage first.
func (s *Service) List(ctx context.Context, a Actor, channelID *uuid.UUID) ([]Feed, error)
func (s *Service) Get(ctx context.Context, a Actor, id uuid.UUID) (*Feed, error)
func (s *Service) Create(ctx context.Context, a Actor, in CreateInput) (*Feed, Secrets, error)
func (s *Service) Update(ctx context.Context, a Actor, id uuid.UUID, in UpdateInput) (*Feed, *Secrets, error)
func (s *Service) Delete(ctx context.Context, a Actor, id uuid.UUID) error
func (s *Service) ReplaceToken(ctx context.Context, a Actor, id uuid.UUID) (*Feed, Secrets, error)
func (s *Service) SendTest(ctx context.Context, a Actor, id uuid.UUID) (*EventRecord, error)
func (s *Service) Events(ctx context.Context, a Actor, id uuid.UUID, limit int) ([]EventRecord, error)

// Receiving (section 3.1).
type Incoming struct {
    Header http.Header
    Body   []byte
}
type Receipt struct {
    ID        uuid.UUID
    State     string // "pending" or "skipped", or the stored state of a duplicate
    Duplicate bool
}
func (s *Service) Receive(ctx context.Context, token string, in Incoming) (Receipt, error)

// Enqueue stores one normalised event for a feed. Receive ends here, and so
// will stage 2's GitHub and Bitbucket events.
func (s *Service) Enqueue(ctx context.Context, f *Feed, card Card, deliveryID string, test bool) (Receipt, error)

// Delivery (section 2.4).
func (s *Service) Run(ctx context.Context, every time.Duration)
func (s *Service) Kick()
```

Errors, as `internal/feeds` exports them and the hook handler maps them:

| Error | Meaning | Status |
| --- | --- | --- |
| `ErrUnknownToken` | no feed has this token, the token was replaced, or it is not a token | 404 |
| `ErrUnverified` | the required header or signature is missing or wrong | 401 |
| `*TooManyError{Wait time.Duration}` | the feed's own rate limit | 429 with `Retry-After` |
| `ErrTooLarge` | body over `MaxHookBody` | 413 |
| `ErrBatch` | a CloudEvents batch | 415 |
| `apperrors` validation | unreadable JSON, no event name | 400 |

Management errors go through `httpx.Error` like everything else (`{"error": "...", "fields": {...}}`).

### 2.3 Permission rule

May manage a feed: the actor is an organization admin (`auth.PermChannelsAll`), or the feed's destination is a channel and the actor is that channel's owner or admin (`chat.IsChannelAdmin`).
Feeds for a person or a team are managed by organization admins only.
`List` with a `channelID` needs the same rule for that channel; `List` without one needs an organization admin and returns every feed of the organization.
A feed the actor may not manage answers 404, not 403, so its existence is not told.
`Create` checks the rule against the destination asked for.

Valid destinations:

- channel: in the organization, not deleted, not archived, type `public`, `group` or `announcement` (not `dm`, not `feed`);
- person: an active, not deleted user of the organization;
- team: a not deleted team of the organization.

A feed's destination cannot be changed; delete it and make another.

Every create, change, token replacement and delete writes `audit.Write` in the same transaction: actions `feed.created`, `feed.updated`, `feed.token_replaced`, `feed.deleted`, `ResourceType` `"feed"`, `ResourceID` the feed, `Old` and `New` the feed's JSON (section 3.2) without any token, hash or secret.

### 2.4 Delivery worker

- `Enqueue` inserts with `ON CONFLICT (feed_id, delivery_id) DO NOTHING RETURNING id`.
  On conflict it reads the stored row's id and state and returns `Duplicate: true`.
  An event whose name the feed does not choose (section 4.6) is inserted with `state = 'skipped'` and is never delivered, so "Last events" can show it.
  After a pending insert it calls `Kick()` and sets `feeds.last_event_at = NOW()`.
- `Run(ctx, every)` is started in `cmd/teamup/main.go` as `go feedsService.Run(sweepCtx, 2*time.Second)`.
  It wakes on `every` or on `Kick()` (a channel with a buffer of one), whichever is first.
  Every replica runs it; claiming is atomic.
- Claiming, up to 20 rows per round:

```sql
UPDATE feed_events e
SET attempts = e.attempts + 1, next_attempt_at = NOW() + interval '2 minutes'
WHERE e.id IN (
    SELECT id FROM feed_events
    WHERE state = 'pending' AND next_attempt_at <= NOW()
    ORDER BY received_at, id
    LIMIT 20
    FOR UPDATE SKIP LOCKED)
RETURNING e.id, e.feed_id, e.org_id, e.card, e.attempts, e.is_test
```

  The two minutes are the lease: a server that dies mid-delivery leaves the row due again two minutes later.
  The round's rows are delivered one at a time, in `received_at` order.
- Delivering one event:
  1. Load the feed. Gone: nothing to do (the row went with it).
  2. Work out the conversations:
     channel: the channel, which must not be deleted or archived;
     person: `chat.OpenFeedInbox(org, feed, user, feed.name)` if the user is active;
     team: the same for every active member of the team, when the team is not deleted.
     A destination that is gone is a permanent failure: `state = 'failed'`, `last_error` says which ("the channel was archived"), no retries.
     A team with no active members is delivered with nothing posted.
  3. For each conversation, `chat.PostBotMessage` with
     `ID = uuid.NewSHA1(messageNamespace, append(eventID[:], channelID[:]...))`,
     where `messageNamespace = uuid.MustParse("b8d6c2a4-5e1f-4c7a-9d3e-2f6a8b1c0e57")`.
     The id is the same on every attempt, so a retry after a partial delivery posts only where it had not yet posted.
  4. All posted: `state = 'delivered'`, `delivered_at = NOW()`, `last_error = ''`.
  5. An error: `last_error` = the error's text (first 500 characters); if `attempts >= 8`, `state = 'failed'`; otherwise `next_attempt_at = NOW() + backoff[attempts-1]` with `backoff = 10s, 1m, 5m, 15m, 1h, 3h, 6h`.
- Alerts: `BotPost.Alert` is set when `card.Alert` is true (section 5.3), with `Title = Summary(card)` and `Body = card.Text` (or the summary when there is no text).
  A test event never alerts.
- Retention: once an hour the worker deletes `feed_events` older than 30 days.
  So a delivery id is remembered for 30 days.

### 2.5 Posting into chat: `internal/chat/bot.go`

```go
package chat

// BotPost is one feed event posted into one conversation.
type BotPost struct {
    // ID is chosen by the caller and makes the post idempotent: a second post
    // with the same ID posts nothing and reports created == false.
    ID         uuid.UUID
    ChannelID  uuid.UUID
    FeedID     uuid.UUID
    SenderName string          // the feed's name, at most 80 characters
    Content    string          // plain text summary: search, push, forward, older clients
    Card       json.RawMessage // section 5, stored as is in messages.card
    ReplyTo    *uuid.UUID      // stage 3 (one thread per change); nil in stage 1
    Alert      *BotAlert       // nil: post only
}

// BotAlert is what the bell and phones say about a failure or a rollback.
type BotAlert struct {
    Title string
    Body  string
}

// PostBotMessage writes a bot message, shows it live in the conversation,
// and, for an alert, notifies its members. created is false when a message
// with p.ID already exists; then nothing is broadcast or notified.
func (s *Service) PostBotMessage(ctx context.Context, p BotPost) (*Message, bool, error)

// OpenFeedInbox returns the person's own conversation with a feed, creating
// it the first time: a channel of type 'feed', named after the feed, with
// that person as its only member (role 'member'), and a feed_inboxes row.
// Safe against two callers at once (advisory lock on feed and user).
func (s *Service) OpenFeedInbox(ctx context.Context, orgID, feedID, userID uuid.UUID, name string) (uuid.UUID, error)

// RenameFeedInboxes follows a feed's new name.
func (s *Service) RenameFeedInboxes(ctx context.Context, feedID uuid.UUID, name string) error

// ArchiveFeedInboxes archives every person's conversation with a feed that is
// being deleted. Their history stays readable in search; the conversations
// leave the sidebar.
func (s *Service) ArchiveFeedInboxes(ctx context.Context, feedID uuid.UUID) error
```

`PostBotMessage`:

1. `sentinelStripper` and `checkLength` on `Content` as for any message.
2. Insert with the same CTE shape as `createMessage` (org and type read from the channel, channel must not be deleted), with `user_id NULL`, `kind 'bot'`, `feed_id`, `sender_name`, `card`, `reply_to` resolved through `threadRootFor`, and `ON CONFLICT (id) DO NOTHING`.
   No row back from an existing channel means a duplicate: return `created == false`.
3. It does not call `notifyMentions` or `notifyAnnouncement`: text from outside must not be able to ping people by name or notify a whole organization.
4. Broadcast `protocol.TypeChatMessage` to the channel with no one excluded (`""`).
5. It does not call `pushToChannel`: only alerts reach phones (owner decision).
6. Alert: recipients are the channel's members whose `COALESCE(notify_level, 'all') <> 'none'`.
   `NotifyMany(ctx, orgID, recipients, "feed.alert", title, alert.Body, data)` with
   title `"#<channel name>: <alert.Title>"` in a channel and `"<sender name>: <alert.Title>"` in a `feed` conversation,
   and `data = {"kind": "feed.alert", "channelId": ..., "messageId": ..., "url": "/chat/<channelId>"}`.
   NotifyMany writes the bell and pushes to every device, which is what "notify on phones" means here.

Changes in `internal/chat` for messages with no author (backend builder, all in `chat.go`, `history_days.go`, `forward.go` and `routes.go` as needed):

- Every `JOIN users u ON u.id = m.user_id` over messages becomes `LEFT JOIN users u ON u.id = m.user_id`, and the author's name column becomes `COALESCE(m.sender_name, u.name, '')`.
  Today that is `chat.go` lines 1578, 1740, 1757 and 2599 and `history_days.go` lines 54, 145 and 186.
- `messageColumns` adds `m.feed_id, m.sender_name, m.card`; `scanMessages` scans the author into `uuid.NullUUID` (a bot message keeps `UserID == uuid.Nil`) and fills `Bot` and `Card`.
- Comparisons with a message's author that must count bot messages use `IS DISTINCT FROM`: the unread count (`msg.user_id <> $2`, line 831) and the read counts (`cm.user_id <> m.user_id`, lines 1860 and 1967).
- `getMessageOwner` scans into `uuid.NullUUID`.
  A bot message cannot be edited by anybody (`EditMessage` answers 403 "a feed's message cannot be edited").
  A bot message can be deleted by the channel's admins and organization admins at any time; the three-minute window is about what people said (see the questions for the owner).
- `AuthorizePost` refuses a channel of type `feed`: "this conversation only shows a feed's events".
  That covers top-level messages and thread replies, over REST and the WebSocket.
- `AddMember` refuses type `feed`; `RemoveMember` refuses type `feed` ("mute it instead"): a person's feed conversation is theirs alone and follows the feed.
- `claimChannelName` ignores `feed` channels (`type NOT IN ('dm', 'feed')`), so a person's "Deploys" conversation never blocks a `#deploys` channel.
- `ForwardMessage(s)`: a bot message forwards its `content`, the plain summary, as an ordinary message.
- Reactions and thread replies on bot messages work as on any message, in channels.

`chat.Message` gains:

```go
// Bot is set on kind "bot": who it is shown from.
Bot *BotSender `json:"bot,omitempty"`
// Card is set on kind "bot": what the web renders (internal/feeds Card).
Card json.RawMessage `json:"card,omitempty"`

type BotSender struct {
    Name   string     `json:"name"`
    FeedID *uuid.UUID `json:"feedId"`
}
```

`pkg/protocol.MessageData` gains the same two fields, `Bot *BotSender` (its own `protocol.BotSender` with `FeedID *string`) and `Card json.RawMessage`, and `messageToData` copies them, so a message arriving live renders exactly as after a reload.
On a bot message `userId` is the nil UUID `"00000000-0000-0000-0000-000000000000"` and `userName` is the sender name, in REST and over the WebSocket alike.
The Kind comment on both structs gains `"bot"`.

### 2.6 Wiring in `cmd/teamup` (backend builder)

- `main.go`: after `chatService` exists,
  `feedsService, err := feeds.NewService(dbPool, chatService, feeds.Config{BaseURL: cfg.BaseURL, Secret: cfg.AuthSecret})`, `SetLogger(logger)`, and after the limiter exists `feedsService.SetLimiter(limiter)`.
- Routes: `feeds.RegisterRoutes(protected, feedsService)` inside the protected group, and `feeds.RegisterHook(api, feedsService)` beside `calls.RegisterWebhook` (no session).
- Worker: `go feedsService.Run(sweepCtx, 2*time.Second)` with the other sweeps.
- `limits.go`, `publicLimits`:
  `{Name: "feed-hook", Method: http.MethodPost, Route: "/api/hooks/:token", Limit: per(1200, minute), Who: ratelimit.ByAddress}`.
- `limits.go`, `memberLimits`:
  `{Name: "feed-change", Method: POST, Route: "/api/feeds", Limit: per(60, hour)}`,
  `{Name: "feed-token", Method: POST, Route: "/api/feeds/:id/token", Limit: per(30, hour)}`,
  `{Name: "feed-test", Method: POST, Route: "/api/feeds/:id/test", Limit: per(60, hour)}`, all `ByUser`.
- `/api/hooks/:token` is not added to `webhookRoutes` in `security.go`: the 2 MiB cap of `limitBodies` is the cap we want, and the handler checks it again itself.
- The access log already logs any route containing `:token` as registered (`observability.GinLogger`), so the token never reaches the application log.

## 3. HTTP API

### 3.1 The hook: `POST /api/hooks/:token`

Token: `tuf_` followed by 32 random bytes in unpadded base64url (43 characters), 47 characters in all.
It is stored as `sha256(token)` in `feeds.token_hash` and looked up by that hash; `token_hint` keeps its last four characters.
The URL people paste is `<BaseURL>/api/hooks/<token>`.
It is shown once, when the feed is made and when its token is replaced, and never again.

In order, `Receive` and its handler:

1. `Content-Length` over `MaxHookBody` (2 MiB): 413 before reading.
2. The token does not have the token's shape: 404, without asking the database.
3. No feed with that hash, or its source is not `webhook`: 404.
4. Read the body through `io.LimitReader(MaxHookBody + 1)`: over the limit, 413.
5. Verification, when the feed asks for it:
   `header`: the header named `verify_header` is present and `sha256(value)` equals `header_value_hash` (`subtle.ConstantTimeCompare`), else 401;
   `hmac`: `X-TeamUp-Signature` or `X-Hub-Signature-256` is `sha256=<hex of HMAC-SHA256(key, body)>`, compared with `hmac.Equal`, else 401.
6. The feed's own limits, `Allow("feed-minute", feedID, 300 per minute)` and `Allow("feed-hour", feedID, 6000 per hour)`: 429 with `Retry-After` in seconds.
   They come after verification, so a request that fails it never uses up the feed's limit, and a leaked URL cannot keep a signed sender out (review of PR 254).
7. `Read` (section 4) makes a `Card` and a delivery id: unreadable, 400.
8. `Enqueue`.

Responses, all `application/json`:

| Case | Status | Body |
| --- | --- | --- |
| queued | 202 | `{"id": "<event id>", "state": "pending", "duplicate": false}` |
| an event this feed does not post | 202 | `{"id": "...", "state": "skipped", "duplicate": false}` |
| a delivery id seen before | 200 | `{"id": "<first event's id>", "state": "<its state>", "duplicate": true}` |
| unknown, replaced or malformed token | 404 | `{"error": "no feed has this address"}` |
| wrong or missing header or signature | 401 | `{"error": "this feed needs its header or signature"}` |
| too large | 413 | `{"error": "an event can be at most 2 MB"}` |
| CloudEvents batch | 415 | `{"error": "send one event per request"}` |
| unreadable | 400 | `{"error": "<what was wrong>"}` |
| too many | 429 | `{"error": "..."}` with `Retry-After` |

Only POST is registered; anything else is the router's 404.

### 3.2 Management API (signed in)

All under `/api`, in the protected group, JSON in and out.

| Method and path | Who | Request | Response |
| --- | --- | --- | --- |
| `GET /feed-catalogue` | anybody signed in | | 200 `{"groups": CatalogueGroup[]}` |
| `GET /feeds?channelId=<id>` | that channel's admins, organization admins | | 200 `{"feeds": Feed[]}` |
| `GET /feeds` | organization admins | | 200 `{"feeds": Feed[]}` (all of the organization) |
| `POST /feeds` | see section 2.3 | `CreateFeedRequest` | 201 `{"feed": Feed, "url": string, "secret"?: string}` |
| `GET /feeds/:id` | may manage | | 200 `{"feed": Feed}` |
| `PATCH /feeds/:id` | may manage | `UpdateFeedRequest` | 200 `{"feed": Feed, "secret"?: string}` |
| `DELETE /feeds/:id` | may manage | | 204 |
| `POST /feeds/:id/token` | may manage | | 200 `{"feed": Feed, "url": string}` |
| `POST /feeds/:id/test` | may manage | | 202 `{"event": FeedEvent}` |
| `GET /feeds/:id/events?limit=50` | may manage | | 200 `{"events": FeedEvent[]}`, newest first, `limit` 1 to 200, default 50 |

The catalogue route is `/feed-catalogue`, not `/feeds/catalogue`, so it never competes with `/feeds/:id`.

The shapes, as TypeScript (the Go JSON tags match these names exactly):

```ts
export type FeedVerifyMode = 'none' | 'header' | 'hmac';

export type FeedDestination =
  | { type: 'channel'; id: string; name: string }
  | { type: 'person'; id: string; name: string }
  | { type: 'team'; id: string; name: string };

export interface Feed {
  id: string;
  name: string;
  source: 'webhook';
  destination: FeedDestination;
  /** Shown on events that name no project. '' when unset. */
  project: string;
  /** ['*'] for everything, or catalogue names and possibly 'other'. */
  events: string[];
  verify: { mode: FeedVerifyMode; header: string }; // header is '' unless mode is 'header'
  /** The URL with the token hidden: "https://teamup.example.com/api/hooks/tuf_…Qx7a". */
  urlHint: string;
  createdBy: { id: string; name: string } | null;
  createdAt: string;
  updatedAt: string;
  lastEventAt: string | null;
  /** Events that gave up in the last 7 days. */
  failedCount: number;
}

export interface CreateFeedRequest {
  name: string; // 1 to 80 characters after trimming
  destination: { type: 'channel' | 'person' | 'team'; id: string };
  project?: string; // up to 120 characters
  events?: string[]; // default: the catalogue's defaults (section 4.6)
  verify?: { mode: FeedVerifyMode; header?: string }; // header defaults to "Authorization"
}

export interface UpdateFeedRequest {
  name?: string;
  project?: string;
  events?: string[];
  /** Changing the mode, or the header's name, makes a new secret, returned once. */
  verify?: { mode: FeedVerifyMode; header?: string };
}

export interface FeedEvent {
  id: string;
  receivedAt: string;
  deliveredAt: string | null;
  state: 'pending' | 'delivered' | 'skipped' | 'failed';
  attempts: number;
  lastError: string;
  test: boolean;
  card: FeedCardData; // section 5
}

export interface CatalogueGroup {
  name: string; // "Builds", "Tasks", "Images", "Deploys", "Other"
  events: { name: string; title: string; default: boolean }[];
}
```

`secret` is returned when verification is `header` (the header's value, which TeamUp makes: `tuh_` and 32 random bytes in base64url) or `hmac` (the signing key: `tus_` and 32 random bytes in base64url), on create and on a PATCH that changes the mode or the header name.
It is shown once.

Validation (400 with `fields`):

- `name`: 1 to 80 characters after collapsing spaces.
- `project`: up to 120 characters, plain text.
- `events`: exactly `["*"]`, or a non-empty list of catalogue names and `"other"`, each at most once.
- `verify.header`: 1 to 100 characters of `[A-Za-z0-9-]`, and not `Content-Type`, `Content-Length`, `Host`, `X-TeamUp-Signature`, `X-Hub-Signature-256`, or any `Ce-*`.
- `destination`: section 2.3; refused with 400 on `destination` when it is not one.

Deleting a feed: deletes the row (its events go with it), calls `chat.ArchiveFeedInboxes`, and writes the audit row, in that order inside one transaction where the database allows; the archive call runs after commit and is retried by nothing (an archived conversation left behind is harmless).

Renaming a feed calls `chat.RenameFeedInboxes` after commit.

`SendTest` enqueues, through the queue like any event, the card
`{"v": 1, "kind": "plain", "source": "test", "event": "test", "status": "info", "alert": false, "title": "Test event", "text": "If you can read this, <feed name> reaches this conversation.", "project": <feed project>, "occurredAt": now}`
with delivery id `test:<random uuid>` and `is_test = true`.
The event name `test` is always delivered, whatever the feed's events.

## 4. Reading payloads

### 4.1 Which kind

`Read(header http.Header, body []byte, f *Feed) (Card, string, error)` returns the card and the delivery id.

1. A `Ce-Specversion` header: a binary-mode CloudEvent.
   Context attributes from the `Ce-*` headers (`Ce-Id`, `Ce-Source`, `Ce-Type`, `Ce-Subject`, `Ce-Time`), `data` is the body.
2. `Content-Type: application/cloudevents-batch+json`: `ErrBatch`.
3. `Content-Type: application/cloudevents+json`, or a JSON object body with a top-level `specversion`: a structured-mode CloudEvent.
   Attributes from the body; `data` is the `data` member (or `data_base64` decoded).
   Harbor sends this form.
4. Otherwise a JSON object with a string `event`: the simple JSON.
5. Otherwise 400: "say which event this is: a CloudEvents type, or an event field".

A CloudEvent is then read by the first reader that claims its type:
`dev.tekton.event.` (section 4.3), `harbor.` (section 4.4), anything else (section 4.5).

Delivery id:

- CloudEvents: `ce:` + source + `#` + id; if that is over 200 characters, `ce:` + hex sha256 of it.
- Simple JSON: the `deliveryId` field, else the `Idempotency-Key` header, else `X-Delivery-Id`, each up to 200 characters; else a random UUID, so each request posts (`teamup-notify` always sends an id).

Plain text only.
Every string taken from a payload has control characters other than newline removed, is trimmed, and is cut to its field's length (section 5.1).
A `url` is kept only when it parses as an absolute `http` or `https` URL.
Nothing is ever rendered as HTML or Markdown: the web renders card fields as text.

### 4.2 The simple JSON

```json
{
  "event": "deploy.done",
  "project": "billing-api",
  "status": "success",
  "title": "Deployed 1.4.2",
  "text": "Deployed in 2m 10s",
  "url": "https://harbor.example.com/...",
  "version": "1.4.2",
  "previous": "1.4.1",
  "environment": "production",
  "server": "vm-3.example.com",
  "commit": "a1b2c3d",
  "branch": "main",
  "durationSeconds": 130,
  "occurredAt": "2026-12-24T14:30:00Z",
  "deliveryId": "deploy-1.4.2-done-1766567400"
}
```

Only `event` is required: lower-cased, 1 to 100 characters of `[a-z0-9._-]`.
`time` is read as `occurredAt` when `occurredAt` is absent; with neither, the time received.
Unknown members are ignored.
`card.source` is `"simple"`.

### 4.3 Tekton

Tekton sends binary-mode CloudEvents (`Ce-*` headers, JSON body); `data` is `{"pipelineRun": {...}}`, `{"taskRun": {...}}` or `{"customRun": {...}}`, the whole object with `metadata`, `spec` and `status`.
`card.source` is `"tekton"`.

Type to event (`<phase>` is the type's fourth part, as in `dev.tekton.event.pipelinerun.successful.v1`):

| Phase | PipelineRun | TaskRun, CustomRun |
| --- | --- | --- |
| `queued` | `build.queued` | `task.queued` |
| `started` | `build.started` | `task.started` |
| `running`, `unknown` | `build.running` | `task.running` |
| `successful` | `build.done` | `task.done` |
| `failed` | `build.failed`, or `build.cancelled` when the cancelled rule holds | `task.failed`, or `task.cancelled` |

The cancelled rule: the `Succeeded` condition's `reason` is one of `Cancelled`, `PipelineRunCancelled`, `CancelledRunFinally`, `StoppedRunFinally`, `PipelineRunStopped`, `TaskRunCancelled`.
Tekton has no cancelled type; a cancelled run arrives as `failed`.
An unrecognised phase becomes `build.<phase>` or `task.<phase>` and is read as an unknown event (section 4.6).

Fields (`r` is the run object, `L` its `metadata.labels`, `A` its `metadata.annotations`, `P` its `spec.params` by name with string values):

| Card field | From |
| --- | --- |
| `project` | `L["teamup.dev/project"]`, else the feed's project, else `L["app.kubernetes.io/part-of"]`, else the pipeline name (PipelineRun) or task name (TaskRun), else `r.metadata.name` |
| `pipeline.name` | `L["tekton.dev/pipeline"]`, else `spec.pipelineRef.name` |
| `pipeline.run` | `metadata.name` |
| `pipeline.task` | TaskRun: `L["tekton.dev/pipelineTask"]`, else `L["tekton.dev/task"]`, else `spec.taskRef.name` |
| `pipeline.step` | TaskRun: the first `status.steps[]` whose `terminated.exitCode` is not 0, its `name` |
| `status` | from the event (section 4.6) |
| `title` | the catalogue title with the pipeline or task name: "build-and-push passed" |
| `text` | the `Succeeded` condition's `message` |
| `durationSeconds` | `status.completionTime - status.startTime`, when both are there |
| `commit` | `L` or `A["pipelinesascode.tekton.dev/sha"]`, else `P` `revision`, `git-revision`, `commit`, `commit-sha`, `git-sha`, `sha` |
| `branch` | `A` or `L["pipelinesascode.tekton.dev/branch"]`, else `P` `branch`, `git-branch` |
| `version` | `P` `version`, `image-tag`, `tag` |
| `url` | `A["teamup.dev/url"]`, else `A["pipelinesascode.tekton.dev/log-url"]` |
| `occurredAt` | `Ce-Time`, else now |

### 4.4 Harbor

Harbor's CloudEvents payload format is structured mode (a JSON envelope with `specversion`, `id`, `source`, `type`, `time`, `data`, and `operator` beside `data`).
`card.source` is `"harbor"`.

| Type | Event | Status |
| --- | --- | --- |
| `harbor.artifact.pushed` | `image.pushed` | success |
| `harbor.artifact.pulled` | `image.pulled` | info |
| `harbor.artifact.deleted` | `image.deleted` | info |
| `harbor.scan.completed` | `scan.done` | success, or warning when the severity is `High` or `Critical` |
| `harbor.scan.failed` | `scan.failed` | failure |
| `harbor.scan.stopped` | `scan.stopped` | cancelled |
| `harbor.replication.status.changed` | `replication.failed` when `data.replication.job_status` contains "fail" (any case), else `replication.done` | failure or success |
| `harbor.quota.exceeded` | `quota.exceeded` | warning |
| `harbor.quota.warned` | `quota.warning` | warning |
| `harbor.tag_retention.finished` | `retention.done` | info |

Any other `harbor.*` type becomes `harbor.<rest>` as an unknown event.

Fields (`d` is `data`, `res` is `d.resources[0]`):

| Card field | From |
| --- | --- |
| `project` | `d.repository.name`, else the feed's project, else `d.repository.namespace` |
| `image.repository` | `d.repository.repo_full_name` |
| `image.tag` | `res.tag`, unless it starts with `sha256:` |
| `image.digest` | `res.digest` |
| `image.url` | `res.resource_url` |
| `version` | `image.tag` |
| `scan` | the first value of `res.scan_overview`: `scan_status` as `status`, `severity`, `summary.total`, `summary.fixable`, `summary.summary` as `counts`, `scanner.name` as `scanner` |
| `text` | push: "Pushed by <operator>"; scan: "<total> vulnerabilities, <fixable> fixable" or "No vulnerabilities"; replication: `job_status`; quota: `d.custom_attributes.Details`; retention: "<retained> of <total> kept" |
| `title` | the catalogue title with the image: "Image pushed billing-api:1.4.2" |
| `occurredAt` | `time` |

### 4.5 Any other CloudEvent

`event` is the CloudEvent `type`, lower-cased and cut to 100 characters (characters outside `[a-z0-9._-]` become `-`).
When `data` is a JSON object, its members are read as the simple JSON's are (`project`, `status`, `title`, `text`, `url`, `version`, `previous`, `environment`, `server`, `commit`, `branch`, `durationSeconds`); `event` inside `data` is ignored.
`title` falls back to `Ce-Subject`, then to the type.
`card.source` is `"cloudevents"`.

### 4.6 Events: the catalogue, status and choosing

The catalogue, served by `GET /api/feed-catalogue` and defined once in `card.go`:

| Group | Event | Default status | Title | Chosen by default |
| --- | --- | --- | --- | --- |
| Builds | `build.queued` | pending | Build queued | no |
| Builds | `build.started` | running | Build started | yes |
| Builds | `build.running` | running | Build running | no |
| Builds | `build.done` | success | Build passed | yes |
| Builds | `build.failed` | failure | Build failed | yes |
| Builds | `build.cancelled` | cancelled | Build cancelled | yes |
| Tasks | `task.queued` | pending | Task queued | no |
| Tasks | `task.started` | running | Task started | no |
| Tasks | `task.running` | running | Task running | no |
| Tasks | `task.done` | success | Task passed | no |
| Tasks | `task.failed` | failure | Task failed | yes |
| Tasks | `task.cancelled` | cancelled | Task cancelled | no |
| Images | `image.pushed` | success | Image pushed | yes |
| Images | `image.pulled` | info | Image pulled | no |
| Images | `image.deleted` | info | Image deleted | yes |
| Images | `scan.done` | success | Scan finished | yes |
| Images | `scan.failed` | failure | Scan failed | yes |
| Images | `scan.stopped` | cancelled | Scan stopped | no |
| Images | `replication.done` | success | Replicated | no |
| Images | `replication.failed` | failure | Replication failed | yes |
| Images | `quota.warning` | warning | Storage quota nearly full | yes |
| Images | `quota.exceeded` | warning | Storage quota full | yes |
| Images | `retention.done` | info | Old tags cleaned up | no |
| Deploys | `deploy.booked` | pending | Deploy booked | yes |
| Deploys | `deploy.started` | running | Deploy started | yes |
| Deploys | `deploy.done` | success | Deployed | yes |
| Deploys | `deploy.failed` | failure | Deploy failed | yes |
| Deploys | `rollback.done` | success | Rolled back | yes |
| Deploys | `rollback.failed` | failure | Rollback failed | yes |
| Other | `other` | | Any other event | yes |

A new feed with no `events` given gets every name chosen by default, `other` included.

Status values: `pending`, `running`, `success`, `failure`, `cancelled`, `warning`, `info`.
A status given in a payload is lower-cased and read with these synonyms:
`succeeded`, `successful`, `ok`, `passed`, `pass` are `success`;
`failed`, `fail`, `error`, `errored` are `failure`;
`canceled`, `aborted`, `stopped` are `cancelled`;
`in_progress`, `in-progress`, `started` are `running`;
`queued`, `waiting`, `booked` are `pending`;
anything else is ignored.
With no usable status: the catalogue's default; for an unknown event, by its last part: `failed`, `failure`, `error` give `failure`, `done`, `succeeded`, `success` give `success`, `started` gives `running`, anything else `info`.

Choosing: a feed posts an event when its `events` is `["*"]`, or contains the event's name, or contains `other` and the name is not in the catalogue.
`test` is always posted.

Unknown event names become a plain card.

## 5. The card

### 5.1 `Card`, as stored in `feed_events.card` and `messages.card`

```ts
export type FeedCardKind = 'build' | 'image' | 'deploy' | 'plain';
export type FeedStatus = 'pending' | 'running' | 'success' | 'failure' | 'cancelled' | 'warning' | 'info';

export interface FeedCardData {
  v: 1;
  kind: FeedCardKind;
  source: 'tekton' | 'harbor' | 'cloudevents' | 'simple' | 'test' | string;
  event: string;            // "deploy.done"; up to 100
  status: FeedStatus;
  alert: boolean;           // notified phones
  title: string;            // up to 200; never empty
  text?: string;            // up to 2000
  url?: string;             // http(s) only; up to 2000
  project?: string;         // up to 120
  version?: string;         // up to 120
  previous?: string;        // up to 120
  environment?: string;     // up to 120
  server?: string;          // up to 120
  commit?: string;          // up to 64
  branch?: string;          // up to 200
  durationSeconds?: number; // whole seconds, >= 0
  pipeline?: { name?: string; run?: string; task?: string; step?: string }; // each up to 200
  image?: { repository?: string; tag?: string; digest?: string; url?: string }; // each up to 300
  scan?: {
    status?: string;   // Harbor's scan_status, as sent
    severity?: string; // "None", "Low", "Medium", "High", "Critical", "Unknown"
    total?: number;
    fixable?: number;
    counts?: Record<string, number>; // severity -> count
    scanner?: string;
  };
  occurredAt: string;       // RFC 3339
  /** "commit:<sha>" when there is a commit, else "version:<project>@<version>" when both, else "". Stage 3 joins threads on it. */
  changeKey: string;
}
```

The Go `Card` struct in `card.go` has exactly these JSON names, with `omitempty` on every optional field.
Readers produce it; `Normalise(card *Card)` then fills `kind`, `status`, `alert`, `title` and `changeKey`, cuts lengths and drops bad URLs, so every reader's output obeys the same rules.

### 5.2 Kind

`build.*`, `task.*` are `build`;
`image.*`, `scan.*`, `replication.*`, `quota.*`, `retention.*` are `image`;
`deploy.*`, `rollback.*` are `deploy`;
anything else, `test` included, is `plain`.
The web renders an unknown `kind` (a later stage's) as `plain`, and an unknown `v` as `plain` too.

### 5.3 Alert, title and summary

`alert` is `status == "failure"` or `event` starts with `rollback.`.

`title`, when the payload gives none: the catalogue's title, then
for `build` and `task` the pipeline or task name ("build-and-push passed" reads as the title with the name in front: `<name> passed`, `<name> failed`, `<name> started`, using the catalogue's verb),
for `deploy.*` and `rollback.*` " <version>" and, with an environment, " to <environment>" ("Deployed 1.4.2 to production", "Rolled back to 1.4.1"),
for `image.*` " <repository>:<tag>",
for an unknown event the event name itself.

`Summary(card)` is the message's `content` and the alert's title: `"<project>: <title>"`, or `"<title>"` without a project.
The message's `content` is the summary, then a newline and `text` when there is text, cut to 4000 characters.

### 5.4 On the wire

A bot message is an ordinary message in `GET /api/channels/:id/messages`, `GET /api/messages/:id/thread`, search, and the `chat.message` WebSocket frame, with:

```json
{
  "id": "…",
  "channelId": "…",
  "userId": "00000000-0000-0000-0000-000000000000",
  "userName": "Tekton",
  "content": "billing-api: build-and-push failed\nTasks Completed: 3 (Failed: 1, Cancelled 0), Skipped: 0",
  "kind": "bot",
  "bot": { "name": "Tekton", "feedId": "…" },
  "card": { "v": 1, "kind": "build", "source": "tekton", "event": "build.failed", "status": "failure", "alert": true, "title": "build-and-push failed", "…": "…" },
  "reactions": {},
  "createdAt": "…"
}
```

`bot.feedId` is `null` once the feed is deleted.

## 6. Web

### 6.1 Files

| File | What |
| --- | --- |
| `web/src/features/feeds/types.ts` | the types of sections 3.2 and 5.1, exactly as written there |
| `web/src/features/feeds/api.ts` | `feedsApi`, typed calls (below), using `api` from `@/shared/api/client` |
| `web/src/features/feeds/cardView.ts` | pure: `FeedCardData` to what is drawn (tone, label, rows) |
| `web/src/features/feeds/cardView.test.ts` | Vitest |
| `web/src/features/feeds/eventChoice.ts` | pure: catalogue plus `events` to checkbox state and back, `['*']` handling |
| `web/src/features/feeds/eventChoice.test.ts` | Vitest |
| `web/src/features/feeds/FeedCard.tsx` | the card |
| `web/src/features/feeds/FeedsTab.tsx` | the Feeds tab in channel settings |
| `web/src/features/feeds/FeedsAdminTab.tsx` | the Feeds tab in Admin: every feed, and feeds to a person or a team |
| `web/src/features/feeds/FeedForm.tsx` | create and edit: name, project, events, verification; destination only when creating |
| `web/src/features/feeds/FeedSecretDialog.tsx` | the URL and secret, shown once, with copy buttons and setup snippets |
| `web/src/features/feeds/FeedEvents.tsx` | the last events of a feed |
| `web/src/features/chat/ChannelSettingsDialog.tsx` | edit: the Feeds tab |
| `web/src/features/chat/ChatPage.tsx` | edit: `Message` type, bot messages, `feed` conversations |
| `web/src/features/admin/AdminPage.tsx` | edit: the Feeds tab |

```ts
export const feedsApi = {
  catalogue: () => api.get<{ groups: CatalogueGroup[] }>('/feed-catalogue'),
  list: (channelId?: string) => api.get<{ feeds: Feed[] }>('/feeds', { params: channelId ? { channelId } : {} }),
  get: (id: string) => api.get<{ feed: Feed }>(`/feeds/${id}`),
  create: (body: CreateFeedRequest) => api.post<{ feed: Feed; url: string; secret?: string }>('/feeds', body),
  update: (id: string, body: UpdateFeedRequest) => api.patch<{ feed: Feed; secret?: string }>(`/feeds/${id}`, body),
  remove: (id: string) => api.delete(`/feeds/${id}`),
  replaceToken: (id: string) => api.post<{ feed: Feed; url: string }>(`/feeds/${id}/token`),
  sendTest: (id: string) => api.post<{ event: FeedEvent }>(`/feeds/${id}/test`),
  events: (id: string, limit = 50) => api.get<{ events: FeedEvent[] }>(`/feeds/${id}/events`, { params: { limit } }),
};
```

React Query keys: `['feeds', channelId ?? 'all']`, `['feed-events', feedId]`, `['feed-catalogue']`.

### 6.2 The card

`FeedCard({ card }: { card: FeedCardData })`, with `data-testid="feed-card"`, `data-kind={card.kind}`, `data-status={card.status}` and `data-event={card.event}`, so tests can find it.

- A coloured left edge and a status badge by tone: success green, failure red, running and pending blue, cancelled and info grey, warning amber; a `rollback.*` event that is not a failure is violet, its colour of its own.
  Light and dark themes both.
- First line: the project in bold (when there is one) and the title.
- `build`: pipeline and run, failing task and step, duration ("2m 10s"), branch, short commit (7 characters).
- `image`: `repository:tag` (or short digest), scan severity with the counts by severity, scanner.
- `deploy`: environment and server, `previous` to `version` ("1.4.1 to 1.4.2"; for a rollback "1.4.2 back to 1.4.1"), duration.
- `plain`: title and text only.
- `text` below, as plain text with line breaks kept, clamped to six lines with "Show more".
- `url` as an "Open" link, `target="_blank" rel="noopener noreferrer"`.
- `occurredAt` is not shown when it is within a minute of the message's time; otherwise "happened at <time>".
- Every value is rendered as text, never through the Markdown or rich-text renderer.

### 6.3 Where bot messages render

In `ChatPage.tsx`, `Message` gains `bot?: { name: string; feedId: string | null }` and `card?: FeedCardData`, and `kind` gains `'bot'`.
`MessageBubble` (timeline and thread panel, and anywhere else that draws a message) handles `kind === 'bot'`:
the avatar is a robot icon, the name is `bot.name` with a small "Bot" badge, the body is `<FeedCard card={message.card} />` (or the plain `content` when `card` is missing),
there is no presence dot or status note, no edit, and delete only when the viewer administers the channel;
reply in thread, reactions and forward stay.
Two bot messages in a row from the same feed group like a person's run of messages, keyed on `bot.feedId` rather than `userId`.
A bot message is never "own" (`isOwn` is false).

### 6.4 A person's feed conversation (`type === 'feed'`)

- In the sidebar it is listed with direct messages, with the robot icon and the feed's name.
- The composer is replaced by one line: "This conversation shows events from <name>. Mute it from its menu if it is too busy."
- Its header offers only the notifications menu (no settings dialog, no call buttons, no add people).

### 6.5 The Feeds tab in channel settings

Shown in `ChannelSettingsDialog` when the viewer manages the channel (`managesMembers` there) and the channel is not a `dm` or `feed`.
States:

- loading: skeleton rows;
- empty: "Post events from Tekton, Harbor, your servers' deploy scripts, or anything that can send a web request." with a "New feed" button;
- list: each feed with its name, project, the masked URL, how many events are chosen ("Everything" or "9 events"), last event time, and a red count when `failedCount > 0`; actions Edit, Send test, Last events, Replace URL, Delete (with a confirm);
- error: the API's message and a Retry button.

"New feed" opens `FeedForm` with the destination fixed to this channel.
After create or Replace URL, `FeedSecretDialog` shows the URL (and the secret, if any) once, says it will not be shown again, and offers snippets for:
Tekton (`kubectl patch configmap config-events -n tekton-pipelines --type merge -p '{"data":{"sink":"<url>"}}'`),
Harbor (Project, Webhooks, New webhook, Notify type HTTP, Payload format CloudEvents, Endpoint URL, and Auth Header with the secret when the feed asks for a header),
`teamup-notify` (`TEAMUP_NOTIFY_URL='<url>' teamup-notify deploy.done --project billing-api --version 1.4.2 --from 1.4.1`, and where to get it: `<BaseURL>/teamup-notify`),
and `curl` with the simple JSON.

"Send test" posts and shows a toast "Test event sent"; the card appears in the channel within seconds.
"Last events" opens `FeedEvents`: newest first, each with time, event name, project, title, state badge (Delivered, Waiting, Not posted (skipped), Failed) and `lastError` when there is one; it refreshes every 5 seconds while open.

`FeedForm` events: a choice of "Everything" or "Choose", and under Choose the catalogue's groups with a checkbox per event and "Other events"; defaults from the catalogue.
Verification: None (the URL is the secret), A header (name, default `Authorization`), or A signature (HMAC-SHA256 of the body in `X-TeamUp-Signature: sha256=<hex>`).

### 6.6 The Feeds tab in Admin

In `AdminPage.tsx`, a tab "Feeds" when `can(user, PERMS.channelsAll)`.
It lists every feed of the organization with its destination ("#devteam", "Asha", "Team Platform"), and "New feed" with the destination chosen from a channel, a person or a team; the rest is the same components as section 6.5.

## 7. `teamup-notify` and deploys

### 7.1 The command

Path: `scripts/teamup-notify`, executable, `#!/bin/sh`, POSIX sh only (dash, busybox ash), needing nothing but `curl`, plus `openssl` only when signing.
`scripts/embed.go` (package `scripts`) exposes it to the binary:

```go
package scripts

import _ "embed"

// TeamupNotify is scripts/teamup-notify, which the server hands out at /teamup-notify.
//
//go:embed teamup-notify
var TeamupNotify []byte
```

Usage:

```
teamup-notify EVENT [options]

  --project NAME        project the event is about        (TEAMUP_NOTIFY_PROJECT)
  --status STATUS       success, failure, running, ...; default from the event
  --version V           version deployed or built
  --from V              the version before (sent as "previous")
  --env NAME            environment, such as production   (TEAMUP_NOTIFY_ENVIRONMENT)
  --server NAME         which server                      (default: hostname)
  --title TEXT          headline; default from the event
  --text TEXT           details, plain text
  --link URL            a link to open (sent as "url")
  --commit SHA          commit
  --branch NAME         branch
  --duration SECONDS    how long it took
  --id ID               delivery id; default a new random one per call
  --feed-url URL        the feed's URL                    (TEAMUP_NOTIFY_URL)
  --secret KEY          sign the body (HMAC-SHA256)       (TEAMUP_NOTIFY_SECRET)
  --header 'Name: v'    send a header the feed requires   (TEAMUP_NOTIFY_HEADER)
  --timeout SECONDS     per attempt, default 10
  --dry-run             print the JSON and send nothing
  --quiet               print nothing on success
  -h, --help
```

Example: `teamup-notify rollback.done --project billing-api --version 1.4.1 --from 1.4.2`.

Configuration, highest first: flags, environment variables, then the first config file that exists of `$TEAMUP_NOTIFY_CONFIG`, `/etc/teamup-notify.env`, `$HOME/.config/teamup-notify.env`.
A config file is `KEY=VALUE` lines for `TEAMUP_NOTIFY_URL`, `TEAMUP_NOTIFY_SECRET`, `TEAMUP_NOTIFY_HEADER`, `TEAMUP_NOTIFY_PROJECT`, `TEAMUP_NOTIFY_ENVIRONMENT`; it is parsed, never sourced, and other keys are ignored.

Behaviour:

- Builds the simple JSON of section 4.2 with only the fields given, escaping `\`, `"`, tab and newline, and dropping other control characters.
  `occurredAt` is now in UTC.
- Sends it with `curl -sS -K -`, the URL and any header written to curl's config on standard input, so neither the token nor a header value is in any process's arguments; the body comes from a `mktemp` file removed on exit.
- Signs with `openssl dgst -sha256 -hmac` when a secret is set and sends `X-TeamUp-Signature: sha256=<hex>`; a secret without `openssl` installed is exit 2.
- Retries up to 3 attempts in all, waiting 2 and then 5 seconds, on no answer, a 5xx or a 429 (then waiting `Retry-After` when it is at most 30 seconds); the same delivery id every time, so a retry never posts twice.

Exit codes:

| Code | Meaning |
| --- | --- |
| 0 | accepted (202), or already had it (200 duplicate) |
| 2 | usage: unknown option, no event, bad event name, secret without openssl |
| 3 | not configured: no feed URL |
| 4 | refused: 4xx other than 429 (wrong URL 404, signature 401, bad payload 400, too large 413) |
| 5 | could not deliver: no answer, 5xx or 429 after the retries |

Errors go to standard error with what to do ("the feed's URL was refused (404): it was replaced or deleted; copy it again from the Feeds tab").

### 7.2 `scripts/deploy.sh`

Settings in `.deploy.env` (and in `.deploy.env.example`, commented):

| Setting | Meaning |
| --- | --- |
| `TEAMUP_DEPLOY_NOTIFY_URL` | the feed's URL; unset, deploys report nothing |
| `TEAMUP_DEPLOY_NOTIFY_SECRET` | the feed's signing key, when it asks for a signature |
| `TEAMUP_DEPLOY_NOTIFY_PROJECT` | default `teamup` |
| `TEAMUP_DEPLOY_NOTIFY_ENVIRONMENT` | default `production` |

What it reports, and from where:

| Event | When | Sent by |
| --- | --- | --- |
| `deploy.booked` | a deploy asked for outside the window is booked; text "Booked for 20:00 Asia/Kolkata", and "a rollback to <tag>" when it is one | the laptop, after the booking succeeded |
| `deploy.done` | the server side ended with 0 and the commit is the latest `main`; or it ended with 5 and the site answers (the text says it was slow to start) | the server side; after a slow start the laptop, or the server side itself for a booked deploy |
| `rollback.done` | the same, when `--ref` deployed an earlier commit of `main` than the latest | the server side |
| `deploy.failed` | the server side ended with anything but 0 and 5; or the site check failed after a 5 or after a 0 | the server side; the laptop for the site check (the server side for a booked deploy's) |

Nothing is posted while it waits for calls to end, and nothing for `--check`.

How:

- The laptop reads the server's current `TEAMUP_VERSION` with the `TEAMUP_IMAGE` and `TEAMUP_DOMAIN` it already reads; that is `--from`.
  `ROLLBACK=1` when the commit is not `origin/main`'s tip, which it already detects.
- When `TEAMUP_DEPLOY_NOTIFY_URL` is set, the laptop copies its own `scripts/teamup-notify` to `$HOME/.teamup-deploy-notify.d/teamup-notify` on the server (the directory mode 700 and owned by the deploy user, a symlink there removed, never followed; never `/tmp`, see the owner's security finding of 25 December 2026) and writes `$HOME/.teamup-deploy-notify.env` there (mode 600, through ssh's standard input, never in a command line) with `TEAMUP_NOTIFY_URL`, `TEAMUP_NOTIFY_SECRET`, `TEAMUP_NOTIFY_PROJECT`, `TEAMUP_NOTIFY_ENVIRONMENT`.
  When it is not set, it removes that file, so an old URL never reports a later deploy.
  The laptop's copy is used, not the deployed commit's, so a rollback to a commit older than `teamup-notify` still reports.
- The server-side script takes two more arguments, `ROLLBACK` (11) and `PREVIOUS` (12), and keeps a `FAIL_REASON` that each `exit` sets first: 3 "could not tell whether anybody is in a call", 4 "people were still in calls after <n> minutes; nothing was changed", 5 "the new version did not become healthy".
- A new exit 5: after the healthy wait, a server that is not healthy now ends with 5 instead of 0, and says so.
  It does not post `deploy.failed` by itself for it (owner's decision of 25 December 2026, section 11 point 6): the site check decides.
  The laptop no longer dies on a server exit of 5: it runs its site check anyway, and when the site answers it reports `deploy.done` (`rollback.done` for a rollback) with the note that it was slow to start and exits 0; when the check fails it reports `deploy.failed` with the reason (the version did not become healthy and the site did not answer) and exits non-zero.
  Any other non-zero server exit still ends the laptop's run at once, as before.
  A booked deploy (the server's timer, no laptop) is told so by a fourteenth argument `BOOKED` (1) and does the equivalent check itself in its trap: it curls `/healthz` through the configured domain (`TEAMUP_DOMAIN` in `.env`), or `https://localhost` when there is none, and reports done or failed from that; its exit code stays 5.
- Its `EXIT` trap writes `/tmp/teamup-deploy.done` first, as now, and then, when `$HOME/.teamup-deploy-notify.d/teamup-notify` (overridable for tests with `TEAMUP_DEPLOY_NOTIFY_BIN`) and `$HOME/.teamup-deploy-notify.env` exist, and the command and its directory are owned by the deploy user, are not symlinks and are not group- or world-writable, runs
  `TEAMUP_NOTIFY_CONFIG="$HOME/.teamup-deploy-notify.env" "$HOME/.teamup-deploy-notify.d/teamup-notify" <event> --version "$TAG" --from "$PREVIOUS" --server "$(hostname)" --commit "$COMMIT" --duration <seconds since the script started> --text "<FAIL_REASON or the subject line>" --id "teamup-deploy-$TAG-<event>-<start epoch>" --quiet || true`.
  The trap's exit code stays the deploy's.
- The laptop's `deploy.booked` and site-check `deploy.failed` use the same command with `--feed-url` and `--secret` from `.deploy.env`, each followed by `|| true`, with a `--timeout 10`.
- Notifying never fails or slows a deploy by more than the timeouts: every call ends in `|| true`.

### 7.3 nginx

`nginx.conf` gains a location for the hook so the token is not written to nginx's access log:

```nginx
# Feed events from Tekton, Harbor and deploy scripts. The path carries the
# feed's secret token, so it is logged without it.
location ^~ /api/hooks/ {
    access_log /var/log/nginx/access.log hooks;
    limit_req zone=api burst=2000 nodelay;
    client_max_body_size 2m;
    proxy_set_header X-Request-ID $request_id;
    proxy_pass http://teamup_backend;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

with, beside `noquery`, a `log_format hooks` identical to it but logging the literal path `/api/hooks/:token` instead of `$request_path`.
The 2 MiB body limit is nginx's default already and matches the application's; it is written out so the two are seen together.

### 7.4 `/teamup-notify` (integration step)

After the three branches are merged, the coordinator adds to `cmd/teamup/main.go`:
`router.GET("/teamup-notify", ...)` serving `scripts.TeamupNotify` as `text/x-shellscript; charset=utf-8` with `Content-Disposition: attachment; filename=teamup-notify`, no session needed, and `/teamup-notify` added to the SPA fallback's exclusions if it would otherwise shadow it.
So a VM gets it with `curl -fsSL https://teamup.example.com/teamup-notify -o /usr/local/bin/teamup-notify && chmod +x /usr/local/bin/teamup-notify`.
It is not in the backend builder's scope because `scripts/teamup-notify` does not exist in the backend worktree.

## 8. Test plan

All Go tests that touch the database use `testsupport.DB(t)`, `SeedOrg`, `SeedUser`, `SeedChannel` and `SeedTeam`, as the existing packages do.
A builder's change passes `make check` (or its part of it) before it is handed back.

### 8.1 Backend

`internal/feeds`:

- `read_test.go`, table-driven over `testdata/`:
  `tekton-pipelinerun-successful.json`, `tekton-pipelinerun-failed.json`, `tekton-pipelinerun-cancelled.json`, `tekton-taskrun-failed.json` (binary mode: each file is `{"headers": {...}, "body": {...}}`),
  `harbor-artifact-pushed.json`, `harbor-scan-completed.json`, `harbor-scan-failed.json`, `harbor-replication.json` (structured mode, same wrapper),
  `simple-deploy-done.json`, `simple-rollback-done.json`, `generic-cloudevent.json`, `unknown-event.json`;
  each asserts the exact card (event, status, alert, kind, title, project, version, and the tool's own block) and delivery id.
- `read_test.go`, refusals: no event, a batch, invalid JSON, a CloudEvent with no type; control characters dropped, lengths cut, a `javascript:` URL dropped.
- `card_test.go`: status synonyms, default status by suffix, alert rule, titles, summary, change key, choosing (`*`, names, `other`, `test`).
- `token_test.go`: shape, hash lookup, hint; header check; HMAC check with both header names; constant-time comparisons used.
- `receive_test.go` (DB): a good event is queued (202); the same delivery id twice is one row and answers duplicate; a wrong token, a replaced token (old refused, new accepted) and a malformed token are 404; missing or wrong header or signature 401; over 2 MiB 413; the feed's own limit 429 with `Retry-After`; an event not chosen is skipped.
- `worker_test.go` (DB, with a fake `Chat` and with the real `chat.Service`):
  a channel event posts one bot message with the card; a person's event creates their feed conversation once and posts there; a team's event posts once to each active member and skips a deactivated one;
  a delivery that fails after posting to half a team, retried, posts to the other half only;
  backoff times and the give-up after 8 attempts; an archived channel fails at once with its reason;
  two workers claiming at once never deliver one event twice;
  the 30-day sweep.
- `feeds_test.go` (DB): the permission rule for each destination (organization admin, channel owner, channel admin, plain member refused with 404, another organization's feed 404); validation; secrets returned once and never in `Get` or `List`; audit rows for create, update, token replacement and delete, with no secret in them; delete archives the feed conversations.
- `routes_test.go`: every route's request and response JSON against the shapes of section 3.2 field by field.

`internal/chat`:

- `bot_test.go` (DB): `PostBotMessage` stores `user_id NULL`, `kind 'bot'`, sender, card; posting the same id twice gives one row and one broadcast; an alert notifies members except those with `notify_level 'none'`, and a non-alert notifies nobody and pushes nothing; mentions in a bot message notify nobody; a bot message in an announcement channel does not notify the organization;
  timeline, thread, search and history-days reads return bot messages with `bot` and `card`; unread counts and read counts include them;
  a bot message cannot be edited, and a channel admin can delete it after three minutes;
  a `feed` channel refuses posting, adding and removing members; its name does not block a channel of the same name; `OpenFeedInbox` twice at once makes one conversation.
- The database constraint: a `user` message with no author and a `bot` message with an author are both refused.

`cmd/teamup`:

- `feeds_route_test.go` in the real binary (as `webhook_route_test.go` does): `/api/hooks/:token` needs no session and `/api/feeds` does; the rate limit rules name real routes (start-up already checks).

### 8.2 Web (Vitest)

- `cardView.test.ts`: tone for every status, rollback violet, rollback failure red; the rows for each kind from the backend's fixture cards (copied into the test as literals); unknown kind and unknown `v` render as plain; durations ("45s", "2m 10s", "1h 3m"); short commit; scan counts in severity order.
- `eventChoice.test.ts`: `['*']` to all checked and back; defaults; "Other events"; never an empty list.
- Component tests where the repo already has them (Testing Library): the Feeds tab's empty, list and error states; the secret dialog shows the URL and says it will not be shown again; a bot message renders a card, not Markdown, and has no edit action.

### 8.3 Scripts

- `scripts/teamup_notify_test.go` (no database; an `httptest` server):
  the JSON for each flag; escaping of quotes, backslashes, tabs and newlines; the delivery id is the same on every retry; retries on 503 and 429 then exit 5; 404 exit 4; no URL exit 3; bad option exit 2; `--dry-run` sends nothing; the config file is parsed, and a line such as `$(touch /tmp/x)` is not run; the signature matches `HMAC-SHA256`; the URL and header value never appear in the arguments of the `curl` process (a fake `curl` first on `PATH` that records its arguments and then runs the real one); it runs under `dash` when `dash` is installed.
- `scripts/deploy_notify_test.go`:
  the server-side part, cut from `deploy.sh` between `<<'REMOTE_SCRIPT'` and `REMOTE_SCRIPT`, run with a fake `sudo` first on `PATH` that answers its `docker` commands, against an `httptest` server:
  success reports `deploy.done`, a rollback reports `rollback.done` with `--from`, people still in calls reports `deploy.failed` with that reason and posts nothing while waiting, not healthy exits 5 and posts nothing by itself, a booked deploy that is not healthy checks the site itself and reports `deploy.done` or `deploy.failed`, a report command that is a symlink (or in a symlinked directory) is not run, and a feed that answers 500 or does not answer leaves the deploy's exit code as it was;
  the laptop part with a fake `ssh` and `scp` first on `PATH` and a temporary git repository as `origin`: outside the window it reports `deploy.booked` once; `--check` reports nothing; without `TEAMUP_DEPLOY_NOTIFY_URL` it reports nothing and removes the server's notify file.
- `nginx -t` on the changed `nginx.conf` where nginx is installed (the existing compose test, if it already validates nginx, covers this).

### 8.4 Playwright (written by the coordinator after the merge)

File: `web/e2e/meetings.y-feeds.spec.ts`, with helpers in `web/e2e/support/feeds.ts`.
It runs against the real stack (`web/e2e/run-meetings.sh`), creates feeds through the API as the owner, and posts to `/api/hooks/<token>` with Node's `fetch`, reading payloads from `internal/feeds/testdata/`.

Cases:

1. A Tekton CloudEvent: `tekton-pipelinerun-failed.json` in binary mode appears in `#devteam` as a build card with status failure, the pipeline name and the project; a channel member gets a `feed.alert` notification.
2. A Harbor push: `harbor-artifact-pushed.json` in structured mode appears as an image card with `repository:tag`; nobody is notified.
3. A `teamup-notify` call: `scripts/teamup-notify deploy.done --project billing-api --version 1.4.2 --from 1.4.1` run with `TEAMUP_NOTIFY_URL` set appears as a deploy card "1.4.1 to 1.4.2"; it exits 0; nobody is notified.
4. A failed deploy notifying: `teamup-notify deploy.failed ...` and `teamup-notify rollback.done ...` each give a channel member a notification in the bell; a member who set the channel's notifications to none gets none.
5. A bad token refused: a made-up token, and the old token after Replace URL, are 404 and post nothing; the new URL works.
6. A repeated delivery posting once: the same CloudEvent (same source and id) sent three times leaves one card in the channel, and the second and third answers say duplicate.
7. The Feeds tab, through the UI as a channel admin: create a feed, copy its URL from the dialog, Send test shows the test card in the channel, Last events lists it as Delivered; a plain member does not see the tab.
8. A feed to a person: an event reaches that person's own feed conversation, where the composer is replaced by its note.

Screenshots of the card kinds in light and dark, desktop and phone, go in `.scratch/feeds/screens/` for review.

## 9. File ownership

No file is edited by two builders.
A builder who needs a change in a file they do not own asks the coordinator.

| File | Backend | Web | Scripts |
| --- | --- | --- | --- |
| `migrations/0074_feeds.up.sql`, `.down.sql` | creates | | |
| `internal/feeds/**` (code, tests, `testdata/`) | creates | | |
| `internal/chat/bot.go`, `internal/chat/bot_test.go` | creates | | |
| `internal/chat/chat.go`, `history_days.go`, `forward.go`, `routes.go` | edits | | |
| `pkg/protocol/messages.go` | edits | | |
| `cmd/teamup/main.go`, `cmd/teamup/limits.go` | edits | | |
| `cmd/teamup/feeds_route_test.go` | creates | | |
| `web/src/features/feeds/**` | | creates | |
| `web/src/features/chat/ChatPage.tsx`, `ChannelSettingsDialog.tsx` | | edits | |
| `web/src/features/admin/AdminPage.tsx` | | edits | |
| any other file under `web/src/` the web work needs | | edits | |
| `scripts/teamup-notify`, `scripts/embed.go` | | | creates |
| `scripts/teamup_notify_test.go`, `scripts/deploy_notify_test.go` | | | creates |
| `scripts/deploy.sh` | | | edits |
| `.deploy.env.example` | | | edits |
| `nginx.conf` | | | edits |
| `docs/BUILD-AND-DEPLOY.md` | | | edits |

After the merge, the coordinator alone edits `cmd/teamup/main.go` for `/teamup-notify` (section 7.4) and creates `web/e2e/meetings.y-feeds.spec.ts` and `web/e2e/support/feeds.ts`.

The web builder codes against sections 3.2, 5.1 and 5.4 only, and may stub `feedsApi` in tests; it does not run the backend branch.
The scripts builder codes against section 3.1's responses and may test `teamup-notify` against its own `httptest` server; it does not need the backend branch.

## 10. How later stages fit

- Stage 2 (GitHub and Bitbucket into feeds): `feeds.source` already allows `github` and `bitbucket`; stage 2 adds a `connection_id` column, and `internal/integrations` calls `feeds.Service.Enqueue` with a card it builds, reusing the queue, idempotency, choosing and delivery unchanged.
  New card kinds (`pull`) and Tekton's richer card are additions the web already falls back from (unknown kind renders plain).
- Stage 3 (one thread per change): every card already carries `changeKey`, and `chat.BotPost.ReplyTo` already exists; stage 3 adds the lookup of a conversation's thread root by change key and a `chat.UpdateBotCard` for the root's status badge.
- Stage 4 (filters and personal feeds): filters are a new `feeds.filters JSONB` column read where choosing happens (section 4.6); personal feeds reuse `feed_inboxes` and the person destination.

## 11. Owner's answers (24 December 2026)

The owner confirmed every assumption this design makes:

1. A High or Critical scan result is an amber warning in the channel and notifies nobody; only a scan that failed to run notifies phones.
2. A feed to a person gives each person one read-only conversation per feed, named after it; a team feed gives every member theirs.
3. The same rule everywhere: only failures and rollbacks notify phones, to people and teams as to channels; other events raise the unread badge only.
4. A deploy that gives up because people stayed in calls posts `deploy.failed` with that reason, and notifies.
5. Channel admins and organization admins may delete a bot message at any time; people's own messages keep the three-minute window.
6. A new version that is not reported healthy within the server side's wait (a 5, "slow to start") is not called failed by the server side.
   The laptop runs its normal site check anyway: if the site answers, `deploy.done` (or `rollback.done`) with a note that it was slow to start, exit 0; if not, `deploy.failed` with the reason, exit non-zero.
   A booked deploy, which has no laptop, makes the same check from the server before deciding.
   (Owner, 25 December 2026.)
