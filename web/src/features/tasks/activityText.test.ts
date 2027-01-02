import { describe, expect, it } from 'vitest';
import { activityLine } from './activityText';

const names = (id: string) => (id === 'u1' ? 'Asha' : undefined);

describe('a line of task history', () => {
  it('says a comment was written, not that a field called comment changed', () => {
    expect(activityLine({ field: 'comment', newValue: 'Looks good' }, names)).toEqual({ verb: 'commented', to: 'Looks good' });
    // Recorded with the title, which the page shows above anyway.
    expect(activityLine({ field: 'created', newValue: 'Port the contracts' }, names)).toEqual({ verb: 'created it' });
  });
  it('says where a task moved, and the key it had', () => {
    expect(activityLine({ field: 'project', oldValue: 'TASK-7', newValue: 'Photon as PHO-31' }, names)).toEqual({
      verb: 'moved it to Photon as PHO-31, was TASK-7',
    });
  });
  it('names people rather than showing their ids', () => {
    expect(activityLine({ field: 'assigneeId', oldValue: 'u1', newValue: 'u2' }, names)).toEqual({
      verb: 'changed the assignee',
      from: 'Asha',
      to: 'somebody',
    });
    expect(activityLine({ field: 'assigneeId', oldValue: 'u1', newValue: '' }, names)).toEqual({ verb: 'unassigned it', from: 'Asha' });
  });
  it('words priorities and types the way the page does', () => {
    expect(activityLine({ field: 'priority', oldValue: 'high', newValue: 'urgent' }, names)).toEqual({
      verb: 'changed priority',
      from: 'High',
      to: 'Urgent',
    });
    expect(activityLine({ field: 'taskType', oldValue: 'task', newValue: 'subtask' }, names)).toEqual({
      verb: 'changed the type',
      from: 'Task',
      to: 'Sub-task',
    });
  });
  it('words statuses and dates the way the page does', () => {
    expect(activityLine({ field: 'status', oldValue: 'todo', newValue: 'in_review' }, names)).toEqual({
      verb: 'changed status',
      from: 'To do',
      to: 'In review',
    });
    expect(activityLine({ field: 'dueDate', newValue: '2026-11-13T18:29:59Z' }, names).verb).toBe('changed the due date');
    expect(activityLine({ field: 'dueDate', oldValue: '2026-11-13T18:29:59Z', newValue: '' }, names).verb).toBe('removed the due date');
  });
  it('says what a task was blocked on as a sentence, for every kind of reason', () => {
    // It read "said it is blocked on to Waiting for...": a verb, then "to".
    // The server writes the reason in words: a note, "waiting on <person>",
    // "waiting for <task>", or several of them joined with "; ".
    expect(activityLine({ field: 'blockedOn', oldValue: '', newValue: 'Waiting for keys' }, names)).toEqual({
      verb: 'said it is blocked',
      detail: 'Waiting for keys',
    });
    expect(activityLine({ field: 'blockedOn', oldValue: '', newValue: 'waiting on Asha Rao' }, names)).toEqual({
      verb: 'said it is blocked',
      detail: 'waiting on Asha Rao',
    });
    expect(activityLine({ field: 'blockedOn', oldValue: '', newValue: 'waiting for Ship the fix' }, names)).toEqual({
      verb: 'said it is blocked',
      detail: 'waiting for Ship the fix',
    });
    expect(
      activityLine({ field: 'blockedOn', oldValue: '', newValue: 'Vendor; waiting on Asha Rao; waiting for Ship the fix' }, names)
    ).toEqual({ verb: 'said it is blocked', detail: 'Vendor; waiting on Asha Rao; waiting for Ship the fix' });
    expect(activityLine({ field: 'blockedOn', oldValue: '', newValue: 'No reason given' }, names)).toEqual({
      verb: 'said it is blocked, with no reason given',
    });
  });
  it('never joins a blocked-on line with "to" after "on"', () => {
    for (const newValue of ['Waiting for keys', 'waiting on Asha Rao', 'waiting for Ship the fix']) {
      const line = activityLine({ field: 'blockedOn', oldValue: '', newValue }, names);
      expect(line.to).toBeUndefined();
      expect(line.verb).not.toMatch(/ on$/);
    }
  });
  it('says what a blocked-on reason changed from and to, and what was cleared', () => {
    expect(activityLine({ field: 'blockedOn', oldValue: 'Waiting for keys', newValue: 'Keys Monday' }, names)).toEqual({
      verb: 'changed what it is blocked on',
      from: 'Waiting for keys',
      to: 'Keys Monday',
    });
    expect(activityLine({ field: 'blockedOn', oldValue: 'Keys Monday', newValue: '' }, names)).toEqual({
      verb: 'cleared what it was blocked on',
      detail: 'Keys Monday',
    });
  });
  it('says a task was deleted and brought back, not that a field changed', () => {
    expect(activityLine({ field: 'deleted' }, names)).toEqual({ verb: 'deleted it' });
    expect(activityLine({ field: 'restored' }, names)).toEqual({ verb: 'brought it back' });
  });
});
