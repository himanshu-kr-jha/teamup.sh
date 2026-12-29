import { describe, expect, it } from 'vitest';
import { exportConfirmSentence, exportProblem, trailTitle, trailActivity, leavingSteps } from './exportWords';

describe('exportConfirmSentence', () => {
  it('names one person and says they are not told', () => {
    expect(exportConfirmSentence(['Asha Patel'], false)).toBe('Exporting Asha Patel’s mail is recorded permanently with your reason. Asha Patel is not told.');
  });
  it('names several people', () => {
    expect(exportConfirmSentence(['Asha Patel', 'Ravi Kumar'], false)).toBe(
      'Exporting the mail of Asha Patel and Ravi Kumar is recorded permanently with your reason. They are not told.'
    );
  });
  it('says everybody for every mailbox', () => {
    expect(exportConfirmSentence([], true)).toBe('Exporting every mailbox is recorded permanently with your reason, once for each mailbox. Nobody is told.');
  });
});

describe('exportProblem', () => {
  it('asks for a mailbox, then for a reason of 10 characters', () => {
    expect(exportProblem(0, 'Legal hold for the dispute', false)).toMatch(/choose/i);
    expect(exportProblem(1, '   short   ', false)).toMatch(/10 characters/);
    expect(exportProblem(1, 'Legal hold for the dispute', false)).toBe('');
  });
  it('needs no mailbox for every mailbox', () => {
    expect(exportProblem(0, 'We are leaving TeamUp Mail', true)).toBe('');
  });
});

describe('trailTitle', () => {
  it('reads as who exported whose mail', () => {
    expect(trailTitle({ actorName: 'Mia', people: ['Ravi Kumar'], kind: 'admin' })).toEqual({ actor: 'Mia', verb: 'exported', what: 'Ravi Kumar’s mail' });
    expect(trailTitle({ actorName: 'Olive', people: ['A', 'B', 'C'], kind: 'all' })).toEqual({ actor: 'Olive', verb: 'exported', what: 'every mailbox (3)' });
  });
});

describe('leavingSteps', () => {
  it('ticks the export once an export of every mailbox is ready', () => {
    expect(leavingSteps(false)[1].done).toBe(false);
    expect(leavingSteps(true)[1].done).toBe(true);
    expect(leavingSteps(true)).toHaveLength(4);
  });
});

describe('trailActivity', () => {
  const none = { downloads: [], deletions: [] };
  it('says how often it was downloaded', () => {
    expect(trailActivity(none)).toBe('not downloaded');
    expect(trailActivity({ downloads: ['2026-12-01T10:00:00Z'], deletions: [] })).toBe('downloaded 1 time');
    expect(trailActivity({ downloads: ['a', 'b'], deletions: [] })).toBe('downloaded 2 times');
  });
  it('says who removed the file', () => {
    expect(trailActivity({ downloads: ['a'], deletions: [{ actorName: 'Otto Otherholder' }] })).toBe('downloaded 1 time, file removed by Otto Otherholder');
    expect(trailActivity({ downloads: [], deletions: [{ actorName: 'Mia' }] })).toBe('not downloaded, file removed by Mia');
  });
});
