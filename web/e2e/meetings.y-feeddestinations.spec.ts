import { mkdirSync } from 'node:fs';
import type { Locator, Page } from '@playwright/test';
import { expect, settled, test } from './support/fixtures';
import type { Api } from './support/api';
import { botMessages, feedConversation, postToHook, waitForDelivery } from './support/feeds';
import { layoutProblems } from './support/layout';
import { apiAs, idOf } from './support/meetings';

// One feed, several destinations (.scratch/feeds/design-destinations.md): an
// organization admin makes one feed into two channels and a team, filters
// one of them, adds a place later while the address stays the same, and
// removes one. Each place gets only what is meant for it.

const suffix = Date.now().toString(36).slice(-5);
const SHOTS = process.env.E2E_FEED_SHOTS_DIR ?? 'test-results/feed-shots';
const FEED = `Releases ${suffix}`;

let owner: Api;
let pat: Api;
let alice: Api;
const names = {
  deploys: `deploys-${suffix}`,
  oncall: `oncall-${suffix}`,
  later: `later-${suffix}`,
  team: `Releasers ${suffix}`,
  ops: `ops-${suffix}`,
  secret: `secret-${suffix}`,
};
const ids = { deploys: '', oncall: '', later: '', team: '', ops: '', secret: '' };
let feedId = '';
let url = '';

test.beforeAll(async () => {
  mkdirSync(SHOTS, { recursive: true });
  owner = await apiAs('owner');
  pat = await apiAs('pat');
  alice = await apiAs('alice');
  for (const key of ['deploys', 'oncall', 'later'] as const) {
    ids[key] = (await owner.post<{ id: string }>('/channels', { type: 'public', name: names[key] })).id;
  }
  const team = await owner.post<{ id: string }>('/teams', { name: names.team, description: '' });
  ids.team = team.id;
  await owner.post(`/teams/${team.id}/members`, { userId: idOf('pat') });
});

test.afterAll(async () => {
  await Promise.all([owner?.dispose(), pat?.dispose(), alice?.dispose()]);
});

const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 390, height: 844, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 390, height: 844, phone: 'android' as const },
];

/** Picks one place in a destination picker of the dialog: its kind, then the option. */
async function choose(dialog: Locator, kind: 'A channel' | 'A team', field: string, name: string) {
  await dialog.getByRole('radiogroup', { name: 'Kind of destination' }).getByLabel(kind).check();
  await dialog.getByRole('combobox', { name: field }).click();
  const search = dialog.page().getByRole('combobox', { name: kind === 'A channel' ? 'Search channels' : 'Search teams' });
  await search.fill(name);
  await dialog.page().getByRole('option', { name }).first().click();
}

async function feedsAdmin(page: Page): Promise<Locator> {
  await page.goto('/organization?tab=feeds');
  const row = page.getByTestId('feed-row').filter({ hasText: FEED });
  return row;
}

/** Sends one simple event to the feed's address, as a deploy script would, and waits for the worker. */
async function send(event: 'deploy.done' | 'deploy.failed', tag: string) {
  const answer = await postToHook(url, {
    body: { event, project: 'billing-api', title: `${event} ${tag}`, environment: 'production', deliveryId: `${tag}-${suffix}` },
  });
  expect(answer.status, JSON.stringify(answer.body)).toBe(202);
  await waitForDelivery(owner, feedId, answer.body.id!);
}

const titles = async (api: Api, channelId: string) =>
  (await botMessages(api, channelId)).filter((m) => m.bot.feedId === feedId).map((m) => m.card.title);

test.describe.serial('one feed, several destinations', () => {
  test('1. an admin makes one feed into two channels and a team', async ({ as }) => {
    test.setTimeout(120_000);
    const page = (await as('owner')).page;
    await page.goto('/organization?tab=feeds');
    await page.getByRole('button', { name: 'New feed' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill(FEED);
    await choose(dialog, 'A channel', 'Where it posts', names.deploys);
    await choose(dialog, 'A channel', 'Where it posts', names.oncall);
    await choose(dialog, 'A team', 'Where it posts', names.team);
    await expect(dialog.getByTestId('feed-chosen-destinations').getByRole('listitem')).toHaveText([
      `#${names.deploys}`,
      `#${names.oncall}`,
      `Team ${names.team}`,
    ]);
    await dialog.getByRole('radiogroup', { name: 'Which events' }).getByLabel('Everything').check();
    await dialog.getByRole('button', { name: 'Create feed' }).click();
    const shown = page.getByTestId('feed-secret-value').first();
    await expect(shown).toBeVisible();
    url = (await shown.textContent())!.trim();
    await page.getByRole('button', { name: 'I have copied it' }).first().click();

    const row = page.getByTestId('feed-row').filter({ hasText: FEED });
    await expect(row.getByTestId('feed-destination-name')).toHaveText([`#${names.deploys}`, `#${names.oncall}`, `Team ${names.team}`]);
    const listed = await owner.get<{ feeds: Array<{ id: string; name: string }> }>('/feeds');
    feedId = listed.feeds.find((f) => f.name === FEED)!.id;
  });

  test('2. #oncall gets only failures, through a filter of its own', async ({ as }) => {
    const page = (await as('owner')).page;
    const row = await feedsAdmin(page);
    await row.getByRole('button', { name: `Filters for #${names.oncall}` }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Only failures').check();
    await dialog.getByRole('button', { name: 'Save filters' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row.getByTestId('feed-destination').nth(1).getByTestId('feed-destination-filters')).toHaveText('Only failures');

    await send('deploy.done', 'first');
    await send('deploy.failed', 'second');
    expect(await titles(owner, ids.deploys)).toEqual(['deploy.done first', 'deploy.failed second']);
    expect(await titles(owner, ids.oncall)).toEqual(['deploy.failed second']);
    const inbox = await feedConversation(pat, FEED);
    expect(inbox, 'the team member has a conversation with the feed').toBeTruthy();
    expect(await titles(pat, inbox!.id)).toEqual(['deploy.done first', 'deploy.failed second']);
  });

  test('3. a place added later gets new events, at the same address', async ({ as }) => {
    const page = (await as('owner')).page;
    const row = await feedsAdmin(page);
    const hint = (await row.getByTestId('feed-url-hint').textContent())!.trim();
    await row.getByRole('button', { name: 'Add destination' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText('Its address stays as it is.')).toBeVisible();
    await choose(dialog, 'A channel', 'Also posts to', names.later);
    await dialog.getByRole('button', { name: 'Add destination' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row.getByTestId('feed-destination-name')).toHaveCount(4);
    await expect(row.getByTestId('feed-url-hint')).toHaveText(hint);
    // Nothing secret is shown again: no address dialog.
    await expect(page.getByTestId('feed-secret-value')).toHaveCount(0);

    await send('deploy.done', 'third');
    expect(await titles(owner, ids.later)).toEqual(['deploy.done third']);
    expect(await titles(owner, ids.deploys)).toHaveLength(3);
  });

  test('4. removing the team stops its members getting events; the rest go on', async ({ as }) => {
    const page = (await as('owner')).page;
    const row = await feedsAdmin(page);
    await row.getByRole('button', { name: `Remove Team ${names.team}` }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText(`Stop posting ${FEED} to Team ${names.team}?`)).toBeVisible();
    await dialog.getByRole('button', { name: 'Remove destination' }).click();
    await expect(row.getByTestId('feed-destination-name')).toHaveText([`#${names.deploys}`, `#${names.oncall}`, `#${names.later}`]);

    const inbox = (await pat.get<{ channels: Array<{ id: string; name: string; type: string }> }>('/channels')).channels.find(
      (c) => c.type === 'feed' && c.name === FEED
    );
    expect(inbox, "the member's conversation with the feed is archived").toBeUndefined();
    await send('deploy.failed', 'fourth');
    expect(await titles(owner, ids.oncall)).toEqual(['deploy.failed second', 'deploy.failed fourth']);
    expect(await titles(owner, ids.later)).toEqual(['deploy.done third', 'deploy.failed fourth']);
  });

  test("5. a channel's admin sees the feed in their channel, with only their own place to change", async ({ as }) => {
    // Alice runs #ops; a private channel she is not in is one more destination.
    ids.ops = (await alice.post<{ id: string }>('/channels', { type: 'public', name: names.ops })).id;
    ids.secret = (await owner.post<{ id: string }>('/channels', { type: 'group', name: names.secret })).id;
    await owner.post(`/feeds/${feedId}/destinations`, { type: 'channel', id: ids.ops });
    await owner.post(`/feeds/${feedId}/destinations`, { type: 'channel', id: ids.secret });

    const page = (await as('alice')).page;
    await page.goto(`/chat/${ids.ops}`);
    await page.getByRole('button', { name: 'Channel settings' }).click();
    const settings = page.getByRole('dialog');
    await settings.getByRole('tab', { name: 'Feeds' }).click();
    const row = settings.getByTestId('feed-row').filter({ hasText: FEED });
    await expect(row.getByTestId('feed-destination-name')).toHaveText([
      `#${names.deploys}`,
      `#${names.oncall}`,
      `#${names.later}`,
      `#${names.ops}`,
      'a private channel',
    ]);
    await expect(row.getByTestId('feed-managed-elsewhere')).toBeVisible();
    await expect(row.getByTestId('feed-url-hint')).toHaveCount(0);
    for (const action of ['Edit', 'Send test', 'Last events', 'Add destination', 'Delete']) {
      await expect(row.getByRole('button', { name: action, exact: true })).toHaveCount(0);
    }
    await expect(row.getByRole('button', { name: /^Remove/ })).toHaveCount(1);
    await expect(row.getByRole('button', { name: `Remove #${names.ops}` })).toBeVisible();
    expect(JSON.stringify(await alice.get(`/feeds/${feedId}`))).not.toContain(names.secret);
  });

  for (const v of VIEWS) {
    test(`screens ${v.tag}`, async ({ as }) => {
      test.setTimeout(120_000);
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      const shot = async (name: string) => {
        await page.evaluate(() => document.fonts.ready);
        // A dialog or a tab fading in would be pictured half-way.
        await settled(page);
        const report = await layoutProblems(page, { phone: !!v.phone });
        expect(report.problems, `${name} ${v.tag}`).toEqual([]);
        await page.screenshot({ path: `${SHOTS}/${name}-${v.tag}.png` });
      };

      const row = await feedsAdmin(page);
      await expect(row.getByTestId('feed-destination')).toHaveCount(5);
      await row.scrollIntoViewIfNeeded();
      await shot('destinations-row');

      await row.getByRole('button', { name: 'Add destination' }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('combobox', { name: 'Also posts to' })).toBeVisible();
      await shot('destinations-add');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      await expect(dialog).toBeHidden();

      await row.getByRole('button', { name: 'Last events' }).click();
      await expect(page.getByTestId('feed-event-deliveries').first()).toBeVisible();
      await shot('destinations-events');
      await page.keyboard.press('Escape');
      await expect(page.getByRole('dialog')).toBeHidden();

      // In #oncall's settings, the feed shows where else it posts, and #oncall is marked.
      await page.goto(`/chat/${ids.oncall}`);
      await page.getByRole('button', { name: 'Channel settings' }).click();
      const settings = page.getByRole('dialog');
      await settings.getByRole('tab', { name: 'Feeds' }).click();
      const there = settings.getByTestId('feed-row').filter({ hasText: FEED });
      await expect(there.getByTestId('feed-destination').filter({ hasText: 'this channel' })).toHaveText(new RegExp(`#${names.oncall}`));
      await shot('destinations-channel-tab');

      // Alice, in #ops: the feed with only her own place to change.
      const a = await as('alice', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      await a.page.goto(`/chat/${ids.ops}`);
      await a.page.getByRole('button', { name: 'Channel settings' }).click();
      const hers = a.page.getByRole('dialog');
      await hers.getByRole('tab', { name: 'Feeds' }).click();
      await expect(hers.getByTestId('feed-row').filter({ hasText: FEED }).getByTestId('feed-destination')).toHaveCount(5);
      await a.page.evaluate(() => document.fonts.ready);
      await settled(a.page);
      expect((await layoutProblems(a.page, { phone: !!v.phone })).problems).toEqual([]);
      await a.page.screenshot({ path: `${SHOTS}/destinations-channel-admin-${v.tag}.png` });
    });
  }
});
