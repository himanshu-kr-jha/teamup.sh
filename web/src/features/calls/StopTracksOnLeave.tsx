// Every camera and microphone a call opens is let go of when the call is left,
// whenever that is.
//
// LiveKit stops the tracks it has published when the room disconnects, but not
// one it is still publishing: leaving a call a moment after joining, while the
// microphone was being opened or published, left it open, and the browser's
// microphone light on. Seen in CI, 0.3 s after Join.

import { useEffect } from 'react';
import { useRoomContext } from '@livekit/components-react';
import { RoomEvent, type LocalTrack, type Room } from 'livekit-client';

/**
 * Notes every track the room's own participant creates, stops them all when the
 * room disconnects, and stops at once any that arrives after that. Returns how
 * to stop watching, which also lets them go: it is called when the call closes.
 */
export function guardLocalTracks(room: Room): () => void {
  const me = room.localParticipant;
  const made = new Set<LocalTrack>();
  let left = false;
  const original = me.createTracks;
  me.createTracks = async function (this: typeof me, ...args: Parameters<typeof original>) {
    const tracks = await original.apply(this, args);
    if (left) {
      tracks.forEach((t) => t.stop());
      throw new Error('The call has been left.');
    }
    tracks.forEach((t) => made.add(t));
    return tracks;
  };
  const letGo = () => {
    left = true;
    made.forEach((t) => t.stop());
    made.clear();
  };
  room.on(RoomEvent.Disconnected, letGo);
  return () => {
    room.off(RoomEvent.Disconnected, letGo);
    // A track still being made when this closes is stopped as it arrives (left).
    me.createTracks = original;
    letGo();
  };
}

/** guardLocalTracks for the room this sits in. Renders nothing. */
export function StopTracksOnLeave() {
  const room = useRoomContext();
  useEffect(() => guardLocalTracks(room), [room]);
  return null;
}
