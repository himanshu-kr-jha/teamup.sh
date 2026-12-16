# Product gaps, December batch

Status: ready-for-agent
Date: 2026-12-13
Resolves the remaining parts of:

- `.scratch/v1-gaps/issues/11-message-search.md` (section 1)
- `.scratch/v1-gaps/issues/01-dialog-and-error-feedback.md` and `.scratch/v1-gaps/issues/02-create-channel-from-the-ui.md` (section 2)
- `.scratch/feature-services/issues/09-call-history-and-detail.md` (section 3)
- `.scratch/feature-services/issues/03-organization-profile-and-config.md` and `.scratch/v1-gaps/issues/06-members-roles-and-teams-admin.md` (section 4)
- `.scratch/v1-gaps/issues/12-presence-indicators.md` (section 5)
- `.scratch/calendar-and-meetings/issues/59-smart-call-names.md` (section 6)
- `.scratch/feature-services/issues/02-file-access-control.md` (section 7)
- `.scratch/v1-gaps/issues/13-remove-controls-for-features-not-in-v1.md` (section 8)

## Context

An audit on 2026-12-13 left a `2026-12-13, audit:` comment on each ticket above, saying what is built and what is still missing, with file and line references.
Everything below builds on what those comments describe; this section only repeats what the design depends on.

- Message search is `GET /api/search/messages` (`internal/chat/routes.go` `SearchMessages`, `internal/chat/chat.go` `SearchMessages` and `searchMessagesSQL`).
  It takes `q`, `channelId`, `userId`, `limit` (default 25, at most 100) and `offset` (at most `maxSearchOffset` = 10,000), and returns `{results: [...]}` with no way to tell whether more exist.
  It matches replies as well as top-level messages, but `SearchResult` does not say which a hit is.
  The web client already declares `dateFrom` and `dateTo` on `messagesApi.search` (`web/src/shared/api/client.ts`), which the server ignores.
- The header box is `web/src/features/search/SearchBox.tsx`.
  A message hit navigates to `/chat/:channelId` (line 204) and a failed request shows nothing.
- Chat history loads a day at a time: `GET /channels/:id/messages?unit=day&tz=...&before=...&beforeId=...` (`internal/chat/history_days.go` `GetMessagesForDay`, at most `MaxDayMessages` = 300 per read), with a `(created_at, id)` cursor, top-level messages only (`reply_to IS NULL`).
  There is no way to read forward from a point.
  `ChatPage.tsx` keeps the newest day in the query cache (`['messages', channelId]`) and older days in local state (`older`), merged by `mergeOlder` (`web/src/features/chat/history.ts`).
  A thread opens beside the conversation from `openThreadId`, reads `GET /messages/:id/thread` (which works from any message in the thread), and scrolls to its newest reply.
- Errors reach the browser as `{"error": "..."}` through `internal/httpx/respond.go` `Error`, using `pkg/errors` codes (`CodeValidation` and `CodeBadRequest` are 400, `CodeConflict` is 409).
  Binding failures are written raw (`c.JSON(400, gin.H{"error": err.Error()})`), so a missing field reads "Key: 'Title' Error:Field validation for 'Title' failed on the 'required' tag".
  `apiFieldErrors` in `web/src/shared/api/errors.ts` reads a `fields` object nobody sends, and `FormDialog` (`web/src/shared/components/FormDialog.tsx`) has one form-level error slot.
- Channel names are `VARCHAR(255)` with no uniqueness; teams (`teams_org_id_name_live`) and roles (`UNIQUE (org_id, name)`) are already unique per organization and answer 409.
- The Calls page (`web/src/features/calls/CallsPage.tsx`) queries `['calls', {search, status}]` with the app default `staleTime` of 5 minutes (`web/src/shared/api/queryClient.ts`), has no socket listener, and never renders `createdByName`.
  `call.ended` is sent to the call's participants and the people it rang (`internal/calls/calls.go` around line 615); the Calendar page already refreshes on it (`CalendarPage.tsx:179`).
  `ActiveCallProvider.tsx` `leave` (around lines 446-462) navigates to `/calls` without touching the cache.
- `PATCH /api/org` takes `name`, `logoUrl` and `settings`, gated on `org.settings`, and does not validate the name; `orgApi.update` is never called.
  Every organization has a `subdomain` (`NOT NULL`, set by the setup wizard, `hostname_rfc1123`), which no screen shows and nothing routes on.
  The organization's name beside the logo comes from the branding query (`['branding']`, `web/src/features/branding/useBranding.ts`).
- `PATCH /api/teams/:id` takes a name; the service lets an administrator or the person who runs that team (`requireRunsTeam`) change it.
  The Teams tab in `web/src/features/admin/AdminPage.tsx` only sends `parentId` or `managerId`.
- `PresenceDot` (`web/src/features/presence/PresenceDot.tsx`) and `usePresence` (one roster query, refreshed from `presence.changed` frames) are used in chat and on the Organization page, not in `web/src/features/tasks`.
  The board card renders the assignee at `BoardView.tsx:686-689`; the task page at `TaskDetailPage.tsx:442-452`.
- A rename of a call (`internal/calls/names.go` `RenameCall`) is told to signed-in people over the WebSocket only (`announceRename`).
  Guests have no WebSocket, but they are in the LiveKit room, and the server already sends data packets into rooms with `media.SendData` for the meeting chat (`teamup.meeting-chat`) and notes (`teamup.meeting-notes`), which the guest page listens to.
  `GuestJoinPage.tsx:63` stops refetching the meeting once joined, and the bar shows `joined.title` (`:289`).
- File access refusals come from `validateAccess` and `validateObjectAccess` (`internal/files/files.go`), called from `GenerateUploadURL`, `GenerateDownloadURL`, `RecordAttachment` (`files.go:273, 391, 660`) and the multipart start and completion (`multipart.go:206, 295`).
  The service already has a component logger (`files.go` `SetLogger`), and the only trace of a refusal today is the generic access log line.
- `README.md` "Not built" (around line 163) and `docs/ARCHITECTURE.md` "Not built at all" (around line 401) list compliance export, but not two-factor authentication or self-service account deletion.
- Theme colours are tokens in `web/src/index.css`, dark mode is the `dark` class, and the Playwright fixture opens a person with `as(person, { phone: 'android', theme: 'dark', width: 375, height: 812 })`.
  `web/e2e/support/meetings.ts` has `sql()` for seeding backdated rows and `apiAs()` for API calls.

## Owner request

The owner asked, on 2026-12-13, to close these gaps found by the audit:

1. Message search: a result opens the message itself, scrolled to and highlighted, loading older history around it if needed, including in a thread; plus filters (date, channel, person), paging and an error state.
2. Forms: per-field validation errors, decided once on the server and applied to the main forms; creating a channel rejects a duplicate, too long or missing name with a clear message next to the field.
3. Calls list: a channel filter, who started each call, and the list refreshes when a call ends.
4. Rename the organization from the UI and show its subdomain; rename a team from the UI.
5. A presence dot on task assignees, on the board and the task page.
6. A guest already in a call sees a rename of the call.
7. Refused file URL requests are logged with user, organization and key.
8. Two-factor authentication and account deletion written down as deferred (documentation only).

Task visibility and sorting, call recording and backend hardening are covered by other work and are not in this spec.

## How to read the criteria

Each criterion names the test that proves it.
A Go test name is a new test unless it already appears in the Context or the audit comment; it lives in the package named beside it.
A Playwright test lives in the named spec under `web/e2e/`, and runs through `make check` like the others.
"Phone" means the Android fixture at 375 by 812 pixels; "dark" means `theme: 'dark'`.
Every UI criterion that names phone or dark also saves a screenshot under the spec's screenshot folder, and the screenshots are looked at before the PR, the same way `meetings.y-callnames.spec.ts` does.

## 1. Message search opens the message

### Design

**Server, search.**
`SearchResult` gains `threadRootId` (the root's id when the hit is a reply, absent otherwise).
`GET /search/messages` also takes `dateFrom` and `dateTo`, each an RFC 3339 instant; the client turns the reader's chosen calendar days into instants in the reader's time zone (start of `dateFrom`'s day, end of `dateTo`'s day), so the server never guesses a zone.
A malformed date, or `dateFrom` after `dateTo`, is a 400 in the shape of section 2, with the field named.
The response becomes `{results, hasMore}`: the query reads `limit + 1` rows and reports whether the extra one existed.
Paging stays offset based, inside the existing 10,000 cap; past the cap `hasMore` is false.

**Server, history around a message.**
`GET /channels/:id/messages?unit=day&around=<messageId>&tz=...` returns the day, in the reader's zone, that holds the message, or the message's thread root when the message is a reply, with `hasMore` (older days exist) and `hasNewer` (newer days exist).
A day busier than `MaxDayMessages` is read as a window of at most 300 messages that contains the target, so the target is never cut off.
`GET /channels/:id/messages?unit=day&after=<createdAt>&afterId=<id>&tz=...` returns the next day after that cursor that has anything in it, oldest first, with `hasNewer`.
Both go through the same `requireMembership` check as today, and a message that is not in that channel, is deleted, or belongs to another organization answers 404.

**Web, opening a hit.**
A hit navigates to `/chat/:channelId?message=<id>`, which also works as a link pasted or reloaded.
If the message, or its thread root, is already loaded, the page scrolls it to the middle of the list; otherwise it loads the `around` day in place of what is on screen and enters a "reading history" state.
In that state, scrolling up loads older days as today, scrolling down loads newer days with `after`, and a "Jump to the newest" button sits above the composer.
When a newer page meets the newest page already in the cache, or `hasNewer` is false, the two join and the state ends.
Messages arriving over the socket while reading history go to the newest page as today and do not move the reader; the "Jump to the newest" button shows a count of them.
The message found is highlighted with a tinted background and a left rule in the primary colour for about three seconds, then fades; it carries `data-found="true"` while highlighted and takes keyboard focus (`tabIndex={-1}`), so a screen reader announces it.
A reply opens its thread beside the conversation (on a phone, the thread view), scrolls the thread to that reply instead of the newest, and highlights it the same way; the root is highlighted in the conversation too.
A message that is gone (404) opens the conversation at its newest day with a toast "That message is no longer there."

**Web, the search page.**
The header box stays a quick look: up to 8 message hits and 6 files, each opening as above, and a last row "See all results for “...”" that opens `/search?q=...`.
Pressing Enter in the box opens the same page.
`/search` is a full page with the query box, three filters (Channel, from the conversations the reader can read; Person, from the organization's members, searchable like other people pickers; Date, a from and a to day), and the results.
The filters and the query live in the address (`q`, `channel`, `person`, `from`, `to`), so Back and a reload keep them.
Results show conversation, author, time, a snippet with the match highlighted, and "in a thread" on a reply.
"Show more results" appends the next 25 while `hasMore` is true; past the cap it says "Narrow your search to see older results."
An empty result says "Nothing matches “...”" and, when filters are set, offers "Clear filters".
A failed request, in the box or on the page, shows "Search is not working right now." with a "Try again" button, and the box shows the same line in place of results.
On a phone the filters fold behind a "Filters" button showing how many are set, and open as a sheet.

### Acceptance criteria

1. Given a reply in a thread matches the query, when the searcher searches, then the result carries `threadRootId` equal to the thread's root, and a top-level hit carries none.
   Proved by `TestSearchSaysWhichThreadAReplyIsIn` (`internal/chat/search_test.go`).
2. Given messages on three different days match, when the searcher passes `dateFrom` and `dateTo` around the middle day, then only that day's messages come back, the bounds are inclusive, and a message one millisecond outside either bound is left out.
   Proved by `TestSearchCanBeNarrowedToADateRange` (`internal/chat/search_test.go`).
3. Given a malformed `dateFrom`, or a `dateFrom` after `dateTo`, when the search is asked for, then it answers 400 with `fields.dateFrom` or `fields.dateTo` saying what is wrong.
   Proved by `TestSearchRefusesAnImpossibleDateRange` (`internal/chat/search_test.go`).
4. Given 30 matching messages, when the searcher asks for 25 and then for 25 from offset 25, then the first answer has 25 results and `hasMore: true`, the second has 5 and `hasMore: false`, and no message appears in both.
   Proved by extending `TestSearchIsPaged` (`internal/chat/search_test.go`).
5. Given a channel whose history spans 40 days and a message on the 30th day back, when the client asks for `around` that message, then it gets exactly that day, oldest first, with `hasMore` and `hasNewer` both true.
   Proved by `TestHistoryAroundAMessageIsItsDay` (`internal/chat/history_days_test.go`).
6. Given a day with 700 messages and a target as the 450th, when the client asks for `around` it, then the answer holds at most 300 messages, includes the target, and paging older and newer from its ends reaches every message of the day exactly once.
   Proved by `TestHistoryAroundAMessageOnABusyDayStillHoldsIt` (`internal/chat/history_days_test.go`).
7. Given the client holds a day, when it asks for `after` that day's newest message, then it gets the next day that has messages, skipping empty days, and `hasNewer` is false on the newest day.
   Proved by `TestHistoryReadsForwardADayAtATime` (`internal/chat/history_days_test.go`).
8. Given a reply, when the client asks for `around` it, then it gets the day holding the thread's root.
   Proved by `TestHistoryAroundAReplyIsItsRootsDay` (`internal/chat/history_days_test.go`).
9. Given a message in a private channel the caller is not in, in another organization, or deleted, when the caller asks for `around` it, then the answer is 404 and says nothing about the message.
   Proved by `TestHistoryAroundIsRefusedWhereTheMessageCannotBeRead` (`internal/chat/history_days_test.go`).
10. Given a message written 30 days ago (seeded with `sql()`) in the seeded channel, with newer messages on 10 later days, when Olivia searches a word only it holds and picks the hit, then the page opens `/chat/<channel>?message=<id>`, the message is in view with `data-found="true"` and focus, and no newer day had to be loaded first (asserted by counting `/messages` requests: one `around` read).
    Proved by `an old message opens where it was written, highlighted` (`web/e2e/meetings.y-msgsearch.spec.ts`).
11. Given that state, when Olivia scrolls down, then newer days load until the newest messages show and "Jump to the newest" disappears; and when she instead presses "Jump to the newest", then the newest message is in view.
    Proved by `reading history from a found message reaches the newest again` (`web/e2e/meetings.y-msgsearch.spec.ts`).
12. Given Pat posts in the channel while Olivia is reading history there, when the message arrives, then Olivia's view does not move and the "Jump to the newest" button shows 1.
    Proved by `a message arriving while reading history waits behind the button` (`web/e2e/meetings.y-msgsearch.spec.ts`).
13. Given a reply in a thread matches, when Olivia picks it, then the thread opens beside the conversation, the reply is scrolled into view and highlighted in the thread, and the root is highlighted in the conversation.
    Proved by `a reply found by search opens its thread at that reply` (`web/e2e/meetings.y-msgsearch.spec.ts`).
14. Given the same reply, when Olivia opens it on a phone in dark mode, then the thread view shows the reply highlighted, the highlight is visible against the dark background, and nothing scrolls sideways.
    Proved by `a found reply on a phone, dark` (`web/e2e/meetings.y-msgsearch.spec.ts`), with a screenshot.
15. Given a link `/chat/<channel>?message=<id>` to a message since deleted, when Olivia opens it, then the conversation opens at its newest day and a toast says "That message is no longer there."
    Proved by `a link to a deleted message opens the conversation and says so` (`web/e2e/meetings.y-msgsearch.spec.ts`).
16. Given hits across two channels, two authors and three days, when Olivia opens "See all results", sets Channel, then Person, then a date range, then each filter narrows the list, the address carries each filter, a reload keeps them, and "Clear filters" brings every hit back.
    Proved by `the search page narrows by channel, person and date, and keeps them in the address` (`web/e2e/meetings.y-msgsearch.spec.ts`).
17. Given 30 matching messages, when Olivia is on the search page, then 25 show, "Show more results" brings the other 5, and the button then disappears.
    Proved by `the search page pages through results` (`web/e2e/meetings.y-msgsearch.spec.ts`).
18. Given the search request fails (routed to answer 500), when Olivia types in the header box and when she opens the search page, then each says "Search is not working right now." with "Try again", and "Try again" shows results once the route is released.
    Proved by `a failed search says so and can be tried again` (`web/e2e/meetings.y-msgsearch.spec.ts`).
19. Given a phone in dark mode, when Olivia opens the search page and the filters sheet, then the filters, the result list and the highlighted snippets are readable, nothing overflows 375 pixels, and the "Filters" button shows the number set.
    Proved by `the search page on a phone, dark` (`web/e2e/meetings.y-msgsearch.spec.ts`), with screenshots of the list and the sheet.
20. Given the existing search guarantees, when the suite runs, then `TestSearchOnlyReturnsReadableChannels`, `TestSearchNeverCrossesOrganizations` and `TestSearchHighlightDoesNotEmitHTML` still pass with the new parameters set.
    Proved by those tests, each given one case with `dateFrom` and `dateTo`.

## 2. Field errors from the server, shown next to the field

### Design

**One error shape.**
Every 4xx answer keeps `error`, a sentence a person can read, and may add `fields`, an object from the request's JSON field name to a sentence about that field:

```json
{"error": "There is already a channel called “design”.", "fields": {"name": "There is already a channel called “design”."}}
```

With one field, `error` is that field's sentence; with several, `error` is "Some fields need attention." so an older client still shows something true.
A 5xx never carries `fields`.
Invalid input is 400; a name already taken is 409.

**Go side.**
`pkg/errors.AppError` gains `Fields map[string]string`, with constructors `apperrors.Field(code, field, message)` and `apperrors.Fields(code, map)`.
`httpx.Error` writes `fields` when the error carries them and the status is below 500.
A new `httpx.Bind(c, &req) bool` replaces the raw `ShouldBindJSON` failure: validator errors become `fields` keyed by the JSON tag, with plain sentences ("Give it a name.", "At most 80 characters.", "Choose one of: low, medium, high, urgent."), and malformed JSON becomes "That request could not be read." with no fields.
Messages are written for people, in the product's voice, and never contain Go type or struct names.

**Rules for names**, applied on create and on rename, after trimming and collapsing inner spaces:

| Form | Endpoint | Field rules |
|---|---|---|
| New channel | `POST /channels` | `name` required for group, public and announcement; at most 80 characters; unique among the organization's live, non-DM channels, ignoring case |
| Channel settings | `PATCH /channels/:id` | the same `name` rules, not counting the channel itself |
| New task | `POST /tasks` | `title` required, at most 500 characters (today's `titleMaxLength`); `dueDate` and `startDate` must be dates; `dueDate` not before `startDate`; `assigneeId` and `projectId` must name people and projects of this organization |
| Organization name | `PATCH /org` | `name` required, at most 100 characters |
| New team, team rename | `POST /teams`, `PATCH /teams/:id` | `name` required, at most 100 characters, unique (already, now with `fields.name`) |
| New role, role edit | `POST /roles`, `PATCH /roles/:id` | `name` required, at most 60 characters (today's rule), unique (already, now with `fields.name`) |
| Profile | `PATCH /users/:id` | `name` required, at most 100 characters; `jobTitle` at most 80 (today's `MaxJobTitle`) |

The duplicate channel check runs inside the create or rename transaction under a per-organization advisory lock, so two people creating "design" at the same moment get one channel and one field error.
No unique index is added, so channels that already share a name are left as they are; the rule applies only to new names.
A private channel's name counts as taken even for somebody who cannot see it, and the message says only that the name is taken, never who has it or what kind it is.

**Web side.**
A `FormField` component (label, control, hint, error) renders an error as a line under the control in the destructive colour, sets `aria-invalid` and `aria-describedby` on the control, and clears the error as soon as that field is edited.
`FormDialog` reads `apiFieldErrors(err)` on failure and hands each field's message to the matching `FormField` through context; the form-level banner shows only what no field on the form claimed, and is hidden when every message found its field.
After a failed submit, focus moves to the first field with an error.
The same `useFieldErrors` hook serves forms that are not dialogs (Settings > Profile, the organization name card of section 4).
The forms moved onto it in this work are the seven rows of the table, plus their client-side checks: the client still disables submit with a reason when a required field is empty, and also shows "At most N characters" under the field as the limit is passed, using the same numbers as the server.

### Acceptance criteria

1. Given an `AppError` with one field, when `httpx.Error` writes it, then the body is `{"error": <that message>, "fields": {<field>: <that message>}}` with the error's status; with two fields, `error` is "Some fields need attention."; with a 5xx, there is no `fields` and the message is the fallback.
   Proved by `TestAFieldErrorCarriesItsFields`, `TestSeveralFieldErrorsAreSummarised` and `TestAServerErrorNeverCarriesFields` (`internal/httpx/respond_test.go`).
2. Given a request missing a required field, over a `max`, or outside a `oneof`, when `httpx.Bind` reads it, then the answer is 400 with `fields` keyed by the JSON names (`title`, not `Title`) and the body contains no Go struct or tag text.
   Proved by `TestABindingErrorNamesTheJSONField` and `TestMalformedJSONIsOneSentence` (`internal/httpx/respond_test.go`).
3. Given a group channel "Design" exists, when anybody in the organization creates "design", " Design ", or renames another channel to "DESIGN", then the answer is 409 with `fields.name` saying the name is taken; and in another organization "Design" is accepted.
   Proved by `TestAChannelNameIsUniqueInItsOrganization` (`internal/chat/chat_test.go`).
4. Given a private channel "Payroll" the caller is not in, when the caller creates "payroll", then the answer is 409 and the message neither names the channel's members nor says it is private.
   Proved by `TestATakenPrivateNameSaysOnlyThatItIsTaken` (`internal/chat/chat_test.go`).
5. Given a group, public or announcement channel with no name, a name of only spaces, or a name of 81 characters, when it is created through the API, then the answer is 400 with `fields.name`; and a name of exactly 80 characters is accepted; and a DM still needs no name.
   Proved by `TestAChannelNeedsANameOfAtMost80Characters` (`internal/chat/chat_test.go`).
6. Given two creates of "launch" racing in parallel, when both commit, then exactly one channel exists and the other request got 409.
   Proved by `TestTwoPeopleCreatingTheSameNameAtOnceGetOneChannel` (`internal/chat/chat_test.go`).
7. Given a task with no title, a title of 501 characters, a due date of "tomorrow", or a due date before its start date, when it is created, then the answer is 400 with `fields.title`, `fields.dueDate` or `fields.dueDate` respectively.
   Proved by `TestCreatingATaskNamesTheFieldThatIsWrong` (`internal/tasks/routes_test.go`).
8. Given an empty or 101-character organization name, team name, or display name, or a 61-character role name, when each is saved, then each answers 400 with `fields.name`; and a duplicate team or role name answers 409 with `fields.name`.
   Proved by `TestOrganizationTeamRoleAndProfileNamesAreChecked` (`internal/org/routes_test.go`).
9. Given Olivia opens "New channel" and types the name of an existing channel, when she presses "Create channel", then the dialog stays open, "There is already a channel called “...”." shows under the Name field, the field is marked invalid and focused, no banner repeats it, and typing in the field clears the message.
   Proved by `a taken channel name is said under the name` (`web/e2e/meetings.y-forms.spec.ts`).
10. Given Olivia types 81 characters into the channel name, when the 81st arrives, then "At most 80 characters." shows under the field and "Create channel" is disabled with that reason; and a name pasted past the limit through the API path (the request routed to bypass the client check) is answered by the server's message under the field.
    Proved by `a channel name too long is said before and after sending` (`web/e2e/meetings.y-forms.spec.ts`).
11. Given each of the other forms in the table, when the server refuses one field (forced with `page.route` where the client would not let it through), then the message shows under that field and not in a banner: New task, Team (create and rename), Role, Organization name, and Settings > Profile.
    Proved by `every main form shows the server's word under the field` (`web/e2e/meetings.y-forms.spec.ts`).
12. Given a server error (routed to 500) on New channel, when Olivia submits, then the banner says "Could not create channel." and no field is marked.
    Proved by `a server failure stays a form-level message` (`web/e2e/meetings.y-forms.spec.ts`).
13. Given a phone in dark mode, when the New channel dialog shows a field error, then the message is legible (destructive token in dark), wraps inside the dialog, and the submit button stays on screen above the keyboard area.
    Proved by `field errors on a phone, dark` (`web/e2e/meetings.y-forms.spec.ts`), with a screenshot.
14. Given the field error helpers, when they are unit tested, then `apiFieldErrors` returns `{}` for a 5xx and for a response with no `fields`, and `FormDialog` shows a banner only for messages no field claimed.
    Proved by `web/src/shared/api/errors.test.ts` (extended) and `web/src/shared/components/FormDialog.test.tsx` (new).

## 3. Calls list: by channel, who started it, and fresh when a call ends

### Design

A "Channel" filter sits beside the status filter: "All conversations", then the reader's channels by name (DMs are left out, because a DM call is already named after the person).
It sends `channelId` to `GET /calls`, which already filters and already limits the list to what the reader may see.
The choice lives in the address (`/calls?channel=<id>`), so a reload or a link keeps it, and an unknown or unreadable id is treated as "All conversations".
On a phone the header keeps the title and "New Call"; the status and channel filters move to a row under the header, each half the width.

Each card says who started it, in the muted line with the times: "Started by Olivia Owner" for a call, "Organized by Olivia Owner" for a scheduled meeting, and "you" in place of your own name.
A call with no creator name (a stand-up's call) shows no such line.

The list stays fresh:

- the Calls page listens for `call.ended` and `call.renamed` on the socket and invalidates `['calls']`;
- leaving a call (`ActiveCallProvider` `leave`) invalidates `['calls']` before it navigates to `/calls`;
- the calls query uses `staleTime: 0` and `refetchOnMount: 'always'`, like the chat's newest page;
- while any listed call is active, the page refetches every 30 seconds, which covers a channel member who was never in the call and so gets no `call.ended`.

### Acceptance criteria

1. Given calls in two channels the reader is in and one in a channel they are not in, when the list is asked for with `channelId` of each, then each answer holds only that channel's calls, and the third channel's id returns nothing.
   Proved by extending `TestListCallsFiltersByStatusAndChannel` (`internal/calls/calls_test.go`) with the unreadable channel case.
2. Given every listed call, when the list is read, then each carries `createdBy` and `createdByName` of whoever started it.
   Proved by `TestListedCallsSayWhoStartedThem` (`internal/calls/calls_test.go`).
3. Given Olivia has calls in the seeded channel and in a second channel, when she picks the seeded channel in "Channel", then only its calls show, the address has `?channel=`, a reload keeps the filter, and "All conversations" brings the rest back.
   Proved by `the calls list narrows to one channel and keeps it in the address` (`web/e2e/meetings.y-callslist.spec.ts`).
4. Given Pat started a call that Olivia is in, when Olivia looks at the list, then the card says "Started by Pat Platform", and Pat's own list says "Started by you"; a scheduled meeting says "Organized by".
   Proved by `each call says who started it` (`web/e2e/meetings.y-callslist.spec.ts`).
5. Given Olivia is in a call and leaves it, when she lands on `/calls`, then that call shows as ended with its duration, without a reload, within 2 seconds.
   Proved by `leaving a call shows it ended on the list at once` (`web/e2e/meetings.y-callslist.spec.ts`).
6. Given Olivia has `/calls` open and Pat ends a call Olivia was in from another browser, when `call.ended` arrives, then the card turns to ended without a reload.
   Proved by `a call ended elsewhere turns to ended on an open list` (`web/e2e/meetings.y-callslist.spec.ts`).
7. Given Sam is in a channel where a call runs that Sam never joined, when the call ends, then Sam's open list shows it ended within 35 seconds, with the clock advanced in the test rather than waited.
   Proved by `a channel call ends on the list of somebody who was not in it` (`web/e2e/meetings.y-callslist.spec.ts`).
8. Given a phone in dark mode, when Olivia opens `/calls` with a channel filter set, then both filters are on one row under the header, readable, and nothing overflows 375 pixels; and on a computer in dark mode the "Started by" line sits in the muted colour.
   Proved by `the calls list filters on a phone, dark` (`web/e2e/meetings.y-callslist.spec.ts`), with screenshots for phone and computer.

## 4. Rename the organization and a team

### Design

**Organization.**
Organization > Appearance gets a first card, "Organization", for whoever holds `org.settings` (the tab is already gated on it).
It has a "Name" field with Save, built on the section 2 field errors, and a read-only "Subdomain" line showing the subdomain in a monospace chip with the hint "Chosen at setup. It cannot be changed here."
The subdomain line is hidden if the subdomain is empty.
Saving calls `orgApi.update({ name })`, then invalidates `['branding']` and the organization query, so the name beside the logo, the sign-in page and the browser title change without a reload; a toast says "Organization renamed."
The server trims and collapses spaces and enforces the section 2 rules; the name is not unique across instances.
Somebody without `org.settings` never sees the card, and `PATCH /org` keeps refusing them.

**Team.**
Each team row on Organization > Teams gets "Rename" for whoever sees the row's buttons today and may change the team: an administrator, or the person who runs that team or one above it (the service's `requireRunsTeam`).
It opens a `FormDialog` with Name and Description, prefilled, that sends `orgApi.updateTeam(id, { name, description })` and invalidates `['teams']`, `['managed-teams']` and the people directory, so the new name shows in the team list, the people pickers and the task filter.
A taken name is the existing 409, now shown under the field.

### Acceptance criteria

1. Given an administrator renames the organization to "  Acme   Labs ", when it is read back, then the name is "Acme Labs" and the subdomain is unchanged.
   Proved by `TestRenamingTheOrganizationTidiesTheNameAndKeepsTheSubdomain` (`internal/org/org_test.go`).
2. Given a member without `org.settings`, when they send `PATCH /org` with a name, then the answer is 403 and the name is unchanged.
   Proved by `TestOnlyOrgSettingsMayRenameTheOrganization` (`internal/org/routes_test.go`), added if `internal/org/permissions_test.go` does not already cover it.
3. Given the manager of Backend, when they rename Platform (under Backend) and when they rename Sales, then the first succeeds and the second is refused with 403 and the name unchanged.
   Proved by `TestATeamIsRenamedByWhoeverRunsIt` (`internal/org/permissions_test.go`).
4. Given Olivia on Organization > Appearance, when she renames the organization, then the sidebar's name beside the logo changes without a reload, the sign-in page shows the new name, and the subdomain line shows the seed's subdomain; the test restores the old name at the end.
   Proved by `the organization is renamed from Appearance, and its subdomain is shown` (`web/e2e/meetings.y-rename.spec.ts`).
5. Given Alice, who has no `org.settings`, when she opens Organization, then there is no Appearance tab and no organization name field.
   Proved by `only whoever holds org.settings sees the organization name` (`web/e2e/meetings.y-rename.spec.ts`).
6. Given Olivia creates a throwaway team and renames it with "Rename", when she saves, then the row shows the new name and description, the task board's team filter lists the new name, and a rename to "Backend" shows "There is already a team called “Backend”." under the Name field.
   Proved by `a team is renamed from its row, and a taken name is said under the field` (`web/e2e/meetings.y-rename.spec.ts`).
7. Given Mia, who manages Backend, when she opens Teams, then "Rename" shows on Backend and Platform and not on Sales.
   Proved by `a team's manager may rename their teams and no others` (`web/e2e/meetings.y-rename.spec.ts`).
8. Given a phone in dark mode, when Olivia opens the Organization card and the Rename dialog, then the field, the subdomain chip and the buttons fit 375 pixels, the chip is legible in dark, and a 100-character name wraps or truncates without overflow.
   Proved by `renaming on a phone, dark` (`web/e2e/meetings.y-rename.spec.ts`), with screenshots.

## 5. Presence on task assignees

### Design

The assignee's avatar on a board card and on the task page wears the same `PresenceDot` as chat, in the avatar's bottom right corner, from the shared `usePresence` roster.
On the board card, where the avatar is 20 pixels, the dot is 8 pixels with the background ring; on the task page it is the standard 10 pixels.
The dot has the existing label ("Available", "Busy", "Away", "On leave", with the person's note on hover), so it is announced, and the board avatar stays `decorative` with the dot carrying the label.
On the task page the line under the assignee's name also says the status in words ("Away", "On leave until 18 Dec"), because a dot alone is easy to miss there.
An unassigned task shows no dot.
No new request is made per card: the board reads the roster `usePresence` already holds.

### Acceptance criteria

1. Given Pat is assigned "Pat tune pipeline" and is signed in elsewhere, when Olivia opens the board, then Pat's card shows a dot labelled "Available"; when Pat's browser closes, then the dot turns to "Away" without Olivia reloading, once the server counts him gone (the test advances the presence clock rather than waiting).
   Proved by `an assignee's presence shows on the board and follows them` (`web/e2e/meetings.y-taskpresence.spec.ts`).
2. Given Pat sets himself Busy with a note from the availability picker, when Olivia opens Pat's task, then the assignee avatar shows the red dot and the line under his name says "Busy" with the note.
   Proved by `the task page says the assignee's status in words` (`web/e2e/meetings.y-taskpresence.spec.ts`).
3. Given the test puts Sam on leave today through the leave API, when Olivia opens the board, then Sam's cards show the "On leave" dot.
   Proved by `an assignee on leave shows on leave` (`web/e2e/meetings.y-taskpresence.spec.ts`).
4. Given the board with all seeded tasks, when it loads, then presence is fetched once for the page (one roster request), not per card, and unassigned cards have no dot.
   Proved by `the board reads presence once` (`web/e2e/meetings.y-taskpresence.spec.ts`), counting requests to `/api/presence/`.
5. Given a phone in dark mode, when Olivia opens the board and a task, then each dot sits on its avatar's corner with the ring separating it from the card, and the board card's footer does not grow in height.
   Proved by `presence on a phone, dark` (`web/e2e/meetings.y-taskpresence.spec.ts`), with screenshots of a card and the task page.

## 6. A guest in the call sees it renamed

### Design

`RenameCall` also sends a reliable data packet into the call's LiveKit room on a new topic `teamup.call-title`, with `{ "title": <the name a guest sees> }`, next to the existing WebSocket broadcast.
The name a guest sees is `callname.ForGuest`, which after a rename is the typed title.
A failure to send is logged and does not fail the rename, the same as the meeting chat's packet.
The guest room (`GuestRoom` in `GuestJoinPage.tsx`) keeps the title in state, seeded from `joined.title`, and replaces it when a packet on that topic arrives from the server (no participant identity).
On a LiveKit reconnect the guest room refetches `guestApi.meeting` once and takes its title, so a packet missed while disconnected is caught up.
Signed-in clients ignore the topic; they already have `call.renamed`.

### Acceptance criteria

1. Given an active call with a room, when the organizer renames it, then the media fake records one `SendData` to that room on `teamup.call-title` whose payload's `title` is the new name, and a guest's `GuestMeeting` read afterwards has the same title.
   Proved by `TestARenameIsSentIntoTheRoomForGuests` (`internal/calls/names_test.go`).
2. Given the media layer fails to send, when the organizer renames the call, then the rename still succeeds and a warning is logged.
   Proved by `TestARenameSurvivesTheRoomNotHearingIt` (`internal/calls/names_test.go`).
3. Given a packet on `teamup.call-title` from a participant rather than the server, when the guest room receives it, then the title does not change.
   Proved by `callTitlePacket` unit cases in `web/src/features/calls/callTitle.test.ts`.
4. Given a guest has joined a meeting by its link and Olivia, in the call, renames it, when the rename is saved, then the guest's bar shows the new name within 2 seconds, without a reload.
   Proved by `a guest in the call sees it renamed at once` (`web/e2e/meetings.y-callnames.spec.ts`).
5. Given the guest's connection drops while Olivia renames the call (the guest page taken offline with `context.setOffline`), when it reconnects, then the bar shows the new name.
   Proved by `a guest who missed a rename while reconnecting catches up` (`web/e2e/meetings.y-callnames.spec.ts`).
6. Given a guest on a phone in dark mode, when the call is renamed to 120 characters, then the bar truncates the name cleanly with "You are a guest" still hidden on a phone and the menu button still visible.
   Proved by `a long rename on a guest's phone, dark` (`web/e2e/meetings.y-callnames.spec.ts`), with a screenshot.

## 7. Refused file URLs are logged

### Design

Every refusal from `validateAccess` or `validateObjectAccess` is logged once, at warn level, by the files component logger, with:

- `event`: `file_access_refused`;
- `action`: `upload_url`, `download_url`, `record`, `multipart_start` or `multipart_complete`;
- `user_id` and `org_id` of the caller;
- `object_key` for a download, record or completion, or `category`, `ref_id` and `filename` for an upload;
- `reason`: an internal word that the client never sees (`other_org`, `malformed_key`, `not_a_member`, `no_parent_access`, `not_the_uploader`, `unknown_category`);
- `request_id` when the request has one.

It never logs a presigned URL, a query string, a passcode or a guest token.
The refusal the client sees does not change: the same uniform "access denied".
The logging is in the service, beside the checks, so a new caller of the checks is logged without remembering to.
A request for a missing object that the caller may read is not a refusal and is not logged by this.

### Acceptance criteria

1. Given a member asks for a download URL for another organization's object key, when it is refused, then exactly one warn line has `event=file_access_refused`, `action=download_url`, the caller's `user_id` and `org_id`, the requested `object_key` and `reason=other_org`.
   Proved by `TestARefusedDownloadIsLoggedWithWhoAndWhat` (`internal/files/access_log_test.go`), with the logger writing to a buffer.
2. Given an upload URL request for a channel the caller is not in, when it is refused, then the line has `action=upload_url`, `category`, `ref_id`, `filename` and `reason=no_parent_access`.
   Proved by `TestARefusedUploadIsLoggedWithItsParent` (`internal/files/access_log_test.go`).
3. Given a multipart start and completion, and a record call, each refused, when they are refused, then each logs one line with its own `action`.
   Proved by `TestEveryRefusingPathLogs` (`internal/files/access_log_test.go`).
4. Given any refused or allowed request, when the logs are read, then no line contains `X-Amz-Signature`, `X-Amz-Credential`, or the presigned URL's host and path together.
   Proved by `TestFileLogsNeverHoldAPresignedURL` (`internal/files/access_log_test.go`).
5. Given an allowed download, when it succeeds, then no `file_access_refused` line is written, and the client's refusal body for the refused cases is still exactly "access denied".
   Proved by `TestAnAllowedRequestIsNotLoggedAsRefused` (`internal/files/access_log_test.go`), and the existing `internal/files/access_test.go` staying green.

## 8. Two-factor authentication and account deletion are deferred, on paper

### Design

Documentation only; no code and no settings change.
The decision is written in three places, so it is found from wherever somebody looks:

- `docs/adr/0003-two-factor-and-account-deletion-deferred.md`, a short ADR in the shape of `0001-recurring-meetings.md`: the decision (not in v1), why (sign-in can go through the organization's OIDC provider, which brings its own second factor; an administrator deactivates a member today, and deletion with retention and export is its own piece of work), what is in place instead (password change, session list and revocation, deactivation), and what would bring each back (a customer requirement, or the workspace suite's single sign-on work).
- `README.md`, the "Not built" line gains "two-factor sign-in · self-service account deletion", linking the ADR.
- `docs/ARCHITECTURE.md`, the "Not built at all" list gains the same two, linking the ADR.

While editing those two lines, "guest access" and "guest/external access" are corrected, because meeting guests by link are live: they become "guest access beyond meetings".

### Acceptance criteria

1. Given the three files, when they are read, then each names two-factor authentication and self-service account deletion as deferred, and the README and architecture entries link the ADR.
   Proved by review of the PR; there is no automated test for prose.
2. Given the ADR, when it is read, then it says what is in place instead and what would bring each back, one sentence per line.
   Proved by review of the PR.
3. Given ticket 13, when this lands, then its last checkbox ("Anything removed is recorded as deferred") is ticked with a comment pointing at the ADR.
   Proved by the ticket.

## Defaults chosen without asking

- Search opens a full `/search` page for filters and paging, and keeps the header box as a quick look, because three filters and paging do not fit a dropdown at 375 pixels.
- A found message is reached by loading the day that holds it and reading forward and back from there, not by walking back from today, so an old message costs one request instead of one per day.
- Dates in the search filter are whole days in the reader's time zone, inclusive at both ends.
- Search paging stays offset based with `hasMore`, inside today's 10,000 cap; a cursor is not worth it for a ranked list.
- The highlight on a found message lasts about three seconds and the link keeps `?message=` in the address, so a reload or a shared link finds it again.
- The error shape is `error` plus optional `fields` keyed by JSON field name, which is what `apiFieldErrors` already expects; no error `code` is added to the body.
- Channel names are unique per organization, ignoring case, including private channels, and limited to 80 characters; team, organization and display names to 100; role names stay at 60.
- Channels that already share a name are left alone; no migration renames them and no unique index is added.
- The calls channel filter leaves out direct messages.
- The calls list refetches every 30 seconds only while one of its calls is active.
- The organization name is edited on Organization > Appearance, beside the logo and colour, rather than on a new tab, and the subdomain is shown read-only.
- Team rename is offered to whoever the server already lets rename the team, which includes the person who runs it, not only administrators.
- Presence dots go on assignees only, on the board and the task page; the dashboard tabs, reporters and followers are left as they are.
- A guest learns a rename from a LiveKit data packet, the way guests already get the meeting chat and notes, with a refetch after a reconnect; polling was the other option and would add a request every few seconds per guest.
- File refusals are logged in the service at warn level, one line each, with no rate limit on the log.
- The deferral is recorded as an ADR plus the two existing "not built" lists.

## Questions for the owner

1. Should a channel name be unique across the whole organization, including private channels somebody cannot see, so that creating "payroll" can say "taken" when a private "Payroll" exists?
   The spec does this (it is how Slack behaves, and it keeps @-mentions and search results unambiguous), at the cost of revealing that some channel by that name exists.
   The alternative is uniqueness only among channels the creator can see, which never reveals anything but allows two channels with the same name.

## Out of scope

- Task visibility and sorting, call recording, and backend hardening, which other work covers.
- Opening a file search hit at the message that carries it; file hits keep opening their conversation.
- Searching meeting chat or task comments.
- Renaming or deduplicating channels that already share a name.
- Changing an organization's subdomain.
- Presence on the dashboard tabs, on reporters and on followers.
- Building two-factor authentication or account deletion.
- Rate limiting or alerting on file refusal logs.
