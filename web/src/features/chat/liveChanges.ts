import type { QueryClient } from '@tanstack/react-query';
import type { Message as Frame, WSMessageType } from '@/shared/types/protocol';

/** An edit arrives as a partial chat.message with no author. See ticket 31. */
export function isEditFrame(frame: { userId?: string }): boolean {
  return !frame.userId;
}

/**
 * An edit, or a file its sender removed: the same partial frame. A removal
 * carries the message's whole list of files, the removed one as `{id, removed}`,
 * and no edit time, so the text and when it was last edited stay as they were.
 */
export function applyEdit<T>(
  message: T,
  edit: { content: string; editedAt?: string; attachments?: unknown[] | null }
): T {
  const files = edit.attachments && edit.attachments.length > 0 ? edit.attachments : null;
  if (files && !edit.editedAt) return { ...message, content: edit.content, attachments: files };
  const next = { ...message, content: edit.content, editedAt: edit.editedAt };
  return files ? { ...next, attachments: files } : next;
}

/** One file of a message taken back by its sender, in its place. */
export function applyFileRemoved<T extends { attachments?: Array<{ id: string }> | null }>(message: T, attachmentId: string): T {
  if (!message.attachments) return message;
  return {
    ...message,
    attachments: message.attachments.map((a) => (a.id === attachmentId ? { id: a.id, removed: true } : a)),
  };
}

export function applyDelete<T>(message: T, at: string): T {
  return { ...message, deletedAt: at, content: '', attachments: [] };
}

type Subscribe = (type: WSMessageType, handler: (msg: Frame) => void) => () => void;

/**
 * Keeps what is cached right for screens that are not open. The chat page patches
 * what is on screen and always re-reads a conversation when opened, but a closed
 * thread would otherwise show an edited or deleted message from cache for minutes.
 * Stale, not refetched: nothing is fetched until somebody looks.
 */
export function watchChatChanges(on: Subscribe, client: QueryClient): () => void {
  const threadsChanged = () => {
    client.invalidateQueries({ queryKey: ['thread'], refetchType: 'none' });
  };
  const unsubscribers = [
    on('chat.membership.changed', () => {
      client.invalidateQueries({ queryKey: ['channels'] });
    }),
    on('chat.delete', threadsChanged),
    // A change's thread moved its first message's badge on.
    on('chat.card', threadsChanged),
    on('chat.message', (msg) => {
      const payload = msg.payload as { message?: { userId?: string } };
      if (payload?.message && isEditFrame(payload.message)) threadsChanged();
    }),
  ];
  return () => unsubscribers.forEach((unsubscribe) => unsubscribe());
}
