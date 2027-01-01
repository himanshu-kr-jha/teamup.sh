/**
 * Call recording, the parts of it that are plain logic (spec:
 * .scratch/call-recording-live/spec.md). The screens are in Recording.tsx.
 */
import type { AxiosError } from 'axios';
import { apiErrorMessage } from '@/shared/api/errors';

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
  /** Who pressed Stop, when somebody did. */
  stoppedByName?: string;
}

/**
 * The recording state from a packet in the room, or null for anything else.
 * Only the server announces recording: a packet another participant published
 * has a sender, and is ignored, so nobody can fake or hide the notice.
 */
export function recordingFromPacket(
  payload: Uint8Array,
  from: { identity: string } | undefined,
  topic: string | undefined
): RecordingPacket | null {
  if (topic !== RECORDING_TOPIC || from) return null;
  try {
    const p = JSON.parse(new TextDecoder().decode(payload)) as Partial<RecordingPacket>;
    if (typeof p.active !== 'boolean' || typeof p.callId !== 'string') return null;
    return {
      callId: p.callId,
      active: p.active,
      startedBy: String(p.startedBy ?? ''),
      startedByName: String(p.startedByName ?? ''),
      at: String(p.at ?? ''),
      reason: String(p.reason ?? ''),
      ...(p.stoppedByName ? { stoppedByName: String(p.stoppedByName) } : {}),
    };
  } catch {
    return null;
  }
}

/**
 * Whether the notice shows: when either the server says the call is recorded
 * or LiveKit's own room.isRecording does, so a lost packet can only
 * over-announce, never under-announce.
 */
export function recordingShown(server: boolean, roomIsRecording: boolean): boolean {
  return server || roomIsRecording;
}

/** How long after the server said stopped a "recording" from the room counts as late. */
export const LATE_ROOM_WORD_MS = 15_000;

/**
 * Whether to believe LiveKit's room.isRecording when it changes. Shortly after
 * the server said this recording stopped, a "recording" from the room is late:
 * a recording stopped a second after it started has its recorder come up after
 * the stop, and the room's word for that arrived after the server's, which left
 * the notice up. Later than that it is believed again, so a start whose packet
 * was lost still shows: the notice may over-announce, never under-announce.
 */
export function roomSaysRecording(recording: boolean, { stoppedAt, now }: { stoppedAt: number | null; now: number }): boolean {
  if (!recording) return false;
  return stoppedAt === null || now - stoppedAt > LATE_ROOM_WORD_MS;
}

/** The server's answer for a start of a call somebody else already records. */
const ALREADY_RECORDED = 'This call is already being recorded.';

/**
 * What a refused start leaves the button showing, and the toast to show: a 409
 * means somebody else already records it, so the button shows it running; any
 * other refusal changes nothing and shows the server's own words.
 */
export function afterStartFailed(err: unknown): { recording: boolean; toast: string | null } {
  const res = (err as AxiosError<{ error?: string }>)?.response;
  if (res?.status === 409 && res.data?.error === ALREADY_RECORDED) return { recording: true, toast: null };
  // A 503 here is a sentence written for people (the recorder is not running,
  // one call at a time), which apiErrorMessage would replace with the fallback.
  if (res && typeof res.data?.error === 'string' && res.data.error) return { recording: false, toast: res.data.error };
  return { recording: false, toast: apiErrorMessage(err, 'Could not start recording. Try again.') };
}

/** What everybody is told when a recording stops: who stopped it, or why it stopped by itself. */
export function stoppedText(p: { reason?: string; stoppedByName?: string }): string {
  if (p.stoppedByName) return `Recording stopped by ${p.stoppedByName}`;
  const reason = (p.reason ?? '').trim();
  if (!reason) return 'Recording stopped';
  if (reason.startsWith('Recording stopped')) return reason;
  return `Recording stopped. ${reason}${/[.!?]$/.test(reason) ? '' : '.'}`;
}

/** A recording's length as a clock shows it: 0:42, 9:00, 1:02:05. */
export function recordingLength(ms: number | null | undefined): string {
  if (ms == null || ms < 0) return '';
  const total = Math.round(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const two = (n: number) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`;
}

/** A file's size, in the unit that reads best: 840 KB, 50 MB, 1.3 GB. */
export function recordingSize(bytes: number | null | undefined): string {
  if (bytes == null || bytes < 0) return '';
  const units = ['KB', 'MB', 'GB'] as const;
  let n = bytes / 1024;
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  const shown = n >= 10 || Number.isInteger(n) ? Math.round(n).toString() : n.toFixed(1);
  return `${shown} ${units[i]}`;
}
