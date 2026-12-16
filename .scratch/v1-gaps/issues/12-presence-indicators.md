# 12 — Presence indicators

**What to build:** You can see who is online.

The presence service is implemented and its endpoints are registered; the WebSocket already carries presence updates. Nothing in the interface shows any of it — the green dot next to the signed-in user in the sidebar is decoration.

**Blocked by:** None — can start immediately.

**Status:** ready-for-agent

- [ ] A member's avatar shows whether they are online, away or offline
- [ ] Status changes appear live over the existing WebSocket, without a refresh
- [ ] Presence is shown consistently wherever people appear: message authors, member lists, task assignees
- [ ] A user can set themselves away or busy, and it persists across a reload
- [ ] Closing the last tab eventually shows the user as offline rather than leaving them online forever
- [ ] Presence never leaks across organizations

## Comments

2026-12-13, audit: partly done.
PresenceDot (web/src/features/presence/PresenceDot.tsx) shows online, away, busy and offline, updated live by usePresence over the WebSocket.
It appears on message authors (web/src/features/chat/ChatPage.tsx:1862), DM rows and the DM header (ChatPage.tsx:1088, 1180), and the members list (web/src/features/admin/AdminPage.tsx:379, 1509).
A user sets away or busy from AvailabilityPicker.tsx, stored on the server.
Presence expires when nobody refreshes it, and stays within the organization (internal/presence/expiry_test.go TestPresenceDisappearsWhenNobodyRefreshesIt, TestGetAllOnlineOnlySeesItsOwnOrganisation; sessions_test.go TestTheSessionsOfAProcessThatDiedStopCountingByThemselves).
Still missing: task assignees show no presence, on the board or the task page; nothing under web/src/features/tasks uses PresenceDot.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 5.
