// Finding people, conversations and tasks by what is typed: the rules the
// Ctrl+K palette and the search box in the top bar share, so a name found in
// one is found the same way, in the same order, in the other.
import { keepPreviousData, queryOptions } from '@tanstack/react-query';
import { tasksApi } from '@/shared/api/client';
import { fold, matches, personFacts, rankBy, type PersonLike } from '@/shared/utils/peopleSearch';
import { rank } from '@/features/shortcuts/rank';

/** A person as the people list has them. */
export interface FindablePerson extends PersonLike {
  id: string;
  isActive?: boolean;
}

/** A conversation as the conversation list has it. */
export interface FindableConversation {
  id: string;
  name?: string | null;
  type: string;
  unreadCount?: number;
  counterpartId?: string;
}

/** A task as the task list has it. */
export interface FindableTask {
  id: string;
  title: string;
  key?: string | null;
}

/**
 * Everybody else who matches, best first: by name, then by email, company role
 * or team. Yourself and anybody deactivated are left out, as nobody opens a
 * chat with either.
 */
export function findPeople<T extends FindablePerson>(people: T[], term: string, selfId: string | undefined): T[] {
  const others = people.filter((p) => p.id !== selfId && p.isActive !== false);
  return rankBy(others, term, (p) => personFacts(p));
}

/** Words that find your own chat besides your name, as WhatsApp's "You". */
const YOU_WORDS = ['you', 'me', 'myself'];

/**
 * Whether what is typed finds your own chat: your name or email, or a start of
 * "you", "me" or "myself" (one letter is not enough, or every "y" would).
 */
export function findsYou(me: FindablePerson | null | undefined, term: string): boolean {
  if (!me) return false;
  const t = fold(term.trim());
  if (!t) return false;
  if (YOU_WORDS.some((w) => w === t || (t.length >= 2 && w.startsWith(t)))) return true;
  return matches(personFacts(me), term);
}

/** Channels and group conversations that match by name; a chat with one person is found as that person. */
export function findConversations<T extends FindableConversation>(conversations: T[], term: string): T[] {
  return rank(
    conversations.filter((c) => c.type !== 'dm' && c.type !== 'self'),
    term,
    (c) => [c.name]
  );
}

/** Tasks that match by title or key (TEA-12), best first. */
export function findTasks<T extends FindableTask>(tasks: T[], term: string): T[] {
  return rank(tasks, term, (t) => [t.title, t.key]);
}

/** The chat you already have with somebody, or with yourself, if there is one. */
export function directChatWith<T extends FindableConversation>(conversations: T[], personId: string): T | undefined {
  // Your own chat is "with" you: its counterpart is you.
  return conversations.find((c) => (c.type === 'dm' || c.type === 'self') && c.counterpartId === personId);
}

/** An unread count as a badge shows it. */
export const unreadText = (n: number) => (n > 9 ? '9+' : String(n));

/** How many matching tasks are asked of the server, to rank here. */
export const TASKS_ASKED = 10;

/**
 * Fewest letters the server is asked about. People and groups are found from
 * the first letter, from lists the app holds; messages, files and tasks only
 * from three. A one- or two-letter piece of a word matches almost everything
 * and is the most expensive search there is: no trigram index can answer it,
 * and at 1,000 users the box's prefix searches were what saturated PostgreSQL
 * (load test, 28 Dec 2026).
 */
export const SERVER_MIN_LETTERS = 3;

/**
 * How long typing must pause before the server is asked. Long enough that a
 * word typed at an ordinary pace (150 to 250 ms a letter) is asked about once,
 * when it is finished, rather than at each pause for breath inside it.
 */
export const SERVER_PAUSE_MS = 400;

/** Whether what is typed is worth asking the server about. */
export const asksServer = (term: string) => term.trim().length >= SERVER_MIN_LETTERS;

/**
 * How long an answer is good for: going back to words just searched, or
 * opening the box again, shows it without asking again.
 */
export const SEARCH_FRESH_MS = 30_000;

/**
 * The server finds the tasks that match, among everything the caller may see,
 * with a query made for it rather than the board's. One query for both the
 * palette and the box, so what one has fetched the other shows at once. A
 * request for words since replaced is cancelled.
 */
export const taskSearch = (term: string) =>
  queryOptions({
    queryKey: ['tasks', 'find', term],
    queryFn: ({ signal }) => tasksApi.find({ q: term, limit: TASKS_ASKED }, { signal }),
    enabled: asksServer(term),
    staleTime: SEARCH_FRESH_MS,
    placeholderData: keepPreviousData,
  });
