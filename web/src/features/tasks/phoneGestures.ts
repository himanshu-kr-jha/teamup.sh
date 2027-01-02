/** How long a finger rests on a row before it is a press and hold. */
export const HOLD_MS = 500;
/** How far a finger may wander and still be resting, or not yet be going anywhere. */
const SLOP = 10;

export type Gesture = 'pending' | 'hold' | 'swipe' | 'scroll';

/**
 * What a finger on a phone's task row is doing, from how far it has moved and
 * for how long: resting long enough is a press and hold (the row's menu),
 * moving right more than down is a swipe (mark done), anything else is the
 * page scrolling, which the row leaves alone.
 */
export function gestureOf({ dx, dy, ms }: { dx: number; dy: number; ms: number }): Gesture {
  const far = Math.max(Math.abs(dx), Math.abs(dy)) > SLOP;
  if (!far) return ms >= HOLD_MS ? 'hold' : 'pending';
  return dx > 0 && Math.abs(dx) > Math.abs(dy) * 1.5 ? 'swipe' : 'scroll';
}

/** A swipe that has carried the row a third of its width marks the task done when let go. */
export function swipeDone(dx: number, width: number): boolean {
  return dx >= width / 3;
}

/** The order of the list layout's status sections: what is moving first, as the boards draw it. */
export const LIST_ORDER = ['in_progress', 'in_review', 'todo', 'blocked', 'done'] as const;

/** Status sections in the list's order; any other grouping as it came. */
export function listOrdered<T extends { id: string; status?: string }>(groups: T[]): T[] {
  if (!groups.every((g) => g.status)) return groups;
  const at = (g: T) => (LIST_ORDER as readonly string[]).indexOf(g.status!);
  return [...groups].sort((a, b) => at(a) - at(b));
}
