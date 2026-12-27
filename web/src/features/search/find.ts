// Finding people, conversations and tasks by what is typed: the rules the
// Ctrl+K palette and the search box in the top bar share, so a name found in
// one is found the same way, in the same order, in the other.
import { keepPreviousData, queryOptions } from '@tanstack/react-query';
import { tasksApi } from '@/shared/api/client';
import { personFacts, rankBy, type PersonLike } from '@/shared/utils/peopleSearch';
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

/** Channels and group conversations that match by name; a chat with one person is found as that person. */
export function findConversations<T extends FindableConversation>(conversations: T[], term: string): T[] {
  return rank(
    conversations.filter((c) => c.type !== 'dm'),
    term,
    (c) => [c.name]
  );
}

/** Tasks that match by title or key (TEA-12), best first. */
export function findTasks<T extends FindableTask>(tasks: T[], term: string): T[] {
  return rank(tasks, term, (t) => [t.title, t.key]);
}

/** The chat you already have with somebody, if there is one. */
export function directChatWith<T extends FindableConversation>(conversations: T[], personId: string): T | undefined {
  return conversations.find((c) => c.type === 'dm' && c.counterpartId === personId);
}

/** An unread count as a badge shows it. */
export const unreadText = (n: number) => (n > 9 ? '9+' : String(n));

/** How many matching tasks are asked of the server, to rank here. */
export const TASKS_ASKED = 10;

/**
 * The server finds the tasks that match, among everything the caller may see.
 * One query for both the palette and the box, so what one has fetched the
 * other shows at once.
 */
export const taskSearch = (term: string) =>
  queryOptions({
    queryKey: ['tasks', 'find', term],
    queryFn: () => tasksApi.list({ search: term, limit: TASKS_ASKED }),
    enabled: term !== '',
    staleTime: 30_000,
    placeholderData: keepPreviousData,
  });
