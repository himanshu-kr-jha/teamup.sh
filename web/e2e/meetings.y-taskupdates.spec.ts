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
  status: `Release notes ${stamp}`,
};
const ids: Record<string, string> = {};
const SHOTS = 'test-results/task-updates';

const card = (page: Page, title: string) => page.getByTestId('task-card').filter({ hasText: title, visible: true });
const chip = (page: Page) => page.getByTestId('updated-chip');
const badge = (page: Page) => page.getByRole('navigation', { name: 'Main' }).getByTestId('tasks-unread-badge');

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
  ids.status = (await owner.post('/tasks', { title: T.status, assigneeId: idOf('alice') })).id;
  await owner.dispose();
});

test.afterAll(async () => {
  const owner = await apiAs('owner');
  for (const id of [ids.done, ids.inProject, ids.status]) if (id) await owner.del(`/tasks/${id}`).catch(() => {});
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
    const owner = await apiAs('owner');
    await owner.patch(`/tasks/${ids.status}`, { status: 'in_review' });
    await owner.dispose();

    const alice = await as('alice');
    const page = alice.page;
    await page.goto('/tasks?view=all&updated=1');
    const news = card(page, T.status).getByTestId('task-news');
    // What shows, then what a screen reader also hears.
    await expect(news).toHaveText(/^Status: In Review/);

    const marked = readOf(page, ids.status);
    await card(page, T.status).getByRole('link', { name: T.status }).click();
    await expect(page.getByRole('heading', { name: T.status })).toBeVisible();
    await marked;
    // The status is lit for a moment, and said to be changed.
    const status = page.getByTestId('prop-status');
    await expect(status).toHaveAttribute('data-changed', '');
    await expect(status).toContainText('changed since you last looked');
    // News of changes opens on All, with the line right above the change.
    await expect(page.getByRole('tab', { name: /^All/ })).toHaveAttribute('aria-selected', 'true');
    const line = page.getByTestId('task-comments').getByRole('separator', { name: 'New since you last looked' });
    await expect(line).toBeVisible();
    await expect(line.locator('xpath=following-sibling::li[1]')).toContainText('changed status');
    await page.screenshot({ path: `${SHOTS}/detail-changed-field.png` });
    expect(alice.problems).toEqual([]);
  });
});

test.describe('on a phone and in dark mode', () => {
  test('the button, the label and the column marks fit a 360 pixel phone, light and dark', async ({ as }) => {
    const owner = await apiAs('owner');
    await owner.post(`/tasks/${ids.inProject}/comments`, { content: `Phone check ${stamp}` });
    await owner.dispose();

    for (const theme of ['light', 'dark'] as const) {
      const alice = await as('alice', { width: 360, height: 760, theme });
      const page = alice.page;
      await page.goto('/tasks?view=all');
      await expect(chip(page)).toHaveText('1 updated');
      await expect(page.getByTestId('pill-news')).toHaveCount(1);
      // Nothing wider than the screen.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      await page.screenshot({ path: `${SHOTS}/phone-${theme}.png` });
      await chip(page).click();
      await expect(card(page, T.inProject).getByTestId('task-news')).toHaveText(/^Olivia commented/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      await page.screenshot({ path: `${SHOTS}/phone-updated-${theme}.png` });
      expect(alice.problems).toEqual([]);
    }

    const alice = await as('alice', { theme: 'dark' });
    await alice.page.goto('/tasks?view=all');
    await expect(card(alice.page, T.inProject).getByTestId('task-news')).toBeVisible();
    await alice.page.screenshot({ path: `${SHOTS}/board-dark.png` });
  });
});
