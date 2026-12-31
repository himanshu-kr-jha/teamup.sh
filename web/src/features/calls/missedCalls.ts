/**
 * Calls the server has said did not happen (turned down, or the person called
 * was busy or on leave), with the conversation each one left a note in.
 *
 * The word can reach the caller before, during or after their own page has set
 * about joining the call, and for a busy person it comes at once: the call is
 * made and over in the same breath. Whichever way round it arrives, the page
 * that is trying to join must be able to find out, so the word is kept for a
 * short while instead of being acted on once and forgotten.
 */
export const MISSED_FRESH_MS = 30_000;
const KEPT = 20;

export interface MissedCalls {
  /** Remember that a call did not happen, and where its note is. */
  note(callId: string, channelId: string): void;
  /** Where to send somebody who has just found the call over, if it was one that did not happen. Taken out once used. */
  take(callId: string): string | undefined;
}

export function createMissedCalls(now: () => number = Date.now): MissedCalls {
  const seen = new Map<string, { channelId: string; at: number }>();
  return {
    note(callId, channelId) {
      seen.delete(callId);
      seen.set(callId, { channelId, at: now() });
      if (seen.size > KEPT) seen.delete(seen.keys().next().value as string);
    },
    take(callId) {
      const hit = seen.get(callId);
      if (!hit) return undefined;
      seen.delete(callId);
      // An old one is a call somebody opens from a list long afterwards: that
      // says it has ended, as for any other.
      return now() - hit.at <= MISSED_FRESH_MS ? hit.channelId : undefined;
    },
  };
}
