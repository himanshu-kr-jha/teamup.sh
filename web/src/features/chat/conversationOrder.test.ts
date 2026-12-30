import { QueryClient, QueryObserver } from '@tanstack/react-query';
import { describe, expect, it } from 'vitest';
import { byRecentActivity, touchConversation, touched } from './conversationOrder';

const design = { id: 'design', createdAt: '2026-11-01T09:00:00Z', lastMessageAt: '2026-11-20T09:00:00Z' };
const general = { id: 'general', createdAt: '2026-10-01T09:00:00Z', lastMessageAt: '2026-11-27T09:00:00Z' };
const quiet = { id: 'quiet', createdAt: '2026-09-01T09:00:00Z' };
const fresh = { id: 'fresh', createdAt: '2026-11-28T09:00:00Z' };

describe('the conversation list order', () => {
  it('puts the latest message first, and one never written in counts from when it was made', () => {
    expect(byRecentActivity([quiet, design, fresh, general]).map((c) => c.id)).toEqual(['fresh', 'general', 'design', 'quiet']);
  });

  it('keeps the order it was given for ties, and does not change the list it was given', () => {
    const a = { id: 'a', createdAt: '2026-11-01T09:00:00Z' };
    const b = { id: 'b', createdAt: '2026-11-01T09:00:00Z' };
    const given = [a, b];
    expect(byRecentActivity(given).map((c) => c.id)).toEqual(['a', 'b']);
    expect(given).toEqual([a, b]);
  });

  it('moves a conversation to the top when a message arrives in it', () => {
    const list = touched([general, design, quiet], 'quiet', '2026-11-28T10:00:00Z');
    expect(byRecentActivity(list).map((c) => c.id)).toEqual(['quiet', 'general', 'design']);
  });

  it('never moves one back for a frame that arrives late, and leaves the list alone then', () => {
    const list = [general, design];
    expect(touched(list, 'general', '2026-11-01T00:00:00Z')).toBe(list);
    expect(touched(list, 'nowhere', '2026-11-28T10:00:00Z')).toBe(list);
    expect(touched(list, 'general', 'not a time')).toBe(list);
  });
});

// The list is read again when the socket comes up, to catch what was missed.
// A message that arrives while that read is on its way is newer than what the
// read will bring back, and must not be lost to it.
describe('a message that arrives while the list is being read again', () => {
  it('is not lost to the older answer', async () => {
    const stale = { data: [{ ...quiet }, { ...general }] };
    const current = { data: [{ ...quiet, lastMessageAt: '2026-11-28T10:00:00Z' }, { ...general }] };
    let reads = 0;
    let answerFirstRead!: () => void;
    const client = new QueryClient();
    client.setQueryData(['channels'], stale);
    const observer = new QueryObserver(client, {
      queryKey: ['channels'],
      queryFn: () => {
        reads++;
        if (reads === 1) return new Promise<typeof stale>((resolve) => { answerFirstRead = () => resolve(stale); });
        return Promise.resolve(current);
      },
    });
    const stop = observer.subscribe(() => {});
    // The read is on its way, and has not yet seen the message.
    await Promise.resolve();
    expect(reads).toBe(1);

    touchConversation(client, 'quiet', '2026-11-28T10:00:00Z');
    answerFirstRead();
    await new Promise((r) => setTimeout(r, 20));

    const list = (client.getQueryData(['channels']) as typeof stale).data;
    expect(byRecentActivity(list).map((c) => c.id)).toEqual(['quiet', 'general']);
    stop();
  });
});
