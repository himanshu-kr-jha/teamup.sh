/**
 * Where the "New messages" line goes in a conversation just opened: above the
 * oldest of the messages that were unread when it was opened. The server
 * counts what others wrote since you last read, so your own words and the
 * call events the conversation writes itself are passed over.
 */
export function firstNewMessageId(
  messages: ReadonlyArray<{ id: string; userId: string; kind?: string }>,
  unread: number,
  me: string | undefined
): string | undefined {
  if (unread <= 0) return undefined;
  let left = unread;
  let first: string | undefined;
  for (let i = messages.length - 1; i >= 0 && left > 0; i--) {
    const msg = messages[i];
    if (msg.userId === me || msg.kind === 'event') continue;
    first = msg.id;
    left--;
  }
  return first;
}
