// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FeedsTab } from './FeedsTab';
import { MyFeeds } from './MyFeeds';
import { byText, cleanup, click, render, settle, withDestinations } from './testing';
import type { Feed } from './types';

const feedsApi = vi.hoisted(() => ({
  catalogue: vi.fn(),
  list: vi.fn(),
  mine: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  replaceToken: vi.fn(),
  sendTest: vi.fn(),
  events: vi.fn(),
  repositories: vi.fn(),
  destinationChoices: vi.fn(),
  addDestination: vi.fn(),
  updateDestination: vi.fn(),
  removeDestination: vi.fn(),
}));
vi.mock('./api', () => ({ feedsApi }));
vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'u9', name: 'Asha Rao' } }),
}));

const feed = (over: Partial<Feed> = {}): Feed => withDestinations({
  id: 'f1',
  name: 'Tekton',
  source: 'webhook',
  destination: { type: 'channel', id: 'c1', name: 'devteam' },
  project: '',
  events: ['*'],
  filters: { failuresOnly: false, environments: [], branches: [], projects: [] },
  personal: false,
  verify: { mode: 'none', header: '' },
  urlHint: 'https://teamup.example.com/api/hooks/tuf_…Qx7a',
  createdBy: null,
  createdAt: '2026-12-20T10:00:00Z',
  updatedAt: '2026-12-20T10:00:00Z',
  lastEventAt: null,
  failedCount: 0,
  repository: null,
  dashboardUrl: '',
  noAccess: false,
  ...over,
}, over);

const ok = <T,>(data: T) => Promise.resolve({ data });

function type(el: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
  setter.call(el, value);
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

beforeEach(() => {
  Object.values(feedsApi).forEach((f) => f.mockReset());
  feedsApi.catalogue.mockReturnValue(
    ok({ groups: [{ name: 'Builds', events: [{ name: 'build.failed', title: 'Build failed', default: true }] }] })
  );
  feedsApi.destinationChoices.mockReturnValue(ok({ channels: [], people: [], teams: [] }));
});
afterEach(cleanup);

describe('filters on a feed', () => {
  it('a feed row explains its filters in plain words', async () => {
    feedsApi.list.mockReturnValue(
      ok({ feeds: [feed({ filters: { failuresOnly: true, environments: ['production'], branches: [], projects: [] } }), feed({ id: 'f2' })] })
    );
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    const rows = host.querySelectorAll('[data-testid="feed-row"]');
    expect(rows[0].querySelector('[data-testid="feed-filters"]')?.textContent).toBe('Only failures, only production');
    expect(rows[1].querySelector('[data-testid="feed-filters"]')).toBeNull();
  });

  it('the form sends the filters it was given, and explains them as they are typed', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    feedsApi.create.mockReturnValue(ok({ feed: feed(), url: 'https://x/api/hooks/tuf_T' }));
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    await click(byText('button', 'New feed', host));
    type(document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!, 'Tekton');
    await click(document.querySelector('#feed-filters input[type="checkbox"]'));
    type(document.querySelector<HTMLInputElement>('input[aria-label="Only these environments"]')!, 'production, Production');
    type(document.querySelector<HTMLInputElement>('input[aria-label="Only these branches"]')!, 'main, release/*');
    await settle();
    expect(document.querySelector('[data-testid="feed-filter-summary"]')?.textContent).toContain(
      'Only failures, only production, branches main and release/*'
    );
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create.mock.calls[0][0].filters).toEqual({
      failuresOnly: true,
      environments: ['production'],
      branches: ['main', 'release/*'],
      projects: [],
    });
  });

  it('an unfiltered new feed sends no filters, and an edit that leaves them alone sends none', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [feed({ filters: { failuresOnly: false, environments: [], branches: ['main'], projects: [] } })] }));
    feedsApi.update.mockReturnValue(ok({ feed: feed() }));
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    await click(byText('button', 'Edit', host));
    expect(document.querySelector<HTMLInputElement>('input[aria-label="Only these branches"]')!.value).toBe('main');
    await click(byText('button', 'Save feed', document.body));
    expect(feedsApi.update.mock.calls[0][1].filters).toBeUndefined();
  });

  it('clearing the filters in an edit sends them empty', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [feed({ filters: { failuresOnly: true, environments: [], branches: [], projects: [] } })] }));
    feedsApi.update.mockReturnValue(ok({ feed: feed() }));
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    await click(byText('button', 'Edit', host));
    await click(document.querySelector('#feed-filters input[type="checkbox"]'));
    await click(byText('button', 'Save feed', document.body));
    expect(feedsApi.update.mock.calls[0][1].filters).toEqual({
      failuresOnly: false,
      environments: [],
      branches: [],
      projects: [],
    });
  });
});

describe('My feeds', () => {
  it('lists only the signed-in person\'s own feeds, without a "Posts to" line', async () => {
    feedsApi.mine.mockReturnValue(
      ok({ feeds: [feed({ name: 'My deploys', personal: true, destination: { type: 'person', id: 'u9', name: 'Asha Rao' } })] })
    );
    const host = await render(<MyFeeds />);
    expect(feedsApi.mine).toHaveBeenCalled();
    expect(feedsApi.list).not.toHaveBeenCalled();
    expect(host.textContent).toContain('My feeds');
    expect(host.textContent).toContain('My deploys');
    expect(host.querySelector('[data-testid="feed-destination"]')).toBeNull();
  });

  it('lists a feed an admin made for the person and lets them manage it', async () => {
    feedsApi.mine.mockReturnValue(
      ok({
        feeds: [feed({ name: 'From the admin', personal: false, destination: { type: 'person', id: 'u9', name: 'Asha Rao' } })],
      })
    );
    feedsApi.replaceToken.mockReturnValue(ok({ feed: feed(), url: 'https://x/api/hooks/tuf_N' }));
    feedsApi.remove.mockReturnValue(ok({}));
    const host = await render(<MyFeeds />);
    expect(host.textContent).toContain('From the admin');
    for (const label of ['Edit', 'Send test', 'Last events', 'Replace URL', 'Delete']) {
      expect(byText('button', label, host)).toBeTruthy();
    }
    await click(byText('button', 'Delete', host));
    await click(byText('button', 'Delete feed', document.body));
    expect(feedsApi.remove).toHaveBeenCalledWith('f1');
  });

  it('warns plainly on a feed of a repository the person can no longer see', async () => {
    const repository = { id: 'r1', name: 'acme/billing', private: true, present: true };
    feedsApi.mine.mockReturnValue(
      ok({
        feeds: [
          feed({ id: 'f1', name: 'Lost', source: 'github', personal: true, urlHint: '', repository, noAccess: true }),
          feed({ id: 'f2', name: 'Fine', source: 'github', personal: true, urlHint: '', repository }),
        ],
      })
    );
    const host = await render(<MyFeeds />);
    const rows = host.querySelectorAll('[data-testid="feed-row"]');
    expect(rows[0].querySelector('[data-testid="feed-no-access"]')?.textContent).toBe(
      'You no longer have access to this repository; nothing is posted.'
    );
    expect(rows[1].querySelector('[data-testid="feed-no-access"]')).toBeNull();
  });

  const pickSource = async (label: string) => {
    const radio = Array.from(document.querySelectorAll<HTMLLabelElement>('[aria-label="Receives from"] label')).find((l) =>
      l.textContent?.startsWith(label)
    );
    await click(radio?.querySelector('input') ?? null);
  };

  it('a GitHub feed of their own follows one repository they can see, never every one', async () => {
    feedsApi.mine.mockReturnValue(ok({ feeds: [] }));
    feedsApi.repositories.mockReturnValue(
      ok({ connected: true, account: 'acme', every: false, repositories: [{ id: 'r1', name: 'acme/site', private: false, present: true }] })
    );
    const host = await render(<MyFeeds />);
    await click(byText('button', 'New feed', host));
    type(document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!, 'My code');
    await pickSource('GitHub');
    expect(feedsApi.repositories).toHaveBeenCalledWith('github', undefined);
    expect(document.body.textContent).not.toContain('Every repository');
    expect(byText('button', 'Create feed', document.body)?.getAttribute('title')).toBe('Choose the repository to follow.');
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create).not.toHaveBeenCalled();
  });

  it('says why when no repository they can see is connected', async () => {
    feedsApi.mine.mockReturnValue(ok({ feeds: [] }));
    feedsApi.repositories.mockReturnValue(ok({ connected: true, account: 'acme', every: false, repositories: [] }));
    const host = await render(<MyFeeds />);
    await click(byText('button', 'New feed', host));
    await pickSource('Bitbucket');
    expect(document.body.textContent).toContain('No Bitbucket repository you have access to is connected');
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create).not.toHaveBeenCalled();
  });

  it('makes a feed to the person themselves, with no destination to choose', async () => {
    feedsApi.mine.mockReturnValue(ok({ feeds: [] }));
    feedsApi.create.mockReturnValue(ok({ feed: feed({ personal: true }), url: 'https://x/api/hooks/tuf_T' }));
    const host = await render(<MyFeeds />);
    await click(byText('button', 'New feed', host));
    expect(document.querySelector('#feed-destination')).toBeNull();
    expect(document.body.textContent).toContain('Only you can read it');
    type(document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!, 'My deploys');
    await settle();
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create.mock.calls[0][0]).toMatchObject({
      name: 'My deploys',
      destination: { type: 'person', id: 'u9' },
    });
  });
});
