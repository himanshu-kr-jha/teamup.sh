// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FeedsTab } from './FeedsTab';
import { FeedsAdminTab } from './FeedsAdminTab';
import { FeedEvents } from './FeedEvents';
import { byText, cleanup, click, destinationOf, render, settle, withDestinations } from './testing';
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
  repositories: vi.fn(),
  destinationChoices: vi.fn(),
  addDestination: vi.fn(),
  updateDestination: vi.fn(),
  removeDestination: vi.fn(),
}));
vi.mock('./api', () => ({ feedsApi }));

const devteam = { type: 'channel' as const, id: 'c1', name: 'devteam' };
const oncall = { type: 'channel' as const, id: 'c2', name: 'oncall' };
const platform = { type: 'team' as const, id: 't1', name: 'Platform' };

const feed = (over: Partial<Feed> = {}): Feed =>
  withDestinations(
    {
      id: 'f1',
      name: 'Deploys',
      source: 'webhook',
      destination: devteam,
      project: '',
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
      repository: null,
      dashboardUrl: '',
      noAccess: false,
      ...over,
    },
    over
  );

const ok = <T,>(data: T) => Promise.resolve({ data });

const choices = {
  channels: [
    { id: 'c1', name: 'devteam' },
    { id: 'c2', name: 'oncall' },
  ],
  people: [{ id: 'u2', name: 'Ravi', email: 'ravi@example.com' }],
  teams: [{ id: 't1', name: 'Platform' }],
};

beforeEach(() => {
  Object.values(feedsApi).forEach((f) => f.mockReset());
  feedsApi.catalogue.mockReturnValue(
    ok({ groups: [{ name: 'Builds', events: [{ name: 'build.failed', title: 'Build failed', default: true }] }] })
  );
  feedsApi.destinationChoices.mockReturnValue(ok(choices));
});
afterEach(cleanup);

function type(el: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
  setter.call(el, value);
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

/** Picks one place in a destination picker: its kind, then the option. */
async function choose(kind: 'A channel' | 'A person' | 'A team', name: string, label = 'Where it posts') {
  const radio = byText('[aria-label="Kind of destination"] label', kind, document.body);
  if (radio) await click(radio.querySelector('input'));
  await click(document.querySelector(`[role="combobox"][aria-label="${label}"]`));
  await click(byText('[role="option"]', name, document.body));
}

const names = (scope: ParentNode) =>
  Array.from(scope.querySelectorAll('[data-testid="feed-destination-name"]')).map((e) => e.textContent);

describe('making a feed that posts to several places', () => {
  it('in Admin: two channels and a team, sent as a list', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    feedsApi.create.mockReturnValue(ok({ feed: feed(), url: 'https://x/api/hooks/tuf_N' }));
    const host = await render(<FeedsAdminTab />);
    await click(byText('button', 'New feed', host));
    type(document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!, 'Deploys');
    await settle();
    expect(byText('button', 'Create feed', document.body)?.getAttribute('title')).toBe('Choose where this feed posts.');
    await choose('A channel', '#devteam');
    await choose('A channel', '#oncall');
    await choose('A team', 'Platform');
    const chips = Array.from(document.querySelectorAll('[data-testid="feed-chosen-destinations"] li')).map((l) => l.textContent);
    expect(chips).toEqual(['#devteam', '#oncall', 'Team Platform']);
    // A place already chosen is not offered again.
    await click(byText('[aria-label="Kind of destination"] label', 'A channel', document.body)!.querySelector('input'));
    await click(document.querySelector('[role="combobox"][aria-label="Where it posts"]'));
    expect(byText('[role="option"]', '#devteam', document.body)).toBeNull();
    await click(document.querySelector('[aria-label="Remove #oncall"]'));
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create.mock.calls[0][0]).toMatchObject({
      name: 'Deploys',
      destinations: [
        { type: 'channel', id: 'c1' },
        { type: 'team', id: 't1' },
      ],
    });
    expect(feedsApi.create.mock.calls[0][0].destination).toBeUndefined();
  });

  it("in a channel's settings: this channel, and anywhere else added", async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [] }));
    feedsApi.create.mockReturnValue(ok({ feed: feed(), url: 'https://x/api/hooks/tuf_N' }));
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    await click(byText('button', 'New feed', host));
    type(document.querySelector<HTMLInputElement>('input[placeholder="Tekton"]')!, 'Deploys');
    const chips = document.querySelector('[data-testid="feed-chosen-destinations"]')!;
    expect(chips.textContent).toContain('this channel');
    expect(chips.querySelector('button')).toBeNull();
    await choose('A channel', '#oncall', 'Also posts to');
    await click(byText('button', 'Create feed', document.body));
    expect(feedsApi.create.mock.calls[0][0].destinations).toEqual([
      { type: 'channel', id: 'c1' },
      { type: 'channel', id: 'c2' },
    ]);
  });
});

describe("a feed's destinations on its row", () => {
  const three = () =>
    feed({
      destinations: [
        destinationOf(devteam),
        destinationOf(oncall, { filters: { failuresOnly: true, environments: ['production'], branches: [], projects: [] } }),
        destinationOf(platform, { gone: 'the team was deleted' }),
      ],
    });

  it('lists each place with its own filters, marks this channel, and says why one no longer posts', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [three()] }));
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    const lines = host.querySelectorAll('[data-testid="feed-destination"]');
    expect(names(host)).toEqual(['#devteam', '#oncall', 'Team Platform']);
    expect(lines[0].textContent).toContain('this channel');
    expect(lines[1].querySelector('[data-testid="feed-destination-filters"]')?.textContent).toBe('Only failures, only production');
    expect(lines[2].querySelector('[data-testid="feed-destination-gone"]')?.textContent).toBe(
      'Nothing is posted here: the team was deleted.'
    );
    expect(byText('button', 'Add destination', host)).not.toBeNull();
  });

  it('adds a place with filters of its own, and the address is not shown again', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [feed()] }));
    feedsApi.addDestination.mockReturnValue(ok({ feed: feed(), destination: destinationOf(oncall) }));
    const host = await render(<FeedsAdminTab />);
    await click(byText('button', 'Add destination', host));
    expect(document.body.textContent).toContain('Its address stays as it is.');
    await choose('A channel', '#oncall', 'Also posts to');
    await click(document.querySelector('#feed-destination-filters input[type="checkbox"]'));
    await click(byText('button', 'Add destination', document.querySelector('[role="dialog"]')!));
    expect(feedsApi.addDestination).toHaveBeenCalledWith('f1', {
      type: 'channel',
      id: 'c2',
      filters: { failuresOnly: true, environments: [], branches: [], projects: [] },
    });
    // Nothing secret to show: the dialog closes and no address is revealed.
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.querySelector('[data-testid="feed-secret-value"]')).toBeNull();
  });

  it("changes one place's filters", async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [three()] }));
    feedsApi.updateDestination.mockReturnValue(ok({ feed: three(), destination: destinationOf(oncall) }));
    const host = await render(<FeedsAdminTab />);
    await click(host.querySelector('[aria-label="Filters for #oncall"]'));
    const envs = document.querySelector<HTMLInputElement>('[aria-label="Only these environments"]')!;
    expect(envs.value).toBe('production');
    type(envs, 'production, staging');
    await settle();
    await click(byText('button', 'Save filters', document.body));
    expect(feedsApi.updateDestination).toHaveBeenCalledWith('f1', 'd-c2', {
      failuresOnly: true,
      environments: ['production', 'staging'],
      branches: [],
      projects: [],
    });
  });

  it('removes a place only after asking, and never the last one', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [three(), feed({ id: 'f2', name: 'Alone' })] }));
    feedsApi.removeDestination.mockReturnValue(Promise.resolve({}));
    const host = await render(<FeedsAdminTab />);
    const rows = host.querySelectorAll('[data-testid="feed-row"]');
    expect(rows[1].querySelector('[aria-label^="Remove"]')).toBeNull();
    await click(rows[0].querySelector('[aria-label="Remove #oncall"]'));
    expect(feedsApi.removeDestination).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain('Stop posting Deploys to #oncall?');
    await click(byText('button', 'Remove destination', document.body));
    expect(feedsApi.removeDestination).toHaveBeenCalledWith('f1', 'd-c2');
  });

  it('removing a team says its members keep the conversation only if the feed reaches them another way', async () => {
    feedsApi.list.mockReturnValue(ok({ feeds: [three()] }));
    const host = await render(<FeedsAdminTab />);
    await click(host.querySelector('[aria-label="Remove Team Platform"]'));
    const text = document.querySelector('[role="dialog"]')!.textContent!;
    expect(text).toContain('unless the feed still reaches them another way');
    expect(text).toContain('opens again the next time the feed posts to them');
  });

  it('for a channel admin who does not manage the feed: only their own place, and nothing hidden is named', async () => {
    feedsApi.list.mockReturnValue(
      ok({
        feeds: [
          feed({
            canManage: false,
            urlHint: '',
            destinations: [
              destinationOf(devteam),
              destinationOf(platform, { canRemove: false }),
              destinationOf({ type: 'channel', id: '', name: '' }, { id: 'd-hidden', hidden: true, canRemove: false }),
            ],
          }),
        ],
      })
    );
    const host = await render(<FeedsTab channel={{ id: 'c1', name: 'devteam' }} />);
    const row = host.querySelector('[data-testid="feed-row"]')!;
    expect(names(row)).toEqual(['#devteam', 'Team Platform', 'a private channel']);
    for (const action of ['Edit', 'Send test', 'Last events', 'Replace URL', 'Delete', 'Add destination']) {
      expect(byText('button', action, row)).toBeNull();
    }
    expect(row.querySelector('[data-testid="feed-url-hint"]')).toBeNull();
    expect(row.querySelector('[data-testid="feed-managed-elsewhere"]')?.textContent).toContain('Made by Asha');
    expect(row.querySelector('[aria-label="Remove #devteam"]')).not.toBeNull();
    expect(row.querySelector('[aria-label="Filters for #devteam"]')).not.toBeNull();
    expect(row.querySelector('[aria-label="Remove Team Platform"]')).toBeNull();
  });
});

describe('Last events at each place', () => {
  it('shows what became of the event at each destination when there are several', async () => {
    const card = { v: 1, kind: 'deploy', source: 'simple', event: 'deploy.failed', status: 'failure', alert: true, title: 'Deploy failed', occurredAt: '2026-12-20T10:00:00Z', changeKey: '' };
    feedsApi.events.mockReturnValue(
      ok({
        events: [
          {
            id: 'e1',
            receivedAt: '2026-12-20T10:00:00Z',
            deliveredAt: null,
            state: 'pending',
            attempts: 2,
            lastError: '#oncall: post failed',
            test: false,
            card,
            deliveries: [
              { destinationId: 'd1', type: 'channel', name: 'devteam', state: 'delivered', attempts: 1, lastError: '', deliveredAt: '2026-12-20T10:00:01Z' },
              { destinationId: 'd2', type: 'channel', name: 'oncall', state: 'pending', attempts: 2, lastError: 'post failed', deliveredAt: null },
              { destinationId: 'd3', type: 'team', name: 'Platform', state: 'skipped', attempts: 0, lastError: "This destination's filters leave it out.", deliveredAt: null },
            ],
          },
        ],
      })
    );
    await render(<FeedEvents feed={feed()} onClose={() => undefined} />);
    const lines = Array.from(document.querySelectorAll('[data-testid="feed-event-delivery"]'));
    expect(lines.map((l) => l.getAttribute('data-state'))).toEqual(['delivered', 'pending', 'skipped']);
    expect(lines[1].textContent).toContain('#oncall');
    expect(lines[1].textContent).toContain('tried 2 times');
    expect(lines[1].textContent).toContain('post failed');
    expect(lines[2].textContent).toContain('Team Platform');
    // The summed-up error is not shown twice.
    expect(document.querySelector('[data-testid="feed-event-error"]')).toBeNull();
  });
});
