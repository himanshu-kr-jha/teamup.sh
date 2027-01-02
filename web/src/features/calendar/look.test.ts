import { describe, expect, it } from 'vitest';
import { layerOf, rangeTitle, shortRange, visibleDays, weekNowLine } from './layout';

const d = (y: number, m: number, day: number, h = 0, min = 0) => new Date(y, m - 1, day, h, min);

describe('the look of the boards', () => {
  it('a range title leaves the year out when it is this year or the week runs into it', () => {
    const now = d(2027, 1, 2, 9);
    const week = visibleDays(d(2026, 12, 31), 'week');
    expect(rangeTitle(week, 'week', d(2026, 12, 31), now)).toBe('Dec 28 – Jan 3');
    expect(rangeTitle(visibleDays(d(2027, 1, 6), 'week'), 'week', d(2027, 1, 6), now)).toBe('Jan 4 – 10');
    expect(rangeTitle([d(2027, 1, 2)], 'day', d(2027, 1, 2), now)).toBe('Sat, Jan 2');
    expect(rangeTitle([], 'month', d(2027, 3, 1), now)).toBe('March');
    expect(rangeTitle(visibleDays(d(2025, 6, 11), 'week'), 'week', d(2025, 6, 11), now)).toBe('Jun 9 – 15, 2025');
    expect(rangeTitle([], 'month', d(2025, 3, 1), now)).toBe('March 2025');
  });

  it('a block says its times as the board does, without AM and PM', () => {
    expect(shortRange(d(2027, 1, 2, 11), d(2027, 1, 2, 12))).toBe('11:00 – 12:00');
    expect(shortRange(d(2027, 1, 2, 13), d(2027, 1, 2, 15))).toBe('1:00 – 3:00');
  });

  it('each thing belongs to one of the layers the left column shows or hides', () => {
    const base = { startsAt: '', endsAt: '' };
    expect(layerOf({ ...base, kind: 'busy', source: 'meeting' })).toBe('meetings');
    expect(layerOf({ ...base, kind: 'open', source: 'block' })).toBe('meetings');
    expect(layerOf({ ...base, kind: 'focus', source: 'block' })).toBe('focus');
    expect(layerOf({ ...base, kind: 'entry', source: 'block' })).toBe('entries');
    expect(layerOf({ ...base, kind: 'busy', source: 'google' })).toBe('google');
  });

  it('the now line runs across the whole week when today is in it, and nowhere otherwise', () => {
    const week = visibleDays(d(2027, 1, 2), 'week');
    expect(weekNowLine(week, d(2027, 1, 2, 10, 30))).toBe(630);
    expect(weekNowLine(visibleDays(d(2027, 1, 20), 'week'), d(2027, 1, 2, 10, 30))).toBeNull();
  });
});
