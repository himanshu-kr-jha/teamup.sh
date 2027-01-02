import { AxiosError, AxiosHeaders } from 'axios';
import { describe, expect, it } from 'vitest';
import { RECORDING_TOPIC, afterStartFailed, recordingFromPacket, recordingShown, roomSaysRecording, LATE_ROOM_WORD_MS } from './recordingModel';

// Acceptance tests for call recording, written before the build from
// .scratch/call-recording-live/spec.md (A7, B3, B4, E4).

const packet = (m: unknown) => new TextEncoder().encode(JSON.stringify(m));

const started = {
  callId: 'c1',
  active: true,
  startedBy: 'u-asha',
  startedByName: 'Asha Rao',
  at: '2026-12-13T10:05:00Z',
  reason: '',
};

function refused(status: number, error: string): AxiosError {
  const config = { headers: new AxiosHeaders() };
  return new AxiosError(`Request failed with status code ${status}`, 'ERR_BAD_RESPONSE', config, {}, {
    status,
    statusText: '',
    headers: {},
    config,
    data: { error },
  });
}

describe('call recording', () => {
  it('only the server\'s packets change the recording state', () => {
    expect(RECORDING_TOPIC).toBe('teamup.recording');
    expect(recordingFromPacket(packet(started), undefined, RECORDING_TOPIC)).toEqual(started);
    const stopped = { ...started, active: false, reason: 'Nobody was left in the call' };
    expect(recordingFromPacket(packet(stopped), undefined, RECORDING_TOPIC)).toEqual(stopped);
    // A participant cannot fake the notice, nor hide it.
    expect(recordingFromPacket(packet(started), { identity: 'mallory' }, RECORDING_TOPIC)).toBeNull();
    expect(recordingFromPacket(packet(stopped), { identity: 'mallory' }, RECORDING_TOPIC)).toBeNull();
    // Nor does anything on another topic, or anything that is not a recording state.
    expect(recordingFromPacket(packet(started), undefined, 'teamup.meeting-notes')).toBeNull();
    expect(recordingFromPacket(new TextEncoder().encode('not json'), undefined, RECORDING_TOPIC)).toBeNull();
    expect(recordingFromPacket(packet({ callId: 'c1' }), undefined, RECORDING_TOPIC)).toBeNull();
  });

  it('the notice shows when either the server or LiveKit says recording', () => {
    expect(recordingShown(true, false)).toBe(true);
    expect(recordingShown(false, true)).toBe(true);
    expect(recordingShown(true, true)).toBe(true);
    expect(recordingShown(false, false)).toBe(false);
  });

  it('a room that says recording just after the server said it stopped is late, and is not believed', () => {
    // Stopped a second after it started: the recorder comes up after the stop, and
    // LiveKit's "recording" for it arrives once the server has already said stopped.
    expect(roomSaysRecording(true, { stoppedAt: 1_000, now: 3_000 })).toBe(false);
    expect(roomSaysRecording(true, { stoppedAt: null, now: 3_000 })).toBe(true);
    expect(roomSaysRecording(false, { stoppedAt: null, now: 3_000 })).toBe(false);
    // Long after, it is a new recording whose start packet was lost: it shows.
    expect(roomSaysRecording(true, { stoppedAt: 1_000, now: 1_000 + LATE_ROOM_WORD_MS + 1 })).toBe(true);
  });

  it('a 409 on start shows the recording as running', () => {
    const outcome = afterStartFailed(refused(409, 'This call is already being recorded.'));
    expect(outcome.recording).toBe(true);
  });

  it('a refused start shows the server\'s words and changes nothing', () => {
    for (const [status, words] of [
      [503, 'The recorder is not running right now, so this call cannot be recorded. Try again in a few minutes.'],
      [503, 'Recording is not available on this server yet.'],
      [503, 'Another call is being recorded. This server records one call at a time.'],
      [409, 'Recording is turned off for this organization. An admin can turn it on in Organization settings.'],
      [403, 'You may not record calls.'],
    ] as const) {
      // A 409 that is not "already recorded" (recording off) is a refusal like any other.
      expect(afterStartFailed(refused(status, words))).toEqual({ recording: false, toast: words });
    }
    // Never "failed to start recording", and never nothing.
    const offline = afterStartFailed(new AxiosError('Network Error', 'ERR_NETWORK'));
    expect(offline.recording).toBe(false);
    expect(offline.toast).toBeTruthy();
  });
});
