# 18 — Fix calls package: LiveKit API imports and unused variables

**What to build:** Fix the calls package by updating LiveKit server-sdk-go imports to v2.7.0 API and removing unused variables.

**Blocked by:** None — can start immediately

**Status:** resolved

- [x] Update LiveKit imports to use v2.7.0 API (livekit.ServerInfo, livekit.RoomServiceClient, etc.)
- [x] Fix livekit.CreateRoomRequest, livekit.RoomRecordingRequest struct usage
- [x] Update livekit.RecordingOutput_MP4, livekit.RecordingPreset_H264_720P_30 constants
- [x] Fix livekit.SignalRequest_Offer, SignalRequest_Answer, SignalRequest_Ice usage
- [x] Fix livekit.ICE struct field names (Candidate, SdpMid, SdpMlineindex)
- [x] Remove unused 'userID' variable in calls.go line 118
- [x] Add missing livekit import for ServerInfo if needed

**Type:** task

## Comments

2026-12-13, audit: done.
`go build ./...` and `go vet ./internal/calls/` pass on main.
`internal/calls/calls.go` imports `livekit/protocol/livekit` and `server-sdk-go/v2` and uses `lksdk.RoomServiceClient` and `lksdk.EgressClient` (lines 83-84, 170-171); recording uses `RoomCompositeEgressRequest` (`internal/calls/media.go:33`).
The `SignalRequest` and `ICE` relay code no longer exists, because browsers talk to LiveKit directly; only a no-op `HandleCallSignaling` remains (`internal/calls/calls.go:978`).
