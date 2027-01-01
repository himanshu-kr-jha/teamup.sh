/**
 * Hiding a conversation (owner, 31 Dec 2026), as Slack's "Close conversation":
 * a conversation with a person, or a feed's, taken out of your own list. Nothing
 * is deleted and the other side notices nothing.
 *
 * The server says which are hidden (`hidden`, as of `hiddenAt`) and still lists
 * them, so a link to one opens it. The list leaves them out. It comes back when
 * anything new is said in it: the server works that out on the next read, and
 * the list in hand, which follows the socket, sees it in `touched`.
 */

export interface Hideable {
  id: string;
  type?: string;
  hidden?: boolean;
  hiddenAt?: string | null;
}

/** A conversation with a person, or a feed's; channels are left instead and your own chat is pinned. */
export function canHide(c: { type?: string }): boolean {
  return c.type === 'dm' || c.type === 'feed';
}

export function isHidden(c: { hidden?: boolean }): boolean {
  return !!c.hidden;
}

/** What the list shows: everything but the hidden ones, apart from the one open. */
export function listedConversations<T extends Hideable>(list: T[], openId: string | null | undefined): T[] {
  return list.filter((c) => !isHidden(c) || c.id === openId);
}

export function withHidden<T extends Hideable>(list: T[], id: string, hiddenAt: string): T[] {
  return list.map((c) => (c.id === id ? { ...c, hidden: true, hiddenAt } : c));
}

export function withShown<T extends Hideable>(list: T[], id: string): T[] {
  return list.map((c) => (c.id === id ? { ...c, hidden: false, hiddenAt: null } : c));
}

/**
 * A message sent at `at` landed in this conversation: one hidden before it is
 * shown again. The server stamps a hide no earlier than the latest message, so
 * anything later is new; compared to the millisecond, as JavaScript reads times.
 */
export function shownByMessage<T extends Hideable>(c: T, at: number): T {
  if (!c.hidden) return c;
  const hiddenAt = c.hiddenAt ? Date.parse(c.hiddenAt) : 0;
  return at >= hiddenAt ? { ...c, hidden: false } : c;
}
