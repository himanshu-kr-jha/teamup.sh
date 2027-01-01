import type { QueryClient } from '@tanstack/react-query';
import { shownByMessage, type Hideable } from './hidden';

/**
 * The conversation list puts the ones in use first: the latest message on top,
 * and a conversation nobody writes in sinks. One that never had a message
 * counts from when it was made, so a new one is found at the top.
 */

interface Ordered extends Hideable {
  id: string;
  createdAt?: string;
  lastMessageAt?: string | null;
}

const activity = (c: Ordered) => Date.parse(c.lastMessageAt || c.createdAt || '') || 0;

/** Newest activity first. Equal ones keep the order they came in. */
export function byRecentActivity<T extends Ordered>(list: T[]): T[] {
  return list
    .map((c, i) => ({ c, i, at: activity(c) }))
    .sort((a, b) => b.at - a.at || a.i - b.i)
    .map((x) => x.c);
}

/**
 * The list with one conversation's latest message moved to `at`. Never moved
 * back: frames can arrive out of order, and a late one is not newer.
 */
export function touched<T extends Ordered>(list: T[], channelId: string, at: string): T[] {
  const when = Date.parse(at);
  if (!when) return list;
  let changed = false;
  const next = list.map((c) => {
    if (c.id !== channelId) return c;
    // Something new said in a conversation somebody hid brings it back.
    const shown = shownByMessage(c, when);
    const now = c.lastMessageAt ? Date.parse(c.lastMessageAt) : 0;
    if (now >= when) {
      if (shown !== c) changed = true;
      return shown;
    }
    changed = true;
    return { ...shown, lastMessageAt: new Date(when).toISOString() };
  });
  return changed ? next : list;
}

/**
 * Moves a conversation up in the list in hand, wherever it is shown.
 *
 * A read of the list already on its way may have been answered before this
 * message, and landing after it would put back what it changed: the order, the
 * unread count, and a hidden conversation the message brought back, as on a
 * second device that re-reads its list when the first one hides it. So that
 * read is done again; invalidating cancels the one on its way. Only then: on
 * every message it would be a read of the whole list for everybody connected.
 */
export function touchConversation(queryClient: QueryClient, channelId: string, at: string | undefined) {
  queryClient.setQueryData(['channels'], (old: any) => {
    if (!old?.data) return old;
    const data = touched(old.data, channelId, at || new Date().toISOString());
    return data === old.data ? old : { ...old, data };
  });
  if (queryClient.getQueryState(['channels'])?.fetchStatus === 'fetching') {
    void queryClient.invalidateQueries({ queryKey: ['channels'], exact: true });
  }
}
