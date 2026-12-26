// @vitest-environment happy-dom
import { act, useEffect, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Message as Frame, WSMessageType } from '@/shared/types/protocol';
import { FeedCard } from './FeedCard';
import { applyCardUpdate, cardFrame, watchCardUpdates } from './liveCard';
import { cleanup, render } from './testing';
import type { FeedCardData } from './types';

afterEach(cleanup);

const opened: FeedCardData = {
  v: 1,
  kind: 'pull',
  source: 'github',
  event: 'pull.opened',
  status: 'running',
  alert: false,
  title: '#12 Faster invoices',
  project: 'billing-api',
  code: { provider: 'github', repository: 'acme/billing-api', number: 12 },
  occurredAt: '2026-12-25T10:00:00Z',
  changeKey: 'pull:github/acme/billing-api#12',
};

const withChange = (stage: string, status: FeedCardData['status'], title: string, event: string): FeedCardData => ({
  ...opened,
  change: { stage, status, event, title, at: '2026-12-25T10:05:00Z' },
});

const message = { id: 'root', channelId: 'c1', content: 'billing-api: #12 Faster invoices', card: opened };

/** A socket to drive by hand: what watchCardUpdates subscribes to. */
function fakeSocket() {
  const handlers = new Map<WSMessageType, Array<(msg: Frame) => void>>();
  const on = (type: WSMessageType, handler: (msg: Frame) => void) => {
    handlers.set(type, [...(handlers.get(type) ?? []), handler]);
    return () => handlers.set(type, (handlers.get(type) ?? []).filter((h) => h !== handler));
  };
  const send = (type: WSMessageType, payload: unknown) => {
    for (const h of handlers.get(type) ?? []) h({ type, payload } as Frame);
  };
  return { on, send, count: (type: WSMessageType) => handlers.get(type)?.length ?? 0 };
}

describe('cardFrame', () => {
  it('reads a chat.card frame', () => {
    const card = withChange('built', 'success', 'build-and-push passed', 'build.done');
    expect(cardFrame({ channelId: 'c1', messageId: 'root', card })).toEqual({ channelId: 'c1', messageId: 'root', card });
  });

  it('refuses one with no message or no card', () => {
    expect(cardFrame({ channelId: 'c1', card: opened })).toBeNull();
    expect(cardFrame({ channelId: 'c1', messageId: 'root' })).toBeNull();
    expect(cardFrame(null)).toBeNull();
  });
});

describe('applyCardUpdate', () => {
  it('replaces the card and nothing else', () => {
    const card = withChange('deployed', 'success', 'Deployed 1.4.2 to production', 'deploy.done');
    expect(applyCardUpdate(message, card)).toEqual({ ...message, card });
  });
});

describe('watchCardUpdates', () => {
  it('patches the message wherever it is, and stops when told', () => {
    const socket = fakeSocket();
    const patch = vi.fn();
    const stop = watchCardUpdates(socket.on, patch);
    const card = withChange('failed', 'failure', 'build-and-push failed', 'build.failed');
    socket.send('chat.card', { channelId: 'c1', messageId: 'root', card });
    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch.mock.calls[0][0]).toBe('root');
    expect(patch.mock.calls[0][1](message)).toEqual({ ...message, card });

    socket.send('chat.card', { channelId: 'c1' });
    expect(patch).toHaveBeenCalledTimes(1);
    stop();
    expect(socket.count('chat.card')).toBe(0);
  });

  it('moves the badge on screen live, as the change moves on', async () => {
    const socket = fakeSocket();
    function Root() {
      const [shown, setShown] = useState(message);
      useEffect(
        () =>
          watchCardUpdates<typeof message>(socket.on, (id, update) =>
            setShown((m) => (m.id === id ? update(m) : m))
          ),
        []
      );
      return <FeedCard card={shown.card} />;
    }
    const host = await render(<Root />);
    const badge = () => host.querySelector('[data-testid="feed-card-status"]')?.textContent;
    const stage = () => host.querySelector('[data-testid="feed-card"]')?.getAttribute('data-change');
    expect(badge()).toBe('Open');
    expect(stage()).toBeNull();

    await act(async () =>
      socket.send('chat.card', {
        channelId: 'c1',
        messageId: 'root',
        card: withChange('failed', 'failure', 'build-and-push failed', 'build.failed'),
      })
    );
    expect(badge()).toBe('Failed');
    expect(stage()).toBe('failed');
    expect(host.textContent).toContain('Latest: build-and-push failed');

    await act(async () =>
      socket.send('chat.card', {
        channelId: 'c1',
        messageId: 'root',
        card: withChange('rolled_back', 'success', 'Rolled back to 1.4.1 in production', 'rollback.done'),
      })
    );
    expect(badge()).toBe('Rolled back');
    expect(host.querySelector('[data-testid="feed-card-status"]')?.className).toContain('violet');

    // Another message's card leaves this one alone.
    await act(async () =>
      socket.send('chat.card', {
        channelId: 'c1',
        messageId: 'other',
        card: withChange('deployed', 'success', 'Deployed', 'deploy.done'),
      })
    );
    expect(badge()).toBe('Rolled back');
  });
});
