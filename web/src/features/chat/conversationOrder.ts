import type { QueryClient } from '@tanstack/react-query';

/**
 * The conversation list puts the ones in use first: the latest message on top,
 * and a conversation nobody writes in sinks. One that never had a message
 * counts from when it was made, so a new one is found at the top.
 */

interface Ordered {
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
    const now = c.lastMessageAt ? Date.parse(c.lastMessageAt) : 0;
    if (now >= when) return c;
    changed = true;
    return { ...c, lastMessageAt: new Date(when).toISOString() };
  });
  return changed ? next : list;
}

/** Moves a conversation up in the list in hand, wherever it is shown. */
export function touchConversation(queryClient: QueryClient, channelId: string, at: string | undefined) {
  queryClient.setQueryData(['channels'], (old: any) => {
    if (!old?.data) return old;
    const data = touched(old.data, channelId, at || new Date().toISOString());
    return data === old.data ? old : { ...old, data };
  });
  // The list is read again when the socket comes up, to catch what was missed.
  // If that read is still on its way, the server answered it before this
  // message existed, and the answer would put the list back as it was. Ask
  // again: the new read starts after the message and replaces the old one.
  if (queryClient.isFetching({ queryKey: ['channels'] }) > 0) {
    void queryClient.invalidateQueries({ queryKey: ['channels'] });
  }
}
