// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import {
  MINE_WORDS,
  ownFirst,
  rememberMineAs,
  rememberedMineAs,
  resolveBoardScope,
  type Mine,
} from './boardFilters';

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
