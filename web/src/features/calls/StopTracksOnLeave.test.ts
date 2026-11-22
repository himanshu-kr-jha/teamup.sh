import { describe, expect, it } from 'vitest';
import { RoomEvent, type Room } from 'livekit-client';
import { guardLocalTracks } from './StopTracksOnLeave';

// Leaving a call a moment after joining, while the microphone was still being
// opened or published, left it open. Every track a call makes is stopped when it
// is left, and one that arrives after that is stopped as it arrives.

function fakeRoom() {
  const handlers = new Map<string, Set<() => void>>();
  const made: { stopped: boolean; stop(): void }[] = [];
  let release: (() => void) | null = null;
  const localParticipant = {
    // Opening a device takes a moment: resolved by finish().
    createTracks: () =>
      new Promise<typeof made>((resolve) => {
        release = () => {
          const t = { stopped: false, stop() { this.stopped = true; } };
          made.push(t);
          resolve([t]);
        };
      }),
  };
  const room = {
    localParticipant,
    on: (e: string, h: () => void) => void (handlers.get(e) ?? handlers.set(e, new Set()).get(e)!).add(h),
    off: (e: string, h: () => void) => void handlers.get(e)?.delete(h),
    emit: (e: string) => handlers.get(e)?.forEach((h) => h()),
  };
  return { room, made, finish: () => release!() };
}

describe('the tracks a call makes', () => {
  it('are stopped when the call is left, the ones still being published too', async () => {
    const f = fakeRoom();
    guardLocalTracks(f.room as unknown as Room);
    const opening = f.room.localParticipant.createTracks();
    f.finish();
    await opening;
    expect(f.made[0].stopped).toBe(false);
    f.room.emit(RoomEvent.Disconnected);
    expect(f.made[0].stopped).toBe(true);
  });

  it('are stopped as they arrive, if the call was left while they were being opened', async () => {
    const f = fakeRoom();
    guardLocalTracks(f.room as unknown as Room);
    const opening = f.room.localParticipant.createTracks();
    f.room.emit(RoomEvent.Disconnected);
    f.finish();
    await expect(opening).rejects.toThrow('left');
    expect(f.made[0].stopped).toBe(true);
  });

  it('are let go of when the call closes here, and LiveKit has its own method back', async () => {
    const f = fakeRoom();
    const before = f.room.localParticipant.createTracks;
    const stop = guardLocalTracks(f.room as unknown as Room);
    expect(f.room.localParticipant.createTracks).not.toBe(before);
    const opening = f.room.localParticipant.createTracks();
    stop();
    expect(f.room.localParticipant.createTracks).toBe(before);
    f.finish();
    await expect(opening).rejects.toThrow('left');
    expect(f.made[0].stopped).toBe(true);
  });
});
