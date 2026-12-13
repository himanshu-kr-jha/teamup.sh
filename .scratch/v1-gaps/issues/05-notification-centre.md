# 05 — Notification centre

**What to build:** The bell shows how many notifications you actually have, and opens a list you can read and clear.

The badge is currently a hardcoded number and there is no notifications UI at all. Everything behind it works: being assigned a task or mentioned in a channel already stores a notification and pushes it over the open WebSocket, and endpoints exist for listing, counting, marking read and archiving. Nothing displays any of it.

**Blocked by:** None — can start immediately.

**Status:** resolved

- [ ] The badge shows the real unread count and disappears at zero
- [ ] Opening the bell lists notifications newest first, showing what happened, who caused it and when
- [ ] Each entry links through to the task or message it refers to
- [ ] Opening one marks it read and updates the count
- [ ] "Mark all read" clears the badge
- [ ] Archiving removes an entry from the list
- [ ] A notification arriving while the tab is open appears without a refresh
- [ ] An empty state is shown rather than a blank panel

## Comments

2026-12-13, audit: done.
web/src/features/notifications/NotificationBell.tsx shows the real unread count from /notifications/unread-count and hides the badge at zero (lines 48-52, 134), lists newest first with who and when (line 210), opens and marks read (line 83), links through to the task, channel, call, leave or project (lines 91-104), marks all read (113), archives (120), and refreshes on the notification.new WebSocket frame (63).
Server tests are in internal/notifications/notifications_test.go (TestNotificationIsStoredAndCounted, TestMarkReadAndMarkAllRead, TestArchiveRemovesFromTheList, TestNotificationIsBroadcastLive).
