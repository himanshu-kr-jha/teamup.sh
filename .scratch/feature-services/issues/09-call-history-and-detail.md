# 09 — Call history and detail

**What to build:** The Calls screen shows the calls that have actually happened or are happening now, and one can be opened to see who was on it.

Starting, joining and ending a call are already implemented and write to the database, but listing and fetching calls are not, so the Calls screen has nothing to show and a finished call leaves no trace.

**Blocked by:** 01 — Shared database test harness.

**Status:** ready-for-agent

- [ ] The Calls screen lists the organization's calls, most recent first, with an empty state when there are none
- [ ] Active calls are distinguished from ended ones, and an active call can be joined from the list
- [ ] Filtering by status, and by the channel a call belongs to, returns the right subset
- [ ] Each entry shows title, type, who started it, when it started, and duration for ended calls
- [ ] Opening a call shows its participants and when each joined and left
- [ ] A call that has just ended appears in history without a manual refresh
- [ ] Requesting a call that does not exist, or one from another organization, reports not-found

## Comments

2026-12-13, audit: partly done.
ListCalls and GetCall exist (internal/calls/calls.go:1085, 1177) with status and channel filters on the API (internal/calls/routes.go:107-119).
The Calls screen (web/src/features/calls/CallsPage.tsx) lists calls with an empty state (line 164-168), a status filter (line 125), active versus ended badges, a Join button for joinable calls, the start time and the duration of ended calls (line 250-253).
The call log dialog (web/src/features/calls/CallLogDialog.tsx) shows who joined, when, and when they left.
Tests: internal/calls/calls_test.go TestCreatedCallIsPersistedAndListed, TestListCallsIsEmptyForANewOrganization, TestCallsDoNotCrossOrganizations, TestListCallsFiltersByStatusAndChannel, TestGetCallUnknownIsNotFound, TestParticipantAttendanceIsTracked.
Still missing: the list does not show who started a call; createdByName is in the type (CallsPage.tsx:34) but never rendered.
Filtering by channel exists in the API but not on the Calls screen.
A call that has just ended may not appear as ended without a refresh: nothing invalidates the ['calls'] query when a call ends (no call.ended listener on CallsPage, and leaving navigates to /calls without invalidating, ActiveCallProvider.tsx:446-462), and the default staleTime is 5 minutes (web/src/shared/api/queryClient.ts).
This last point was read from the code, not reproduced in a browser.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 3.
