/**
 * Call recording, the parts of it that are plain logic (spec:
 * .scratch/call-recording-live/spec.md).
 *
 * TODO(impl): A7, B3, B4, E4. Signatures only, so the acceptance tests in
 * recording.test.ts compile; every function still answers as if nothing were
 * recorded.
 */

/** The LiveKit data topic the server announces recording on (internal/calls). */
export const RECORDING_TOPIC = 'teamup.recording';

/** What the server says about a call's recording, in a packet on RECORDING_TOPIC. */
export interface RecordingPacket {
  callId: string;
  active: boolean;
  startedBy: string;
  startedByName: string;
  at: string;
  /** Why it stopped by itself, or '' when somebody stopped it. */
  reason: string;
}

/**
 * The recording state from a packet in the room, or null for anything else.
 * Only the server announces recording: a packet another participant published
 * has a sender, and is ignored, so nobody can fake or hide the notice.
 */
export function recordingFromPacket(
  _payload: Uint8Array,
  _from: { identity: string } | undefined,
  _topic: string | undefined
): RecordingPacket | null {
  return null; // TODO(impl): B4
}

/**
 * Whether the notice shows: when either the server says the call is recorded
 * or LiveKit's own room.isRecording does, so a lost packet can only
 * over-announce, never under-announce.
 */
export function recordingShown(_server: boolean, _roomIsRecording: boolean): boolean {
  return false; // TODO(impl): B3
}

/**
 * What a refused start leaves the button showing, and the toast to show: a 409
 * means somebody else already records it, so the button shows it running; any
 * other refusal changes nothing and shows the server's own words.
 */
export function afterStartFailed(_err: unknown): { recording: boolean; toast: string | null } {
  return { recording: false, toast: null }; // TODO(impl): A7, E4
}
