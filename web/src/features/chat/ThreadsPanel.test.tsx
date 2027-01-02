// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '@/features/feeds/testing';

const threads = vi.fn();
vi.mock('@/shared/api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/shared/api/client')>()),
  channelsApi: {
    threads: (id: string, before?: { at: string; id: string }) => threads(id, before),
  },
}));

const { ThreadsPanel } = await import('./ThreadsPanel');

const now = new Date().toISOString();
const summary = (id: string, over: Record<string, unknown> = {}) => ({
  root: {
    id,
    channelId: 'c1',
    userId: 'u2',
    userName: 'Mia Kapoor',
    content: `Release ${id} is on staging.`,
    attachments: [],
    reactions: {},
    createdAt: now,
  },
  replyCount: 4,
  lastReplyAt: now,
  lastReply: {
    id: `${id}-last`,
    userId: 'u3',
    userName: 'Pat Lee',
    content: 'Checks pass.',
    createdAt: now,
  },
  participants: [
    { id: 'u2', name: 'Mia Kapoor' },
    { id: 'u3', name: 'Pat Lee' },
  ],
  unread: 0,
  ...over,
});

async function panel(over: Record<string, unknown> = {}) {
  const props = {
    channelId: 'c1',
    where: '#platform',
    onOpen: vi.fn(),
    onClose: vi.fn(),
    ...over,
  };
  const host = await render(<ThreadsPanel {...props} />);
  await settle();
  return { host, props };
}

beforeEach(() => threads.mockReset());
afterEach(cleanup);

describe('the threads panel', () => {
  it('is headed Threads, says where, and closes', async () => {
    threads.mockResolvedValue({ data: { threads: [summary('r1')] } });
    const { host, props } = await panel();
    expect(host.querySelector('h2')?.textContent).toBe('Threads');
    expect(host.textContent).toContain('#platform');
    await click(host.querySelector('button[aria-label="Close threads"]'));
    expect(props.onClose).toHaveBeenCalled();
  });

  it('lists each thread with its message, its size, its last reply and who took part, and opens it', async () => {
    threads.mockResolvedValue({
      data: { threads: [summary('r1'), summary('r2', { unread: 2 })] },
    });
    const { host, props } = await panel();
    const rows = host.querySelectorAll('[data-thread]');
    expect(rows.length).toBe(2);
    expect(rows[0].textContent).toContain('Release r1 is on staging.');
    expect(rows[0].textContent).toContain('4 replies');
    expect(rows[0].textContent).toContain('Pat Lee: Checks pass.');
    expect(rows[0].querySelectorAll('[data-participant]').length).toBe(2);
    expect(rows[0].querySelector('[data-thread-unread]')).toBeNull();
    expect(rows[1].querySelector('[data-thread-unread]')?.textContent).toBe('2 new');
    await click(rows[1].querySelector('button'));
    expect(props.onOpen).toHaveBeenCalledWith('r2');
  });

  it('says so when the conversation has no threads yet', async () => {
    threads.mockResolvedValue({ data: { threads: [] } });
    const { host } = await panel();
    expect(host.textContent).toContain('No threads yet');
  });

  it('reads older threads on request when a page is full', async () => {
    const full = Array.from({ length: 30 }, (_, i) =>
      summary(`r${i}`, {
        lastReplyAt: new Date(Date.now() - i * 60_000).toISOString(),
      })
    );
    threads.mockResolvedValueOnce({ data: { threads: full } });
    threads.mockResolvedValueOnce({ data: { threads: [summary('old')] } });
    const { host } = await panel();
    await click(byText('button', 'Show older threads', host));
    await settle();
    // Where the page ended, with the root's id to break a tie at that time.
    expect(threads).toHaveBeenLastCalledWith('c1', { at: full[29].lastReplyAt, id: full[29].root.id });
    expect(host.querySelectorAll('[data-thread]').length).toBe(31);
  });
  it('names a feed by its name and shows its card title, not an empty author or a blank line', async () => {
    const card = { v: 1, kind: 'event', source: 'tekton', event: 'deploy.done', status: 'ok', alert: false, title: 'Deployed 2.14 to staging' };
    threads.mockResolvedValue({
      data: {
        threads: [
          summary('feed', {
            root: { id: 'feed', channelId: 'c1', userId: '', userName: '', kind: 'bot', bot: { name: 'Tekton', feedId: 'f1' }, card, content: '', attachments: [], reactions: {}, createdAt: now },
            lastReply: { id: 'feed-last', userId: '', userName: '', kind: 'bot', bot: { name: 'Tekton', feedId: 'f1' }, card: { ...card, title: 'Rolled back' }, content: '', createdAt: now },
          }),
        ],
      },
    });
    const { host } = await panel();
    const row = host.querySelector('[data-thread="feed"]');
    expect(row?.textContent).toContain('Tekton');
    expect(row?.textContent).toContain('Deployed 2.14 to staging');
    expect(row?.textContent).toContain('Tekton: Rolled back');
    expect(row?.textContent).not.toContain('Sent a file');
  });

  it('shows a shared mail as the mail, not its JSON', async () => {
    const content = JSON.stringify({ subject: 'Invoice for December', from: 'billing@example.test' });
    threads.mockResolvedValue({
      data: { threads: [summary('mail', { root: { id: 'mail', channelId: 'c1', userId: 'u2', userName: 'Mia Kapoor', kind: 'mail_card', content, attachments: [], reactions: {}, createdAt: now } })] },
    });
    const { host } = await panel();
    const row = host.querySelector('[data-thread="mail"]');
    expect(row?.textContent).not.toContain('{');
  });
});
