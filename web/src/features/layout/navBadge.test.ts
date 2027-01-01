import { describe, expect, it } from 'vitest';
import { navBadge, navTarget } from './navBadge';

describe('the Tasks link with news', () => {
  it('opens only the updated tasks while there are any', () => {
    expect(navTarget('/tasks', { tasks: 2 })).toBe('/tasks?updated=1');
    expect(navTarget('/tasks', { tasks: 0 })).toBe('/tasks');
    expect(navTarget('/chat', { tasks: 2 })).toBe('/chat');
  });

  it('says how many tasks have news', () => {
    expect(navBadge('/tasks', { chats: 0, tasks: 1 })?.spoken).toBe('1 task with unread updates');
    expect(navBadge('/tasks', { chats: 0, tasks: 0 })).toBeNull();
  });
});

describe('how each place shows what is new', () => {
  it('gives only Activity a red number', () => {
    expect(navBadge('/activity', { chats: 0, tasks: 0, activity: 6 })).toMatchObject({ count: 6, look: 'alert', testId: 'activity-unread-badge' });
    for (const path of ['/chat', '/mail', '/tasks']) {
      expect(navBadge(path, { chats: 3, tasks: 3, mail: 3, activity: 3 })?.look, path).not.toBe('alert');
    }
  });

  it('shows Chat as a dot, and Mail and Tasks as a grey number', () => {
    expect(navBadge('/chat', { chats: 3, tasks: 0 })?.look).toBe('dot');
    expect(navBadge('/mail', { chats: 0, tasks: 0, mail: 12 })?.look).toBe('count');
    expect(navBadge('/tasks', { chats: 0, tasks: 2 })?.look).toBe('count');
  });

  it('still says the number to a screen reader when only a dot shows', () => {
    expect(navBadge('/chat', { chats: 3, tasks: 0 })?.spoken).toBe('3 chats with unread messages');
    expect(navBadge('/activity', { chats: 0, tasks: 0, activity: 1 })?.spoken).toBe('1 unread notification');
    expect(navBadge('/activity', { chats: 0, tasks: 0, activity: 0 })).toBeNull();
  });
});
