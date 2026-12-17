# Voice and video messages recorded on the spot

Status: resolved
Severity: Low
Asked for by: the user, "members can also send voice messages and small video messages that can be recorded on that spot".

## Comments

2026-11-08, orchestrator: decision 61.
`web/src/features/chat/Recorder.tsx`, playing in `AttachmentChip.tsx`.
Verified: `Recorder.test.ts`, and end to end with Chromium's fake microphone and camera, through to playable media in the conversation. Not verified on Safari or a real phone.

2026-12-13, audit: done.
`web/src/features/chat/Recorder.tsx` (`VoiceRecorder`, `VideoNoteDialog`, used in `ChatPage.tsx:46` and `:1565`), played by `VoicePlayer.tsx` and `VideoNotePlayer.tsx` from `AttachmentChip.tsx:112-114`.
Tests: `web/src/features/chat/Recorder.test.ts` (including MP4 chosen on Safari) and `web/e2e/meetings.y-chat.spec.ts:175` ("a voice message and a video message are recorded on the spot and play where they were sent").
Still unchecked on real Safari and a real phone; that is a manual check, not missing code.
