import { describe, expect, it } from 'vitest';
import { firstNewMessageId } from './newMessages';

const m = (id: string, userId: string, kind?: string) => ({ id, userId, kind });

describe('firstNewMessageId', () => {
  const list = [m('a', 'me'), m('b', 'mia'), m('c', 'alice'), m('d', 'me'), m('e', 'alice')];

  it('is the oldest of the last unread messages somebody else wrote', () => {
    expect(firstNewMessageId(list, 2, 'me')).toBe('c');
    expect(firstNewMessageId(list, 1, 'me')).toBe('e');
  });

  it('is nothing when everything is read', () => {
    expect(firstNewMessageId(list, 0, 'me')).toBeUndefined();
  });

  it('counts no call events, and stops at the oldest loaded when more are unread than shown', () => {
    expect(firstNewMessageId([m('x', 'mia', 'event'), m('y', 'mia')], 1, 'me')).toBe('y');
    expect(firstNewMessageId(list, 9, 'me')).toBe('b');
  });
});
