# The chat's call button starts a voice call

Status: resolved
Severity: Low
Asked for by: the user, "in chat video call button make it calling button. initially only mic unmuted and later its choice to make it video call or not".

## Comments

2026-11-08, orchestrator: decision 56.
Verified end to end with real LiveKit: Call from a conversation, the other person answers, both have the microphone on and the camera off, and turning the camera on works.

2026-12-13, audit: done.
The chat's Phone button (`web/src/features/chat/ChatPage.tsx:1196-1198`) calls `startCall`, which creates the call with `callType: 'audio'` (`ChatPage.tsx:884-896`): microphone on, camera off until somebody turns it on.
Test: `web/e2e/meetings.y-more.spec.ts:380` ("Call starts a voice call: microphones on, cameras off, and either side can turn video on").
