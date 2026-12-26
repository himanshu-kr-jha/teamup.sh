import type { Message as Frame, WSMessageType } from '@/shared/types/protocol';
import type { FeedCardData } from './types';

/**
 * A feed's message showing a new card: the badge of a change's thread moving on
 * (.scratch/feeds/design-stage-3.md, section 6). Not an edit, so it has a frame
 * of its own: the text and the edit time stay as they were.
 */
export interface CardFrame {
  channelId: string;
  messageId: string;
  card: FeedCardData;
}

/** A chat.card frame's payload, or null when it is not one. */
export function cardFrame(payload: unknown): CardFrame | null {
  const p = payload as Partial<CardFrame> | null | undefined;
  if (!p || typeof p.messageId !== 'string' || !p.messageId || !p.card || typeof p.card !== 'object') return null;
  return { channelId: p.channelId ?? '', messageId: p.messageId, card: p.card };
}

/** The message with its new card, and nothing else changed. */
export function applyCardUpdate<T extends { card?: FeedCardData }>(message: T, card: FeedCardData): T {
  return { ...message, card };
}

type Subscribe = (type: WSMessageType, handler: (msg: Frame) => void) => () => void;

/**
 * Moves a card wherever its message is shown when the server says it changed.
 * `patch` is the page's own: it finds the message in the timeline, older
 * history and an open thread.
 */
export function watchCardUpdates<T extends { card?: FeedCardData }>(
  on: Subscribe,
  patch: (messageId: string, update: (message: T) => T) => void
): () => void {
  return on('chat.card', (msg) => {
    const frame = cardFrame(msg.payload);
    if (!frame) return;
    patch(frame.messageId, (m) => applyCardUpdate(m, frame.card));
  });
}
