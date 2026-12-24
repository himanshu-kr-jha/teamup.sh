import type { BotAuthor } from './types';

interface MaybeBot {
  userId: string;
  kind?: string;
  bot?: BotAuthor;
}

/** Something a feed posted rather than a person: it has no person to show. */
export const isBotMessage = (m: Pick<MaybeBot, 'kind'>) => m.kind === 'bot';

/**
 * Who a run of messages belongs to. Every bot message carries the same nil
 * user id, so a bot is told apart by its feed (or, once the feed is deleted,
 * by its name) rather than by `userId`.
 */
export function authorKey(m: MaybeBot): string {
  if (!isBotMessage(m)) return m.userId;
  if (m.bot?.feedId) return `bot:${m.bot.feedId}`;
  return `bot:name:${m.bot?.name ?? ''}`;
}

/**
 * What can be done to a bot message: nobody edits it, and it is deleted at any
 * time, with no three-minute window, by those who administer its conversation.
 */
export function botActions(administers: boolean): { canEdit: false; canDelete: boolean } {
  return { canEdit: false, canDelete: administers };
}
