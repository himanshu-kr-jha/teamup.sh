// The board asks the server for one page of each column, with every column's
// total, instead of the whole organization's tasks: the server searches,
// filters and counts, so the totals and the search cover every task, not just
// the cards loaded.

import { ownKinds, type DueFilter, type Mine, type PriorityFilter } from './boardFilters';
import type { BoardFilter, SortBy } from './boardState';

/** How many cards of each column the board loads at first, and adds on "Show more". */
export const BOARD_PAGE = 50;

/** The most moved cards the board asks the server to keep in view (its limit). */
const MAX_MOVED = 100;

/** One answer of the board: a page of each column, and how many each holds in all. */
export interface BoardPage<T extends { id: string; status: string } = { id: string; status: string }> {
  tasks: T[];
  totals: Record<string, number>;
  /** How many tasks of each column you have unread news about, loaded or not. */
  updated?: Record<string, number>;
}

/** The end of this week: Sunday night, here. */
export function endOfWeek(now: Date): Date {
  const end = new Date(now);
  end.setHours(23, 59, 59, 999);
  end.setDate(end.getDate() + ((7 - end.getDay()) % 7));
  return end;
}

export interface BoardAsk {
  /** A status, or 'all'. */
  status: string;
  search: string;
  /** A label's id, or 'all'. */
  labelId: string;
  priority: PriorityFilter;
  due: DueFilter;
  /** How far each column has been shown, where it is more than one page. */
  shown: Record<string, number>;
  /** Cards moved on this board, kept in view wherever they now sort. */
  include: string[];
  /** Project ids, and 'none' for no project; empty or left out is every project. */
  projects?: string[];
  /** Whose tasks: a person's id, or 'all' or left out for anybody's. */
  personId?: string;
  /** How each column is ordered; the board's own order when left out. */
  sort?: SortBy;
  /** Cards per column at first, when not BOARD_PAGE. */
  pageSize?: number;
  /** Only the tasks you have unread news about, whatever else is asked. */
  updated?: boolean;
}

/** What to ask the server for, beyond the scope. */
export function boardParams(ask: BoardAsk, now = new Date()): Record<string, string | number | string[]> {
  const page = ask.pageSize ?? BOARD_PAGE;
  const params: Record<string, string | number | string[]> = { limit: page };
  if (ask.status !== 'all') params.status = ask.status;
  const search = ask.search.trim().split(/\s+/).filter(Boolean).join(' ');
  if (search) params.search = search;
  if (ask.labelId !== 'all') params.labelId = ask.labelId;
  if (ask.priority !== 'any') params.priority = ask.priority;
  if (ask.due !== 'any') {
    params.due = ask.due;
    // Only the browser knows when this person's week ends.
    if (ask.due === 'week') params.dueBy = endOfWeek(now).toISOString();
  }
  if (ask.projects && ask.projects.length > 0) params.projectId = ask.projects;
  if (ask.personId && ask.personId !== 'all') params.assigneeId = ask.personId;
  if (ask.sort && ask.sort !== 'manual') params.sort = ask.sort;
  for (const [status, n] of Object.entries(ask.shown)) {
    if (n > page) params[`limit.${status}`] = n;
  }
  if (ask.include.length > 0) params.include = ask.include.join(',');
  if (ask.updated) params.updated = 1;
  return params;
}

/** One more page of a column. */
export function showMore(shown: Record<string, number>, status: string): Record<string, number> {
  return { ...shown, [status]: (shown[status] ?? BOARD_PAGE) + BOARD_PAGE };
}

/** The loaded cards of one column, in the server's order. */
export function columnOf<T extends { id: string; status: string }>(page: BoardPage<T> | undefined, status: string): T[] {
  return (page?.tasks ?? []).filter((t) => t.status === status);
}

/** How many cards a column has that are not loaded. */
export function remainingIn(page: BoardPage | undefined, status: string): number {
  if (!page) return 0;
  return Math.max(0, (page.totals[status] ?? 0) - columnOf(page, status).length);
}

/**
 * A card moved before the server has answered: it changes column and the two
 * counts change with it, so a drop lands at once. Given the board's order it
 * goes where the server will put it: among the loaded cards where it sorts, or
 * after them when it sorts past them all (the server keeps a moved card in
 * view there). A card the board does not hold, or one already in that column,
 * changes nothing.
 */
export function moveOnBoard<T extends { id: string; status: string }>(
  page: BoardPage<T>,
  id: string,
  status: string,
  order?: (a: T, b: T) => number
): BoardPage<T> {
  const task = page.tasks.find((t) => t.id === id);
  if (!task || task.status === status) return page;
  const totals = { ...page.totals };
  totals[task.status] = Math.max(0, (totals[task.status] ?? 0) - 1);
  totals[status] = (totals[status] ?? 0) + 1;
  const moved = { ...task, status };
  if (!order) return { ...page, tasks: page.tasks.map((t) => (t.id === id ? moved : t)), totals };

  const rest = page.tasks.filter((t) => t.id !== id);
  let at = rest.findIndex((t) => t.status === status && order(moved, t) < 0);
  if (at < 0) {
    // After the column's last loaded card, or where the column would be.
    const last = rest.map((t) => t.status).lastIndexOf(status);
    at = last >= 0 ? last + 1 : rest.length;
  }
  return { ...page, tasks: [...rest.slice(0, at), moved, ...rest.slice(at)], totals };
}

interface Ordered {
  id: string;
  createdAt: string;
  updatedAt?: string;
  priority?: string;
  dueDate?: string | null;
  position?: number;
  mine?: Mine[] | null;
}

const PRIORITY_RANK: Record<string, number> = { urgent: 0, high: 1, medium: 2, low: 3 };

/** The server's order for each sort, before its own tie-breakers. */
function bySort(sort: SortBy): (a: Ordered, b: Ordered) => number {
  const time = (s?: string | null) => (s ? Date.parse(s) : NaN);
  switch (sort) {
    case 'priority':
      return (a, b) => (PRIORITY_RANK[a.priority ?? ''] ?? 4) - (PRIORITY_RANK[b.priority ?? ''] ?? 4);
    case 'due':
      // Soonest first; no due date last.
      return (a, b) => {
        const x = time(a.dueDate);
        const y = time(b.dueDate);
        if (Number.isNaN(x) || Number.isNaN(y)) return Number(Number.isNaN(x)) - Number(Number.isNaN(y));
        return x - y;
      };
    case 'updated':
      return (a, b) => (time(b.updatedAt) || 0) - (time(a.updatedAt) || 0);
    case 'created':
      return (a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt);
    default:
      return () => 0;
  }
}

/**
 * The order the server pages a column in: what the viewer has unread news
 * about first, then on a board of everybody's work the viewer's own (assigned
 * to them, then followed), then by position and newest first.
 */
export function boardOrder(yoursFirst: boolean, sort: SortBy = 'manual', news?: { has: (id: string) => boolean }) {
  const sorted = bySort(sort);
  const fresh = (t: Ordered) => (news?.has(t.id) ? 0 : 1);
  const rank = (t: Ordered) => {
    if (!yoursFirst) return 0;
    const kinds = ownKinds(t.mine);
    return kinds.includes('assigned') ? 0 : kinds.includes('added') ? 1 : 2;
  };
  return (a: Ordered, b: Ordered) =>
    fresh(a) - fresh(b) ||
    rank(a) - rank(b) ||
    sorted(a, b) ||
    (a.position ?? 0) - (b.position ?? 0) ||
    Date.parse(b.createdAt) - Date.parse(a.createdAt) ||
    (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/** The cards moved on this board, each once, the latest kept when there are too many. */
export function withMoved(moved: string[], id: string): string[] {
  return [...moved.filter((m) => m !== id), id].slice(-MAX_MOVED);
}

/**
 * Why a board shows no task, so it can say so in words that fit: nothing
 * matches what was asked for (a search or a filter), nothing with news is
 * waiting, a ready-made view with a filter of its own (Overdue, Blocked) has
 * nothing in it, or nothing is here yet. Null while there are tasks, or none loaded.
 */
export function boardEmpty(facts: {
  loaded: boolean;
  total: number;
  filtered: boolean;
  searching: boolean;
  updatedOnly: boolean;
  viewFiltered?: boolean;
}): 'no-results' | 'caught-up' | 'view-clear' | 'nothing-yet' | null {
  if (!facts.loaded || facts.total > 0) return null;
  if (facts.searching) return 'no-results';
  if (facts.updatedOnly) return 'caught-up';
  if (facts.filtered) return 'no-results';
  return facts.viewFiltered ? 'view-clear' : 'nothing-yet';
}

/** What a ready-made view with a filter of its own says when nothing is in it. */
export function clearViewWords(filter: Pick<BoardFilter, 'due' | 'status'>): { title: string; body: string } {
  if (filter.due === 'overdue') return { title: 'Nothing overdue', body: 'Tasks past their due date and not done show here.' };
  if (filter.status === 'blocked') return { title: 'Nothing blocked', body: 'Tasks waiting on something or somebody show here.' };
  return { title: 'Nothing here', body: 'Tasks that fit this view show here.' };
}
