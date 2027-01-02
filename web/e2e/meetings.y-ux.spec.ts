import type { Page } from '@playwright/test';
import { expect, openTasks, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { expectSection } from './support/settings';

// A pass over the app as somebody running it from a laptop and from a phone.

/** A task's status as the server has it. */
async function statusOf(id: string) {
  const alice = await apiAs('alice');
  const task = await alice.get(`/tasks/${id}`);
  await alice.dispose();
  return task.status as string;
}

/** The card for a title on whichever board is on screen. */
const card = (page: Page, title: string) =>
  page.locator('[aria-roledescription="draggable"]').filter({ hasText: title, visible: true }).first();

/** A phone's row for a title: a phone swipes and holds rows rather than dragging them. */
const phoneRow = (page: Page, title: string) => page.getByTestId('phone-row').filter({ hasText: title, visible: true }).first();

test.describe('dragging a task to another column changes its status', () => {
  const stamp = Date.now();
  const made: string[] = [];
  const make = async (title: string) => {
    const alice = await apiAs('alice');
    const id = (await alice.post('/tasks', { title, assigneeId: idOf('alice'), status: 'todo' })).id as string;
    await alice.dispose();
    made.push(id);
    return id;
  };

  test.afterAll(async () => {
    const owner = await apiAs('owner');
    for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
    await owner.dispose();
  });

  test('with a mouse, from To do to In review, and a click still opens the task', async ({ as }) => {
    const title = `Dragged by mouse ${stamp}`;
    const id = await make(title);
    const { page } = await as('alice');
    await openTasks(page, '?tab=board');

    const from = await card(page, title).boundingBox();
    const to = await page.getByRole('region', { name: 'In review' }).boundingBox();
    if (!from || !to) throw new Error('board not drawn');
    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/api/tasks/${id}`));
    await page.mouse.move(from.x + 40, from.y + 20);
    await page.mouse.down();
    await page.mouse.move(from.x + 60, from.y + 30, { steps: 4 });
    // While it is held, the column under it says so.
    await page.mouse.move(to.x + to.width / 2, to.y + 120, { steps: 12 });
    await expect(page.getByRole('region', { name: 'In review' })).toHaveAttribute('data-drop-over', '');
    await page.mouse.up();

    expect((await saved).ok()).toBe(true);
    await expect(page.getByRole('region', { name: 'In review' }).getByText(title)).toBeVisible();
    expect(await statusOf(id)).toBe('in_review');

    // Picking a card up needs a few pixels of travel, so a plain click is a click.
    await page.getByRole('link', { name: new RegExp(title) }).filter({ visible: true }).click();
    await expect(page).toHaveURL(new RegExp(`/tasks/${id}$`));
  });

  test('with the keyboard, a column per arrow press', async ({ as }) => {
    const title = `Dragged by keyboard ${stamp}`;
    const id = await make(title);
    const { page } = await as('alice');
    await openTasks(page, '?tab=board');

    await card(page, title).focus();
    // M picks a card up; Space and Enter are the card's own (a quick look, and open).
    await page.keyboard.press('m');
    // What a screen reader hears, from here on.
    await expect(page.locator('[id^="DndLiveRegion"]')).toContainText(title);
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('region', { name: 'In progress' })).toHaveAttribute('data-drop-over', '');
    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/api/tasks/${id}`));
    await page.keyboard.press('Space');
    expect((await saved).ok()).toBe(true);
    expect(await statusOf(id)).toBe('in_progress');
  });

  test('on a phone, held down it opens the menu, which moves it; swiped right it is done', async ({ as }) => {
    const title = `Held on a phone ${stamp}`;
    const id = await make(title);
    const swiped = `Swiped on a phone ${stamp}`;
    const swipedId = await make(swiped);
    const { page } = await as('alice', { phone: 'android' });
    await openTasks(page, '?tab=board');
    await expect(page.getByTestId('phone-hint')).toHaveText('Swipe right to mark done · press and hold to change status or select several');

    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', x = 0, y = 0) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x, y, id: 1 }] });

    // Held still: its menu, and the page it links to does not open.
    await phoneRow(page, title).scrollIntoViewIfNeeded();
    const from = await phoneRow(page, title).boundingBox();
    if (!from) throw new Error('row not drawn');
    await touch('touchStart', from.x + 40, from.y + 20);
    await page.waitForTimeout(800);
    await touch('touchEnd');
    const blocked = page.getByRole('menuitem', { name: 'Mark Blocked' });
    await expect(blocked).toBeVisible();
    await expect(page).toHaveURL(/\/tasks(\?|$)/);
    await blocked.click();
    // Blocked asks what it is blocked on before it moves.
    const dialog = page.getByRole('dialog', { name: 'Mark blocked' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Blocked on', { exact: true }).fill('Waiting for the vendor');
    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/api/tasks/${id}`));
    await dialog.getByRole('button', { name: 'Mark blocked' }).click();
    expect((await saved).ok()).toBe(true);
    await expect(page.getByText('Moved to Blocked.', { exact: true })).toBeVisible();
    expect(await statusOf(id)).toBe('blocked');

    // Swiped right, past a third of the row: done.
    await phoneRow(page, swiped).scrollIntoViewIfNeeded();
    const row = await phoneRow(page, swiped).boundingBox();
    if (!row) throw new Error('row not drawn');
    const y = row.y + 20;
    await touch('touchStart', row.x + 20, y);
    for (let i = 1; i <= 10; i++) await touch('touchMove', row.x + 20 + i * 24, y + 1);
    const done = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/api/tasks/${swipedId}`));
    await touch('touchEnd');
    expect((await done).ok()).toBe(true);
    await expect(page.getByText('Moved to Done.', { exact: true })).toBeVisible();
    expect(await statusOf(swipedId)).toBe('done');
    await expect(page).toHaveURL(/\/tasks(\?|$)/);
  });

  test('on a phone, held down it picks several, which the bar moves together', async ({ as }) => {
    const first = `Picked first ${stamp}`;
    const second = `Picked second ${stamp}`;
    const firstId = await make(first);
    const secondId = await make(second);
    const { page } = await as('alice', { phone: 'android' });
    await openTasks(page, '?tab=board');
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchEnd', x = 0, y = 0) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x, y, id: 1 }] });

    await phoneRow(page, first).scrollIntoViewIfNeeded();
    const from = await phoneRow(page, first).boundingBox();
    if (!from) throw new Error('row not drawn');
    await touch('touchStart', from.x + 40, from.y + 20);
    await page.waitForTimeout(800);
    await touch('touchEnd');
    await page.getByRole('menuitem', { name: 'Select several' }).click();
    const bar = page.getByTestId('bulk-bar');
    await expect(bar).toContainText('1 selected');
    // While picking, a tap picks a row rather than opening it, and its box says so.
    await phoneRow(page, second).getByText(second).tap();
    await expect(bar).toContainText('2 selected');
    await expect(page).toHaveURL(/\/tasks(\?|$)/);
    await expect(phoneRow(page, second).getByRole('checkbox', { name: new RegExp(second) })).toBeChecked();
    // No new-task button under the bar.
    await expect(page.getByRole('button', { name: 'New task' })).toHaveCount(0);

    await bar.getByRole('button', { name: /^Status/ }).tap();
    await page.getByRole('menuitem', { name: 'In review' }).tap();
    await expect(page.getByText('Moved to In review: 2 tasks.', { exact: true })).toBeVisible();
    await expect(bar).toHaveCount(0);
    expect(await statusOf(firstId)).toBe('in_review');
    expect(await statusOf(secondId)).toBe('in_review');
    await expect(page.getByRole('button', { name: 'New task' })).toBeVisible();
  });
});

test.describe('the organization on a phone', () => {
  test('every team action is on screen, the chosen tab is in view, and deleting asks first', async ({ as }) => {
    const owner = await apiAs('owner');
    const name = `Tiny team ${Date.now()}`;
    await owner.post('/teams', { name });
    await owner.dispose();

    const { page } = await as('owner', { phone: 'android' });
    await page.goto('/organization?tab=teams');
    // On a phone the chosen section fills the screen, its title on top and a way back to the list.
    await expectSection(page, 'Teams');
    await expect(page.getByRole('heading', { level: 1, name: 'Teams' })).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole('link', { name: 'All settings' })).toBeVisible();
    // Nothing on the page reaches past the screen's edge.
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
    const row = page.locator('div.rounded-lg', { has: page.getByText(name, { exact: true }) }).last();
    await row.scrollIntoViewIfNeeded();
    for (const label of ['Add member', 'Members']) {
      await expect(row.getByRole('button', { name: label, exact: true })).toBeInViewport({ ratio: 1 });
    }

    await row.getByRole('button', { name: `Delete the team ${name}` }).click();
    await expect(page.getByRole('dialog', { name: `Delete ${name}?` })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByText(name, { exact: true })).toBeVisible();

    await row.getByRole('button', { name: `Delete the team ${name}` }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete team' }).click();
    await expect(page.getByText(name, { exact: true })).toHaveCount(0);
  });

  test('the calendar names the time zone in words', async ({ as }) => {
    const { page } = await as('alice');
    await page.goto('/calendar');
    await expect(page.getByText(/^Times in .+ \(GMT[+-]?[\d:]*\)$|^Times in GMT/)).toBeVisible();
    await expect(page.getByText(/Times in \w+\/\w+/)).toHaveCount(0);
  });

  test('search is a tap away in the header', async ({ as }) => {
    const { page } = await as('alice', { phone: 'iphone' });
    await page.goto('/chat');
    await page.getByRole('button', { name: 'Search people, groups, messages, files and tasks' }).click();
    await expect(page.getByRole('combobox', { name: 'Search people, groups, messages, files and tasks' })).toBeFocused();
    await page.getByRole('button', { name: 'Close search' }).click();
    await expect(page.getByRole('combobox', { name: 'Search people, groups, messages, files and tasks' })).toBeHidden();
  });
});
