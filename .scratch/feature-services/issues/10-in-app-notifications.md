# 10 — In-app notification centre

**What to build:** Something happening to you produces a notification you can see, count and clear.

Nothing in the codebase currently calls the notification creation path at all, so this slice has to wire at least one real trigger as well as implement storage and reads — otherwise there is nothing to demonstrate. It is blocked on both chat messages and tasks so that a mention and an assignment are available as triggers.

**Blocked by:** 06 — Chat message persistence and history; 07 — Task board and detail.

**Status:** resolved

- [ ] Being assigned a task creates a notification for the assignee
- [ ] Being mentioned in a channel message creates a notification for the mentioned user
- [ ] A user is not notified about their own action
- [ ] The bell shows an accurate unread count that survives a reload
- [ ] The notification list shows what happened, who caused it, when, and links through to the task or message
- [ ] Marking one notification read updates the count; marking all read clears it
- [ ] Archiving a notification removes it from the list
- [ ] A new notification appears live over the existing WebSocket connection without a refresh
- [ ] Notifications are only ever visible to their recipient

## Comments

2026-12-13, audit: done.
Triggers: task assignment (internal/tasks/tasks.go:48-55, skipped for your own action) and channel mentions (internal/chat/chat.go:106), plus many later kinds.
Storage, count, mark read, mark all read and archive: internal/notifications/routes.go:26-32.
UI: web/src/features/notifications/NotificationBell.tsx shows the real unread count, marks an entry read when it is opened (line 83), links through to the task, channel, call or leave page (lines 91-104), marks all read (113) and archives (120), and refreshes live on the notification.new WebSocket frame (line 63).
Tests: internal/notifications/notifications_test.go TestNotificationIsStoredAndCounted, TestNotificationIsBroadcastLive, TestMarkReadAndMarkAllRead, TestMarkReadIsScopedToTheRecipient, TestNotificationsAreOnlyVisibleToTheirRecipient, TestArchiveRemovesFromTheList; internal/chat/mentions_days_test.go TestSomebodyIsMentionedByUsernameOrByNameAndOnlyThem.
