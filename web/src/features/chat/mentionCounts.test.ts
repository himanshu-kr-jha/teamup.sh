import { describe, expect, it } from 'vitest';
import { clearMentionCount, countIncomingMention } from './mentionCounts';

const list = () => [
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
});

describe('clearMentionCount', () => {
  it('clears one conversation and returns the same list when there is nothing to clear', () => {
    const next = clearMentionCount(list(), 'c2');
    expect(next.find((c) => c.id === 'c2')?.mentionCount).toBe(0);
    const same = clearMentionCount(next, 'c2');
    expect(same).toBe(next);
  });
});
