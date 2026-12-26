import { describe, expect, it } from 'vitest';
import {
  ACCESS_CHOICES,
  accessProblem,
  accessTitle,
  actionWords,
  actionsSummary,
  entryTitle,
  bandText,
  bareName,
  confirmSentence,
  firstName,
  leaverChoices,
  leaverParams,
  newestFirst,
  reasonHelp,
  untilWords,
  type AccessEntry,
} from './access';

describe('the reason', () => {
  it('counts up to ten characters, then says it is enough', () => {
    expect(reasonHelp('')).toMatch(/at least 10 characters/);
    expect(reasonHelp('legal')).toBe('5 of 10 characters. 5 more, please.');
    expect(reasonHelp('legal hold')).toBe('10 characters.');
  });
  it('does not count the spaces around it', () => {
    expect(reasonHelp('   legal   ')).toBe('5 of 10 characters. 5 more, please.');
  });
  it('stops a form without a person or a long enough reason', () => {
    expect(accessProblem({ userId: '', reason: 'legal hold 2026' })).toBe('Choose whose mailbox to read.');
    expect(accessProblem({ userId: 'u', reason: 'too short' })).toMatch(/at least 10/);
    expect(accessProblem({ userId: 'u', reason: 'legal hold 2026' })).toBe('');
  });
  it('refuses one that is far too long', () => {
    expect(accessProblem({ userId: 'u', reason: 'x'.repeat(1001) })).toMatch(/1000/);
  });
});

describe('how long', () => {
  it('offers 1 hour, 1 day and 7 days', () => {
    expect(ACCESS_CHOICES.map((c) => [c.label, c.hours])).toEqual([
      ['1 hour', 1],
      ['1 day', 24],
      ['7 days', 168],
    ]);
  });
});

describe('the words', () => {
  it("says the spec's sentence with the person's first name", () => {
    expect(confirmSentence('Asha Patel')).toBe("Opening Asha Patel's mail is recorded permanently with your reason. Asha is not told.");
    expect(firstName('  ')).toBe('They');
  });
  it('says the red band', () => {
    expect(bandText('Asha Patel')).toBe("You are reading Asha Patel's mail. This is recorded.");
  });
  it('names a box once, whether or not the list added the words', () => {
    expect(accessTitle('access', 'Asha Patel')).toBe('Asha Patel (read-only)');
    expect(accessTitle('access', 'Asha Patel (read-only)')).toBe('Asha Patel (read-only)');
    expect(accessTitle('left', 'Asha Patel')).toBe('Asha Patel (left)');
    expect(bareName('Asha Patel (left)')).toBe('Asha Patel');
  });
  it('says how long is left', () => {
    const now = new Date(2026, 11, 26, 10, 0);
    expect(untilWords(new Date(2026, 11, 26, 14, 30).toISOString(), now)).toBe('until 14:30');
    expect(untilWords(new Date(2026, 11, 27, 9, 5).toISOString(), now)).toBe('until 27 Dec, 09:05');
    expect(untilWords(new Date(2026, 11, 26, 9, 0).toISOString(), now)).toBe('ended');
    expect(untilWords('soon', now)).toBe('');
    expect(untilWords(undefined, now)).toBe('');
  });
});

describe('the audit list', () => {
  const entry = (id: string, startedAt: string): AccessEntry => ({
    id,
    actorName: 'Ravi Kumar',
    mailboxName: 'Asha Patel',
    reason: 'legal hold 2026',
    startedAt,
    until: startedAt,
    actions: [],
  });
  it('sums up what was read and downloaded', () => {
    expect(actionsSummary([])).toBe('Nothing read');
    expect(actionsSummary([{ kind: 'read', what: 'Q3', at: '' }])).toBe('1 conversation read');
    expect(
      actionsSummary([
        { kind: 'read', what: 'a', at: '' },
        { kind: 'read', what: 'b', at: '' },
        { kind: 'downloaded', what: 'c.pdf', at: '' },
      ])
    ).toBe('2 conversations read, 1 attachment downloaded');
  });
  it('counts pages listed and changes too', () => {
    expect(
      actionsSummary([
        { kind: 'listed', what: 'Inbox', at: '', subjects: ['a', 'b'] },
        { kind: 'listed', what: 'Archive', at: '', subjects: [] },
        { kind: 'changed', what: 'move:archive', at: '' },
      ])
    ).toBe('2 pages listed, 1 change');
  });
  it('says each action in words', () => {
    expect(actionWords({ kind: 'listed', what: 'Inbox', at: '', subjects: ['a', 'b', 'c'] })).toBe('Listed 3 conversations in Inbox');
    expect(actionWords({ kind: 'listed', what: 'Archive', at: '', subjects: ['a'] })).toBe('Listed 1 conversation in Archive');
    expect(actionWords({ kind: 'read', what: 'Q3', at: '' })).toBe('Read Q3');
    expect(actionWords({ kind: 'searched', what: 'invoice', at: '' })).toBe('Searched for invoice');
    expect(actionWords({ kind: 'changed', what: 'move:archive', at: '' })).toBe('Moved to Archive');
    expect(actionWords({ kind: 'changed', what: 'read', at: '' })).toBe('Marked read');
    expect(actionWords({ kind: 'copied', what: 'task', at: '' })).toBe('Made a task from a message');
    expect(actionWords({ kind: 'ended', what: 'permission removed', at: '' })).toBe('Ended: the permission was taken away');
  });
  it("names a receiver's reading of a leaver's mailbox", () => {
    expect(entryTitle({ ...entry('l', '2026-12-26T10:00:00Z'), kind: 'left' })).toEqual({
      actor: 'Ravi Kumar',
      verb: 'read',
      mailbox: 'Asha Patel',
      tail: "'s mail (left)",
    });
    expect(entryTitle(entry('a', '2026-12-26T10:00:00Z')).verb).toBe('opened');
  });
  it("orders a receiver's reading by its latest action", () => {
    const left = { ...entry('l', '2026-12-20T10:00:00Z'), kind: 'left' as const, until: '2026-12-27T10:00:00Z' };
    expect(newestFirst([entry('a', '2026-12-26T10:00:00Z'), left]).map((e) => e.id)).toEqual(['l', 'a']);
  });
  it('puts the newest opening first', () => {
    const list = newestFirst([entry('a', '2026-12-25T10:00:00Z'), entry('b', '2026-12-26T10:00:00Z')]);
    expect(list.map((e) => e.id)).toEqual(['b', 'a']);
  });
});

describe('their mail, when somebody leaves', () => {
  it('words the three choices as the spec does, the default first', () => {
    const c = leaverChoices('Ravi Kumar');
    expect(c.map((x) => x.mode)).toEqual(['forward', 'keep', 'close']);
    expect(c[0].label).toBe('Forward new mail to Ravi Kumar for 30 days, with an automatic reply, then keep it read-only for them');
    expect(c[1].label).toBe('Keep receiving, read-only for Ravi Kumar');
    expect(c[2].label).toBe('Stop receiving');
  });
  it('sends the mode, and the receiver unless nobody receives', () => {
    expect(leaverParams('forward', 'u1')).toEqual({ mail: 'forward', mailTo: 'u1' });
    expect(leaverParams('keep', 'u1')).toEqual({ mail: 'keep', mailTo: 'u1' });
    expect(leaverParams('close', 'u1')).toEqual({ mail: 'close' });
  });
});
