import type { Locator, Page } from '@playwright/test';
import { expect, openTasks, test } from './support/fixtures';
import { apiAs } from './support/meetings';

// Task list paging (load test of 27 December 2026, ~/Documents/Ongoing_Projects/
// teamup-speedups/REPORT.md section 1). The board used to fetch every task of
// the organization on every focus and search them in the browser. It now loads
// 50 cards a column with "Show more", the server searches and filters, and the
// counts cover every task, loaded or not. The command palette and the blocked-on
// picker ask the server for what matches instead of fetching everything.
//
// Other specs share the seeded organization, so every check here narrows the
// board with this run's own word first.

// Letters only: searches below look for card numbers such as "01", which the
// digits of a timestamp would contain about one run in ten.
const stamp = String(Date.now()).replace(/\d/g, (d) => 'abcdefghij'[Number(d)]);
const word = `pangolin${stamp}`;
const MANY = 55;
const made: string[] = [];
const oldest = `${word} card 01`;

test.beforeAll(async () => {
  const owner = await apiAs('owner');
  // Oldest first, so card 01 sorts last (newest first) and is not on the first page.
  for (let i = 1; i <= MANY; i++) {
    const task = await owner.post('/tasks', { title: `${word} card ${String(i).padStart(2, '0')}`, status: 'todo' });
    made.push(task.id);
  }
  await owner.dispose();
});

test.afterAll(async () => {
  const owner = await apiAs('owner');
  for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
  await owner.dispose();
});

const column = (page: Page, name: string) => page.getByRole('region', { name });

async function headCount(region: Locator): Promise<number> {
  const head = (await region.locator(':scope > div').first().innerText()).replace(/\s+/g, ' ');
  return Number(head.match(/(\d+)\s*$/)?.[1]);
}

async function searchBoard(page: Page, text: string) {
  await openTasks(page, '?tab=board&scope=all');
  await page.getByRole('textbox', { name: 'Search tasks' }).filter({ visible: true }).fill(text);
}

test.describe('task list paging', () => {
  test('a column shows 50 cards, counts all of them, and shows more on request', async ({ as }) => {
    const { page } = await as('owner');
    await searchBoard(page, word);
    const todo = column(page, 'To Do');
    await expect(async () => expect(await headCount(todo)).toBe(MANY)).toPass({ timeout: 15_000 });
    await expect(todo.getByTestId('task-card')).toHaveCount(50);
    await expect(todo.getByTestId('task-card').filter({ hasText: oldest })).toHaveCount(0);

    const more = todo.getByRole('button', { name: 'Show 5 more in To Do' });
    await expect(more).toBeVisible();
    await more.click();
    await expect(todo.getByTestId('task-card')).toHaveCount(MANY);
    await expect(todo.getByTestId('task-card').filter({ hasText: oldest })).toBeVisible();
    await expect(todo.getByTestId('show-more')).toHaveCount(0);
  });

  test('search finds a card that is not loaded, by every word in any order', async ({ as }) => {
    const { page } = await as('owner');
    await searchBoard(page, `01 card ${word}`);
    const todo = column(page, 'To Do');
    // A word matches the title or the key, so another of this run's cards
    // whose key holds "01" (TASK-101) is rightly found too.
    await expect(async () => {
      const cards = await todo.getByTestId('task-card').allInnerTexts();
      expect(cards.filter((text) => text.includes(oldest))).toHaveLength(1);
      for (const text of cards) if (!text.includes(oldest)) expect(text).toMatch(/\b[A-Z]+-\d*01\b/);
      expect(await headCount(todo)).toBe(cards.length);
    }).toPass({ timeout: 15_000 });
  });

  test('a card moved into a column whose cards are not all loaded stays in view', async ({ as }) => {
    const { page } = await as('owner');
    await searchBoard(page, word);
    const todo = column(page, 'To Do');
    await todo.getByRole('button', { name: 'Show 5 more in To Do' }).click();
    const card = todo.getByTestId('task-card').filter({ hasText: oldest });
    await card.getByRole('button', { name: 'Task actions' }).click();
    await page.getByRole('menuitem', { name: 'Move to In Progress' }).click();
    const going = column(page, 'In Progress');
    await expect(going.getByTestId('task-card').filter({ hasText: oldest })).toBeVisible();
    await expect(async () => {
      expect(await headCount(todo)).toBe(MANY - 1);
      expect(await headCount(going)).toBe(1);
    }).toPass({ timeout: 15_000 });
    // After the refresh that follows the move it is still there.
    await page.waitForLoadState('networkidle');
    await expect(going.getByTestId('task-card').filter({ hasText: oldest })).toBeVisible();
  });

  test('the command palette finds a task the board never loaded', async ({ as }) => {
    const { page } = await as('owner');
    await openTasks(page, '?tab=board&scope=all');
    // A key pressed before the shortcut listener is mounted does nothing, so it is pressed until it opens.
    const palette = page.getByTestId('command-palette');
    await expect(async () => {
      if (!(await palette.isVisible())) await page.keyboard.press('ControlOrMeta+k');
      await expect(palette).toBeVisible({ timeout: 1_000 });
    }).toPass({ timeout: 20_000 });
    await page.keyboard.type(oldest);
    await expect(palette.getByText(oldest)).toBeVisible();
  });

  test('the blocked-on picker searches the server for the task it waits for', async ({ as }) => {
    const { page } = await as('owner');
    await searchBoard(page, `${word} card 02`);
    // The search is debounced and the board redraws when its answer arrives.
    // Card 02 is past the first page, so it is on the board only once the
    // server has answered; acting on whatever card was first before then
    // acted on one about to be replaced.
    const card = page.getByTestId('task-card').filter({ visible: true, hasText: `${word} card 02` });
    await expect(card).toHaveCount(1);
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
    await card.getByRole('button', { name: 'Task actions' }).click();
    await page.getByRole('menuitem', { name: 'Mark Blocked' }).click();
    await page.locator('#blockedTask').click();
    await page.getByRole('combobox', { name: 'Search tasks' }).last().fill(`${word} 01`);
    await expect(page.getByRole('option', { name: new RegExp(oldest) })).toBeVisible();
    await page.keyboard.press('Escape');
  });
});
