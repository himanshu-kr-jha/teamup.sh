import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Reported by the owner (30 December 2026): Tasks shows a number when there is
// news on a task, but inside Tasks it is hard to find which task it was. The
// task was often not on the board at all: under another project filter, in
// Done, past Show more. Now each card says what happened (B), "N updated"
// shows only those tasks (A), the board says when the view hides some (C), and
// the task draws a line above what is new (D).
//
// Other specs share the seeded organization, so Alice's news is read away
// first and everything here is found by this run's own stamped titles.

const stamp = Date.now();
const letters = (n: number) =>
  String(n)
    .split('')
    .map((d) => 'ABCDEFGHIJ'[Number(d)])
    .join('');
const KEY = `U${letters(stamp % 1_000_000)}`;
const T = {
  done: `Quarterly numbers ${stamp}`,
  inProject: `Project work ${stamp}`,
};
const ids: Record<string, string> = {};
const SHOTS = 'test-results/task-updates';

const card = (page: Page, title: string) => page.getByTestId('task-card').filter({ hasText: title, visible: true });
const chip = (page: Page) => page.getByTestId('updated-chip');
const badge = (page: Page) => page.getByRole('navigation', { name: 'Main' }).getByTestId('tasks-unread-badge');

/**
 * What is wrong with the views and the toolbar above the board, in words: an
 * empty list when nothing overlaps, nothing is cut off and the search box is
 * wide enough to read and type in.
 */
function toolbarProblems(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const problems: string[] = [];
    const name = (el: Element) => el.getAttribute('aria-label') || el.getAttribute('data-testid') || el.textContent?.trim() || el.tagName;
    const row = document.querySelector('[data-testid="board-toolbar"]')!;
    const box = row.getBoundingClientRect();
    const items = Array.from(row.children).filter((el) => el.getBoundingClientRect().width > 0);
    items.forEach((el, i) => {
      const r = el.getBoundingClientRect();
      if (r.left < box.left - 0.5 || r.right > box.right + 0.5) problems.push(`${name(el)} sticks out of the row`);
      const next = items[i + 1]?.getBoundingClientRect();
      if (next && next.left < r.right - 0.5) problems.push(`${name(el)} overlaps ${name(items[i + 1])}`);
      for (const b of [el, ...Array.from(el.querySelectorAll('button'))]) {
        if (b.tagName === 'BUTTON' && b.scrollWidth > b.clientWidth + 1) problems.push(`${name(b)} has its text cut off`);
      }
    });
    // A phone keeps the box folded behind its header's search button until tapped.
    const search = row.querySelector<HTMLInputElement>('input[aria-label="Search tasks"]')!;
    if (search.getClientRects().length > 0) {
      const style = getComputedStyle(search);
      const room = search.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
      const ctx = document.createElement('canvas').getContext('2d')!;
      ctx.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
      if (room < 64) problems.push(`the search box has only ${room}px to type in`);
      if (ctx.measureText(search.placeholder).width > room + 1) problems.push(`the search box cuts its placeholder "${search.placeholder}"`);
    }
    // The views: the strip starts on a whole tab, not a piece of one ("verdue").
    // Its own couple of pixels of padding scroll with it, so a tab may end inside those.
    const strip = document.querySelector('[role="tablist"][aria-label="Views"]')!;
    const edge = strip.getBoundingClientRect().left + strip.clientLeft + parseFloat(getComputedStyle(strip).paddingLeft);
    for (const tab of Array.from(strip.children)) {
      const r = tab.getBoundingClientRect();
      if (r.left < edge - 1 && r.right > edge + 1) problems.push(`${name(tab)} is cut at the left edge`);
    }
    return problems;
  });
}

/** The page telling the server the task has been read, once it has finished. */
function readOf(page: Page, taskId: string) {
  return page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/notifications/tasks/${taskId}/read`) && r.ok());
}

test.beforeAll(async () => {
  const owner = await apiAs('owner');
  const project = await owner.post('/projects', { name: `Updates ${stamp}`, key: KEY });
  ids.project = project.id;
  ids.done = (await owner.post('/tasks', { title: T.done, assigneeId: idOf('alice'), status: 'done' })).id;
  ids.inProject = (await owner.post('/tasks', { title: T.inProject, assigneeId: idOf('alice'), projectId: project.id })).id;
  await owner.dispose();
});

test.afterAll(async () => {
  const owner = await apiAs('owner');
  for (const id of Object.values(ids).filter((v) => v !== ids.project)) if (id) await owner.del(`/tasks/${id}`).catch(() => {});
  await owner.dispose();
});

test.beforeEach(async () => {
  // Whatever Alice was told before, here or by other specs, is read.
  const alice = await apiAs('alice');
  await alice.patch('/notifications/read-all', {});
  await alice.dispose();
});

test.describe('finding the task the number on Tasks is about', () => {
  test('a comment on a task the view hides is found, named, and marked new inside it', async ({ as }) => {
    const alice = await as('alice');
    const page = alice.page;
    await page.goto(`/tasks?view=all&projects=${KEY}`);
    await expect(card(page, T.inProject)).toBeVisible();
    await expect(chip(page), 'no news, no button').toHaveCount(0);

    const owner = await apiAs('owner');
    await owner.post(`/tasks/${ids.done}/comments`, { content: 'Can you add the December figures?' });

    // The number says there is news, and the board in front of Alice does not show it.
    await expect(badge(page)).toHaveText('1', { timeout: 10_000 });
    await expect(card(page, T.done)).toHaveCount(0);
    // C: it says so, quietly, with the way to it.
    const hint = page.getByTestId('hidden-news');
    await expect(hint).toHaveText(/1 updated task isn’t in this view -\s*Show it/);
    await expect(chip(page)).toHaveText('1 updated');
    await expect(chip(page)).toHaveAttribute('aria-pressed', 'false');
    await page.screenshot({ path: `${SHOTS}/hidden-hint.png` });

    // A: Show it lists only the updated tasks, whatever the project filter.
    await hint.getByRole('button', { name: 'Show it' }).click();
    await expect(page).toHaveURL(/[?&]updated=1/);
    await expect(chip(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('updated-notice')).toContainText('Only tasks with news for you');
    await expect(card(page, T.done)).toBeVisible();
    await expect(card(page, T.inProject), 'only the news').toHaveCount(0);
    await expect(hint).toHaveCount(0);
    // B: the card says what happened, in words a screen reader hears whole.
    const news = card(page, T.done).getByTestId('task-news');
    await expect(news).toHaveText(/^Olivia commented/);
    await expect(news).toHaveAttribute('title', 'Updated since you last opened it: Olivia Owner commented');
    await expect(page.getByRole('region', { name: 'Done' }).getByTestId('column-updated')).toHaveText('1 updated');
    await page.screenshot({ path: `${SHOTS}/updated-on.png` });

    // Turned off with the same button, back to the project filter.
    await chip(page).click();
    await expect(page).not.toHaveURL(/updated=1/);
    await expect(card(page, T.inProject)).toBeVisible();

    // On the whole board the task leads Done, however old, and the column says so.
    await page.goto('/tasks?view=all');
    const doneColumn = page.getByRole('region', { name: 'Done' });
    await expect(doneColumn.getByTestId('task-card').first()).toContainText(T.done);
    await expect(doneColumn.getByTestId('column-updated')).toHaveText('1 updated');
    await expect(page.getByTestId('hidden-news')).toHaveCount(0);
    await page.screenshot({ path: `${SHOTS}/board-labels.png` });

    // And in the list, on its row.
    await page.getByRole('radio', { name: 'list' }).click();
    const row = page.getByTestId('task-row').filter({ hasText: T.done });
    await expect(row.getByTestId('task-news')).toHaveText(/^Olivia commented/);
    await row.scrollIntoViewIfNeeded();
    await page.screenshot({ path: `${SHOTS}/list-labels.png` });
    await page.getByRole('radio', { name: 'board' }).click();

    // A second comment counts up.
    await owner.post(`/tasks/${ids.done}/comments`, { content: 'And the totals, please.' });
    await expect(card(page, T.done).getByTestId('task-news')).toHaveText(/^2 new · Olivia commented/, { timeout: 10_000 });
    await owner.dispose();

    // The number on Tasks opens the updated tasks straight away.
    await page.goto('/chat');
    await badge(page).click();
    await expect(page).toHaveURL(/\/tasks\?(.*&)?updated=1/);
    await expect(card(page, T.done)).toBeVisible();

    // D: inside the task, a line above what came since Alice last looked.
    const marked = readOf(page, ids.done);
    await card(page, T.done).getByRole('link', { name: T.done }).click();
    await expect(page.getByRole('heading', { name: T.done })).toBeVisible();
    await marked;
    const line = page.getByTestId('task-comments').getByRole('separator', { name: 'New since you last looked' });
    await expect(line).toBeVisible();
    // Above the first of the two new comments.
    const items = page.getByTestId('task-comments').getByRole('tabpanel').locator(':scope ul > li');
    await expect(items.nth(0)).toHaveAttribute('data-testid', 'new-since');
    await expect(items.nth(1)).toContainText('December figures');
    await page.screenshot({ path: `${SHOTS}/detail-divider.png` });

    // It stays for this visit, even once read, and is gone the next.
    await page.waitForTimeout(500);
    await expect(line).toBeVisible();
    await page.reload();
    await expect(page.getByRole('heading', { name: T.done })).toBeVisible();
    await expect(page.getByTestId('task-comment').first()).toBeVisible();
    await expect(line).toHaveCount(0);

    // Read, the board is quiet again.
    await page.goto('/tasks?view=all');
    await expect(card(page, T.done)).toBeVisible();
    await expect(card(page, T.done).getByTestId('task-news')).toHaveCount(0);
    await expect(chip(page)).toHaveCount(0);
    await expect(badge(page)).toHaveCount(0);
    expect(alice.problems).toEqual([]);
  });

  test('a change of status is named on the card and lit up on the task', async ({ as }) => {
    // A task of its own each run: one shared between repeats was already In
    // Review the second time, so the change changed nothing and said nothing.
    const title = `Release notes ${Date.now()}`;
    const owner = await apiAs('owner');
    const task = await owner.post('/tasks', { title, assigneeId: idOf('alice') });
    ids[`status-${task.id}`] = task.id;
    // Being given it is news too; read, so what is left is the change.
    const reader = await apiAs('alice');
    await reader.patch('/notifications/read-all', {});
    await reader.dispose();
    await owner.patch(`/tasks/${task.id}`, { status: 'in_review' });
    await owner.dispose();

    const alice = await as('alice');
    const page = alice.page;
    await page.goto('/tasks?view=all&updated=1');
    const news = card(page, title).getByTestId('task-news');
    // What shows, then what a screen reader also hears.
    await expect(news).toHaveText(/^Status: In review/);

    const marked = readOf(page, task.id);
    await card(page, title).getByRole('link', { name: title }).click();
    await expect(page.getByRole('heading', { name: title })).toBeVisible();
    await marked;
    // The status is lit for a moment, and said to be changed.
    const status = page.getByTestId('prop-status');
    await expect(status).toHaveAttribute('data-changed', '');
    await expect(status).toContainText('changed since you last looked');
    // News of changes opens on All, with the line right above the change.
    await expect(page.getByRole('tab', { name: /^All/ })).toHaveAttribute('aria-selected', 'true');
    const line = page.getByTestId('task-comments').getByRole('separator', { name: 'New since you last looked' });
    await expect(line).toBeVisible();
    // Right above the change, or above the task being made a moment before
    // it, which is near enough to the news to count as part of it.
    const next = line.locator('xpath=following-sibling::li[1]');
    await expect(next).toContainText(/changed status|created it/);
    await expect(line.locator('xpath=following-sibling::li[position() <= 2]').filter({ hasText: 'changed status' })).toHaveCount(1);
    await page.screenshot({ path: `${SHOTS}/detail-changed-field.png` });
    expect(alice.problems).toEqual([]);
  });
});

test.describe('on the scrum table', () => {
  test('"N updated" shows only the tasks with news there too, and the table is not saved or rearranged meanwhile', async ({ as }) => {
    // Mia leads Alice: a task Mia gave her, which Alice then comments on.
    const title = `Scrum news ${Date.now()}`;
    const quiet = `Scrum quiet ${Date.now()}`;
    const mia = await apiAs('mia');
    const task = await mia.post('/tasks', { title, assigneeId: idOf('alice') });
    const other = await mia.post('/tasks', { title: quiet, assigneeId: idOf('alice') });
    ids[`scrum-${task.id}`] = task.id;
    ids[`scrum-${other.id}`] = other.id;
    await mia.patch('/notifications/read-all', {});
    const alice = await apiAs('alice');
    await alice.post(`/tasks/${task.id}/comments`, { content: 'Started on it.' });
    await alice.dispose();
    await mia.dispose();

    const { page, problems } = await as('mia');
    await page.goto('/tasks/reports?tab=scrum');
    const table = page.getByTestId('scrum-table');
    await expect(table.getByRole('link', { name: quiet })).toBeVisible();
    await expect(table.getByRole('link', { name: title })).toBeVisible();
    await expect(chip(page)).toHaveText('1 updated');
    await expect(chip(page)).toHaveAttribute('aria-pressed', 'false');

    await chip(page).click();
    await expect(page).toHaveURL(/[?&]updated=1/);
    await expect(chip(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('updated-notice')).toContainText('Only tasks with news for you');
    await expect(table.getByRole('link', { name: title })).toBeVisible();
    await expect(table.getByTestId('task-news')).toHaveText(/^Alice commented/);
    await expect(table.getByRole('link', { name: quiet }), 'only the news').toHaveCount(0);
    // The table is not the whole team now: no saving it, no moving it.
    await expect(page.getByRole('button', { name: 'Complete scrum' })).toBeDisabled();
    await expect(table.getByRole('columnheader', { name: 'Move' })).toHaveCount(0);
    await page.screenshot({ path: `${SHOTS}/scrum-updated.png` });

    // Read, the table says so and the way back is there.
    await page.goto(`/tasks/${task.id}`);
    await expect(page.getByRole('heading', { name: title })).toBeVisible();
    await page.goBack();
    await expect(page).toHaveURL(/tab=scrum.*updated=1|updated=1.*tab=scrum/);
    await expect(page.getByRole('status').filter({ hasText: 'You are all caught up' })).toBeVisible();
    await page.getByRole('button', { name: 'Show all tasks' }).first().click();
    await expect(page).not.toHaveURL(/updated=1/);
    await expect(table.getByRole('link', { name: quiet })).toBeVisible();
    await expect(chip(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Complete scrum' })).toBeEnabled();
    expect(problems).toEqual([]);
  });
});

test.describe('on a phone and in dark mode', () => {
  test('the button, the label and the column marks fit a 360 and a 390 pixel phone, light and dark, with nothing cut off', async ({ as }) => {
    // Ann's, not Alice's: four phones on top of the tests above ask more of
    // the server in a minute than one person may (1,200 requests), and a
    // repeated run met 429s from the fourth time round.
    const phoneTask = `Phone work ${Date.now()}`;
    const owner = await apiAs('owner');
    const made = await owner.post('/tasks', { title: phoneTask, assigneeId: idOf('ann') });
    ids[`phone-${made.id}`] = made.id;
    const ann = await apiAs('ann');
    await ann.patch('/notifications/read-all', {});
    await ann.dispose();
    await owner.post(`/tasks/${made.id}/comments`, { content: `Phone check ${stamp}` });
    await owner.dispose();

    for (const width of [360, 390]) {
      for (const theme of ['light', 'dark'] as const) {
        const phone = await as('ann', { width, height: 760, theme });
        const page = phone.page;
        await page.goto('/tasks?view=all');
        await expect(chip(page)).toHaveText('1 updated');
        await expect(page.getByTestId('section-news')).toHaveCount(1);
        await page.screenshot({ path: `${SHOTS}/phone-${width}-${theme}.png` });
        // Nothing wider than the screen, and nothing above the board on top of or cut by anything else.
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        expect(await toolbarProblems(page), `${width}px ${theme}, the button off`).toEqual([]);
        await chip(page).click();
        await expect(card(page, phoneTask).getByTestId('task-news')).toHaveText(/^Olivia commented/);
        await page.screenshot({ path: `${SHOTS}/phone-${width}-updated-${theme}.png` });
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        expect(await toolbarProblems(page), `${width}px ${theme}, the button on`).toEqual([]);
        // The search box, a tap away in the header, still takes words with the button on.
        await page.getByRole('button', { name: 'Search tasks' }).click();
        const search = page.getByRole('textbox', { name: 'Search tasks' });
        await search.fill('Phone work');
        await expect(card(page, phoneTask)).toBeVisible();
        await search.fill('');
        expect(phone.problems).toEqual([]);
      }
    }

    const desk = await as('ann', { theme: 'dark' });
    await desk.page.goto('/tasks?view=all');
    await expect(card(desk.page, phoneTask).getByTestId('task-news')).toBeVisible();
    await desk.page.screenshot({ path: `${SHOTS}/board-dark.png` });
  });
});
