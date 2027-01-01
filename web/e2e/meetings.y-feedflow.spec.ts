import { createHmac } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import type { Api } from './support/api';
import {
  botMessages,
  createFeed,
  feedAlertsAbout,
  feedConversation,
  feedMessages,
  fixture,
  happeningNow,
  postToHook,
  teamupNotify,
  waitForDelivery,
  withGitLabToken,
  type MadeFeed,
} from './support/feeds';
import { WEBHOOK_SECRET, fakeGitHub } from './support/github';
import { layoutProblems } from './support/layout';
import { apiAs, idOf } from './support/meetings';
import { sectionLink } from './support/settings';

// Feeds stages 2 to 4 together, as people meet them: an admin connects GitHub
// and makes feeds in a channel's settings, GitHub, GitLab, Tekton, Harbor and a
// deploy script send what happened, and members read the cards. One change from
// its pull request to its deploy is one thread whose first card follows it live.
// A channel admin narrows a feed with a filter, and a plain member makes a feed
// of their own in Settings.

const suffix = Date.now().toString(36).slice(-5);
const SHOTS = process.env.E2E_FEED_SHOTS_DIR ?? 'test-results/feed-shots';
/** The commit the Tekton fixture built, and so the one the pull request of the change ends on. */
const RELEASE_COMMIT = 'a1b2c3d4e5f60718293a4b5c6d7e8f9012345678';

const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 390, height: 844, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 390, height: 844, phone: 'android' as const },
];

/** A card in the open conversation, found by its event. */
const cardFor = (page: Page | Locator, event: string) => page.locator(`[data-testid="feed-card"][data-event="${event}"]`);

/** The value a card shows beside a label, such as Repository or Found. */
const rowOf = (card: Locator, label: string) => card.locator('dt', { hasText: new RegExp(`^${label}$`) }).locator('xpath=following-sibling::dd[1]');

const threadPanel = (page: Page) =>
  page.getByRole('complementary').filter({ has: page.getByRole('heading', { name: 'Thread', exact: true }) });

async function openThread(page: Page, event: string) {
  const message = page.locator('[data-message-id]').filter({ has: cardFor(page, event) }).first();
  await message.getByRole('button', { name: /^\d+ repl(y|ies)/ }).click();
  await expect(threadPanel(page)).toBeVisible();
  return threadPanel(page);
}

/** Opens a channel's settings at its Feeds tab, as one of its admins. */
async function feedsTab(page: Page, channelId: string) {
  await page.goto(`/chat/${channelId}`);
  await page.getByRole('button', { name: 'Channel settings' }).click();
  const settings = page.getByRole('dialog');
  await settings.getByRole('tab', { name: 'Feeds' }).click();
  return settings;
}

/** What the dialog after Create feed shows once: the address, then the secret if there is one. */
async function copyReveal(page: Page): Promise<string[]> {
  const values = page.getByTestId('feed-secret-value');
  await expect(values.first()).toBeVisible();
  const out = (await values.allTextContents()).map((v) => v.trim());
  await page.getByRole('button', { name: 'I have copied it' }).click();
  return out;
}

async function shoot(page: Page, name: string, phone: boolean) {
  await page.evaluate(() => document.fonts.ready);
  const report = await layoutProblems(page, { phone });
  expect(report.problems, name).toEqual([]);
  await page.screenshot({ path: `${SHOTS}/${name}.png` });
}

let owner: Api;
let pat: Api;
let alice: Api;
/** #flow: Olivia made it, so she is its admin; Pat is a member. */
let flow: string;
/** #release-flow: the change from pull request to deploy. */
let releaseFlow: string;

test.beforeAll(async () => {
  mkdirSync(SHOTS, { recursive: true });
  owner = await apiAs('owner');
  pat = await apiAs('pat');
  alice = await apiAs('alice');
  for (const [name, set] of [
    [`flow-${suffix}`, (id: string) => (flow = id)],
    [`release-flow-${suffix}`, (id: string) => (releaseFlow = id)],
  ] as const) {
    const channel = await owner.post('/channels', { type: 'public', name });
    set(channel.id);
    await owner.post(`/channels/${channel.id}/members`, { userId: idOf('pat') });
  }
});

test.afterAll(async () => {
  await Promise.all([owner?.dispose(), pat?.dispose(), alice?.dispose()]);
});

test.describe.serial('feeds from code to deploy', () => {
  let github: Awaited<ReturnType<typeof fakeGitHub>> | undefined;
  let send: (request: APIRequestContext, event: string, payload: unknown) => Promise<void>;
  let n = 0;
  const repoWeb = { id: 11, full_name: 'cognecto/photon-web', html_url: 'https://github.com/cognecto/photon-web', private: true, default_branch: 'main' };
  const repoApi = { id: 12, full_name: 'cognecto/photon-api', html_url: 'https://github.com/cognecto/photon-api', private: true, default_branch: 'main' };
  const pull = (repo: typeof repoWeb, number: number, head: string, sha: string) => ({
    number,
    title: number === 7 ? 'Faster invoice export' : 'Ship billing 1.4.2',
    body: '',
    state: 'open',
    merged: false,
    html_url: `${repo.html_url}/pull/${number}`,
    user: { login: 'alice-gh' },
    head: { ref: head, sha },
    base: { ref: 'main' },
    requested_reviewers: [{ login: 'sam-gh' }],
    created_at: new Date().toISOString(),
  });

  test.beforeAll(async () => {
    github = await fakeGitHub();
    send = async (request, event, payload) => {
      const raw = JSON.stringify(payload);
      const signature = 'sha256=' + createHmac('sha256', WEBHOOK_SECRET).update(raw).digest('hex');
      const res = await request.post(github!.hookUrl().replace(/^https?:\/\/[^/]+/, ''), {
        data: raw,
        headers: {
          'Content-Type': 'application/json',
          'X-GitHub-Event': event,
          'X-GitHub-Delivery': `${event}-${suffix}-${++n}`,
          'X-Hub-Signature-256': signature,
        },
      });
      expect(res.status(), `${event} accepted`).toBe(204);
    };
  });

  test.afterAll(async () => {
    // Disconnecting takes the GitHub feeds with it; the other specs expect no GitHub.
    await owner?.del('/integrations/github').catch(() => {});
    await github?.close();
  });

  test('1. an admin connects GitHub and makes a repository feed in a channel; a pull request arrives as a pull card', async ({ as, request }) => {
    test.setTimeout(120_000);
    const o = await as('owner');
    await o.page.goto('/organization');
    await sectionLink(o.page, 'Integrations').click();
    await o.page.getByLabel('GitHub organization').fill('cognecto');
    await o.page.getByRole('button', { name: 'Connect GitHub' }).click();
    await expect(o.page.getByText('Connected to cognecto, seeing 2 repositories.')).toBeVisible({ timeout: 20_000 });

    const settings = await feedsTab(o.page, flow);
    await settings.getByRole('button', { name: 'New feed' }).click();
    const form = o.page.getByRole('dialog', { name: 'New feed' });
    await form.getByLabel('Name').fill('GitHub');
    await form.getByRole('radio', { name: /^GitHub/ }).check();
    await form.getByRole('combobox', { name: 'Repository' }).click();
    await o.page.getByRole('option', { name: 'cognecto/photon-web (private)' }).click();
    await form.getByRole('button', { name: 'Create feed' }).click();
    await expect(form).toBeHidden();
    // A GitHub feed has no address of its own: the connection signs what it sends.
    await expect(settings.getByTestId('feed-source').first()).toHaveText('GitHub · cognecto/photon-web · Private');

    await send(request, 'pull_request', {
      action: 'opened',
      pull_request: pull(repoWeb, 7, 'invoice-export', '0f0e0d0c0b0a09080706050403020100ffeeddcc'),
      repository: repoWeb,
      sender: { login: 'alice-gh' },
    });

    const p = await as('pat');
    await p.page.goto(`/chat/${flow}`);
    const card = cardFor(p.page, 'pull.opened');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-kind', 'pull');
    await expect(card.getByTestId('feed-card-status')).toHaveText('Open');
    await expect(card).toContainText('#7 Faster invoice export');
    await expect(rowOf(card, 'Repository')).toHaveText('cognecto/photon-web');
    await expect(rowOf(card, 'Branches')).toHaveText('invoice-export → main');
    await expect(rowOf(card, 'Author')).toContainText('alice-gh');
    await expect(card.getByRole('link', { name: /Open/ })).toHaveAttribute('href', 'https://github.com/cognecto/photon-web/pull/7');
    // An opened pull request only posts: nobody is alerted.
    const [posted] = (await botMessages(pat, flow)).filter((m) => m.card.event === 'pull.opened');
    expect(await feedAlertsAbout(pat, posted.id)).toEqual([]);
  });

  test('2. a GitLab feed made in the form shows its token once, and a merge request arrives as a pull card', async ({ as }) => {
    const o = await as('owner');
    const settings = await feedsTab(o.page, flow);
    await settings.getByRole('button', { name: 'New feed' }).click();
    const form = o.page.getByRole('dialog', { name: 'New feed' });
    await form.getByLabel('Name').fill('GitLab');
    await form.getByRole('radio', { name: /^GitLab/ }).check();
    await form.getByRole('button', { name: 'Create feed' }).click();
    await expect(o.page.getByTestId('feed-gitlab-steps')).toBeVisible();
    const [url, token] = await copyReveal(o.page);
    expect(token).toMatch(/^tuh_/);

    expect((await postToHook(url, withGitLabToken(fixture('gitlab-merge-request-opened'), 'tuh_wrong'))).status).toBe(401);
    const answer = await postToHook(url, withGitLabToken(fixture('gitlab-merge-request-opened'), token));
    expect(answer.status, JSON.stringify(answer.body)).toBe(202);

    const p = await as('pat');
    await p.page.goto(`/chat/${flow}`);
    const card = cardFor(p.page, 'pull.opened').filter({ hasText: 'acme/billing-api' });
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-kind', 'pull');
    await expect(card.getByTestId('feed-card-status')).toHaveText('Open');
    await expect(rowOf(card, 'Repository')).toHaveText('acme/billing-api');
    await expect(rowOf(card, 'Branches')).toContainText('→ main');
  });

  test('3. a Harbor scan arrives as an image card with its severities, as an amber warning that tells nobody', async ({ as }) => {
    const harbor = await createFeed(owner, { name: 'Harbor', destination: { type: 'channel', id: flow }, events: ['*'] });
    const answer = await postToHook(harbor.url, fixture('harbor-scan-completed'));
    expect(answer.status, JSON.stringify(answer.body)).toBe(202);
    await waitForDelivery(owner, harbor.feed.id, answer.body.id!);

    const p = await as('pat');
    await p.page.goto(`/chat/${flow}`);
    const card = cardFor(p.page, 'scan.done');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-status', 'warning');
    await expect(rowOf(card, 'Image')).toHaveText(/billing-api:1\.4\.2$/);
    await expect(rowOf(card, 'Severity')).toHaveText('High');
    await expect(rowOf(card, 'Found')).toHaveText('2 High, 6 Medium, 4 Low');
    await expect(rowOf(card, 'Fixable')).toHaveText('9 of 12');
    await expect(rowOf(card, 'Scanner')).toContainText('Trivy');
    const [posted] = (await botMessages(pat, flow)).filter((m) => m.card.event === 'scan.done');
    expect(posted.card.alert, 'a High scan only posts').toBe(false);
    expect(await feedAlertsAbout(pat, posted.id)).toEqual([]);
  });

  test('4. a channel admin filters a deploy feed to production; a staging deploy is not posted', async ({ as }) => {
    const o = await as('owner');
    const settings = await feedsTab(o.page, flow);
    await settings.getByRole('button', { name: 'New feed' }).click();
    const form = o.page.getByRole('dialog', { name: 'New feed' });
    await form.getByLabel('Name').fill('Deploys');
    await form.getByLabel('Only these environments').fill('production');
    await expect(form.getByTestId('feed-filter-summary')).toContainText('Only production');
    await form.getByRole('button', { name: 'Create feed' }).click();
    const [url] = await copyReveal(o.page);
    const row = settings.getByTestId('feed-row').filter({ hasText: 'Deploys' });
    await expect(row.getByTestId('feed-filters')).toHaveText('Only production');

    for (const env of ['staging', 'production']) {
      const run = await teamupNotify(['deploy.done', '--project', 'billing-api', '--version', `2.0.0-${env}`, '--env', env], { url });
      expect(run, run.stderr).toMatchObject({ code: 0 });
    }
    const { feeds } = await owner.get<{ feeds: Array<{ id: string; name: string }> }>(`/feeds?channelId=${flow}`);
    const deploys = feeds.find((f) => f.name === 'Deploys')!;
    let states: string[] = [];
    await expect
      .poll(async () => {
        const { events } = await owner.get<{ events: Array<{ state: string; card: { environment?: string } }> }>(`/feeds/${deploys.id}/events`);
        states = events.map((e) => `${e.card.environment} ${e.state}`).sort();
        return states.join(',');
      })
      .toBe('production delivered,staging skipped');

    // The channel shows the production deploy only, and Last events says why the other is missing.
    const p = await as('pat');
    await p.page.goto(`/chat/${flow}`);
    await expect(cardFor(p.page, 'deploy.done')).toHaveCount(1);
    await expect(cardFor(p.page, 'deploy.done')).toContainText('production');
    await row.getByRole('button', { name: 'Last events' }).click();
    await expect(o.page.locator('[data-testid="feed-event"][data-state="skipped"]')).toContainText('Not posted (skipped)');
  });

  test('5. a pull request, its checks, its Tekton build, its Harbor image and its deploy are one thread whose first card follows the change live', async ({ as, request }) => {
    test.setTimeout(120_000);
    await owner.post('/feeds', { name: 'GitHub', source: 'github', destination: { type: 'channel', id: releaseFlow } });
    const feeds: Record<string, MadeFeed> = {};
    for (const name of ['Tekton', 'Harbor', 'Deploys']) {
      feeds[name] = await createFeed(owner, { name, destination: { type: 'channel', id: releaseFlow }, events: ['*'] });
    }
    // A change's badge follows its events in the order they happened, to the
    // second as the tools write it: each step is sent in a second of its own.
    const nextSecond = () => new Promise((done) => setTimeout(done, 1020 - (Date.now() % 1000)));
    const deliver = async (feed: MadeFeed, name: string) => {
      await nextSecond();
      // Recorded on another day: moved to now, so it comes after the pull request's checks.
      const answer = await postToHook(feed.url, happeningNow(fixture(name)));
      expect(answer.status, `${name}: ${JSON.stringify(answer.body)}`).toBe(202);
      await waitForDelivery(owner, feed.feed.id, answer.body.id!);
    };

    const p = await as('pat');
    await p.page.goto(`/chat/${releaseFlow}`);
    await send(request, 'pull_request', {
      action: 'opened',
      pull_request: pull(repoApi, 31, 'release-1.4.2', RELEASE_COMMIT),
      repository: repoApi,
      sender: { login: 'alice-gh' },
    });
    const root = cardFor(p.page, 'pull.opened').first();
    const badge = root.getByTestId('feed-card-status');
    await expect(badge).toHaveText('Open');

    // Each later step is a reply in the thread, and the first card's badge moves with no reload.
    await send(request, 'check_suite', {
      action: 'completed',
      repository: repoApi,
      check_suite: { conclusion: 'success', head_sha: RELEASE_COMMIT, head_branch: 'release-1.4.2', app: { name: 'GitHub Actions' }, pull_requests: [{ number: 31 }] },
    });
    await expect(badge).toHaveText('Built');
    const latest = root.getByTestId('feed-card-latest');
    await expect(latest).toHaveText('Latest: GitHub Actions passed');
    // The Tekton run built the pull request's commit: it joins on that.
    await deliver(feeds.Tekton, 'tekton-pipelinerun-successful');
    await expect(latest).not.toHaveText('Latest: GitHub Actions passed');
    await expect(badge).toHaveText('Built');
    await expect(p.page.getByRole('button', { name: /^2 replies/ })).toBeVisible();
    await deliver(feeds.Harbor, 'harbor-artifact-pushed');
    await deliver(feeds.Harbor, 'harbor-scan-completed');
    await expect(badge).toHaveText('Scanned');
    await nextSecond();
    const run = await teamupNotify(['deploy.done', '--project', 'billing-api', '--version', '1.4.2', '--from', '1.4.1', '--env', 'production'], {
      url: feeds.Deploys.url,
    });
    expect(run, run.stderr).toMatchObject({ code: 0 });
    await expect(badge).toHaveText('Deployed');
    await expect(root).toHaveAttribute('data-change', 'deployed');

    await expect(p.page.getByTestId('feed-card')).toHaveCount(1);
    await expect(p.page.getByRole('button', { name: /^5 replies/ })).toBeVisible();
    const all = await feedMessages(pat, releaseFlow);
    expect(all.map((m) => `${m.userName} ${m.card.event}`)).toEqual([
      'GitHub pull.opened',
      'GitHub build.done',
      'Tekton build.done',
      'Harbor image.pushed',
      'Harbor scan.done',
      'Deploys deploy.done',
    ]);
    expect(new Set(all.slice(1).map((m) => m.replyTo))).toEqual(new Set([all[0].id]));

    const thread = await openThread(p.page, 'pull.opened');
    await expect(thread.getByTestId('feed-card')).toHaveCount(6);
    await expect(cardFor(thread, 'pull.opened').getByTestId('feed-card-status')).toHaveText('Deployed');
  });

  test('5b. a member’s own GitHub feed follows only a repository she can see, never every one', async ({ as }) => {
    const s = await as('alice');
    const page = s.page;
    await page.goto('/settings?tab=profile');
    await page.getByTestId('my-feeds').getByRole('button', { name: 'New feed' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill(`Alice code ${suffix}`);
    await dialog.getByRole('radiogroup', { name: 'Receives from' }).locator('label').filter({ hasText: /^GitHub/ }).locator('input').check();
    // Both repositories are private, and she has access to neither project.
    await expect(dialog.getByText('No GitHub repository you have access to is connected.', { exact: false })).toBeVisible();
    await expect(dialog.getByText('Every repository')).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Create feed' })).toBeDisabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();

    const offered = await alice.get<{ every: boolean; repositories: unknown[] }>('/feed-repositories?source=github');
    expect(offered).toMatchObject({ every: false, repositories: [] });
    await expect(
      alice.post('/feeds', { name: 'Everything', source: 'github', destination: { type: 'person', id: idOf('alice') } })
    ).rejects.toThrow(/403/);
  });

  for (const v of VIEWS) {
    test(`6. new cards and the change's thread ${v.tag}`, async ({ as }) => {
      test.setTimeout(90_000);
      const phone = !!v.phone;
      const s = await as('pat', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      await page.goto(`/chat/${flow}`);
      await expect(cardFor(page, 'deploy.done')).toBeVisible();
      await cardFor(page, 'pull.opened').first().evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await shoot(page, `flow-cards-pulls-${v.tag}`, phone);
      await cardFor(page, 'scan.done').evaluate((el) => el.scrollIntoView({ block: 'center' }));
      await shoot(page, `flow-cards-scan-${v.tag}`, phone);

      await page.goto(`/chat/${releaseFlow}`);
      await expect(cardFor(page, 'pull.opened').first()).toHaveAttribute('data-change', 'deployed');
      await shoot(page, `flow-thread-root-${v.tag}`, phone);
      const conversations = page.getByRole('navigation', { name: 'Conversations', exact: true });
      if (!phone) await expect(conversations).toBeVisible();
      const thread = await openThread(page, 'pull.opened');
      await expect(thread.getByTestId('feed-card')).toHaveCount(6);
      // A laptop has no room for the list, the conversation and the thread: the list steps aside.
      await expect(conversations).toBeHidden();
      await shoot(page, `flow-thread-open-${v.tag}`, phone);
      await cardFor(thread, 'deploy.done').evaluate((el) => el.scrollIntoView({ block: 'end' }));
      await shoot(page, `flow-thread-end-${v.tag}`, phone);
      await thread.getByRole('button', { name: 'Close thread' }).click();
      if (!phone) await expect(conversations).toBeVisible();
    });

    test(`7. a channel feed's filters ${v.tag}`, async ({ as }) => {
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const settings = await feedsTab(s.page, flow);
      const row = settings.getByTestId('feed-row').filter({ hasText: 'Deploys' });
      await expect(row.getByTestId('feed-filters')).toHaveText('Only production');
      await row.scrollIntoViewIfNeeded();
      await shoot(s.page, `flow-filters-row-${v.tag}`, !!v.phone);
      await row.getByRole('button', { name: 'Edit' }).click();
      const form = s.page.getByRole('dialog', { name: /Deploys|Edit/ }).last();
      await form.getByLabel('Only these environments').scrollIntoViewIfNeeded();
      await expect(form.getByLabel('Only these environments')).toHaveValue('production');
      await shoot(s.page, `flow-filters-form-${v.tag}`, !!v.phone);
    });
  }
});

test.describe.serial('a plain member’s own feed', () => {
  const name = `Alice builds ${suffix}`;
  let url = '';

  test('8. a member who is no admin makes a feed for herself in Settings, and its events reach her own feed conversation', async ({ as }) => {
    const s = await as('alice');
    const page = s.page;
    await page.goto('/settings?tab=profile');
    const mine = page.getByTestId('my-feeds');
    await mine.getByRole('button', { name: 'New feed' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText('Only you can read it')).toBeVisible();
    await dialog.getByLabel('Name').fill(name);
    await dialog.getByLabel('Only these branches').fill('main, release/*');
    await dialog.getByRole('button', { name: 'Create feed' }).click();
    [url] = await copyReveal(page);
    await expect(mine.getByTestId('feed-row')).toHaveCount(1);
    await expect(mine.getByTestId('feed-filters')).toHaveText('Branches main and release/*');

    // She is no admin, yet the feed is hers: listed as hers, and hidden from others.
    const listed = await alice.get<{ feeds: Array<{ id: string; personal: boolean }> }>('/feeds?mine=true');
    expect(listed.feeds.map((f) => f.personal)).toEqual([true]);
    await expect(pat.get(`/feeds/${listed.feeds[0].id}`)).rejects.toThrow(/404/);

    const answers = [];
    for (const [branch, title] of [['release/1.4', 'Release build passed'], ['feature/wip', 'Feature build passed']]) {
      const a = await postToHook(url, { body: { event: 'build.done', project: 'billing-api', branch, title, deliveryId: `${branch}-${suffix}` } });
      expect(a.status, JSON.stringify(a.body)).toBe(202);
      answers.push(a.body.state);
    }
    expect(answers).toEqual(['pending', 'skipped']);

    let inbox: { id: string } | undefined;
    await expect.poll(async () => (inbox = await feedConversation(alice, name)) !== undefined).toBe(true);
    await page.goto(`/chat/${inbox!.id}`);
    await expect(cardFor(page, 'build.done')).toHaveCount(1);
    await expect(cardFor(page, 'build.done')).toContainText('Release build passed');
    await expect(page.getByTestId('feed-readonly-note')).toBeVisible();
  });

  for (const v of VIEWS) {
    test(`9. her feeds in Settings ${v.tag}`, async ({ as }) => {
      const s = await as('alice', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      await s.page.goto('/settings?tab=profile');
      const mine = s.page.getByTestId('my-feeds');
      await mine.scrollIntoViewIfNeeded();
      await expect(mine.getByTestId('feed-row')).toHaveCount(1);
      await shoot(s.page, `flow-my-feeds-${v.tag}`, !!v.phone);
    });
  }
});
