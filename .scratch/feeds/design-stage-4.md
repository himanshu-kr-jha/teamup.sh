# Feeds stage 4: filters and personal feeds

Status: settled for building (25 December 2026).
Builds on [design.md](design.md) (section 4.6 choosing, section 10 how later stages fit).
Migration number 0076.

## 1. Migration `0076_feed_filters.up.sql`

```sql
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS filters JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS personal BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE feeds ADD CONSTRAINT feeds_personal_check
    CHECK (NOT personal OR (destination_type = 'person' AND user_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS idx_feeds_personal ON feeds(user_id) WHERE personal;
```

The down file drops the index, the constraint and both columns.

## 2. Filters

Stored as `feeds.filters`, shown and sent as JSON:

```json
{ "failuresOnly": true, "environments": ["production"], "branches": ["main", "release/*"], "projects": ["billing-api"] }
```

Rules, applied in `Enqueue` right after `Chooses` (a test event bypasses both):

- Every filter that is set must pass (and); inside a list any entry may match (or).
- `failuresOnly`: the card's status is `failure`, or it is an alert (`card.Alert`, which covers rollbacks).
- `environments`, `projects`: equal ignoring case.
- `branches`: glob, case-sensitive; `*` matches any run of characters including `/`, `?` one character.
  A card passes when its own branch, or its pull request's source (`code.head`) or target (`code.base`) branch, matches.
  So a feed filtered to `main` keeps the pull requests going into `main`, their reviews and their checks, whose card's own branch is the source branch (or, for a GitLab merge request pipeline, a ref such as `refs/merge-requests/3/head`).
- A card with no value for a filtered field (no branch, no environment, no project) does not pass that filter.
- A card that does not pass is stored as `skipped`, like an event the feed does not choose.
- `project` is read from the card, which already takes the feed's own project when the payload names none.

Validation on create and update (`Filters.Normalise`): at most 20 entries per list, each 1 to 120 characters, one line, trimmed, duplicates dropped (environments and projects compared ignoring case).
Error is a field error on `filters`.
An update with `filters` absent leaves them; `{}` clears them.

Functions in `internal/feeds/filters.go`: `type Filters`, `(Filters).Empty`, `(Filters).Allows(Card) bool`, `cleanFilters(Filters) (Filters, string)`, `globMatch(pattern, s string) bool`.

## 3. Personal feeds

A feed whose destination is the person who makes it.

- `POST /api/feeds` with destination `{type: "person", id: <own id>}` from anyone signed in makes a personal feed (`personal = true`).
  Nobody else may send to a person unless an organization admin.
  A feed an org admin makes for somebody else is not personal (`personal = false`), but it is still theirs to manage.
- The person a feed to a person is for may see, edit (name, events, filters), test, replace the URL of and delete it (`mayManage`), whoever made it; the admin who made it and other org admins keep their rights.
- `GET /api/feeds?mine=true` lists every feed whose destination is the actor as a person (any signed-in person): the ones they made for themselves and the ones an admin made for them.
  Without `mine` and without `channelId` the list stays org admins only.
- At most 10 personal feeds per person.
  Only feeds the person made for themselves count; a feed an admin made for them does not, since they did not create it.
  The count is taken in the insert's transaction under `pg_advisory_xact_lock('feeds-personal:' || <person>)`, so creates at once cannot pass it together.
- A personal GitHub or Bitbucket feed of a person who is not an organization admin reads one repository, and one they can see: a public repository, or one of a TeamUp project they hold live access to (`project_access_grants`, not revoked).
  Every repository, or a private repository they cannot reach, is refused (403).
  `GET /api/feed-repositories` without `channelId` answers anybody: an organization admin gets every repository and `every: true`; anybody else the repositories they can see and `every: false`, and the form then offers no "Every repository".
  With no such repository the form says so and that access is asked for in Projects.
- That access is checked again on every delivery, not only when the feed is made (section 5, answer 8).
  The worker reads it with the feed it loads for the event, as the column `noAccess`, so it costs no extra query, and an event queued before access was taken away is caught too.
  The check holds for every GitHub or Bitbucket feed whose destination is a person who holds no role with `*` or `channels.all` (what `Actor.OrgAdmin` reads): the member's own feed, and a feed an admin made for them, which they manage (section 5, answer 10).
  It reads the destination person's access: the repository must be public, or private with a live grant to its project; a feed of every repository never passes it.
  An event that fails it is stored as `skipped` with the reason "You no longer have access to this repository; nothing is posted.", is not posted and alerts nobody.
  The feed JSON's `noAccess` is then true, and the feed's row in My feeds says the same sentence.
  When access returns the next event is delivered again; nothing is changed on the feed.
  Organization admins' own feeds (and any feed to an admin) and channel feeds are not checked.
- The feed JSON gets `filters` and `personal`.
- Alerts follow the same rule as ever: only `card.Alert` events notify, here the one person.
- Deactivating the person makes deliveries fail permanently as for any person feed (stage 1).

## 4. Web

- `types.ts`: `FeedFilters`, `Feed.filters`, `Feed.personal`, requests carry `filters`.
- `api.ts`: `list` gets a `mine` option.
- `filters.ts` (+ test): `filterSummary(filters)` gives "Only failures, only production, branches main and release/*", `emptyFilters`, `parseList`, `isFiltered`.
- `FeedForm`: a "Only some events" section: a failures checkbox and three comma separated fields.
  A `personal` prop fixes the destination to the person and hides the picker.
- `FeedManager`: shows the summary under the event count; `personal` prop lists `mine` and makes personal feeds.
- `MyFeeds.tsx`: a card in Settings, Profile tab ("My feeds").

## 5. Owner's answers (25 December 2026)

1. A branch, environment or project filter drops an event that does not name that field ("production only" drops an event that names no environment).
   This is as built.
2. "Failures only" lets alerts through too, so a rollback passes.
   This stands as built.
3. Branch globs: `*` crosses `/`, so `release/*` matches `release/1.2/hotfix`.
   This stands as built.
4. CHANGED: when an org admin makes a feed whose destination is another person, that person may manage it (edit, change filters and events, replace its token, delete), exactly as if it were their own personal feed.
   The admin who made it and other org admins keep their rights too.
   It appears in that person's "My feeds" and in `GET /api/feeds?mine=true`.
   It does not count toward their cap of ten personal feeds, because they did not create it.
5. Ten personal feeds per person.
   This stands as built.
6. Personal feeds are listed in Settings, Profile; there is no separate page.
   This stands as built.

7. A member's own GitHub or Bitbucket feed follows exactly one repository they can see: a public one, or one of a project they hold access to in TeamUp.
   Only an organization admin's own feed may read every repository, or a private repository without access.
   This stands as built.
8. CHANGED: that access is checked on every delivery, not only when the feed is made.
   When the person can no longer see the repository (their project access was revoked, or the repository became private without access), the event is skipped with a clear reason, never posted and never alerted, and the feed shows "You no longer have access to this repository; nothing is posted." in My feeds.
   It resumes by itself when access returns.
   Organization admins' feeds and channel feeds are unaffected (section 3).
9. A branch filter matches a pull request's source and target branches too, not only the card's own branch.
   This stands as built.
10. CHANGED: a GitHub or Bitbucket feed an admin made for a member, which that member manages, is checked the same way on every delivery, against the member's access.
   When the member cannot see the repository its events are skipped with the same reason and My feeds shows the same warning; it resumes when access returns.
   Organization admins' own feeds and channel feeds stay unaffected.
