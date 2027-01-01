import { mkdirSync } from 'node:fs';
import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { activity } from './support/frame';
import type { Api } from './support/api';
import {
  botMessages,
  createFeed,
  feedAlertsAbout,
  feedConversation,
  feedMessages,
  fixture,
  postToHook,
  teamupNotify,
  waitForDelivery,
  withCloudEventId,
  withGitLabToken,
  type BotMessage,
} from './support/feeds';
import { layoutProblems } from './support/layout';
import { apiAs, idOf } from './support/meetings';

// Feeds stage 1 (.scratch/feeds/design.md, section 8.4): events from Tekton,
// Harbor and deploy scripts reach a channel or a person as cards, through the
// real hook, the real queue and the real worker. Tools post with Node's fetch
// and no session, as they would from a CI cluster or a VM.

const suffix = Date.now().toString(36).slice(-5);
const SHOTS = process.env.E2E_FEED_SHOTS_DIR ?? 'test-results/feed-shots';

let owner: Api;
let pat: Api;
let sam: Api;
/** #devteam: Olivia made it; Alice, Pat and Sam are members, and Sam set its notifications to none. */
let devteam: string;
let devteamName: string;

test.beforeAll(async () => {
  owner = await apiAs('owner');
  pat = await apiAs('pat');
  sam = await apiAs('sam');
  devteamName = `devteam-${suffix}`;
  const channel = await owner.post('/channels', { type: 'public', name: devteamName });
  devteam = channel.id;
  for (const who of ['alice', 'pat', 'sam'] as const) {
    await owner.post(`/channels/${devteam}/members`, { userId: idOf(who) });
  }
  await sam.put(`/channels/${devteam}/notifications`, { level: 'none' });
});

test.afterAll(async () => {
  await Promise.all([owner?.dispose(), pat?.dispose(), sam?.dispose()]);
});

/** The one bot message a feed posted in a conversation, once it is there. */
async function onlyMessageOf(api: Api, channelId: string, feedId: string): Promise<BotMessage> {
  let mine: BotMessage[] = [];
  await expect
    .poll(async () => {
      mine = (await feedMessages(api, channelId)).filter((m) => m.bot.feedId === feedId);
      return mine.length;
    }, { message: `a message from feed ${feedId}` })
    .toBeGreaterThan(0);
  expect(mine, 'exactly one message from the feed').toHaveLength(1);
  return mine[0];
}

/** A card in the open conversation, found by its event. */
const cardFor = (page: Page | Locator, event: string) => page.locator(`[data-testid="feed-card"][data-event="${event}"]`);

/** The open thread, beside the conversation or over it on a phone. */
const threadPanel = (page: Page) =>
  page.getByRole('complementary').filter({ has: page.getByRole('heading', { name: 'Thread', exact: true }) });

/** Opens the thread of the timeline message whose card is that event's, by its reply count. */
async function openThread(page: Page, event: string) {
  const message = page.locator('[data-message-id]').filter({ has: cardFor(page, event) }).first();
  await message.getByRole('button', { name: /^\d+ repl(y|ies)/ }).click();
  await expect(threadPanel(page)).toBeVisible();
  return threadPanel(page);
}

test.describe('feeds', () => {
  test('1. a Tekton run that failed arrives as a build card and alerts the channel', async ({ as }) => {
    const { feed, url } = await createFeed(owner, { name: 'Tekton', destination: { type: 'channel', id: devteam } });
    const answer = await postToHook(url, fixture('tekton-pipelinerun-failed'));
    expect(answer.status).toBe(202);
    expect(answer.body).toMatchObject({ state: 'pending', duplicate: false });
    await waitForDelivery(owner, feed.id, answer.body.id!);

    const msg = await onlyMessageOf(pat, devteam, feed.id);
    expect(msg.userName).toBe('Tekton');
    expect(msg.card).toMatchObject({ kind: 'build', event: 'build.failed', status: 'failure', project: 'billing-api', alert: true });

    const p = await as('pat');
    await p.page.goto(`/chat/${devteam}`);
    const card = cardFor(p.page, 'build.failed');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-kind', 'build');
    await expect(card).toHaveAttribute('data-status', 'failure');
    await expect(card).toContainText('billing-api');
    await expect(card).toContainText('build-and-push failed');
    await expect(card.getByTestId('feed-card-status')).toHaveText('Failed');

    // Pat is told; Sam, who turned the channel's notifications off, is not.
    const alerts = await feedAlertsAbout(pat, msg.id);
    expect(alerts).toHaveLength(1);
    expect(alerts[0].title).toBe(`#${devteamName}: billing-api: build-and-push failed`);
    expect(alerts[0].data).toMatchObject({ kind: 'feed.alert', channelId: devteam, url: `/chat/${devteam}` });
    expect(await feedAlertsAbout(sam, msg.id)).toHaveLength(0);
  });

  test('2. a Harbor push arrives as an image card and tells nobody', async ({ as }) => {
    const { feed, url } = await createFeed(owner, { name: 'Harbor', destination: { type: 'channel', id: devteam } });
    const answer = await postToHook(url, fixture('harbor-artifact-pushed'));
    expect(answer.status).toBe(202);
    await waitForDelivery(owner, feed.id, answer.body.id!);

    const msg = await onlyMessageOf(pat, devteam, feed.id);
    expect(msg.card).toMatchObject({ kind: 'image', event: 'image.pushed', status: 'success', alert: false });
    expect(await feedAlertsAbout(pat, msg.id)).toHaveLength(0);

    const p = await as('pat');
    await p.page.goto(`/chat/${devteam}`);
    const card = cardFor(p.page, 'image.pushed');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-kind', 'image');
    await expect(card).toContainText('library/billing-api:1.4.2');
    await expect(card.getByTestId('feed-card-status')).toHaveText('Succeeded');
  });

  test('3. teamup-notify reports a deploy as a deploy card, exits 0, and tells nobody', async ({ as }) => {
    const { feed, url } = await createFeed(owner, { name: 'Deploys', destination: { type: 'channel', id: devteam } });
    const run = await teamupNotify(['deploy.done', '--project', 'billing-api', '--version', '1.4.2', '--from', '1.4.1', '--env', 'production'], { url });
    expect(run, run.stderr).toMatchObject({ code: 0 });

    const msg = await onlyMessageOf(pat, devteam, feed.id);
    expect(msg.card).toMatchObject({ kind: 'deploy', event: 'deploy.done', status: 'success', version: '1.4.2', previous: '1.4.1', alert: false });
    expect(await feedAlertsAbout(pat, msg.id)).toHaveLength(0);
    expect(await feedAlertsAbout(sam, msg.id)).toHaveLength(0);

    // The deploy of 1.4.2 is a later event of the 1.4.2 image Harbor pushed in
    // test 2: it is in that change's thread, whose first message's badge says so.
    expect(msg.replyTo, 'the deploy joins the image of its version').toBeTruthy();
    const p = await as('pat');
    await p.page.goto(`/chat/${devteam}`);
    await expect(cardFor(p.page, 'image.pushed').first()).toHaveAttribute('data-change', 'deployed');
    const card = cardFor(await openThread(p.page, 'image.pushed'), 'deploy.done');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('data-kind', 'deploy');
    await expect(card).toContainText('1.4.1 to 1.4.2');
    await expect(card).toContainText('Deployed 1.4.2 to production');
  });

  test('4. a failed deploy and a rollback reach the bell; somebody who muted the channel hears nothing', async ({ as }) => {
    const { feed, url } = await createFeed(owner, { name: 'Production', destination: { type: 'channel', id: devteam } });
    const failed = await teamupNotify(
      ['deploy.failed', '--project', 'billing-api', '--version', '1.4.3', '--from', '1.4.2', '--text', 'the new version did not become healthy'],
      { url }
    );
    expect(failed, failed.stderr).toMatchObject({ code: 0 });
    const rolled = await teamupNotify(['rollback.done', '--project', 'billing-api', '--version', '1.4.2', '--from', '1.4.3'], { url });
    expect(rolled, rolled.stderr).toMatchObject({ code: 0 });

    let msgs: BotMessage[] = [];
    await expect
      .poll(async () => {
        msgs = (await feedMessages(pat, devteam)).filter((m) => m.bot.feedId === feed.id);
        return msgs.map((m) => m.card.event).sort();
      })
      .toEqual(['deploy.failed', 'rollback.done']);
    const failure = msgs.find((m) => m.card.event === 'deploy.failed')!;
    const rollback = msgs.find((m) => m.card.event === 'rollback.done')!;
    expect(failure.card.alert).toBe(true);
    expect(rollback.card.alert).toBe(true);
    // The rollback is a later event of the release that failed: a reply in its thread.
    expect(rollback.replyTo).toBe(failure.id);

    await expect.poll(async () => (await feedAlertsAbout(pat, failure.id)).length).toBe(1);
    await expect.poll(async () => (await feedAlertsAbout(pat, rollback.id)).length).toBe(1);
    expect(await feedAlertsAbout(sam, failure.id)).toHaveLength(0);
    expect(await feedAlertsAbout(sam, rollback.id)).toHaveLength(0);

    // The bell shows them, and opening one goes to the channel.
    const p = await as('pat');
    await p.page.goto('/tasks');
    await activity(p.page).click();
    const rollbackTitle = `#${devteamName}: billing-api: Rolled back to 1.4.2`;
    await expect(p.page.getByText(rollbackTitle)).toBeVisible();
    await expect(p.page.getByText(`#${devteamName}: billing-api: Deploy failed 1.4.3`)).toBeVisible();
    await p.page.getByText(rollbackTitle).click();
    // An alert from a thread opens it there.
    await expect(p.page).toHaveURL(new RegExp(`/chat/${devteam}`));
    await expect(threadPanel(p.page)).toBeVisible();
    const card = cardFor(threadPanel(p.page), 'rollback.done');
    await expect(card).toBeVisible();
    await expect(card).toContainText('1.4.3 back to 1.4.2');
    await expect(card.getByTestId('feed-card-status')).toHaveText('Rolled back');
  });

  test('5. a made-up token and a replaced one are refused and post nothing; the new address works', async () => {
    const { feed, url } = await createFeed(owner, { name: 'Rotated', destination: { type: 'channel', id: devteam } });
    const base = url.slice(0, url.lastIndexOf('/') + 1);
    const madeUp = await postToHook(`${base}tuf_${'x'.repeat(43)}`, fixture('simple-deploy-done'));
    expect(madeUp).toEqual({ status: 404, body: { error: 'no feed has this address' } });

    const replaced = await owner.post<{ url: string; feed: { urlHint: string } }>(`/feeds/${feed.id}/token`);
    expect(replaced.url).not.toBe(url);
    const old = await postToHook(url, fixture('simple-deploy-done'));
    expect(old).toEqual({ status: 404, body: { error: 'no feed has this address' } });
    const { events: before } = await owner.get<{ events: unknown[] }>(`/feeds/${feed.id}/events`);
    expect(before, 'a refused request is not even recorded').toHaveLength(0);

    const fresh = await postToHook(replaced.url, fixture('simple-deploy-done'));
    expect(fresh.status).toBe(202);
    await waitForDelivery(owner, feed.id, fresh.body.id!);
    const msg = await onlyMessageOf(pat, devteam, feed.id);
    expect(msg.card.event).toBe('deploy.done');
  });

  test('6. the same CloudEvent sent three times posts one card; the repeats say duplicate', async () => {
    const { feed, url } = await createFeed(owner, { name: 'Retries', destination: { type: 'channel', id: devteam } });
    const event = fixture('tekton-pipelinerun-successful');
    const first = await postToHook(url, event);
    const second = await postToHook(url, event);
    const third = await postToHook(url, event);
    expect(first.status).toBe(202);
    expect(first.body.duplicate).toBe(false);
    for (const repeat of [second, third]) {
      expect(repeat.status).toBe(200);
      expect(repeat.body).toMatchObject({ id: first.body.id, duplicate: true });
    }
    await waitForDelivery(owner, feed.id, first.body.id!);
    await onlyMessageOf(pat, devteam, feed.id);
    const { events } = await owner.get<{ events: unknown[] }>(`/feeds/${feed.id}/events`);
    expect(events).toHaveLength(1);
  });

  test('7. a channel admin makes a feed in its settings, copies the address, sends a test and sees it delivered; a member sees no Feeds tab', async ({ as }) => {
    const alice = await apiAs('alice');
    const ops = await alice.post('/channels', { type: 'public', name: `ops-${suffix}` });
    await alice.post(`/channels/${ops.id}/members`, { userId: idOf('pat') });
    await alice.dispose();

    const a = await as('alice');
    await a.context.grantPermissions(['clipboard-read', 'clipboard-write']);
    const page = a.page;
    await page.goto(`/chat/${ops.id}`);
    await page.getByRole('button', { name: 'Channel settings' }).click();
    const settings = page.getByRole('dialog');
    await settings.getByRole('tab', { name: 'Feeds' }).click();
    await expect(settings.getByTestId('feeds-empty')).toBeVisible();
    await settings.getByRole('button', { name: 'New feed' }).click();

    const form = page.getByRole('dialog', { name: 'New feed' });
    await form.getByLabel('Name').fill('Smoke tests');
    await form.getByLabel('Project', { exact: true }).fill('billing-api');
    await form.getByRole('button', { name: 'Create feed' }).click();

    const reveal = page.getByRole('dialog', { name: 'Smoke tests is ready' });
    await expect(reveal).toContainText('It will not be shown again.');
    const shown = (await reveal.getByTestId('feed-secret-value').first().textContent())!.trim();
    expect(shown).toMatch(/^http:\/\/localhost:\d+\/api\/hooks\/tuf_[A-Za-z0-9_-]{43}$/);
    await reveal.getByRole('button', { name: 'Copy address' }).click();
    await expect(reveal.getByRole('button', { name: 'Copy address' })).toHaveText('Copied');
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    expect(copied).toBe(shown);
    await reveal.getByRole('button', { name: 'I have copied it' }).click();
    await expect(reveal).toHaveCount(0);

    // The copied address is the feed's: a tool can post to it.
    const fromTool = await postToHook(copied, { body: { event: 'build.started', title: 'Smoke run 42 started' } });
    expect(fromTool.status).toBe(202);

    const row = settings.getByTestId('feed-row').filter({ hasText: 'Smoke tests' });
    await expect(row).toContainText('Project billing-api');
    await expect(row.getByTestId('feed-url-hint')).toHaveText(/\/api\/hooks\/tuf_…[A-Za-z0-9_-]{4}$/);
    await row.getByRole('button', { name: 'Send test' }).click();
    // Exactly: the toast also has a screen reader announcement, "Notification Test event sent".
    await expect(page.getByText('Test event sent', { exact: true })).toBeVisible();

    await row.getByRole('button', { name: 'Last events' }).click();
    const last = page.getByRole('dialog', { name: 'Last events of Smoke tests' });
    const testRow = last.getByTestId('feed-event').filter({ hasText: 'Test event' });
    // It refreshes every five seconds while open.
    await expect(testRow).toHaveAttribute('data-state', 'delivered', { timeout: 20_000 });
    await expect(testRow).toContainText('Delivered');
    await page.keyboard.press('Escape');
    await expect(last).toHaveCount(0);
    // The row says when the feed last heard something.
    await expect(row).toContainText('Last event');
    await expect(row).not.toContainText('No events yet');
    // Not Escape: the "Test event sent" toast opened after this dialog, so it is
    // the top layer and takes the key first, as every toast in TeamUp does.
    await settings.getByRole('button', { name: 'Close' }).last().click();
    await expect(settings).toHaveCount(0);

    const testCard = cardFor(page, 'test');
    await expect(testCard).toBeVisible();
    await expect(testCard).toContainText('If you can read this, Smoke tests reaches this conversation.');
    await expect(cardFor(page, 'build.started')).toContainText('Smoke run 42 started');

    // Pat is only a member: the same dialog, without the tab.
    const p = await as('pat');
    await p.page.goto(`/chat/${ops.id}`);
    await p.page.getByRole('button', { name: 'Channel settings' }).click();
    const patSettings = p.page.getByRole('dialog');
    await expect(patSettings.getByRole('tab', { name: 'Recent files' })).toBeVisible();
    await expect(patSettings.getByRole('tab', { name: 'Feeds' })).toHaveCount(0);
  });

  test('8. a feed to a person reaches their own feed conversation, where nothing can be written', async ({ as }) => {
    const feedName = `Releases ${suffix}`;
    const { feed, url } = await createFeed(owner, { name: feedName, destination: { type: 'person', id: idOf('ann') } });
    const answer = await postToHook(url, fixture('simple-deploy-done'));
    expect(answer.status).toBe(202);
    await waitForDelivery(owner, feed.id, answer.body.id!);

    const ann = await apiAs('ann');
    const inbox = await feedConversation(ann, feedName);
    expect(inbox, 'Ann has a conversation named after the feed').toBeTruthy();
    expect(await ann.status('post', `/channels/${inbox!.id}/messages`, { content: 'hello?' })).toBe(403);
    await ann.dispose();

    const a = await as('ann');
    await a.page.goto('/chat');
    await a.page.getByRole('group', { name: 'Direct messages' }).getByRole('button', { name: new RegExp(feedName) }).click();
    await expect(a.page).toHaveURL(new RegExp(`/chat/${inbox!.id}$`));
    await expect(cardFor(a.page, 'deploy.done')).toBeVisible();
    await expect(a.page.getByTestId('feed-readonly-note')).toHaveText(
      `This conversation shows events from ${feedName}. Mute it from its menu if it is too busy.`
    );
    await expect(a.page.getByRole('textbox', { name: 'Message', exact: true })).toHaveCount(0);
    await expect(a.page.getByRole('button', { name: 'Channel settings' })).toHaveCount(0);
  });
});

// Every kind of card, light and dark, on a computer and on a phone, for a
// person to look at. The layout checks catch what scrolls sideways or runs off.
const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 390, height: 844, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 390, height: 844, phone: 'android' as const },
];

test.describe('feed cards, for review', () => {
  let gallery: string;
  /** How many messages the timeline shows: the later events of a change are in its thread. */
  let galleryRoots: number;
  let personFeedName: string;
  let personInbox: string;

  test.beforeAll(async () => {
    mkdirSync(SHOTS, { recursive: true });
    const channel = await owner.post('/channels', { type: 'public', name: `cards-${suffix}` });
    gallery = channel.id;
    await owner.post(`/channels/${gallery}/members`, { userId: idOf('pat') });
    const tekton = await createFeed(owner, { name: 'Tekton', destination: { type: 'channel', id: gallery }, events: ['*'] });
    const harbor = await createFeed(owner, { name: 'Harbor', destination: { type: 'channel', id: gallery }, events: ['*'] });
    const deploys = await createFeed(owner, { name: 'Deploys', destination: { type: 'channel', id: gallery }, events: ['*'] });
    const sent: Array<[string, string]> = [];
    const send = async (feed: { feed: { id: string }; url: string }, payload: Parameters<typeof postToHook>[1]) => {
      const answer = await postToHook(feed.url, payload);
      expect(answer.status, JSON.stringify(answer.body)).toBe(202);
      sent.push([feed.feed.id, answer.body.id!]);
    };
    await send(tekton, fixture('tekton-pipelinerun-successful'));
    await send(tekton, fixture('tekton-pipelinerun-failed'));
    await send(tekton, fixture('tekton-taskrun-failed'));
    await send(tekton, fixture('tekton-pipelinerun-cancelled'));
    await send(harbor, fixture('harbor-artifact-pushed'));
    await send(harbor, fixture('harbor-scan-completed'));
    await send(harbor, fixture('harbor-scan-failed'));
    await send(deploys, fixture('simple-deploy-done'));
    await send(deploys, fixture('simple-rollback-done'));
    await send(deploys, fixture('generic-cloudevent'));
    // A long text, to see the six-line clamp and "Show more".
    await send(deploys, {
      body: {
        event: 'db.migrated',
        project: 'billing-api',
        title: 'Applied 9 migrations',
        text: Array.from({ length: 9 }, (_, i) => `0${i + 60}_step_${i + 1}: applied in ${(i + 1) * 12} ms`).join('\n'),
        url: 'https://ci.example.com/runs/9',
      },
    });
    for (const [feedId, eventId] of sent) await waitForDelivery(owner, feedId, eventId);
    galleryRoots = (await botMessages(pat, gallery)).length;
    // The release of 1.4.2 (its build, image, scans, deploy and rollback) is one
    // thread, the failed 1.5.0 build and its task another.
    expect(galleryRoots).toBe(4);
    expect(await feedMessages(pat, gallery)).toHaveLength(sent.length);

    personFeedName = `Nightly ${suffix}`;
    const nightly = await createFeed(owner, { name: personFeedName, destination: { type: 'person', id: idOf('pat') } });
    const n = await postToHook(nightly.url, withCloudEventId(fixture('tekton-pipelinerun-failed'), `nightly-${suffix}`));
    await waitForDelivery(owner, nightly.feed.id, n.body.id!);
    personInbox = (await feedConversation(pat, personFeedName))!.id;
  });

  for (const v of VIEWS) {
    test(`cards ${v.tag}`, async ({ as }) => {
      test.setTimeout(120_000);
      const s = await as('pat', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      const shot = async (name: string) => {
        // Fonts and the theme settle before the picture; a toast or a fade would make it misleading.
        await page.evaluate(() => document.fonts.ready);
        const report = await layoutProblems(page, { phone: !!v.phone });
        expect(report.problems, `${name} ${v.tag}`).toEqual([]);
        await page.screenshot({ path: `${SHOTS}/${name}-${v.tag}.png` });
      };

      await page.goto(`/chat/${gallery}`);
      const cards = page.getByTestId('feed-card');
      await expect(cards).toHaveCount(galleryRoots);
      await expect(page.getByText('Show more')).toBeVisible();
      await shot('cards-latest');

      // The failed build's thread, with its failed task.
      let thread = await openThread(page, 'build.failed');
      await expect(cardFor(thread, 'task.failed')).toBeVisible();
      await shot('cards-builds');
      await thread.getByRole('button', { name: 'Close thread' }).click();

      // The release's thread: its image and scans, then its deploy and rollback.
      thread = await openThread(page, 'build.done');
      await cardFor(thread, 'image.pushed').evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await shot('cards-images');
      await cardFor(thread, 'rollback.done').evaluate((el) => el.scrollIntoView({ block: 'end' }));
      await shot('cards-deploys');
      await thread.getByRole('button', { name: 'Close thread' }).click();

      await page.goto(`/chat/${personInbox}`);
      await expect(cardFor(page, 'build.failed')).toBeVisible();
      await expect(page.getByTestId('feed-readonly-note')).toBeVisible();
      await shot('feed-conversation');
    });

    test(`feeds tab ${v.tag}`, async ({ as }) => {
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      await page.goto(`/chat/${gallery}`);
      await page.getByRole('button', { name: 'Channel settings' }).click();
      const settings = page.getByRole('dialog');
      await settings.getByRole('tab', { name: 'Feeds' }).click();
      await expect(settings.getByTestId('feed-row')).toHaveCount(3);
      await page.evaluate(() => document.fonts.ready);
      expect((await layoutProblems(page, { phone: !!v.phone })).problems).toEqual([]);
      await page.screenshot({ path: `${SHOTS}/feeds-tab-${v.tag}.png` });
    });
  }
});

// Feeds stage 2 (.scratch/feeds/design-stage-2.md): GitLab through its own
// hook with its secret token, Tekton's older run status with a dashboard link,
// and Harbor's replications and its default payload format.
test.describe('feeds from GitLab, and richer Tekton and Harbor cards', () => {
  let code: string;

  test.beforeAll(async () => {
    mkdirSync(SHOTS, { recursive: true });
    const channel = await owner.post('/channels', { type: 'public', name: `code-${suffix}` });
    code = channel.id;
    await owner.post(`/channels/${code}/members`, { userId: idOf('pat') });
  });

  test('9. a GitLab feed refuses a request without its secret token, and turns merge requests, pipelines and pushes into cards', async () => {
    const gitlab = await createFeed(owner, { name: 'GitLab', source: 'gitlab', destination: { type: 'channel', id: code } });
    expect(gitlab.secret, 'GitLab is given a secret token').toMatch(/^tuh_/);
    const opened = fixture('gitlab-merge-request-opened');

    for (const token of [null, 'tuh_wrong']) {
      const refused = await postToHook(gitlab.url, withGitLabToken(opened, token));
      expect(refused.status, `token ${token}`).toBe(401);
    }
    const sent: string[] = [];
    for (const name of ['gitlab-merge-request-opened', 'gitlab-pipeline-failed', 'gitlab-merge-request-approved', 'gitlab-push']) {
      const answer = await postToHook(gitlab.url, withGitLabToken(fixture(name), gitlab.secret!));
      expect(answer.status, `${name}: ${JSON.stringify(answer.body)}`).toBe(202);
      sent.push(answer.body.id!);
    }
    for (const id of sent) await waitForDelivery(owner, gitlab.feed.id, id);

    const cards = (await feedMessages(owner, code)).filter((m) => m.bot.feedId === gitlab.feed.id).map((m) => m.card!);
    expect(cards.map((c) => c.event).sort()).toEqual(['build.failed', 'pull.approved', 'pull.opened', 'push.done']);
    const pull = cards.find((c) => c.event === 'pull.opened')!;
    expect(pull.kind).toBe('pull');
    expect(pull.changeKey).toBe('pull:gitlab/acme/billing-api#12');
    const ci = cards.find((c) => c.event === 'build.failed')!;
    expect(ci.changeKey, 'the pipeline of a merge request is on its thread').toBe('pull:gitlab/acme/billing-api#12');
    expect(ci.alert, 'a failed pipeline alerts').toBe(true);
  });

  test('10. a Tekton feed with its dashboard links an older run there, and Harbor says what it replicated', async () => {
    const tekton = await createFeed(owner, {
      name: 'Tekton nightly',
      destination: { type: 'channel', id: code },
      events: ['*'],
      dashboardUrl: 'https://tekton.example.com',
    });
    const harbor = await createFeed(owner, { name: 'Harbor DR', destination: { type: 'channel', id: code }, events: ['*'] });
    const sent: Array<[string, string]> = [];
    for (const [feed, name] of [
      [tekton, 'tekton-pipelinerun-failed-taskruns'],
      [harbor, 'harbor-replication-detail'],
      [harbor, 'harbor-default-push'],
    ] as const) {
      const answer = await postToHook(feed.url, fixture(name));
      expect(answer.status, `${name}: ${JSON.stringify(answer.body)}`).toBe(202);
      sent.push([feed.feed.id, answer.body.id!]);
    }
    for (const [feedId, id] of sent) await waitForDelivery(owner, feedId, id);
    const cards = (await feedMessages(owner, code)).map((m) => m.card!);
    const nightly = cards.find((c) => c.event === 'build.failed' && c.source === 'tekton')!;
    expect(nightly.url).toBe('https://tekton.example.com/#/namespaces/ci/pipelineruns/nightly-e2e-x4k8m');
    expect((nightly.pipeline as { task?: string } | undefined)?.task).toBe('browser-tests');
    const replicated = cards.find((c) => c.event === 'replication.done')!;
    expect(replicated.text).toBe('2 copied');
    expect(cards.some((c) => c.event === 'image.pushed' && c.source === 'harbor')).toBe(true);
  });

  for (const v of VIEWS) {
    test(`code cards ${v.tag}`, async ({ as }) => {
      const s = await as('pat', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      await page.goto(`/chat/${code}`);
      await expect(page.getByTestId('feed-card')).toHaveCount((await botMessages(pat, code)).length);
      const shot = async (name: string) => {
        await page.evaluate(() => document.fonts.ready);
        const report = await layoutProblems(page, { phone: !!v.phone });
        expect(report.problems, `${name} ${v.tag}`).toEqual([]);
        await page.screenshot({ path: `${SHOTS}/${name}-${v.tag}.png` });
      };
      await shot('cards-code-latest');
      // The merge request's thread: its pipeline and its approval.
      const thread = await openThread(page, 'pull.opened');
      await expect(cardFor(thread, 'build.failed')).toBeVisible();
      await shot('cards-code-gitlab');
      await thread.getByRole('button', { name: 'Close thread' }).click();
      // The older Tekton run with its dashboard link, and Harbor's replication and default-format push.
      await cardFor(page, 'replication.done').first().evaluate((el) => el.scrollIntoView({ block: 'end' }));
      await shot('cards-code-images');
    });

    test(`new feed form ${v.tag}`, async ({ as }) => {
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      await page.goto(`/chat/${code}`);
      await page.getByRole('button', { name: 'Channel settings' }).click();
      const settings = page.getByRole('dialog');
      await settings.getByRole('tab', { name: 'Feeds' }).click();
      await expect(settings.getByTestId('feed-row')).toHaveCount(3);
      await expect(settings.getByTestId('feed-source').first()).toHaveText('GitLab');
      await settings.getByRole('button', { name: 'New feed' }).click();
      const form = page.getByRole('dialog', { name: 'New feed' });
      await expect(form.getByRole('radiogroup', { name: 'Receives from' })).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      expect((await layoutProblems(page, { phone: !!v.phone })).problems).toEqual([]);
      await page.screenshot({ path: `${SHOTS}/feed-form-webhook-${v.tag}.png` });
      await form.getByRole('radio', { name: /^GitHub/ }).check();
      // No GitHub is connected in this organization: the form says where to connect it.
      await expect(form.getByText('Connect GitHub first, in Organization, Integrations.').first()).toBeVisible();
      await expect(form.getByText('Who may send to it')).toHaveCount(0);
      await page.screenshot({ path: `${SHOTS}/feed-form-github-${v.tag}.png` });
    });
  }
});

// Feeds stage 3 (.scratch/feeds/design-stage-3.md): the events of one change,
// from several tools, are one thread in the channel, and its first message's
// badge follows the change live, with no reload.
test.describe('one thread per change', () => {
  let release: string;
  let tekton: Awaited<ReturnType<typeof createFeed>>;
  let harbor: Awaited<ReturnType<typeof createFeed>>;
  let deploys: Awaited<ReturnType<typeof createFeed>>;
  let inboxName: string;
  let inbox: string;

  test.beforeAll(async () => {
    mkdirSync(SHOTS, { recursive: true });
    const channel = await owner.post('/channels', { type: 'public', name: `release-${suffix}` });
    release = channel.id;
    await owner.post(`/channels/${release}/members`, { userId: idOf('pat') });
    tekton = await createFeed(owner, { name: 'Tekton', destination: { type: 'channel', id: release }, events: ['*'] });
    harbor = await createFeed(owner, { name: 'Harbor', destination: { type: 'channel', id: release }, events: ['*'] });
    deploys = await createFeed(owner, { name: 'Deploys', destination: { type: 'channel', id: release }, events: ['*'] });
  });

  const deliver = async (feed: Awaited<ReturnType<typeof createFeed>>, payload: Parameters<typeof postToHook>[1]) => {
    const answer = await postToHook(feed.url, payload);
    expect(answer.status, JSON.stringify(answer.body)).toBe(202);
    await waitForDelivery(owner, feed.feed.id, answer.body.id!);
  };
  const notify = async (args: string[]) => {
    const run = await teamupNotify(args, { url: deploys.url });
    expect(run, run.stderr).toMatchObject({ code: 0 });
  };

  test('11. a build, its image, its scan and its deploy are one thread, and its badge moves as they come', async ({ as }) => {
    await deliver(tekton, fixture('tekton-pipelinerun-successful'));
    const p = await as('pat');
    await p.page.goto(`/chat/${release}`);
    // The first in the page is the timeline's; an open thread shows it again.
    const root = cardFor(p.page, 'build.done').first();
    const badge = root.getByTestId('feed-card-status');
    await expect(badge).toHaveText('Succeeded');

    // Each later event lands in the thread, and the root's badge follows on screen.
    await deliver(harbor, fixture('harbor-artifact-pushed'));
    await expect(badge).toHaveText('Built');
    await expect(root).toHaveAttribute('data-change', 'built');
    await deliver(harbor, fixture('harbor-scan-completed'));
    await expect(badge).toHaveText('Scanned');
    await expect(root.getByTestId('feed-card-latest')).toHaveText(/^Latest: /);
    await notify(['deploy.failed', '--project', 'billing-api', '--version', '1.4.2', '--env', 'production', '--text', 'health check failed']);
    await expect(badge).toHaveText('Failed');
    await notify(['deploy.done', '--project', 'billing-api', '--version', '1.4.2', '--from', '1.4.1', '--env', 'production']);
    await expect(badge).toHaveText('Deployed');
    await expect(root).toHaveAttribute('data-change', 'deployed');
    await expect(p.page.getByTestId('feed-card')).toHaveCount(1);
    await expect(p.page.getByRole('button', { name: /^4 replies/ })).toBeVisible();

    const timeline = await botMessages(pat, release);
    expect(timeline).toHaveLength(1);
    const all = await feedMessages(pat, release);
    expect(all.map((m) => `${m.userName} ${m.card.event}`)).toEqual([
      'Tekton build.done',
      'Harbor image.pushed',
      'Harbor scan.done',
      'Deploys deploy.failed',
      'Deploys deploy.done',
    ]);
    // The failed deploy alerted from inside the thread, with a link to it there.
    const failed = all.find((m) => m.card.event === 'deploy.failed')!;
    const alerts = await feedAlertsAbout(pat, failed.id);
    expect(alerts).toHaveLength(1);
    expect(alerts[0].data).toMatchObject({ threadId: timeline[0].id, url: `/chat/${release}?message=${failed.id}` });

    // A rollback from that release joins it too, while the thread is open beside the conversation.
    const thread = await openThread(p.page, 'build.done');
    await expect(thread.getByTestId('feed-card')).toHaveCount(5);
    await notify(['rollback.done', '--project', 'billing-api', '--version', '1.4.1', '--from', '1.4.2', '--env', 'production']);
    await expect(cardFor(thread, 'rollback.done')).toBeVisible();
    await expect(badge).toHaveText('Rolled back');
    await expect(cardFor(thread, 'build.done').getByTestId('feed-card-status')).toHaveText('Rolled back');

    // Another release is a thread of its own.
    await notify(['deploy.booked', '--project', 'billing-api', '--version', '1.4.3', '--env', 'production']);
    await expect(cardFor(p.page, 'deploy.booked')).toBeVisible();
    expect(await botMessages(pat, release)).toHaveLength(2);
  });

  test('12. in a person’s own feed conversation a change’s thread opens to read, with no reply box', async () => {
    inboxName = `Releases ${suffix}`;
    const mine = await createFeed(owner, { name: inboxName, destination: { type: 'person', id: idOf('pat') }, events: ['*'] });
    await deliver(mine, fixture('tekton-pipelinerun-successful'));
    await deliver(mine, fixture('harbor-artifact-pushed'));
    inbox = (await feedConversation(pat, inboxName))!.id;
    const msgs = await feedMessages(pat, inbox);
    expect(msgs).toHaveLength(2);
    expect(msgs[1].replyTo).toBe(msgs[0].id);
  });

  for (const v of VIEWS) {
    test(`threads ${v.tag}`, async ({ as }) => {
      const s = await as('pat', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      const shot = async (name: string) => {
        await page.evaluate(() => document.fonts.ready);
        const report = await layoutProblems(page, { phone: !!v.phone });
        expect(report.problems, `${name} ${v.tag}`).toEqual([]);
        await page.screenshot({ path: `${SHOTS}/${name}-${v.tag}.png` });
      };
      await page.goto(`/chat/${release}`);
      await expect(cardFor(page, 'build.done').first()).toHaveAttribute('data-change', 'rolled_back');
      await shot('thread-root');
      const thread = await openThread(page, 'build.done');
      await expect(thread.getByTestId('feed-card')).toHaveCount(6);
      await shot('thread-open');
      await cardFor(thread, 'rollback.done').evaluate((el) => el.scrollIntoView({ block: 'end' }));
      await shot('thread-open-end');

      await page.goto(`/chat/${inbox}`);
      const mine = await openThread(page, 'build.done');
      await expect(mine.getByText('Later events of this change appear here.')).toBeVisible();
      await expect(mine.getByRole('textbox', { name: 'Reply in thread' })).toHaveCount(0);
      await shot('thread-feed-conversation');
    });
  }
});
