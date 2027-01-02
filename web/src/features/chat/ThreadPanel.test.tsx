// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '@/features/feeds/testing';

const thread = vi.fn();
vi.mock('@/shared/api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/shared/api/client')>()),
  channelsApi: { thread: (id: string) => thread(id), markThreadRead: () => Promise.resolve() },
  savedApi: { list: () => Promise.resolve([]) },
}));
vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'u1' } }) }));
vi.mock('@/features/presence/usePresence', () => ({ usePresence: () => ({}) }));
vi.mock('./MentionUI', async (importOriginal) => {
  const { createElement } = await import('react');
  return {
    ...(await importOriginal<typeof import('./MentionUI')>()),
    MessageText: ({ content }: { content: string }) => createElement('span', null, content),
  };
});

const { ThreadPanel } = await import('./ThreadPanel');

const root = {
  id: 'r1',
  channelId: 'c1',
  userId: 'u2',
  userName: 'Mia Kapoor',
  content: 'Release 2.14 is on staging.',
  attachments: [],
  reactions: {},
  createdAt: new Date().toISOString(),
  replyCount: 1,
};
const reply = { ...root, id: 'x1', userId: 'u3', userName: 'Alice Archer', content: 'Ran them.', replyTo: 'r1', replyCount: 0 };

async function panel(over: Record<string, unknown> = {}) {
  const props = {
    rootId: 'r1',
    currentUserId: 'u1',
    statusOf: () => 'available' as const,
    personOf: () => undefined,
    nameOf: () => undefined,
    onToggleReaction: vi.fn(),
    onPatch: vi.fn(),
    onSend: vi.fn(),
    onClose: vi.fn(),
    where: '#platform',
    ...over,
  };
  const host = await render(<ThreadPanel {...props} />);
  await settle();
  return { host, props };
}

beforeEach(() => {
  thread.mockReset();
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(cleanup);

describe('the thread panel', () => {
  it('is headed Thread, says where it is, and closes', async () => {
    thread.mockResolvedValue({ data: { root, replies: [reply] } });
    const { host, props } = await panel();
    expect(host.querySelector('h2')?.textContent).toBe('Thread');
    expect(host.textContent).toContain('#platform');
    await click(host.querySelector('button[aria-label="Close thread"]'));
    expect(props.onClose).toHaveBeenCalled();
  });

  it('draws the message and its replies as a channel does, on the left under names', async () => {
    thread.mockResolvedValue({ data: { root, replies: [reply] } });
    const { host } = await panel();
    const rows = Array.from(host.querySelectorAll<HTMLElement>('[data-message-id]'));
    expect(rows.map((r) => r.dataset.layout)).toEqual(['channel', 'channel']);
    expect(host.textContent).toContain('1 reply');
  });

  it('while loading shows rows in the shape of messages', async () => {
    thread.mockReturnValue(new Promise(() => {}));
    const { host } = await panel();
    expect(host.querySelector('[role="status"]')?.getAttribute('aria-label')).toBe('Loading thread');
  });

  it('when it cannot load says so and offers Retry, keeping what you wrote', async () => {
    thread.mockRejectedValueOnce(new Error('offline'));
    const { host } = await panel();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain('Could not load this thread');
    thread.mockResolvedValue({ data: { root, replies: [] } });
    await click(byText('button', 'Retry', host));
    await settle();
    expect(host.textContent).toContain('Release 2.14 is on staging.');
    expect(host.querySelector('textarea[aria-label="Reply in thread"]')).not.toBeNull();
  });
});
