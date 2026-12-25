/**
 * Where a feed's alert opens. One from a change's thread (it has a threadId)
 * opens its reply there, with the thread beside the conversation; one that
 * is a thread's first message, or no thread's, opens the conversation as
 * any channel notification does: null.
 */
export function feedAlertPath(n: { type: string; data?: Record<string, unknown> | null }): string | null {
  const data = n.data ?? {};
  const { channelId, messageId, threadId } = data as { channelId?: unknown; messageId?: unknown; threadId?: unknown };
  if (n.type !== 'feed.alert' || typeof channelId !== 'string' || typeof messageId !== 'string' || !threadId) {
    return null;
  }
  return `/chat/${encodeURIComponent(channelId)}?message=${encodeURIComponent(messageId)}`;
}
