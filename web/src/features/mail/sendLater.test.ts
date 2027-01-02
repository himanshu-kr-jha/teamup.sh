import { describe, expect, it } from 'vitest';
import { customTimeProblem, laterPresets, scheduledWords } from './sendLater';

// Send later (MailCompose board): the times offered, the words for when a
// message will go, and a custom time checked before it is asked for.

const at = (s: string) => new Date(s);

describe('the times Send later offers', () => {
  it('offers later today, tomorrow morning and afternoon, and Monday morning, in the future only', () => {
    // A Wednesday at 10:20.
    const p = laterPresets(at('2027-01-06T10:20:00'));
    expect(p.map((x) => x.label)).toEqual(['Later today', 'Tomorrow morning', 'Tomorrow afternoon', 'Monday morning']);
    expect(p[0].at).toEqual(at('2027-01-06T13:00:00'));
    expect(p[1].at).toEqual(at('2027-01-07T08:00:00'));
    expect(p[2].at).toEqual(at('2027-01-07T13:00:00'));
    expect(p[3].at).toEqual(at('2027-01-11T08:00:00'));
  });
  it('leaves out later today in the evening, and Monday when tomorrow is Monday', () => {
    const p = laterPresets(at('2027-01-10T19:30:00')); // a Sunday evening
    expect(p.map((x) => x.label)).toEqual(['Tomorrow morning', 'Tomorrow afternoon']);
  });
});

describe('when a scheduled message goes, in words', () => {
  const now = at('2027-01-06T10:20:00');
  it('says today, tomorrow, or the day', () => {
    expect(scheduledWords(at('2027-01-06T13:00:00'), now)).toBe('today at 13:00');
    expect(scheduledWords(at('2027-01-07T08:00:00'), now)).toBe('tomorrow at 08:00');
    expect(scheduledWords(at('2027-01-11T08:00:00'), now)).toBe('Mon 11 Jan at 08:00');
  });
});

describe('a custom time', () => {
  const now = at('2027-01-06T10:20:00');
  it('must be a time, ahead, within a year', () => {
    expect(customTimeProblem('', now)).toBe('Choose a day and time.');
    expect(customTimeProblem('2027-01-06T10:00', now)).toBe('Choose a time that has not passed yet.');
    expect(customTimeProblem('2028-06-01T10:00', now)).toBe('A message can be scheduled at most a year ahead.');
    expect(customTimeProblem('2027-01-08T09:30', now)).toBeNull();
  });
});
