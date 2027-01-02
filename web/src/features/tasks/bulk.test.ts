import { describe, expect, it, vi } from 'vitest';
import { applyToEach, bulkWords, deletedWords, TASK_UNDO_MS, toggled } from './bulk';

describe('acting on several tasks', () => {
  it('asks once for each, and counts what worked and what did not', async () => {
    const act = vi.fn(async (id: string) => {
      if (id === 'b') throw new Error('no');
    });
    expect(await applyToEach(['a', 'b', 'c'], act)).toEqual({ done: ['a', 'c'], failed: ['b'] });
    expect(act).toHaveBeenCalledTimes(3);
  });

  it('says what happened in a few words', () => {
    expect(bulkWords('Moved to Done', 3, 0)).toBe('Moved to Done: 3 tasks.');
    expect(bulkWords('Deleted', 1, 0)).toBe('Deleted: 1 task.');
    expect(bulkWords('Assigned to Pat', 2, 1)).toBe('Assigned to Pat: 2 tasks. 1 could not be changed.');
    expect(bulkWords('Deleted', 0, 2)).toBe('2 could not be changed.');
  });

  it('picks and unpicks a task', () => {
    const one = toggled(new Set<string>(), 'a');
    expect([...one]).toEqual(['a']);
    expect([...toggled(one, 'a')]).toEqual([]);
  });
});

describe('deleting tasks with Undo', () => {
  it('names what was deleted, and offers Undo for about ten seconds', () => {
    expect(deletedWords(['Fix login'])).toBe('Deleted "Fix login"');
    expect(deletedWords(['a', 'b', 'c'])).toBe('Deleted 3 tasks');
    expect(TASK_UNDO_MS).toBe(10_000);
  });
});
