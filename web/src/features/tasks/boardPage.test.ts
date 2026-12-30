import { describe, expect, it } from 'vitest';
import { BOARD_PAGE, boardOrder, boardParams, columnOf, endOfWeek, moveOnBoard, remainingIn, showMore, withMoved } from './boardPage';

// Wednesday 18 November 2026, noon.
const now = new Date(2026, 10, 18, 12, 0);
const plain = { status: 'all', search: '', labelId: 'all', priority: 'any', due: 'any' } as const;

describe('boardParams', () => {
  it('asks for one page of every column, and nothing it was not given', () => {
    expect(boardParams({ ...plain, shown: {}, include: [] }, now)).toEqual({ limit: BOARD_PAGE });
  });

  it('sends the search, label, priority and due filters to the server', () => {
    expect(
      boardParams({ ...plain, search: '  coupon  round ', labelId: 'l1', priority: 'high', due: 'overdue', shown: {}, include: [] }, now)
    ).toEqual({ limit: BOARD_PAGE, search: 'coupon round', labelId: 'l1', priority: 'high', due: 'overdue' });
  });

  it('due this week says when the week ends here: Sunday night', () => {
    const params = boardParams({ ...plain, due: 'week', shown: {}, include: [] }, now);
    expect(params.due).toBe('week');
    expect(new Date(params.dueBy as string)).toEqual(new Date(2026, 10, 22, 23, 59, 59, 999));
    expect(endOfWeek(new Date(2026, 10, 22, 9))).toEqual(new Date(2026, 10, 22, 23, 59, 59, 999));
  });

  it('a column shown further asks for more of that column only, and keeps the moved cards', () => {
    expect(boardParams({ ...plain, status: 'done', shown: { done: 150, todo: BOARD_PAGE }, include: ['a', 'b'] }, now)).toEqual({
      limit: BOARD_PAGE,
      status: 'done',
      'limit.done': 150,
      include: 'a,b',
    });
  });
});

describe('boardParams for the project filter, a person and a sort', () => {
  it('sends each project once, a person and the sort, and nothing for the defaults', () => {
    expect(boardParams({ ...plain, shown: {}, include: [], projects: ['p1', 'none'], personId: 'u1', sort: 'due' }, now)).toEqual({
      limit: BOARD_PAGE,
      projectId: ['p1', 'none'],
      assigneeId: 'u1',
      sort: 'due',
    });
    expect(boardParams({ ...plain, shown: {}, include: [], projects: [], personId: 'all', sort: 'manual' }, now)).toEqual({ limit: BOARD_PAGE });
  });

  it('asks for a longer first page when told to', () => {
    expect(boardParams({ ...plain, shown: { todo: 150 }, include: [], pageSize: 200 }, now)).toEqual({ limit: 200 });
  });

  it('asks for only the updated tasks when told to', () => {
    expect(boardParams({ ...plain, shown: {}, include: [], updated: true }, now)).toEqual({ limit: BOARD_PAGE, updated: 1 });
  });
});

describe('boardOrder with news', () => {
  const t = (id: string, extra: Record<string, unknown> = {}) => ({ id, createdAt: '2026-11-01T00:00:00Z', ...extra });
  it('puts what you have unread news about first, whatever the sort says, as the server does', () => {
    const list = [t('urgent', { priority: 'urgent' }), t('low', { priority: 'low' }), t('high', { priority: 'high' })];
    expect([...list].sort(boardOrder(false, 'priority', new Set(['low']))).map((x) => x.id)).toEqual(['low', 'urgent', 'high']);
    expect([...list].sort(boardOrder(false, 'priority', new Set())).map((x) => x.id)).toEqual(['urgent', 'high', 'low']);
  });
});

describe('boardOrder with a sort', () => {
  const t = (id: string, extra: Record<string, unknown>) => ({ id, createdAt: '2026-11-01T00:00:00Z', ...extra });
  it('orders by priority, then the board order', () => {
    const list = [t('low', { priority: 'low' }), t('urgent', { priority: 'urgent' }), t('high', { priority: 'high' })];
    expect([...list].sort(boardOrder(false, 'priority')).map((x) => x.id)).toEqual(['urgent', 'high', 'low']);
  });
  it('orders by the soonest due date, with none last', () => {
    const list = [t('none', {}), t('late', { dueDate: '2026-12-01T00:00:00Z' }), t('soon', { dueDate: '2026-11-20T00:00:00Z' })];
    expect([...list].sort(boardOrder(false, 'due')).map((x) => x.id)).toEqual(['soon', 'late', 'none']);
  });
});

describe('showing more', () => {
  it('adds a page to one column', () => {
    expect(showMore({}, 'todo')).toEqual({ todo: 2 * BOARD_PAGE });
    expect(showMore({ todo: 2 * BOARD_PAGE }, 'todo')).toEqual({ todo: 3 * BOARD_PAGE });
  });

  it('says how many a column has beyond what is loaded', () => {
    const page = { tasks: [{ id: '1', status: 'todo' }, { id: '2', status: 'done' }], totals: { todo: 7, done: 1 } };
    expect(remainingIn(page, 'todo')).toBe(6);
    expect(remainingIn(page, 'done')).toBe(0);
    expect(remainingIn(page, 'blocked')).toBe(0);
    expect(remainingIn(undefined, 'todo')).toBe(0);
    expect(columnOf(page, 'todo').map((t) => t.id)).toEqual(['1']);
  });
});

describe('moveOnBoard', () => {
  const page = {
    tasks: [
      { id: '1', status: 'todo' },
      { id: '2', status: 'todo' },
    ],
    totals: { todo: 40, in_progress: 0, in_review: 0, blocked: 0, done: 300 },
  };

  it('moves the card and its count at once, before the server answers', () => {
    const moved = moveOnBoard(page, '1', 'done');
    expect(moved.tasks).toEqual([
      { id: '1', status: 'done' },
      { id: '2', status: 'todo' },
    ]);
    expect(moved.totals).toMatchObject({ todo: 39, done: 301 });
    // Nothing remaining appears or disappears because of a move.
    expect(remainingIn(moved, 'done')).toBe(remainingIn(page, 'done'));
    expect(remainingIn(moved, 'todo')).toBe(remainingIn(page, 'todo'));
  });

  it('puts the card where the server will: in order among the loaded cards, or after them', () => {
    const order = (a: { id: string }, b: { id: string }) => a.id.localeCompare(b.id);
    const board = {
      tasks: [
        { id: 'b', status: 'todo' },
        { id: 'z', status: 'todo' },
        { id: 'a', status: 'done' },
        { id: 'c', status: 'done' },
      ],
      totals: { todo: 2, done: 9 },
    };
    expect(columnOf(moveOnBoard(board, 'b', 'done', order), 'done').map((t) => t.id)).toEqual(['a', 'b', 'c']);
    // It sorts past every loaded card: last, just above "Show more".
    expect(columnOf(moveOnBoard(board, 'z', 'done', order), 'done').map((t) => t.id)).toEqual(['a', 'c', 'z']);
  });

  it('leaves the board alone for a card it does not hold, or one already there', () => {
    expect(moveOnBoard(page, 'elsewhere', 'done')).toBe(page);
    expect(moveOnBoard(page, '1', 'todo')).toBe(page);
  });
});

describe('withMoved', () => {
  it('remembers each moved card once, newest last, up to what the server takes', () => {
    expect(withMoved([], 'a')).toEqual(['a']);
    expect(withMoved(['a', 'b'], 'a')).toEqual(['b', 'a']);
    const many = Array.from({ length: 100 }, (_, i) => `t${i}`);
    const next = withMoved(many, 'new');
    expect(next).toHaveLength(100);
    expect(next[0]).toBe('t1');
    expect(next[next.length - 1]).toBe('new');
  });
});

describe('boardOrder', () => {
  const t = (id: string, createdAt: string, mine: ('assigned' | 'created' | 'added')[] = []) => ({ id, createdAt, mine, position: 0 });

  it('is the server\'s order: yours first on a board of everybody\'s, then newest first', () => {
    const cards = [t('old-mine', '2026-01-01T00:00:00Z', ['assigned']), t('new', '2026-03-01T00:00:00Z'), t('followed', '2026-02-01T00:00:00Z', ['added']), t('created', '2026-04-01T00:00:00Z', ['created'])];
    expect([...cards].sort(boardOrder(true)).map((c) => c.id)).toEqual(['old-mine', 'followed', 'created', 'new']);
    expect([...cards].sort(boardOrder(false)).map((c) => c.id)).toEqual(['created', 'new', 'followed', 'old-mine']);
  });
});
