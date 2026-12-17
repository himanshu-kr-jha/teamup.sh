# Smart call names

Status: ready-for-human

## What

A call started from a direct message was saved with the conversation's name as its caller saw it, which is the other person, so the person called saw their own name over the call.
A channel call was the bare channel name, and a call from the Calls page with no title was "Untitled Call".
The owner chose "Smart names": a typed title always wins, and otherwise each person sees a name worked out for them when it is shown.

## Decisions

Decision 66 in `spec.md`.
In short:

- "Call with Bob" (Bob sees "Call with Olivia"), "Call with Alice, Pat and 2 others", "#design call", and "Olivia's call" while nobody else is in it.
- Worked out on the server for each viewer and sent as `displayTitle`; the web app has one helper that picks it.
- Old titles that are only the conversation's name are cleared by migration 0064, which keeps them to put back on the way down.
- Whoever started a call, or `meetings.all`, renames it from the call bar; everybody in it sees the new name at once, and the log and the calls list keep it.

## Built

- `internal/callname`: the rule, its query, title cleaning, and the guest form of the name.
- `internal/calls/names.go`: naming calls for a viewer, the rename endpoint and its broadcast; `displayTitle` on the calls list, a call, a new call and every ring; the knock notification and the phone's ring say the name.
- `internal/calendar`, `internal/notetaker`, `internal/system`, the guest page and the guest invitation email use the same rule.
- `migrations/0064_call_names`: clears the conversation names saved as titles, and adds `renamed` with its `detail` to the call log.
- Web: `callTitle.ts` (`callName`, the rename checks, the tab title), `RenameCall.tsx`, the call bar and corner window, the ring, the calls list and its search, the call log, the calendar and the screen before a call.

## Comments

2026-12-02, agent: built on branch `smart-call-names`.
Verified: Go tests for the rule (each case, leaving out the viewer, "and N others", a typed title winning, somebody rung in who never came, another organization), the conversation's name dropped on create, the ring, renaming (who may, what is refused, the broadcast, the log) and the migration up, down and up.
Web: `callTitle.test.ts`, `callLog.test.ts`, `layout.test.ts`.
Browser: `web/e2e/meetings.y-callnames.spec.ts`, and the whole suite with `make check`.
Looked at on a computer and at 375 pixels, light and dark: the bar, the corner window with a 120-character name, the ring, the rename box and the calls list.
Not done: a guest already in a call hears a rename only when they next load the page, because guests have no live connection to the server.

2026-12-13, audit: partly done; everything but the guest case is built and live since e514dc9.
Built: `internal/callname`, `internal/calls/names.go` (names per viewer, rename broadcast at `:174` to signed-in members only), `PUT /calls/:id/title` (`internal/calls/routes.go:40`), migration `0064_call_names`, and `web/src/features/calls/callTitle.ts` and `RenameCall.tsx`.
Tests: `internal/callname/callname_test.go`, `web/src/features/calls/callTitle.test.ts`, `web/e2e/meetings.y-callnames.spec.ts`.
Still missing: the decision says everybody in the call sees a new name at once, but a guest already in the call does not.
`web/src/features/calls/GuestJoinPage.tsx:63` stops refetching the meeting once joined, and the guest room shows `joined.title` (`:289`), fixed at the moment of joining.
To close it, the guest room needs the new name, for example by polling the guest meeting endpoint while joined or by setting the LiveKit room's metadata on rename.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 6.
