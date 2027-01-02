/**
 * The red count beside a conversation: how many unread messages name you.
 *
 * The server counts them with the conversation list (mentionCount, of which
 * threadMentionCount are in thread replies) and says, on each message arriving
 * live, whom it names (mentions). These keep the list's copy right between
 * reads of it, the same way the plain unread count is kept: counted as frames
 * arrive rather than re-read.
 */

interface Counted {
  id: string;
  mentionCount?: number;
  /** The part of mentionCount in thread replies: read by reading the thread, not the timeline. */
  threadMentionCount?: number;
}

/** One more for the conversation a message naming `me` arrived in; the same list when it names somebody else. */
export function countIncomingMention<T extends Counted>(
  list: T[],
  incoming: { channelId: string; mentions?: string[]; replyTo?: string },
  me: string
): T[] {
  if (!incoming.mentions?.includes(me)) return list;
  let found = false;
  const next = list.map((c) => {
    if (c.id !== incoming.channelId) return c;
    found = true;
    return {
      ...c,
      mentionCount: (c.mentionCount ?? 0) + 1,
      ...(incoming.replyTo ? { threadMentionCount: (c.threadMentionCount ?? 0) + 1 } : {}),
    };
  });
  return found ? next : list;
}

/**
 * What is left after reading a conversation's timeline: the mentions still
 * waiting in its threads. The same list when there is nothing to clear.
 */
export function clearMentionCount<T extends Counted>(list: T[], id: string): T[] {
  const left = (c: T) => Math.min(c.threadMentionCount ?? 0, c.mentionCount ?? 0);
  if (!list.some((c) => c.id === id && (c.mentionCount ?? 0) > left(c))) return list;
  return list.map((c) => (c.id === id && (c.mentionCount ?? 0) > left(c) ? { ...c, mentionCount: left(c) } : c));
}

/**
 * Whether an edit could move your red count: it names you now, or the
 * conversation already counts mentions of you that it may have taken out. An
 * edit's frame says whom the message names now but not whom it named before,
 * so the list is read again rather than counted.
 */
export function editMovesMentions<T extends Counted>(
  list: T[] | undefined,
  edit: { channelId: string; mentions?: string[] },
  me: string
): boolean {
  if (edit.mentions?.includes(me)) return true;
  return !!list?.some((c) => c.id === edit.channelId && (c.mentionCount ?? 0) > 0);
}
