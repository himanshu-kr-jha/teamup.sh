import { describe, expect, it } from 'vitest';
import { consentLine, countdown, invitedItems, span, zoneName } from './guestWaiting';

const start = '2026-12-02T10:30:00Z';
const at = (iso: string) => new Date(iso);

describe('countdown', () => {
  it('counts down the minutes in the last hour', () => {
    expect(countdown(start, at('2026-12-02T10:18:00Z'))).toEqual({ text: 'Starts in 12 minutes', tone: 'soon' });
    expect(countdown(start, at('2026-12-02T10:28:30Z'))).toEqual({ text: 'Starts in 2 minutes', tone: 'soon' });
    expect(countdown(start, at('2026-12-02T10:29:30Z'))?.text).toBe('Starting now');
  });

  it('says it is starting within a minute either side', () => {
    expect(countdown(start, at('2026-12-02T10:30:40Z'))).toEqual({ text: 'Starting now', tone: 'now' });
  });

  it('says how late it is running once past its start', () => {
    expect(countdown(start, at('2026-12-02T10:35:10Z'))).toEqual({ text: 'Running 5 minutes late', tone: 'late' });
    expect(countdown(start, at('2026-12-02T10:31:10Z'))?.text).toBe('Running 1 minute late');
    expect(countdown(start, at('2026-12-02T11:35:00Z'))?.text).toBe('Running 1 hour 5 minutes late');
  });

  it('gives hours and days further ahead', () => {
    expect(countdown(start, at('2026-12-02T09:00:00Z'))).toEqual({ text: 'Starts in 1 hour 30 minutes', tone: 'later' });
    expect(countdown(start, at('2026-12-02T04:28:00Z'))?.text).toBe('Starts in 6 hours');
    expect(countdown(start, at('2026-11-29T10:30:00Z'))?.text).toBe('Starts in 3 days');
  });

  it('has nothing to say of a meeting with no time', () => {
    expect(countdown(undefined, new Date())).toBeNull();
  });
});

describe('the rest of the waiting screen', () => {
  it('names spans', () => {
    expect(span(1)).toBe('1 minute');
    expect(span(60)).toBe('1 hour');
    expect(span(125)).toBe('2 hours 5 minutes');
  });

  it('names the zone', () => {
    expect(zoneName(at(start), 'Asia/Kolkata')).toBe('India Standard Time (GMT+5:30)');
    expect(zoneName(at(start), 'America/New_York')).toBe('Eastern Standard Time (GMT-5)');
    expect(zoneName(at(start), 'UTC')).toBe('Coordinated Universal Time');
  });

  it('lists who is invited one to an item, guests only counted, so a name with a comma reads as one person', () => {
    expect(invitedItems(['Alice Adams', 'Bob Brown'], 0, 2)).toEqual(['Alice Adams', 'Bob Brown', '2 guests']);
    expect(invitedItems(["Zoë O'Brien, Jr."], 3, 1)).toEqual(["Zoë O'Brien, Jr.", '3 more', '1 guest']);
    expect(invitedItems([], 0, 1)).toEqual(['1 guest']);
    expect(invitedItems([], 0, 0)).toEqual([]);
  });

  it('says what joining agrees to only when there is something', () => {
    expect(consentLine(false, false)).toBe('');
    expect(consentLine(true, false)).toMatch(/transcribed/);
    expect(consentLine(true, true)).toBe('By joining you agree that this meeting is recorded and transcribed.');
  });
});
