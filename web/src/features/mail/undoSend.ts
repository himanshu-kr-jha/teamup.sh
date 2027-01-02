/**
 * Undo send (MailCompose board): after Send the message waits a few seconds in
 * the browser before it is handed to the server, and Undo in that time brings
 * it back to its window. The draft is already saved, so a page closed while it
 * waits leaves the message in Drafts, never half sent.
 */
import { firstName } from './access';
import type { Recipient } from './compose';

export const UNDO_SEND_MS = 5_000;

const holds = new Map<string, () => void>();

/** Waits the Undo time: true when the message should go, false when Undo was pressed. */
export function waitOrUndo(key: string, ms = UNDO_SEND_MS): Promise<boolean> {
  return new Promise((resolve) => {
    const t = setTimeout(() => {
      holds.delete(key);
      resolve(true);
    }, ms);
    holds.set(key, () => {
      clearTimeout(t);
      holds.delete(key);
      resolve(false);
    });
  });
}

/** Stops a message that is waiting to go; false when there was none. */
export function undoSend(key: string): boolean {
  const stop = holds.get(key);
  if (!stop) return false;
  stop();
  return true;
}

/** "Sending your reply to Pat in 5 s", said while it waits. */
export function holdWords(w: { to: Recipient[]; inReplyTo?: string }, seconds: number): string {
  const first = w.to[0];
  const who = first ? (first.name ? firstName(first.name) : first.address) : 'nobody';
  const more = w.to.length > 1 ? ` and ${w.to.length - 1} more` : '';
  return `Sending your ${w.inReplyTo ? 'reply' : 'message'} to ${who}${more} in ${seconds} s`;
}
