# Esc closes the conversation

Status: resolved
Severity: Low
Asked for by: the user, "user should be able to close chat by esc button".

## Comments

2026-11-08, orchestrator: decision 60.
`ChatPage.tsx`. Also fixed
Verified:  the empty conversation pane kept a header with live buttons and a message box holding the last draft.:end to end, including Esc closing the suggestions first.

2026-12-13, audit: done.
`web/src/features/chat/ChatPage.tsx:939` closes the conversation on Escape unless something open over it (suggestions, a dialog, a menu, message picking at `:998`) takes it first.
Test: `web/e2e/meetings.y-chat.spec.ts:40-50`: Esc closes the suggestions first, then the conversation, leaving no message box (`no-conversation`).
