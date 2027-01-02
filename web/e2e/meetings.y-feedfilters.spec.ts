import { mkdirSync } from 'node:fs';
import { expect, test } from './support/fixtures';
import type { Api } from './support/api';
import { botMessages, feedAlertsAbout, feedConversation, postToHook, waitForDelivery } from './support/feeds';
import { layoutProblems } from './support/layout';
import { apiAs } from './support/meetings';

// Feeds stage 4 (.scratch/feeds/design-stage-4.md): a person makes a feed for
// themselves in Settings, narrows it with filters, and only what passes arrives.

const suffix = Date.now().toString(36).slice(-5);
const SHOTS = process.env.E2E_FEED_SHOTS_DIR ?? 'test-results/feed-shots';
const FEED = `My deploys ${suffix}`;

let pat: Api;
let sam: Api;

test.beforeAll(async () => {
  mkdirSync(SHOTS, { recursive: true });
  pat = await apiAs('pat');
  sam = await apiAs('sam');
});

test.afterAll(async () => {
  await Promise.all([pat?.dispose(), sam?.dispose()]);
});

const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 390, height: 844, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 390, height: 844, phone: 'android' as const },
];

test.describe.serial('personal feeds and filters', () => {
  let url = '';
  let feedId = '';

  test('1. a person makes a filtered feed for themselves in Settings', async ({ as }) => {
    test.setTimeout(120_000);
    const s = await as('pat');
    const page = s.page;
    await page.goto('/settings?tab=profile');
    const mine = page.getByTestId('my-feeds');
    await expect(mine).toBeVisible();
    await mine.getByRole('button', { name: 'New feed' }).click();
    const dialog = page.getByRole('dialog');
    // It posts to themselves: there is nothing to choose.
    await expect(dialog.getByText('Only you can read it')).toBeVisible();
    await expect(dialog.getByRole('radiogroup', { name: 'Kind of destination' })).toHaveCount(0);
    await dialog.getByLabel('Name').fill(FEED);
    await dialog.getByLabel('Only failures').check();
    await dialog.getByLabel('Only these environments').fill('production');
    await expect(dialog.getByTestId('feed-filter-summary')).toContainText('Only failures, only production');
    await dialog.getByRole('button', { name: 'Create feed' }).click();
    const shown = page.getByTestId('feed-secret-value').first();
    await expect(shown).toBeVisible();
    url = (await shown.textContent())!.trim();
    await page.getByRole('button', { name: 'I have copied it' }).first().click();
    await expect(mine.getByTestId('feed-row')).toHaveCount(1);
    await expect(mine.getByTestId('feed-filters')).toHaveText('Only failures, only production');
    const listed = await pat.get<{ feeds: Array<{ id: string; personal: boolean }> }>('/feeds?mine=true');
    expect(listed.feeds).toHaveLength(1);
    expect(listed.feeds[0].personal).toBe(true);
    feedId = listed.feeds[0].id;
  });

  test('2. only what passes the filters arrives, and only a failure alerts', async () => {
    const send = async (id: string, body: Record<string, unknown>) => {
      const a = await postToHook(url, { body: { project: 'billing-api', ...body, deliveryId: id } });
      expect(a.status, JSON.stringify(a.body)).toBe(202);
      return a.body;
    };
    const bad = await send(`prod-fail-${suffix}`, { event: 'deploy.failed', environment: 'production', title: 'Deploy failed' });
    const stagingFail = await send(`stg-fail-${suffix}`, { event: 'deploy.failed', environment: 'staging', title: 'Staging failed' });
    const good = await send(`prod-ok-${suffix}`, { event: 'deploy.done', environment: 'production', title: 'Deployed' });
    expect(stagingFail.state).toBe('skipped');
    expect(good.state).toBe('skipped');
    expect(bad.state).toBe('pending');
    await waitForDelivery(pat, feedId, bad.id!);

    const inbox = (await feedConversation(pat, FEED))!;
    const posted = await botMessages(pat, inbox.id);
    expect(posted.map((m) => m.card.event)).toEqual(['deploy.failed']);
    expect(posted[0].card.alert).toBe(true);
    expect(await feedAlertsAbout(pat, posted[0].id)).toHaveLength(1);
  });

  test('3. nobody else sees it, and an organization admin does', async () => {
    await expect(sam.get(`/feeds/${feedId}`)).rejects.toThrow(/404/);
    expect((await sam.get<{ feeds: unknown[] }>('/feeds?mine=true')).feeds).toHaveLength(0);
    const owner = await apiAs('owner');
    try {
      const all = await owner.get<{ feeds: Array<{ id: string }> }>('/feeds');
      expect(all.feeds.map((f) => f.id)).toContain(feedId);
    } finally {
      await owner.dispose();
    }
  });

  for (const v of VIEWS) {
    test(`4. My feeds in Settings ${v.tag}`, async ({ as }) => {
      const s = await as('pat', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      await page.goto('/settings?tab=profile');
      const mine = page.getByTestId('my-feeds');
      await mine.scrollIntoViewIfNeeded();
      await expect(mine.getByTestId('feed-row')).toHaveCount(1);
      await page.evaluate(() => document.fonts.ready);
      expect((await layoutProblems(page, { phone: !!v.phone })).problems).toEqual([]);
      await page.screenshot({ path: `${SHOTS}/my-feeds-${v.tag}.png` });

      await mine.getByRole('button', { name: 'Edit' }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByLabel('Only these branches').scrollIntoViewIfNeeded();
      await dialog.getByLabel('Only these branches').fill('main, release/*');
      await page.evaluate(() => document.fonts.ready);
      expect((await layoutProblems(page, { phone: !!v.phone })).problems).toEqual([]);
      await page.screenshot({ path: `${SHOTS}/feed-filters-form-${v.tag}.png` });
    });
  }
});
