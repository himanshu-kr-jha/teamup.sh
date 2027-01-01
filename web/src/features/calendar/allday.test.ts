import { describe, expect, it } from 'vitest';
import { allDayOn, itemsOnDay, segmentsForDay, type CalendarItem } from './layout';

// An event of whole days from mail (stage 7): it is in the all-day row, on
// the days it covers, once each, and never a 24-hour block among the hours.
// The days are built in this machine's zone, as the server places them on
// its person's clock.

const day = (d: number) => new Date(2027, 0, d);
const allDay = (from: number, to: number): CalendarItem => ({
  kind: 'busy',
  source: 'mail',
  allDay: true,
  title: 'Team offsite',
  inviteState: 'Invited',
  startsAt: day(from).toISOString(),
  endsAt: day(to).toISOString(),
});

describe('events of whole days', () => {
  it('are on each day they cover, once', () => {
    const offsite = allDay(20, 22);
    expect(allDayOn([offsite], day(19))).toEqual([]);
    expect(allDayOn([offsite], day(20))).toEqual([offsite]);
    expect(allDayOn([offsite], day(21))).toEqual([offsite]);
    expect(allDayOn([offsite], day(22))).toEqual([]);
    expect(itemsOnDay([offsite], day(22))).toEqual([]);
    expect(itemsOnDay([offsite], day(20))).toEqual([offsite]);
  });

  it('a few hours over the next day, from another zone, do not make it that day too', () => {
    const shifted: CalendarItem = {
      ...allDay(20, 21),
      startsAt: new Date(day(20).getTime() + 5.5 * 3600_000).toISOString(),
      endsAt: new Date(day(21).getTime() + 5.5 * 3600_000).toISOString(),
    };
    expect(allDayOn([shifted], day(20))).toEqual([shifted]);
    expect(allDayOn([shifted], day(21))).toEqual([]);
    expect(itemsOnDay([shifted], day(21))).toEqual([]);
  });

  it('are never placed among the hours', () => {
    const timed: CalendarItem = { kind: 'busy', startsAt: new Date(2027, 0, 20, 10).toISOString(), endsAt: new Date(2027, 0, 20, 11).toISOString() };
    const segments = segmentsForDay([allDay(20, 21), timed], day(20));
    expect(segments.map((s) => s.item)).toEqual([timed]);
  });
});
