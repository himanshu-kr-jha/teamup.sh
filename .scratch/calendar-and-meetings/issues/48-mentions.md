# Mention people with @

Status: resolved
Severity: Low
Asked for by: the user, "add way to mention members in the chat by @username or @name and that means notification should reach and in chat names, it should show @".

## Comments

2026-11-08, orchestrator: decision 58.
`internal/chat/chat.go` (usernames, trailing punctuation), `web/src/features/chat/mentions.ts`, `MentionUI.tsx`.
Verified: `mentions_days_test.go`, `mentions.test.ts`, and end to end: suggestions, @Name in the message, Alice's notification.

2026-12-13, audit: done.
`internal/chat/chat.go:58-110` finds @username and @Name mentions of members and sends a `chat.mention` notification; `web/src/features/chat/mentions.ts`, `MentionUI.tsx` and `MentionTextarea.tsx` suggest people and show @Name.
Tests: `internal/chat/mentions_days_test.go:42` (TestSomebodyIsMentionedByUsernameOrByNameAndOnlyThem), `web/src/features/chat/mentions.test.ts`, and `web/e2e/meetings.y-chat.spec.ts:11-12` ("typing @ suggests people, the mention shows as @Name, and the person is notified").
