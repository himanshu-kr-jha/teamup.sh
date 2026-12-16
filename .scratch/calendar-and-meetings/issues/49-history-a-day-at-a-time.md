# Chat history a day at a time

Status: resolved
Severity: Low
Asked for by: the user, "load one day messages, for all the chats and when someone tries to go previous dates, load accordingly, so that it feels fast and seamless".

## Comments

2026-11-08, orchestrator: decision 59.
`internal/chat/history_days.go`, `GET /channels/
Verified: id/messages?unit=day&tz=`, and the chat page.:the Go test with Kolkata days and a gap, and end to end with sixty messages on each of two days a week apart.

2026-12-13, audit: done.
`internal/chat/history_days.go:27` (`GetMessagesForDay`), served when `unit=day` (`internal/chat/routes.go:518`), called with the reader's time zone by `channelsApi.getMessageDay` (`web/src/shared/api/client.ts:482-486`) from `ChatPage.tsx:194` and `:267` (older days on the way up).
Tests: `internal/chat/mentions_days_test.go:65` (TestHistoryComesADayAtATimeInTheReadersTimeZone) and `web/e2e/meetings.y-chat.spec.ts:110` ("a conversation opens on its newest day and loads the day before on the way up").
