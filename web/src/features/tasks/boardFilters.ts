// What narrows the task board in the browser, beyond what the server is asked
// for: words in the title or key, a priority, and when it is due.

export type MineAs = 'all' | 'assigned' | 'created' | 'added';
export type Mine = 'assigned' | 'created' | 'added';
export type DueFilter = 'any' | 'overdue' | 'week' | 'none';
export type PriorityFilter = 'any' | 'low' | 'medium' | 'high' | 'urgent';

/** What each way a task can be yours is called, the same words everywhere a task says so. */
export const MINE_WORDS: Record<Mine, string> = { assigned: 'Assigned to you', created: 'Created by you', added: 'Following' };

interface Filterable {
  key?: string;
  title: string;
  status: string;
  priority: string;
  dueDate?: string | null;
}

/** Whether a task's title or key has every word typed, in any order. */
export function matchesSearch(task: Filterable, query: string): boolean {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const about = `${task.key ?? ''} ${task.title}`.toLowerCase();
  return words.every((w) => about.includes(w));
}

/** The end of this week: Sunday night, here. */
function endOfWeek(now: Date): Date {
  const end = new Date(now);
  end.setHours(23, 59, 59, 999);
  end.setDate(end.getDate() + ((7 - end.getDay()) % 7));
  return end;
}

export function matchesDue(task: Filterable, due: DueFilter, now = new Date()): boolean {
  if (due === 'any') return true;
  if (due === 'none') return !task.dueDate;
  if (!task.dueDate || task.status === 'done') return false;
  const at = new Date(task.dueDate);
  if (due === 'overdue') return at < now;
  return at >= now && at <= endOfWeek(now);
}

export const matchesPriority = (task: Filterable, priority: PriorityFilter) => priority === 'any' || task.priority === priority;

/** Which of their own tasks somebody last chose to see, kept on this device; all of them at first. */
export function rememberedMineAs(userId: string | undefined): MineAs {
  try {
    const saved = localStorage.getItem(`teamup.tasks.mineAs.${userId ?? ''}`);
    if (saved === 'all' || saved === 'assigned' || saved === 'created' || saved === 'added') return saved;
  } catch {
    // Storage may be off; the default is fine.
  }
  return 'all';
}

export function rememberMineAs(userId: string | undefined, value: MineAs) {
  try {
    localStorage.setItem(`teamup.tasks.mineAs.${userId ?? ''}`, value);
  } catch {
    // Not remembered, then.
  }
}

/** Which tasks the board shows: your own, your team's, or everybody's. */
export type BoardScope = 'mine' | 'team' | 'all';

/**
 * How a task is yours on a board that mixes your work with everybody else's:
 * assigned to you, or followed. Work you created for somebody else is theirs,
 * so it is left out (the owner listed exactly these two kinds, 13 December 2026).
 */
export function ownKinds(mine: readonly Mine[] | null | undefined): Mine[] {
  const kinds = mine ?? [];
  return (['assigned', 'added'] as const).filter((k) => kinds.includes(k));
}

/**
 * Orders one column's tasks so the viewer's own come first: assigned to them,
 * then followed, then everybody else's, each group in the order given.
 */
export function ownFirst<T extends { mine?: Mine[] | null }>(tasks: T[]): T[] {
  const rank = (t: T) => {
    const kinds = ownKinds(t.mine);
    return kinds.includes('assigned') ? 0 : kinds.includes('added') ? 1 : 2;
  };
  // Array.prototype.sort is stable, so each group keeps the server's order.
  return [...tasks].sort((a, b) => rank(a) - rank(b));
}

const SCOPES: readonly BoardScope[] = ['mine', 'team', 'all'];

/**
 * The board's scope: the address first, then what this person chose last, then
 * All tasks. Team tasks is only for somebody who manages somebody; asked for by
 * anybody else, it is All tasks.
 */
export function resolveBoardScope({
  address,
  remembered,
  managesSomebody,
}: {
  address: string | null;
  remembered: string | null;
  managesSomebody: boolean;
}): BoardScope {
  const allowed = (s: string | null): s is BoardScope =>
    !!s && (SCOPES as readonly string[]).includes(s) && (s !== 'team' || managesSomebody);
  const known = (s: string | null) => !!s && (SCOPES as readonly string[]).includes(s);
  if (known(address)) return allowed(address) ? address : 'all';
  if (allowed(remembered)) return remembered;
  return 'all';
}

/** Which scope somebody last picked on the board, kept on this device. */
export function rememberedBoardScope(userId: string | undefined): string | null {
  try {
    return localStorage.getItem(`teamup.tasks.scope.${userId ?? ''}`);
  } catch {
    // Storage may be off; the default is fine.
    return null;
  }
}

export function rememberBoardScope(userId: string | undefined, value: BoardScope) {
  try {
    localStorage.setItem(`teamup.tasks.scope.${userId ?? ''}`, value);
  } catch {
    // Not remembered, then.
  }
}
