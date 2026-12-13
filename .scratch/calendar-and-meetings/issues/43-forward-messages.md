# Forward a message, files and all

Status: resolved
Severity: Low
Asked for by: the user, "any one can forward the message to other chats. forwarded message will have forwarded written, even files and images".

## Comments

2026-11-08, orchestrator: decision 53.
`internal/chat/forward.go`, `POST /api/messages/:id/forward`, migration 0025 (`messages.forwarded`), `files.Service.CopyObject`, and `web/src/features/chat/ForwardDialog.tsx`.
Verified: `internal/chat/forward_test.go` (marked, files copied under the target, original untouched, a reader-only check, all-or-nothing on targets, limits, deleted), and `web/e2e/meetings.y-more.spec.ts`, where somebody who was never in the original conversation receives it in two and downloads the file.

2026-12-13, audit: done.
`internal/chat/forward.go:39` (`ForwardMessage`) and `:56` (`ForwardMessages`, added later for several at once), routes `internal/chat/routes.go:43-44`, `messages.forwarded` in `migrations/0025_forwarded_messages_and_avatars.up.sql:2`, `files.Service.CopyObject` at `internal/files/files.go:437`, and `web/src/features/chat/ForwardDialog.tsx`.
Tests: `internal/chat/forward_test.go` (TestAForwardedMessageArrivesMarkedWithItsFilesCopiedIntoTheNewConversation, TestForwardingNeedsToReadTheOriginalAndPostInEveryTarget, TestADeletedMessageCannotBeForwarded, TestOneMessageThatCannotBeForwardedStopsTheWholeLot) and `web/e2e/meetings.y-more.spec.ts:31-32`.
