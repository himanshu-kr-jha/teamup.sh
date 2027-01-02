import { describe, expect, it } from 'vitest';
import { callWhen } from './callWhen';

// The time line of a row in Past calls, as on the Side5Meetings board:
// "Today 11:00 – 11:42 AM", "Yesterday 3:00 – 3:55 PM", "Dec 29 · 4:00 – 5:02 PM",
// and a call that never happened in red with what became of it: "Today 10:58 AM · missed".

const at = (d: number, h: number, m = 0) => new Date(2026, 11, d, h, m).toISOString();
const now = new Date(2026, 11, 31, 14, 0);

describe('callWhen', () => {
  it('says today, yesterday or the date, then the time it ran', () => {
    expect(callWhen({ startedAt: at(31, 11), endedAt: at(31, 11, 42), createdAt: at(31, 11) }, now)).toBe('Today 11:00 – 11:42 AM');
    expect(callWhen({ startedAt: at(30, 15), endedAt: at(30, 15, 55), createdAt: at(30, 15) }, now)).toBe('Yesterday 3:00 – 3:55 PM');
    expect(callWhen({ startedAt: at(29, 16), endedAt: at(29, 17, 2), createdAt: at(29, 16) }, now)).toBe('Dec 29 · 4:00 – 5:02 PM');
  });

  it('shows both halves of the day when a call runs across noon', () => {
    expect(callWhen({ startedAt: at(31, 11, 30), endedAt: at(31, 12, 15), createdAt: at(31, 11) }, now)).toBe('Today 11:30 AM – 12:15 PM');
  });

  it('shows the year only for another year', () => {
    const old = { startedAt: new Date(2025, 5, 3, 9).toISOString(), endedAt: new Date(2025, 5, 3, 9, 30).toISOString(), createdAt: '' };
    expect(callWhen(old, now)).toBe('Jun 3, 2025 · 9:00 – 9:30 AM');
  });

  it('gives a meeting to come its planned time', () => {
    expect(callWhen({ scheduledStart: at(31, 15), scheduledEnd: at(31, 15, 45), createdAt: at(30, 9) }, now)).toBe('Today 3:00 – 3:45 PM');
    expect(callWhen({ scheduledStart: new Date(2027, 0, 1, 10).toISOString(), scheduledEnd: new Date(2027, 0, 1, 10, 30).toISOString(), createdAt: '' }, now)).toBe(
      'Tomorrow 10:00 – 10:30 AM'
    );
  });

  it('adds what became of a call that never happened', () => {
    expect(callWhen({ createdAt: at(31, 10, 58) }, now, 'missed')).toBe('Today 10:58 AM · missed');
    expect(callWhen({ scheduledStart: at(31, 10), scheduledEnd: at(31, 10, 30), createdAt: at(30, 9) }, now, 'missed')).toBe('Today 10:00 – 10:30 AM · missed');
  });

  it('says when a call on now started', () => {
    expect(callWhen({ startedAt: at(31, 13, 48), createdAt: at(31, 13, 48) }, now)).toBe('Today from 1:48 PM');
  });
});
