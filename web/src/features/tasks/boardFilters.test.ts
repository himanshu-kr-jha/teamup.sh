// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import {
  MINE_WORDS,
  matchesDue,
  matchesPriority,
  matchesSearch,
  ownFirst,
  rememberMineAs,
  rememberedMineAs,
  resolveBoardScope,
  type Mine,
} from './boardFilters';

// Wednesday 18 November 2026, noon.
const now = new Date(2026, 10, 18, 12, 0);
const task = (over: Partial<{ key: string; title: string; status: string; priority: string; dueDate: string | null }> = {}) => ({
  key: 'CHK-12',
  title: 'Round coupon discounts',
  status: 'todo',
  priority: 'high',
  dueDate: null,
  ...over,
});

describe('matchesSearch', () => {
  it('finds by every word of the title or the key, in any order', () => {
    expect(matchesSearch(task(), 'coupon round')).toBe(true);
    expect(matchesSearch(task(), 'chk-12')).toBe(true);
    expect(matchesSearch(task(), 'coupon refund')).toBe(false);
    expect(matchesSearch(task(), '  ')).toBe(true);
  });
});

describe('matchesDue', () => {
  it('overdue is past its date and not done', () => {
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 17).toISOString() }), 'overdue', now)).toBe(true);
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 17).toISOString(), status: 'done' }), 'overdue', now)).toBe(false);
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 19).toISOString() }), 'overdue', now)).toBe(false);
  });

  it('this week runs to Sunday night', () => {
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 22, 20).toISOString() }), 'week', now)).toBe(true);
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 23, 9).toISOString() }), 'week', now)).toBe(false);
    expect(matchesDue(task({ dueDate: new Date(2026, 10, 17).toISOString() }), 'week', now)).toBe(false);
  });

  it('no due date, and any', () => {
    expect(matchesDue(task(), 'none', now)).toBe(true);
    expect(matchesDue(task({ dueDate: now.toISOString() }), 'none', now)).toBe(false);
    expect(matchesDue(task(), 'any', now)).toBe(true);
  });
});

describe('matchesPriority', () => {
  it('narrows to one priority', () => {
    expect(matchesPriority(task(), 'high')).toBe(true);
    expect(matchesPriority(task(), 'low')).toBe(false);
    expect(matchesPriority(task(), 'any')).toBe(true);
  });
});

describe('remembered choice of my tasks', () => {
  it('is all of them at first, and what was last chosen after', () => {
    localStorage.clear();
    expect(rememberedMineAs('u1')).toBe('all');
    rememberMineAs('u1', 'created');
    expect(rememberedMineAs('u1')).toBe('created');
    expect(rememberedMineAs('u2')).toBe('all');
  });
});

// "My tasks first on the board" (.scratch/my-tasks-first/spec.md).
describe('ownFirst', () => {
  const card = (id: string, mine?: Mine[]) => ({ id, mine });

  it('ownFirst keeps order inside each group', () => {
    const column = [
      card('nobody-1', []),
      card('followed', ['added']),
      card('assigned-1', ['assigned']),
      card('made-for-alice', ['created']),
      card('assigned-and-followed', ['assigned', 'added']),
      card('nobody-2', []),
    ];
    expect(ownFirst(column).map((c) => c.id)).toEqual([
      'assigned-1',
      'assigned-and-followed',
      'followed',
      'nobody-1',
      'made-for-alice',
      'nobody-2',
    ]);
  });

  it('treats a card with no reasons at all as everybody else, and leaves its input alone', () => {
    const column = [card('a'), card('b', ['added']), card('c', ['created']), card('d', ['assigned'])];
    const before = column.map((c) => c.id);
    expect(ownFirst(column).map((c) => c.id)).toEqual(['d', 'b', 'a', 'c']);
    expect(column.map((c) => c.id)).toEqual(before);
    expect(ownFirst([])).toEqual([]);
  });
});

describe('the board scope', () => {
  it("the board's scope comes from the address, then what you chose last, then All tasks", () => {
    // Nothing remembered and nothing asked for: All tasks.
    expect(resolveBoardScope({ address: null, remembered: null, managesSomebody: false })).toBe('all');
    expect(resolveBoardScope({ address: null, remembered: null, managesSomebody: true })).toBe('all');
    // What you chose last.
    expect(resolveBoardScope({ address: null, remembered: 'mine', managesSomebody: false })).toBe('mine');
    expect(resolveBoardScope({ address: null, remembered: 'team', managesSomebody: true })).toBe('team');
    // The address wins over what is remembered.
    expect(resolveBoardScope({ address: 'all', remembered: 'mine', managesSomebody: false })).toBe('all');
    expect(resolveBoardScope({ address: 'mine', remembered: 'all', managesSomebody: true })).toBe('mine');
    expect(resolveBoardScope({ address: 'team', remembered: 'mine', managesSomebody: true })).toBe('team');
    // Team tasks for somebody who manages nobody is not on offer.
    expect(resolveBoardScope({ address: 'team', remembered: null, managesSomebody: false })).toBe('all');
    expect(resolveBoardScope({ address: null, remembered: 'team', managesSomebody: false })).toBe('all');
    // Until it is known whether they manage anybody, nobody is taken at their word for Team tasks.
    expect(resolveBoardScope({ address: 'team', remembered: null, managesSomebody: undefined })).toBe('all');
    expect(resolveBoardScope({ address: null, remembered: 'team', managesSomebody: undefined })).toBe('all');
    expect(resolveBoardScope({ address: 'mine', remembered: null, managesSomebody: undefined })).toBe('mine');
    // Nonsense in either place is ignored.
    expect(resolveBoardScope({ address: 'nonsense', remembered: 'mine', managesSomebody: false })).toBe('mine');
    expect(resolveBoardScope({ address: null, remembered: 'nonsense', managesSomebody: false })).toBe('all');
  });
});

describe('the words for how a task is yours', () => {
  it('are the same everywhere a task says so', () => {
    expect(MINE_WORDS).toEqual({ assigned: 'Assigned to you', created: 'Created by you', added: 'Following' });
  });
});
