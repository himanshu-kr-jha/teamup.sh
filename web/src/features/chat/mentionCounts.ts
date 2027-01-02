/**
 * The red count beside a conversation: how many unread messages name you.
 *
 * The server counts them with the conversation list (mentionCount) and says,
 * on each message arriving live, whom it names (mentions). These keep the
 * list's copy right between reads of it, the same way the plain unread count
 * is kept: counted as frames arrive rather than re-read.
 */

interface Counted {
  id: string;
  mentionCount?: number;
}

/** One more for the conversation a message naming `me` arrived in; the same list when it names somebody else. */
export function countIncomingMention<T extends Counted>(
  list: T[],
  incoming: { channelId: string; mentions?: string[] },
  me: string
): T[] {
  if (!incoming.mentions?.includes(me)) return list;
  let found = false;
  const next = list.map((c) => {
    if (c.id !== incoming.channelId) return c;
    found = true;
    return { ...c, mentionCount: (c.mentionCount ?? 0) + 1 };
  });
  return found ? next : list;
}

/** No mentions left in a conversation you have just read; the same list when there were none. */
export function clearMentionCount<T extends Counted>(list: T[], id: string): T[] {
  if (!list.some((c) => c.id === id && c.mentionCount)) return list;
  return list.map((c) => (c.id === id && c.mentionCount ? { ...c, mentionCount: 0 } : c));
}
