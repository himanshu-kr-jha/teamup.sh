import { describe, expect, it } from 'vitest';
import { blockedCounts, signatureWords, staleWords, stateWords } from './virusScanning';

const at = (y: number, m: number, d: number, h = 0, min = 0) => new Date(y, m - 1, d, h, min);

describe('stateWords', () => {
  const now = new Date('2026-12-31T15:00:00Z');
  const base = { since: null, checkedAt: null, notChecked: false, timeZone: 'UTC' };
  it('says working, off, and not answering since when, in the organization’s time zone', () => {
    expect(stateWords({ ...base, state: 'working' }, now)).toBe('Working');
    expect(stateWords({ ...base, state: 'off' }, now)).toBe('Off on this server');
    expect(stateWords({ ...base, state: 'down', since: '2026-12-31T14:05:00Z' }, now)).toBe('Not answering since 14:05');
    expect(stateWords({ ...base, state: 'down', since: '2026-12-31T14:05:00Z', timeZone: 'Asia/Kolkata' }, now)).toBe('Not answering since 19:35');
    expect(stateWords({ ...base, state: 'down', since: '2026-12-30T23:40:00Z' }, now)).toBe('Not answering since 30 December, 23:40');
    expect(stateWords({ ...base, state: 'down' }, now)).toBe('Not answering');
  });
  it('says the scanner was not checked, rather than not answering, when the last look is old', () => {
    expect(stateWords({ ...base, state: 'down', notChecked: true, checkedAt: '2026-12-31T14:50:00Z' }, now)).toBe('Not checked since 14:50');
    expect(stateWords({ ...base, state: 'down', notChecked: true }, now)).toBe('Not checked yet');
  });
});

describe('signatureWords', () => {
  it('names the signature version and date', () => {
    expect(signatureWords({ databaseVersion: '28210', databaseDate: at(2026, 12, 13, 6, 26).toISOString() })).toBe('Signatures 28210, 13 December 2026');
  });
  it('says so in words of its own when clamd gives no version or date, as with the test signature alone', () => {
    const words = signatureWords({ databaseVersion: '', databaseDate: null });
    expect(words).toMatch(/no signature version or date/);
    expect(words).not.toMatch(/Signatures ,/);
  });
});

describe('staleWords', () => {
  const now = at(2026, 12, 31, 15, 0);
  it('says how old the signatures are past 3 days, and nothing before', () => {
    expect(staleWords({ databaseDate: at(2026, 12, 27, 14, 0).toISOString() }, now)).toBe('Signatures are 4 days old');
    expect(staleWords({ databaseDate: at(2026, 12, 28, 16, 0).toISOString() }, now)).toBeNull();
    expect(staleWords({ databaseDate: null }, now)).toBeNull();
  });
});

describe('blockedCounts', () => {
  it('makes the seven counts from the nine sources', () => {
    const counts = blockedCounts({ mail_in: 2, mail_out: 1, compose: 3, mail_import: 4, chat: 5, tasks: 1, meeting: 6, drive: 7, picture: 8 });
    expect(counts.map((c) => [c.id, c.label, c.count])).toEqual([
      ['mail-in', 'Mail from outside', 2],
      ['mail-sent', 'Mail sent', 4],
      ['imports', 'Imports', 4],
      ['chat-tasks', 'Chat and tasks', 6],
      ['meetings', 'Meetings', 6],
      ['drive', 'Drive', 7],
      ['pictures', 'Pictures', 8],
    ]);
  });
  it('counts a source the server did not send as nothing', () => {
    expect(blockedCounts({}).every((c) => c.count === 0)).toBe(true);
  });
});
