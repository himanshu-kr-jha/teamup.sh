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
