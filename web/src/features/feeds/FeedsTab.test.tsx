// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FeedsTab } from './FeedsTab';
import { FeedsAdminTab } from './FeedsAdminTab';
import { FeedSecretDialog } from './FeedSecretDialog';
import { byText, cleanup, click, render, settle } from './testing';
import type { Feed } from './types';

const feedsApi = vi.hoisted(() => ({
  catalogue: vi.fn(),
  list: vi.fn(),
  get: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  replaceToken: vi.fn(),
  sendTest: vi.fn(),
  events: vi.fn(),
}));
vi.mock('./api', () => ({ feedsApi }));

const feed = (over: Partial<Feed> = {}): Feed => ({
  id: 'f1',
  name: 'Tekton',
  source: 'webhook',
  destination: { type: 'channel', id: 'c1', name: 'devteam' },
  project: 'billing-api',
  events: ['*'],
  filters: { failuresOnly: false, environments: [], branches: [], projects: [] },
  personal: false,
  verify: { mode: 'none', header: '' },
  urlHint: 'https://teamup.example.com/api/hooks/tuf_…Qx7a',
  createdBy: { id: 'u1', name: 'Asha' },
  createdAt: '2026-12-20T10:00:00Z',
  updatedAt: '2026-12-20T10:00:00Z',
  lastEventAt: null,
  failedCount: 0,
  ...over,
});

const ok = <T,>(data: T) => Promise.resolve({ data });

beforeEach(() => {
  Object.values(feedsApi).forEach((f) => f.mockReset());
  feedsApi.catalogue.mockReturnValue(
    ok({ groups: [{ name: 'Builds', events: [{ name: 'build.failed', title: 'Build failed', default: true }] }] })
  );
});
afterEach(cleanup);

const channel = { id: 'c1', name: 'devteam' };

describe('Feeds tab in channel settings', () => {
  it('shows skeleton rows while it loads', async () => {
    feedsApi.list.mockReturnValue(new Promise(() => undefined));
    const host = await render(<FeedsTab channel={channel} />);
    expect(host.querySelector('[data-testid="feeds-loading"]')).not.toBeNull();
  });

  it('asks for this channel only', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    await render(<FeedsTab channel={channel} />);
    expect(feedsApi.list).toHaveBeenCalledWith('c1');
  });

  it('empty: says what feeds are for and offers New feed', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    const host = await render(<FeedsTab channel={channel} />);
    expect(host.textContent).toContain('Post events from Tekton, Harbor');
    expect(byText('button', 'New feed', host)).not.toBeNull();
  });

  it('list: name, project, masked address, how many events, last event, failures, and the actions', async () => {
    feedsApi.list.mockReturnValue(
      ok({
        feeds: [
          feed({ failedCount: 3, lastEventAt: new Date(Date.now() - 5 * 60_000).toISOString() }),
          feed({ id: 'f2', name: 'Harbor', events: ['build.failed', 'other'], project: '' }),
        ],
      })
    );
    const host = await render(<FeedsTab channel={channel} />);
    const rows = host.querySelectorAll('[data-testid="feed-row"]');
    expect(rows).toHaveLength(2);
    const first = rows[0].textContent!;
    expect(first).toContain('Tekton');
    expect(first).toContain('billing-api');
    expect(first).toContain('tuf_…Qx7a');
    expect(first).toContain('Everything');
    expect(first).toContain('5m ago');
    expect(rows[0].querySelector('[data-testid="feed-failed-count"]')?.textContent).toContain('3');
    expect(rows[1].textContent).toContain('2 events');
    expect(rows[1].textContent).toContain('No events yet');
    expect(rows[1].querySelector('[data-testid="feed-failed-count"]')).toBeNull();
    for (const action of ['Edit', 'Send test', 'Last events', 'Replace URL', 'Delete']) {
      expect(byText('button', action, rows[0])).not.toBeNull();
    }
  });

  it('error: the API message and a Retry that asks again', async () => {
    feedsApi.list.mockRejectedValueOnce({ isAxiosError: true, response: { status: 403, data: { error: 'You may not manage feeds here.' } } });
    feedsApi.list.mockReturnValue(ok({ feeds: [feed()] }));
    const host = await render(<FeedsTab channel={channel} />);
    expect(host.querySelector('[role="alert"]')?.textContent).toContain('You may not manage feeds here.');
    await click(byText('button', 'Retry', host));
    expect(feedsApi.list).toHaveBeenCalledTimes(2);
    expect(host.querySelectorAll('[data-testid="feed-row"]')).toHaveLength(1);
  });

  it('Send test posts a test event', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [feed()] }));
    feedsApi.sendTest.mockReturnValue(ok({ event: {} }));
    const host = await render(<FeedsTab channel={channel} />);
    await click(byText('button', 'Send test', host));
    expect(feedsApi.sendTest).toHaveBeenCalledWith('f1');
  });

  it('after Send test the row shows its last event, not "No events yet"', async () => {
    feedsApi.list
      .mockReturnValueOnce(ok({ feeds: [feed()] }))
      .mockReturnValue(ok({ feeds: [feed({ lastEventAt: new Date().toISOString() })] }));
    feedsApi.sendTest.mockReturnValue(ok({ event: {} }));
    const host = await render(<FeedsTab channel={channel} />);
    expect(host.textContent).toContain('No events yet');
    await click(byText('button', 'Send test', host));
    await settle();
    expect(host.textContent).not.toContain('No events yet');
    expect(host.textContent).toContain('Last event');
  });

  it('Delete asks first, and only then deletes', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [feed()] }));
    feedsApi.remove.mockReturnValue(Promise.resolve({}));
    const host = await render(<FeedsTab channel={channel} />);
    await click(byText('button', 'Delete', host.querySelector('[data-testid="feed-row"]')!));
    expect(feedsApi.remove).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain('Delete Tekton?');
    await click(byText('button', 'Delete feed', document.body));
    expect(feedsApi.remove).toHaveBeenCalledWith('f1');
  });

  it('creating shows the address once, and says it will not be shown again', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    feedsApi.create.mockReturnValue(
      ok({ feed: feed(), url: 'https://teamup.example.com/api/hooks/tuf_SECRETTOKEN' })
    );
    const host = await render(<FeedsTab channel={channel} />);
    await click(byText('button', 'New feed', host));
    const name = document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
    setter.call(name, 'Tekton');
    name.dispatchEvent(new Event('input', { bubbles: true }));
    await settle();
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create).toHaveBeenCalledTimes(1);
    expect(feedsApi.create.mock.calls[0][0]).toMatchObject({
      name: 'Tekton',
      destination: { type: 'channel', id: 'c1' },
      events: ['build.failed'],
      verify: { mode: 'none' },
    });
    expect(document.body.textContent).toContain('tuf_SECRETTOKEN');
    expect(document.body.textContent).toContain('will not be shown again');
  });
});

describe('Feeds tab in Admin', () => {
  it('lists every feed with where it posts', async () => {
    feedsApi.list.mockReturnValue(
      ok({
        feeds: [
          feed(),
          feed({ id: 'f2', name: 'Deploys', destination: { type: 'person', id: 'u2', name: 'Asha' } }),
          feed({ id: 'f3', name: 'Images', destination: { type: 'team', id: 't1', name: 'Platform' } }),
        ],
      })
    );
    const host = await render(<FeedsAdminTab />);
    expect(feedsApi.list).toHaveBeenCalledWith(undefined);
    const where = Array.from(host.querySelectorAll('[data-testid="feed-destination"]')).map((e) => e.textContent);
    expect(where).toEqual(['Posts to #devteam', 'Posts to Asha', 'Posts to Team Platform']);
  });
});

describe('FeedSecretDialog', () => {
  it('shows the address and the secret, and says they will not be shown again', async () => {
    await render(
      <FeedSecretDialog
        reveal={{
          feedName: 'Tekton',
          url: 'https://teamup.example.com/api/hooks/tuf_abc',
          secret: 'tuh_secretvalue',
          verify: { mode: 'header', header: 'Authorization' },
        }}
        onClose={() => undefined}
      />
    );
    const values = Array.from(document.querySelectorAll('[data-testid="feed-secret-value"]')).map((e) => e.textContent);
    expect(values).toEqual(['https://teamup.example.com/api/hooks/tuf_abc', 'tuh_secretvalue']);
    expect(document.body.textContent).toContain('will not be shown again');
    expect(document.body.textContent).toContain('teamup-notify');
  });

  it('shows only a new secret when there is no address to show', async () => {
    await render(
      <FeedSecretDialog
        reveal={{ feedName: 'Tekton', secret: 'tus_key', verify: { mode: 'hmac', header: '' } }}
        onClose={() => undefined}
      />
    );
    const values = Array.from(document.querySelectorAll('[data-testid="feed-secret-value"]')).map((e) => e.textContent);
    expect(values).toEqual(['tus_key']);
  });

  it('shows nothing while there is nothing to reveal', async () => {
    await render(<FeedSecretDialog reveal={null} onClose={() => undefined} />);
    expect(document.querySelector('[data-testid="feed-secret-value"]')).toBeNull();
  });
});
