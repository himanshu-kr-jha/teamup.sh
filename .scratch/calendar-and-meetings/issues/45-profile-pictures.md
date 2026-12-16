# Members upload their own profile picture

Status: resolved
Severity: Low
Asked for by: the user, "allow member to upload their profile pic".

## Comments

2026-11-08, orchestrator: decision 55.
`internal/org/avatar.go`, migration 0025 (`user_avatars`), `web/src/features/settings/ProfilePicture.tsx`, `web/src/shared/squareImage.ts`, `web/src/shared/components/UserAvatar.tsx`.
Verified: `internal/org/avatar_test.go`, and end to end: a landscape picture comes back 256 by 256 and shows on the person's messages to a colleague, then goes back to initials.
Not shown yet: pictures on call tiles, task assignees and the conversation list.

2026-12-13, audit: done.
`internal/org/avatar.go:50` (`SetAvatar`), `:104` (`RemoveAvatar`), `:131` (`GetAvatar`), `user_avatars` in `migrations/0025_forwarded_messages_and_avatars.up.sql:7`, `web/src/features/settings/ProfilePicture.tsx`, `web/src/shared/squareImage.ts`, `web/src/shared/components/UserAvatar.tsx`.
The places listed as not shown yet now show the picture: call tiles (`PersonAvatar` in `web/src/features/calls/CallStage.tsx:480`), task assignees (`TaskDetailPage.tsx`, `BoardView.tsx`) and the conversation list (`ChatPage.tsx`).
Tests: `internal/org/avatar_test.go` (TestSomebodySetsTheirOwnPictureAndColleaguesSeeIt, TestNobodyChangesSomebodyElsesPicture, TestOnlyPicturesAreProfilePictures), `UserAvatar.test.ts`, and `web/e2e/meetings.y-avatars.spec.ts:18` ("a profile picture shows wherever its person does": conversation list, header, message, task assignee, comment, channel members).
