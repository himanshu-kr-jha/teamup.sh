import type { BotAuthor, FeedCardData } from '@/features/feeds/types';

/** Somebody as a message shows them. */
export interface Person {
  id: string;
  name: string;
  avatar?: string;
}

/** One thread as the Threads panel lists it. */
export interface ThreadSummary {
  root: Message;
  replyCount: number;
  lastReplyAt: string;
  lastReply?: Message;
  /** The root's author, then the people who answered, in the order they joined in. */
  participants: Person[];
  /** Replies by others since you last read the thread or answered in it. */
  unread: number;
}

export interface Message {
  id: string;
  channelId: string;
  userId: string;
  userName: string;
  userAvatar?: string;
  content: string;
  attachments: any[];
  /** The thread root this is a reply to. Absent on a top-level message. */
  replyTo?: string;
  /** Passed on from another conversation. */
  forwarded?: boolean;
  /** How many replies hang off this message. Only ever set on a root. */
  replyCount?: number;
  /** When this message's thread last moved. */
  lastReplyAt?: string;
  /** Up to three of the people who answered in its thread, the most recent first. */
  repliers?: Person[];
  /** On a message arriving live: the ids of the people it names. */
  mentions?: string[];
  reactions: Record<string, string[]>;
  createdAt: string;
  editedAt?: string;
  deletedAt?: string;
  /** How many other people in the channel have read it. */
  readCount?: number;
  /**
   * "user" for something somebody wrote, "event" for something that happened
   * (a missed call, say), "mail_card" for a mail somebody shared (its content
   * is the card as JSON) and "bot" for something a feed posted. Absent on
   * older messages, which are all "user".
   */
  kind?: string;
  /** Who a "bot" message is from. There is no person: its userId is the nil one. */
  bot?: BotAuthor;
  /** What a feed posted, drawn as a card. */
  card?: FeedCardData;
  pending?: boolean;
  /**
   * The id it was drawn under while sending, kept once the server's id replaces
   * it, so its row stays the same row: a menu opened on a message that was
   * still sending stays open, and offers Forward once it has gone.
   */
  clientKey?: string;
}

/** How long a found message stays lit. */
export const FOUND_LIT_MS = 3000;
