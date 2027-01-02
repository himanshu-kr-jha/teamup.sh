import { describe, expect, it } from 'vitest';
import { averageRate, scheduleText, settingsChanges, storagePercent, weekText } from './healthView';

describe('the health check in words', () => {
  it('says the week and when the email goes', () => {
    expect(weekText('2026-12-28T10:00:00Z', '2027-01-04T10:00:00Z')).toBe('28 Dec to 4 Jan');
    expect(scheduleText({ emailOn: true, weekday: 1, time: '09:00', timeZone: 'Asia/Kolkata', lastSent: null, canSend: true })).toBe(
      'emailed to administrators every Monday at 09:00'
    );
    expect(scheduleText({ emailOn: false, weekday: 1, time: '09:00', timeZone: 'UTC', lastSent: null, canSend: true })).toBe('weekly email off');
  });

  it('averages stand-up attendance over everybody expected, not over stand-ups', () => {
    expect(
      averageRate([
        { id: 'a', name: 'A', present: 9, expected: 10, rate: 90, link: '' },
        { id: 'b', name: 'B', present: 1, expected: 10, rate: 10, link: '' },
        { id: 'c', name: 'C', present: 0, expected: 0, rate: null, link: '' },
      ])
    ).toBe(50);
    expect(averageRate([])).toBeNull();
  });

  it('gives storage as a share of the quota, or nothing without one', () => {
    expect(storagePercent({ usedBytes: 50, quotaBytes: 200, growthBytes: 0 })).toBe(25);
    expect(storagePercent({ usedBytes: 50, quotaBytes: null, growthBytes: 0 })).toBeNull();
  });

  it('names what changed in the weekly email settings', () => {
    const saved = { emailOn: true, weekday: 1, time: '09:00' };
    expect(settingsChanges(saved, saved)).toEqual([]);
    expect(settingsChanges(saved, { emailOn: false, weekday: 3, time: '10:30' })).toEqual(['Weekly email', 'Day', 'Time']);
  });
});
