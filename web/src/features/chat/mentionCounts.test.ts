import { describe, expect, it } from 'vitest';
import { clearMentionCount, countIncomingMention, editMovesMentions } from './mentionCounts';

interface Row {
  id: string;
  unreadCount: number;
  mentionCount?: number;
  threadMentionCount?: number;
}

const list = (): Row[] => [
  { id: 'c1', unreadCount: 0, mentionCount: 0 },
  { id: 'c2', unreadCount: 3, mentionCount: 1 },
];

describe('countIncomingMention', () => {
  it('adds one to the conversation a message naming you arrived in', () => {
    const next = countIncomingMention(list(), { channelId: 'c2', mentions: ['me', 'you'] }, 'me');
    expect(next.find((c) => c.id === 'c2')?.mentionCount).toBe(2);
    expect(next.find((c) => c.id === 'c1')?.mentionCount).toBe(0);
  });

  it('changes nothing for a message that does not name you', () => {
    const before = list();
    expect(countIncomingMention(before, { channelId: 'c2', mentions: ['you'] }, 'me')).toBe(before);
    expect(countIncomingMention(before, { channelId: 'c2' }, 'me')).toBe(before);
  });

  it('counts from nothing on a list from before counts existed', () => {
    const next = countIncomingMention(
      [{ id: 'c1' } as { id: string; mentionCount?: number }],
      { channelId: 'c1', mentions: ['me'] },
      'me'
    );
    expect(next[0].mentionCount).toBe(1);
  });

  it('counts a thread reply naming you as a thread mention too', () => {
    const next = countIncomingMention(list(), { channelId: 'c2', mentions: ['me'], replyTo: 'root' }, 'me');
    const c2 = next.find((c) => c.id === 'c2');
    expect(c2?.mentionCount).toBe(2);
    expect(c2?.threadMentionCount).toBe(1);
  });
});

describe('clearMentionCount', () => {
  it('clears one conversation and returns the same list when there is nothing to clear', () => {
    const next = clearMentionCount(list(), 'c2');
    expect(next.find((c) => c.id === 'c2')?.mentionCount).toBe(0);
    const same = clearMentionCount(next, 'c2');
    expect(same).toBe(next);
  });

  it('keeps the mentions still waiting in threads, which reading the timeline does not read', () => {
    const next = clearMentionCount([{ id: 'c1', mentionCount: 3, threadMentionCount: 1 }], 'c1');
    expect(next[0].mentionCount).toBe(1);
    expect(next[0].threadMentionCount).toBe(1);
    expect(clearMentionCount(next, 'c1')).toBe(next);
  });
});

describe('editMovesMentions', () => {
  it('is true when an edit names you now', () => {
    expect(editMovesMentions(list(), { channelId: 'c1', mentions: ['me'] }, 'me')).toBe(true);
  });

  it('is true when the conversation already counts mentions, since the edit may have taken you out', () => {
    expect(editMovesMentions(list(), { channelId: 'c2' }, 'me')).toBe(true);
  });

  it('is false for an edit that cannot move your count', () => {
    expect(editMovesMentions(list(), { channelId: 'c1', mentions: ['you'] }, 'me')).toBe(false);
    expect(editMovesMentions(undefined, { channelId: 'c1' }, 'me')).toBe(false);
  });
});
