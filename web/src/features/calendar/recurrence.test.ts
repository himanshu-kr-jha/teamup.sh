import { describe, expect, it } from 'vitest';
import {
  choiceOf,
  dayOfMonth,
  describeRepeat,
  isLastWeekdayOfMonth,
  list,
  longDate,
  repeatChoices,
  repeatOf,
  repeatProblem,
  type RepeatKind,
} from './recurrence';

// Tuesday 8 December 2026, the second Tuesday of the month.
const tue8 = new Date(2026, 11, 8, 16, 0);
// Tuesday 29 December 2026, the last (and fifth) Tuesday.
const tue29 = new Date(2026, 11, 29, 16, 0);
const never = { kind: 'never' as const, until: '', count: 0 };

describe('the Repeats list', () => {
  it('offers the choices for the start, in words', () => {
    expect(repeatChoices(tue8).map((c) => c.label)).toEqual([
      'Does not repeat',
      'Every day',
      'Every weekday (Monday to Friday)',
      'Weekly on Tuesday',
      'Every 2 weeks on Tuesday',
      'Monthly on the 8th',
      'Monthly on the second Tuesday',
    ]);
  });

  it('words a weekly meeting with the days picked', () => {
    const weekly = (days: number[]) => repeatChoices(tue8, days).find((c) => c.kind === 'weekly')?.label;
    expect(weekly([])).toBe('Weekly on Tuesday');
    expect(weekly([4, 2])).toBe('Weekly on Tuesday and Thursday');
    expect(repeatChoices(tue8, [1, 3, 5]).find((c) => c.kind === 'biweekly')?.label).toBe('Every 2 weeks on Monday, Wednesday and Friday');
  });

  it('offers the last weekday when it is the last one, and not a fifth', () => {
    const kinds = repeatChoices(tue29).map((c) => c.kind);
    expect(kinds).toContain('monthly-last');
    expect(kinds).not.toContain('monthly-weekday');
    expect(repeatChoices(tue29).find((c) => c.kind === 'monthly-last')?.label).toBe('Monthly on the last Tuesday');
    // The 22nd is the fourth Tuesday and not the last: no "last" offered.
    expect(repeatChoices(new Date(2026, 11, 22)).map((c) => c.kind)).not.toContain('monthly-last');
    // The 24th of February 2026 is both the fourth and the last Tuesday.
    expect(repeatChoices(new Date(2026, 1, 24)).map((c) => c.kind)).toEqual(expect.arrayContaining(['monthly-weekday', 'monthly-last']));
  });
});

describe('the rule a choice makes', () => {
  it('is none for a meeting that does not repeat', () => {
    expect(repeatOf('none', [2], never)).toBeNull();
  });

  it('makes every weekday, weekly and every two weeks', () => {
    expect(repeatOf('weekdays', [], never)).toEqual({ freq: 'weekly', weekdays: [1, 2, 3, 4, 5] });
    expect(repeatOf('weekly', [4, 2], never)).toEqual({ freq: 'weekly', weekdays: [2, 4] });
    expect(repeatOf('biweekly', [2], never)).toEqual({ freq: 'weekly', weekdays: [2], interval: 2 });
  });

  it('makes the monthly kinds and the ends', () => {
    expect(repeatOf('monthly-day', [], { kind: 'until', until: '2027-03-31', count: 0 })).toEqual({ freq: 'monthly', monthlyBy: 'day', until: '2027-03-31' });
    expect(repeatOf('monthly-weekday', [], { kind: 'count', until: '', count: 6 })).toEqual({ freq: 'monthly', monthlyBy: 'weekday', count: 6 });
    expect(repeatOf('monthly-last', [], never)).toEqual({ freq: 'monthly', monthlyBy: 'lastweekday' });
    expect(repeatOf('daily', [], never)).toEqual({ freq: 'daily' });
  });

  it('reads back as the same choice', () => {
    const kinds: RepeatKind[] = ['daily', 'weekdays', 'weekly', 'biweekly', 'monthly-day', 'monthly-weekday', 'monthly-last'];
    for (const kind of kinds) {
      expect(choiceOf(repeatOf(kind, [2, 4], { kind: 'count', until: '', count: 3 })).kind).toBe(kind);
    }
    expect(choiceOf(null)).toEqual({ kind: 'none', weekdays: [], end: 'never' });
    expect(choiceOf({ freq: 'weekly', weekdays: [4, 2], until: '2027-01-01' })).toEqual({ kind: 'weekly', weekdays: [2, 4], end: 'until' });
  });
});

describe('how it reads', () => {
  it('says it as the server does', () => {
    expect(describeRepeat({ freq: 'weekly', weekdays: [2, 4], until: '2027-03-31' }, tue8)).toBe('Every Tuesday and Thursday, until 31 March 2027');
    expect(describeRepeat({ freq: 'weekly', weekdays: [1, 2, 3, 4, 5] }, tue8)).toBe('Every weekday (Monday to Friday)');
    expect(describeRepeat({ freq: 'weekly', weekdays: [1], interval: 2, count: 10 }, tue8)).toBe('Every 2 weeks on Monday, 10 times');
    expect(describeRepeat({ freq: 'daily', count: 1 }, tue8)).toBe('Every day, once');
    expect(describeRepeat({ freq: 'daily', interval: 3 }, tue8)).toBe('Every 3 days');
    expect(describeRepeat({ freq: 'monthly', monthlyBy: 'day' }, new Date(2027, 0, 31))).toBe('Monthly on the 31st');
    expect(describeRepeat({ freq: 'monthly', monthlyBy: 'weekday' }, tue8)).toBe('Monthly on the second Tuesday');
    expect(describeRepeat({ freq: 'monthly', monthlyBy: 'lastweekday' }, tue29)).toBe('Monthly on the last Tuesday');
    expect(describeRepeat({ freq: 'weekly', weekdays: [1, 3, 5] }, tue8)).toBe('Every Monday, Wednesday and Friday');
  });

  it('has the small words right', () => {
    expect([1, 2, 3, 4, 11, 12, 13, 21, 22, 23, 31].map(dayOfMonth)).toEqual(['1st', '2nd', '3rd', '4th', '11th', '12th', '13th', '21st', '22nd', '23rd', '31st']);
    expect(list(['a'])).toBe('a');
    expect(list(['a', 'b'])).toBe('a and b');
    expect(longDate('2027-03-31')).toBe('31 March 2027');
    expect(isLastWeekdayOfMonth(tue29)).toBe(true);
    expect(isLastWeekdayOfMonth(tue8)).toBe(false);
  });
});

describe('what stops it being saved', () => {
  it('needs a day, a sane end, and an end after the start', () => {
    expect(repeatProblem('none', [], never, tue8)).toBeNull();
    expect(repeatProblem('weekly', [], never, tue8)).toMatch(/at least one day/);
    expect(repeatProblem('weekly', [2], never, tue8)).toBeNull();
    expect(repeatProblem('daily', [], { kind: 'until', until: '', count: 0 }, tue8)).toMatch(/last date/);
    expect(repeatProblem('daily', [], { kind: 'until', until: '2026-12-07', count: 0 }, tue8)).toMatch(/before the first/);
    expect(repeatProblem('daily', [], { kind: 'until', until: '2026-12-08', count: 0 }, tue8)).toBeNull();
    expect(repeatProblem('daily', [], { kind: 'count', until: '', count: 0 }, tue8)).toMatch(/1 to 999/);
    expect(repeatProblem('daily', [], { kind: 'count', until: '', count: 1000 }, tue8)).toMatch(/1 to 999/);
  });
});
