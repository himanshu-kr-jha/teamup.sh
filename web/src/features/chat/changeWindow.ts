import { useEffect, useState } from 'react';

/**
 * How long a message can be edited or deleted after it was sent, by anybody.
 * The server holds the same three minutes, and refuses a change after them.
 */
export const CHANGE_WINDOW_MS = 3 * 60 * 1000;

/** Milliseconds left to change a message sent at createdAt, never below 0. */
export function changeTimeLeft(createdAt: string, now: number = Date.now()): number {
  const sent = Date.parse(createdAt);
  if (!sent) return 0;
  return Math.max(0, sent + CHANGE_WINDOW_MS - now);
}

/**
 * Whether a message can still be changed, kept right as time passes: it turns
 * false the moment the three minutes are up, with nothing else on the page
 * needing to change for the menu to know.
 */
export function useStillChangeable(createdAt: string): boolean {
  const [, tick] = useState(0);
  useEffect(() => {
    const left = changeTimeLeft(createdAt);
    if (left <= 0) return;
    const timer = window.setTimeout(() => tick((n) => n + 1), left + 50);
    return () => window.clearTimeout(timer);
  }, [createdAt]);
  return changeTimeLeft(createdAt) > 0;
}
