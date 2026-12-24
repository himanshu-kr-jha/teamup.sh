import { describe, expect, it } from 'vitest';
import { emptyOutOfOffice, outOfOfficeChanged, outOfOfficeProblem, problemField, todayAsDay } from './outOfOffice';

describe('the field a problem is about', () => {
  it('marks the field each problem names', () => {
    const base = { on: true, startsOn: '2026-12-22', endsOn: '2026-12-26', subject: 'Away', body: 'Back soon.' };
    expect(problemField(outOfOfficeProblem({ ...base, startsOn: '' }))).toBe('from');
    expect(problemField(outOfOfficeProblem({ ...base, endsOn: '' }))).toBe('until');
    expect(problemField(outOfOfficeProblem({ ...base, endsOn: '2026-12-01' }))).toBe('until');
    expect(problemField(outOfOfficeProblem({ ...base, subject: ' ' }))).toBe('subject');
    expect(problemField(outOfOfficeProblem({ ...base, body: '' }))).toBe('message');
    expect(problemField('')).toBeNull();
  });
});

// TeamUp Mail stage 6, the automatic reply in Settings, Mail
// (.scratch/mail/spec.md section 6; .scratch/mail/stage-6-test-contract.md).

const ok = { on: true, startsOn: '2026-12-22', endsOn: '2026-12-26', subject: 'Away until Friday 26 December', body: 'I am away.' };

describe('the automatic reply form', () => {
  it('starts empty on today, off', () => {
    expect(emptyOutOfOffice('2026-12-24')).toEqual({
      on: false,
      source: null,
      startsOn: '2026-12-24',
      endsOn: '2026-12-24',
      subject: '',
      body: '',
    });
  });

  it('says today as a day in local time', () => {
    expect(todayAsDay(new Date(2026, 0, 5, 23, 59))).toBe('2026-01-05');
  });

  it('accepts a whole reply, and one day alone', () => {
    expect(outOfOfficeProblem(ok)).toBe('');
    expect(outOfOfficeProblem({ ...ok, endsOn: ok.startsOn })).toBe('');
  });

  it('does not mind what is written while it is off', () => {
    expect(outOfOfficeProblem({ ...ok, on: false, subject: '', body: '' })).toBe('');
  });

  it('refuses dates the wrong way round', () => {
    expect(outOfOfficeProblem({ ...ok, endsOn: '2026-12-21' })).toBe('The last day cannot be before the first.');
  });

  it('needs both days, a subject and a message', () => {
    expect(outOfOfficeProblem({ ...ok, startsOn: '' })).toBe('Choose the first day.');
    expect(outOfOfficeProblem({ ...ok, endsOn: '' })).toBe('Choose the last day.');
    expect(outOfOfficeProblem({ ...ok, subject: '  ' })).toBe('Write a subject.');
    expect(outOfOfficeProblem({ ...ok, body: '' })).toBe('Write the message people get.');
  });

  it('holds the same limits as the server', () => {
    expect(outOfOfficeProblem({ ...ok, subject: 'x'.repeat(201) })).toBe('Keep the subject to 200 characters.');
    expect(outOfOfficeProblem({ ...ok, body: 'x'.repeat(5001) })).toBe('Keep the message to 5000 characters.');
  });

  it('notices a change, and not trailing spaces', () => {
    const saved = { ...ok, source: 'manual' as const };
    expect(outOfOfficeChanged(saved, { ...saved })).toBe(false);
    expect(outOfOfficeChanged({ ...saved, body: 'I am away. ' }, saved)).toBe(false);
    expect(outOfOfficeChanged({ ...saved, on: false }, saved)).toBe(true);
    expect(outOfOfficeChanged({ ...saved, endsOn: '2026-12-27' }, saved)).toBe(true);
  });
});
