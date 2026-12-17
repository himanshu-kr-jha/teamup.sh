# 08 — Start a call from the UI

**What to build:** The "New Call" button starts a call and invites people to it.

The button has an empty click handler. Behind it, creating a call already provisions the room, records the call and its participants, and lists it in history — none of which is reachable from the UI today.

**Blocked by:** 01 — Dialog and form primitives.

**Status:** resolved

- [ ] "New Call" opens a form for a title, call type and who to invite
- [ ] The invitee list offers the organization's members
- [ ] Starting a call adds it to the list as active, without a manual refresh
- [ ] Invitees are notified and can join from the call list
- [ ] The starter is recorded as the host
- [ ] Ending a call moves it to history with its duration
- [ ] The dead "join" and overflow controls on existing call rows either work or are removed

## Comments

2026-12-13, audit: done.
"New call" opens web/src/features/calls/CreateCallDialog.tsx with title, type and invitees from the organization (lines 56-96), and invalidates ['calls'] on success (line 65).
Invitees are rung and can join from their list; the starter is the host (internal/calls/calls_test.go TestCreatorIsRecordedAsHostAndInviteesAsParticipants), and ending closes the call with a duration (TestEndingACallClosesTheRecord, CallsPage.tsx:250-253).
The old dead overflow menu is gone; each row has a working Join, copy-link and call-log button.
One caveat is recorded on feature-services ticket 09: the list may not refresh by itself when a call ends.
