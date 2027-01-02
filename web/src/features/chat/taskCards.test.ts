import { describe, expect, it } from 'vitest';
import { taskCardLine, unfurlKeys } from './taskCards';

const prefixes = new Set(['TASK', 'PHO']);

describe('unfurlKeys', () => {
  it('finds each known task key once, in the order written, at most three', () => {
    expect(unfurlKeys('See PHO-212 and pho-212, also TASK-4', prefixes)).toEqual(['PHO-212', 'TASK-4']);
    expect(unfurlKeys('PHO-1 PHO-2 PHO-3 PHO-4', prefixes)).toEqual(['PHO-1', 'PHO-2', 'PHO-3']);
  });
  it('leaves out words that only look like keys, and keys inside links', () => {
    expect(unfurlKeys('UTF-8 and COVID-19', prefixes)).toEqual([]);
    expect(unfurlKeys('https://example.com/PHO-9 is elsewhere', prefixes)).toEqual([]);
  });
});

describe('taskCardLine', () => {
  const now = new Date('2027-01-04T10:00:00');
  it('says the status, who holds it and when it is due, as the board card does', () => {
    expect(taskCardLine({ status: 'in_progress', assigneeName: 'Alice Archer', dueDate: '2027-01-08T18:29:59.999Z' }, now)).toBe(
      'In progress · Alice Archer · Due Jan 8'
    );
  });
  it('leaves out what the task does not have', () => {
    expect(taskCardLine({ status: 'todo' }, now)).toBe('To do');
    expect(taskCardLine({ status: 'blocked', dueDate: '2027-01-01T18:29:59.999Z' }, now)).toBe('Blocked · Overdue Jan 1');
  });
  it('on a phone leaves the person out, as the phone board does: "In progress · Due Jan 8"', () => {
    expect(
      taskCardLine({ status: 'in_progress', assigneeName: 'Alice Archer', dueDate: '2027-01-08T18:29:59.999Z' }, now, { person: false })
    ).toBe('In progress · Due Jan 8');
  });
});
