import { describe, expect, it } from 'vitest';
import { pinPath, remindChoices, remindText, savedPath } from './saved';

describe('savedPath', () => {
  it('opens each kind where it lives', () => {
    expect(savedPath({ kind: 'message', itemId: 'm1', place: 'c1' })).toBe('/chat/c1?message=m1');
    expect(savedPath({ kind: 'task', itemId: 't1' })).toBe('/tasks/t1');
    expect(savedPath({ kind: 'file', itemId: 'f1' })).toBe('/drive/f/f1');
    expect(savedPath({ kind: 'email', itemId: 'inbox/th1', place: 'b1' })).toBe('/mail/b1/inbox/th1');
  });
  it('has nowhere to open a message or email without its place', () => {
    expect(savedPath({ kind: 'message', itemId: 'm1' })).toBeNull();
    expect(savedPath({ kind: 'email', itemId: 'inbox/th1' })).toBeNull();
  });
});

describe('pinPath', () => {
  it('opens conversations in Chat and projects and views on the board', () => {
    expect(pinPath({ kind: 'channel', itemId: 'c' })).toBe('/chat/c');
    expect(pinPath({ kind: 'conversation', itemId: 'd' })).toBe('/chat/d');
    expect(pinPath({ kind: 'project', itemId: 'p', key: 'PHO' })).toBe('/tasks?projects=PHO');
    expect(pinPath({ kind: 'view', itemId: 'v' })).toBe('/tasks?view=v');
  });
});

describe('remindChoices', () => {
  it('offers this evening only before 5 pm, and next week is next Monday at 9', () => {
    // Saturday 2 January 2027, 10:00.
    const saturday = new Date(2027, 0, 2, 10, 0);
    const choices = remindChoices(saturday);
    expect(choices.map((c) => c.id)).toEqual(['hour', 'tonight', 'tomorrow', 'week']);
    expect(choices[0].at.getHours()).toBe(11);
    expect(choices[1].at.getHours()).toBe(18);
    expect(choices[2].at.getDate()).toBe(3);
    expect(choices[2].at.getHours()).toBe(9);
    expect(choices[3].at.getDay()).toBe(1);
    expect(choices[3].at.getDate()).toBe(4);
    const late = remindChoices(new Date(2027, 0, 2, 19, 0));
    expect(late.map((c) => c.id)).toEqual(['hour', 'tomorrow', 'week']);
  });
  it('on a Monday, next week is a week on', () => {
    const monday = new Date(2027, 0, 4, 10, 0);
    expect(remindChoices(monday).slice(-1)[0].at.getDate()).toBe(11);
  });
});

describe('remindText', () => {
  it('says today and tomorrow in words', () => {
    const now = new Date(2027, 0, 2, 10, 0);
    expect(remindText(new Date(2027, 0, 2, 18, 0).toISOString(), now)).toMatch(/^Today /);
    expect(remindText(new Date(2027, 0, 3, 9, 0).toISOString(), now)).toMatch(/^Tomorrow /);
    expect(remindText(new Date(2027, 0, 4, 9, 0).toISOString(), now)).not.toMatch(/^(Today|Tomorrow)/);
  });
});
