# Several files at once

Status: resolved
Severity: Low
Asked for by: the user, "user should be able to send multiple images or files in one go".

## Comments

2026-11-08, orchestrator: decision 62.
the chat page's file picker.
Verified: end to end with three files in one message.

2026-12-13, audit: done.
The chat's file input takes `multiple` (`web/src/features/chat/ChatPage.tsx:1388`), and staged files go in one message (`web/src/features/files/StagedFiles.tsx`, `staged.test.ts`).
Test: `web/e2e/meetings.y-chat.spec.ts:139` ("several files go up at once and arrive in one message").
