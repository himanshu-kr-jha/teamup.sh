import type { Locator, Page, Request } from '@playwright/test';
import { expect, test, localDay, type Session } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { PEOPLE, readState } from './support/people';

// product-gaps-dec section 1: a search result opens the message itself,
// scrolled to and highlighted, loading history around it, in a thread too;
// and a search page with filters, paging and an error state.
//
// Written before the build, from the spec alone. What the page has to offer
// for these to find it:
// - a found message carries data-found="true" while highlighted, and takes focus;
// - "Jump to the newest" is a button above the composer, with a count of what arrived;
// - the header box's last row is "See all messages for “...”";
// - /search has comboboxes named Channel and Person, inputs labelled From and To,
//   results in a list named "Search results", "Show more results", "Clear filters",
//   and on a phone a "Filters" button that opens a dialog (the sheet).

const SHOTS = 'test-results/msgsearch';
const stamp = () => `${Date.now() % 1_000_000}${Math.floor(Math.random() * 100)}`;
const channelId = () => readState().channelId;

/** Nothing on the page is wider than the screen. */
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

/** Removes console errors a test causes on purpose (a routed 500, a 404 for a gone message). */
function forgive(session: Session, ...patterns: RegExp[]) {
  const kept = session.problems.filter((p) => !patterns.some((re) => re.test(p)));
  session.problems.splice(0, session.problems.length, ...kept);
}

/** A message written at a time in the past, with SQL; returns its id. */
function seedMessage(opts: { channel: string; author: string; content: string; daysAgo: number; hour?: number; replyTo?: string }): string {
  const at = `date_trunc('day', NOW()) - interval '${opts.daysAgo} days' + interval '${opts.hour ?? 12} hours'`;
  return sql(`
    WITH m AS (
      INSERT INTO messages (org_id, channel_id, user_id, content, created_at, reply_to)
      SELECT org_id, '${opts.channel}', '${opts.author}', '${opts.content.replace(/'/g, "''")}', ${at}, ${opts.replyTo ? `'${opts.replyTo}'` : 'NULL'}
      FROM channels WHERE id = '${opts.channel}'
      RETURNING id)
    SELECT id FROM m`);
}

/** Counts reads of a channel's history, by kind, from the moment it is called. */
function countHistoryReads(page: Page, channel: string) {
  const reads = { around: 0, before: 0, after: 0, other: 0 };
  const listen = (req: Request) => {
    const url = new URL(req.url());
    if (!url.pathname.endsWith(`/api/channels/${channel}/messages`) || req.method() !== 'GET') return;
    if (url.searchParams.has('around')) reads.around++;
    else if (url.searchParams.has('before')) reads.before++;
    else if (url.searchParams.has('after')) reads.after++;
    else reads.other++;
  };
  page.on('request', listen);
  return reads;
}

const searchBox = (page: Page) => page.getByRole('combobox', { name: 'Search people, groups, messages, files and tasks' });
const found = (scope: Page | Locator, text: string) => scope.locator('[data-found="true"]').filter({ hasText: text });
const jumpButton = (page: Page) => page.getByRole('button', { name: /Jump to the newest/ });
const threadPanel = (page: Page) => page.locator('aside').filter({ has: page.getByRole('heading', { name: 'Thread' }) });
const results = (page: Page) => page.getByRole('list', { name: 'Search results' }).getByRole('listitem');

/** Picks an option of a filter, whether it is drawn as a native select or as a list. */
async function choose(page: Page, scope: Page | Locator, name: string, option: string | RegExp) {
  const control = scope.getByRole('combobox', { name });
  if ((await control.evaluate((el) => el.tagName)) === 'SELECT') {
    const label = typeof option === 'string' ? option : await control.locator('option').filter({ hasText: option }).first().innerText();
    await control.selectOption({ label });
    return;
  }
  await control.click();
  await page.getByRole('option', { name: option }).first().click();
}

/** Types in the header box and picks the message hit holding the text. */
async function pickHit(page: Page, word: string, text: string) {
  await searchBox(page).fill(word);
  await page.getByRole('listbox', { name: 'Search results' }).getByRole('group', { name: 'Messages' }).getByRole('option').filter({ hasText: text }).first().click();
}

test.describe('message search opens the message', () => {
  test('an old message opens where it was written, highlighted', async ({ as }) => {
    const ch = channelId();
    const word = `quokka${stamp()}`;
    const old = seedMessage({ channel: ch, author: idOf('pat'), content: `the ${word} plan from last month`, daysAgo: 30 });
    for (let d = 25; d >= 16; d--) seedMessage({ channel: ch, author: idOf('owner'), content: `later day ${d} ${stamp()}`, daysAgo: d });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto('/calls');
    const reads = countHistoryReads(page, ch);
    await pickHit(page, word, word);

    await expect(page).toHaveURL(new RegExp(`/chat/${ch}\\?message=${old}$`));
    const hit = found(page, word);
    await expect(hit).toBeVisible({ timeout: 15_000 });
    await expect(hit).toBeInViewport();
    await expect(hit).toBeFocused();
    expect(reads.around, 'one read of the day around the message').toBe(1);
    expect(reads.before, 'no walking back a day at a time').toBe(0);
  });

  test('reading history from a found message reaches the newest again', async ({ as }) => {
    test.setTimeout(120_000);
    const ch = channelId();
    const word = `wombat${stamp()}`;
    const old = seedMessage({ channel: ch, author: idOf('pat'), content: `the ${word} thing`, daysAgo: 12 });
    for (let d = 11; d >= 2; d--) seedMessage({ channel: ch, author: idOf('owner'), content: `filler day ${d} ${stamp()}`, daysAgo: d });
    const owner = await apiAs('owner');
    const newest = `newest ${word}`;
    await owner.post(`/channels/${ch}/messages`, { content: newest });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${ch}?message=${old}`);
    await expect(found(page, word)).toBeVisible({ timeout: 15_000 });
    await expect(jumpButton(page)).toBeVisible();

    // Scrolling down loads newer days until the newest message shows.
    const newestBubble = page.getByTestId('message').filter({ hasText: newest });
    const box = await page.getByTestId('message').filter({ hasText: word }).first().boundingBox();
    await page.mouse.move((box?.x ?? 300) + 10, (box?.y ?? 300) + 10);
    for (let i = 0; i < 60 && !(await newestBubble.isVisible().catch(() => false)); i++) {
      await page.mouse.wheel(0, 2_000);
      await page.waitForTimeout(250);
    }
    await expect(newestBubble).toBeInViewport({ timeout: 15_000 });
    await expect(jumpButton(page)).toHaveCount(0);

    // Or the button takes her there at once.
    await page.goto(`/chat/${ch}?message=${old}`);
    await expect(found(page, word)).toBeVisible({ timeout: 15_000 });
    await jumpButton(page).click();
    await expect(newestBubble).toBeInViewport({ timeout: 15_000 });
    await expect(jumpButton(page)).toHaveCount(0);
    await owner.dispose();
  });

  test('a message arriving while reading history waits behind the button', async ({ as }) => {
    const ch = channelId();
    const word = `platypus${stamp()}`;
    const old = seedMessage({ channel: ch, author: idOf('owner'), content: `an old ${word}`, daysAgo: 9 });
    for (let d = 8; d >= 2; d--) seedMessage({ channel: ch, author: idOf('owner'), content: `between ${d} ${stamp()}`, daysAgo: d });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${ch}?message=${old}`);
    const hit = page.getByTestId('message').filter({ hasText: word }).first();
    await expect(found(page, word)).toBeVisible({ timeout: 15_000 });
    await expect(jumpButton(page)).toBeVisible();
    // Let the highlight's scroll finish before measuring.
    await page.waitForTimeout(500);
    const before = await hit.boundingBox();

    const pat = await apiAs('pat');
    await pat.post(`/channels/${ch}/messages`, { content: `Pat says hello ${word}` });
    await expect(jumpButton(page)).toContainText('1', { timeout: 10_000 });
    const after = await hit.boundingBox();
    expect(Math.abs((after?.y ?? 0) - (before?.y ?? 0)), 'the view did not move').toBeLessThanOrEqual(2);
    await expect(page.getByTestId('message').filter({ hasText: `Pat says hello ${word}` })).not.toBeInViewport();
    await pat.dispose();
  });

  test('a reply found by search opens its thread at that reply', async ({ as }) => {
    const ch = channelId();
    const word = `narwhal${stamp()}`;
    const root = seedMessage({ channel: ch, author: idOf('owner'), content: `root of the ${word.slice(0, 4)} talk`, daysAgo: 20 });
    for (let i = 0; i < 25; i++) seedMessage({ channel: ch, author: idOf('pat'), content: `reply ${i}`, daysAgo: 20, hour: 13, replyTo: root });
    seedMessage({ channel: ch, author: idOf('pat'), content: `the reply about ${word}`, daysAgo: 20, hour: 12, replyTo: root });
    for (let i = 0; i < 10; i++) seedMessage({ channel: ch, author: idOf('pat'), content: `late reply ${i}`, daysAgo: 19, replyTo: root });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto('/calls');
    await pickHit(page, word, word);

    const thread = threadPanel(page);
    await expect(thread).toBeVisible({ timeout: 15_000 });
    const reply = found(thread, `the reply about ${word}`);
    await expect(reply).toBeVisible();
    await expect(reply).toBeInViewport();
    // The root, in the conversation beside it, is highlighted too.
    const rootInConversation = page.locator('[data-found="true"]:not(aside *)').filter({ hasText: 'root of the' });
    await expect(rootInConversation.first()).toBeVisible();
  });

  test('a found reply on a phone, dark', async ({ as }) => {
    const ch = channelId();
    const word = `axolotl${stamp()}`;
    const root = seedMessage({ channel: ch, author: idOf('owner'), content: 'a root on a phone', daysAgo: 15 });
    for (let i = 0; i < 20; i++) seedMessage({ channel: ch, author: idOf('pat'), content: `chatter ${i}`, daysAgo: 15, hour: 13, replyTo: root });
    const reply = seedMessage({ channel: ch, author: idOf('pat'), content: `found on a phone ${word}`, daysAgo: 15, hour: 12, replyTo: root });

    const olivia = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
    const page = olivia.page;
    await page.goto(`/chat/${ch}?message=${reply}`);
    const thread = threadPanel(page);
    await expect(thread).toBeVisible({ timeout: 15_000 });
    const hit = found(thread, word);
    await expect(hit).toBeInViewport();

    // The highlight shows against the dark background.
    const colours = await hit.evaluate((el) => {
      const page = getComputedStyle(document.body).backgroundColor;
      let bg = 'rgba(0, 0, 0, 0)';
      for (let n: Element | null = el; n && (bg === 'rgba(0, 0, 0, 0)' || bg === 'transparent'); n = n.parentElement) {
        bg = getComputedStyle(n).backgroundColor;
      }
      return { page, bg, rule: getComputedStyle(el).borderLeftWidth };
    });
    expect(colours.bg, 'the highlight has a tint of its own').not.toBe(colours.page);
    expect(parseFloat(colours.rule), 'a left rule marks it').toBeGreaterThan(0);
    expect(await noSideways(page), 'nothing scrolls sideways').toBe(true);
    await page.screenshot({ path: `${SHOTS}/found-reply-phone-dark.png` });
  });

  test('a link to a deleted message opens the conversation and says so', async ({ as }) => {
    const ch = channelId();
    const owner = await apiAs('owner');
    const gone = await owner.post(`/channels/${ch}/messages`, { content: `soon gone ${stamp()}` });
    await owner.del(`/messages/${gone.id}`);
    const newest = `still here ${stamp()}`;
    await owner.post(`/channels/${ch}/messages`, { content: newest });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${ch}?message=${gone.id}`);
    await expect(page.getByText('That message is no longer there.', { exact: true })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('message').filter({ hasText: newest })).toBeInViewport();
    forgive(olivia, /status of 404/);
    await owner.dispose();
  });
});

test.describe('the search page', () => {
  test('the search page narrows by channel, person and date, and keeps them in the address', async ({ as }) => {
    const ch = channelId();
    const word = `kakapo${stamp()}`;
    const owner = await apiAs('owner');
    const second = await owner.post('/channels', { type: 'group', name: `search-second-${stamp()}` });
    await owner.post(`/channels/${second.id}/members`, { userId: idOf('pat') });
    for (const [channel, author, daysAgo] of [
      [ch, 'owner', 1],
      [ch, 'pat', 1],
      [ch, 'pat', 3],
      [second.id, 'owner', 1],
      [second.id, 'pat', 1],
      [second.id, 'pat', 5],
    ] as const) {
      seedMessage({ channel, author: idOf(author), content: `${word} from ${author} ${daysAgo} days ago`, daysAgo });
    }

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto('/chat');
    await searchBox(page).fill(word);
    await page.getByRole('option', { name: `See all messages for “${word}”` }).click();
    await expect(page).toHaveURL(new RegExp(`/search\\?.*q=${word}`));
    await expect(results(page)).toHaveCount(6);

    await choose(page, page, 'Channel', second.name);
    await expect(results(page)).toHaveCount(3);
    await expect(page).toHaveURL(new RegExp(`channel=${second.id}`));

    await choose(page, page, 'Person', new RegExp(PEOPLE.pat.name));
    await expect(results(page)).toHaveCount(2);
    await expect(page).toHaveURL(new RegExp(`person=${idOf('pat')}`));

    await page.getByLabel('From', { exact: true }).fill(localDay(-2));
    await page.getByLabel('To', { exact: true }).fill(localDay(0));
    await expect(results(page)).toHaveCount(1);
    await expect(page).toHaveURL(new RegExp(`from=${localDay(-2)}`));
    await expect(page).toHaveURL(new RegExp(`to=${localDay(0)}`));

    await page.reload();
    await expect(results(page)).toHaveCount(1);
    await expect(page.getByRole('combobox', { name: 'Channel' })).toContainText(second.name);
    await expect(page.getByRole('combobox', { name: 'Person' })).toContainText(PEOPLE.pat.name);

    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(results(page)).toHaveCount(6);
    await expect(page).not.toHaveURL(/channel=|person=|from=|to=/);
    await owner.dispose();
  });

  test('the search page pages through results', async ({ as }) => {
    const ch = channelId();
    const word = `pangolin${stamp()}`;
    sql(`
      INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
      SELECT org_id, id, '${idOf('owner')}', '${word} number ' || i, NOW() - (i || ' minutes')::interval
      FROM channels, generate_series(1, 30) AS i WHERE id = '${ch}'`);

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/search?q=${word}`);
    await expect(results(page)).toHaveCount(25);
    await page.getByRole('button', { name: 'Show more results' }).click();
    await expect(results(page)).toHaveCount(30);
    await expect(page.getByRole('button', { name: 'Show more results' })).toHaveCount(0);
  });

  test('a failed search says so and can be tried again', async ({ as }) => {
    const ch = channelId();
    const word = `tuatara${stamp()}`;
    seedMessage({ channel: ch, author: idOf('owner'), content: `a ${word} to find`, daysAgo: 0, hour: 0 });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.route('**/api/search/messages**', (route) => route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"search failed"}' }));
    await page.goto('/chat');

    await searchBox(page).fill(word);
    await expect(page.getByText('Search is not working right now.')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();

    await page.goto(`/search?q=${word}`);
    await expect(page.getByText('Search is not working right now.')).toBeVisible({ timeout: 10_000 });
    await page.unroute('**/api/search/messages**');
    await page.getByRole('button', { name: 'Try again' }).click();
    await expect(results(page).filter({ hasText: word })).toHaveCount(1);
    await expect(page.getByText('Search is not working right now.')).toHaveCount(0);
    forgive(olivia, /status of 500/);
  });

  test('the search page on a phone, dark', async ({ as }) => {
    const ch = channelId();
    const word = `quoll${stamp()}`;
    for (let i = 0; i < 4; i++) {
      seedMessage({ channel: ch, author: idOf('pat'), content: `a long line about the ${word} that has to wrap on a narrow screen ${i}`, daysAgo: i });
    }

    const olivia = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
    const page = olivia.page;
    await page.goto(`/search?q=${word}&channel=${ch}&person=${idOf('pat')}`);
    await expect(results(page)).toHaveCount(4);

    const filters = page.getByRole('button', { name: /^Filters/ });
    await expect(filters).toBeVisible();
    await expect(filters).toContainText('2');
    // Folded away on a phone until asked for.
    await expect(page.getByRole('combobox', { name: 'Channel' })).toBeHidden();

    // The highlighted words are readable.
    const mark = results(page).first().locator('mark').first();
    await expect(mark).toBeVisible();
    const contrast = await mark.evaluate((el) => {
      const s = getComputedStyle(el);
      return { color: s.color, bg: s.backgroundColor };
    });
    expect(contrast.color).not.toBe(contrast.bg);
    expect(await noSideways(page), 'the list fits 375 pixels').toBe(true);
    await page.screenshot({ path: `${SHOTS}/search-page-phone-dark.png` });

    await filters.click();
    const sheet = page.getByRole('dialog');
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole('combobox', { name: 'Channel' })).toBeVisible();
    await expect(sheet.getByRole('combobox', { name: 'Person' })).toBeVisible();
    await expect(sheet.getByLabel('From', { exact: true })).toBeVisible();
    await expect(sheet.getByLabel('To', { exact: true })).toBeVisible();
    expect(await noSideways(page), 'the sheet fits 375 pixels').toBe(true);
    await page.screenshot({ path: `${SHOTS}/search-filters-sheet-phone-dark.png` });
  });
});
