import { describe, expect, it } from 'vitest';
import { canHide, listedConversations, withHidden, withShown } from './hidden';
import { touched } from './conversationOrder';
import { unreadChatCount } from './useUnreadChats';

// Hiding a conversation (owner, 31 Dec 2026): out of your own list until
// something new is said in it. The server marks it; the list in hand follows
// the socket, so the web has to bring it back itself when a message lands.

const bram = { id: 'bram', type: 'dm', lastMessageAt: '2026-12-31T09:00:00.000Z', unreadCount: 2 };
const hidden = { ...bram, hidden: true, hiddenAt: '2026-12-31T10:00:00.000Z' };
const deploys = { id: 'deploys', type: 'feed', lastMessageAt: '2026-12-30T09:00:00.000Z', hidden: false };

describe('hiding a conversation', () => {
  it('is for conversations with a person or a feed, not channels or your own chat', () => {
    expect(canHide({ type: 'dm' })).toBe(true);
    expect(canHide({ type: 'feed' })).toBe(true);
    expect(canHide({ type: 'public' })).toBe(false);
    expect(canHide({ type: 'group' })).toBe(false);
    expect(canHide({ type: 'announcement' })).toBe(false);
    expect(canHide({ type: 'self' })).toBe(false);
  });

  it('leaves a hidden conversation out of the list, unless it is the one open', () => {
    expect(listedConversations([hidden, deploys], null).map((c) => c.id)).toEqual(['deploys']);
    expect(listedConversations([hidden, deploys], 'bram').map((c) => c.id)).toEqual(['bram', 'deploys']);
  });

  it('marks one hidden in the list in hand, and back again for Undo', () => {
    const list = withHidden([bram, deploys], 'bram', '2026-12-31T10:00:00.000Z');
    expect(list[0]).toMatchObject({ hidden: true, hiddenAt: '2026-12-31T10:00:00.000Z' });
    expect(list[1]).toBe(deploys);
    const back = withShown(list, 'bram');
    expect(back[0]).toMatchObject({ hidden: false, hiddenAt: null });
  });

  it('comes back when a new message lands in it', () => {
    const list = touched([hidden, deploys], 'bram', '2026-12-31T10:05:00.000Z');
    expect(list[0].hidden).toBe(false);
    expect(listedConversations(list, null).map((c) => c.id)).toEqual(['bram', 'deploys']);
  });

  it('stays hidden for a frame from before it was hidden', () => {
    const list = touched([hidden], 'bram', '2026-12-31T09:30:00.000Z');
    expect(list[0].hidden).toBe(true);
  });

  it('keeps no badge alive on the Chat tab while hidden', () => {
    expect(unreadChatCount([hidden, { ...deploys, unreadCount: 1 }])).toBe(1);
    expect(unreadChatCount([bram])).toBe(1);
  });
});
