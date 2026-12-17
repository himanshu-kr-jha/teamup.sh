import type { Locator, Page } from '@playwright/test';
import { expect, openTasks, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { entriesIn, expectNoDivider, expectPlain, expectStripedAndTinted, expectYoursFirst, lookOf } from './support/mineLook';

// "My tasks first on the board" (.scratch/my-tasks-first/spec.md). The owner's
// request of 13 December 2026: the Tasks tab opens on the Board with every task
// in the organization, the person's own on top and coloured as theirs, so they
// can tell at once which are theirs. Theirs is assigned to them (or raised by
// them with nobody on it) and what they follow; a task they made for somebody
// else is not.
//
// Other specs share the seeded organization, so every check here finds cards by
// this run's own titles and reads order relative to them, never whole counts.

const stamp = Date.now();
const word = `quokka${stamp}`;
const label = `minefirst-${stamp}`;
const T = {
  // Mia's own, assigned to her, created first so the server lists it below the others.
  mine: `Mia's own ${word}`,
  // Somebody else's on Alice, which Mia follows.
  followed: `Mia follows this ${stamp}`,
  // Mia made it for Alice: not hers on All tasks.
  madeForAlice: `Mia made for Alice ${stamp}`,
  // Alice's own, also matching the search word.
  alices: `Alice's own ${word}`,
  // Sam's, outside Mia's teams.
  sams: `Sam's own ${stamp}`,
  // Moves between hers and not hers.
  handedToMia: `Owner hands to Mia ${stamp}`,
  followLater: `Mia follows later ${stamp}`,
  // Dragged by Mia.
  dragMe: `Mia drags this ${stamp}`,
  // In progress, for the phone's second pill.
  miaInProgress: `Mia in progress ${stamp}`,
};
const made: string[] = [];
const ids: Partial<Record<keyof typeof T, string>> = {};

/** Seven days from now at noon, so it is never overdue and never "no due date". */
const inAFewDays = () => {
  const d = new Date(Date.now() + 3 * 86_400_000);
  d.setHours(12, 0, 0, 0);
  return d.toISOString();
};

test.beforeAll(async () => {
  const mia = await apiAs('mia');
  const owner = await apiAs('owner');
  const alice = await apiAs('alice');
  const sam = await apiAs('sam');
  const keep = (key: keyof typeof T, task: { id: string }) => {
    ids[key] = task.id;
    made.push(task.id);
    return task;
  };
  // Mia's first, so that in the server's order (newest first) everybody else's is above them.
  keep('mine', await mia.post('/tasks', {
    title: T.mine,
    assigneeId: idOf('mia'),
    status: 'todo',
    priority: 'high',
    description: 'What Mia has to do herself, with a line of muted text.',
    dueDate: inAFewDays(),
  }));
  const followed = keep('followed', await owner.post('/tasks', { title: T.followed, assigneeId: idOf('alice'), status: 'todo' }));
  await owner.post(`/tasks/${followed.id}/watchers`, { userId: idOf('mia') });
  keep('dragMe', await mia.post('/tasks', { title: T.dragMe, assigneeId: idOf('mia'), status: 'todo' }));
  keep('miaInProgress', await mia.post('/tasks', { title: T.miaInProgress, assigneeId: idOf('mia'), status: 'in_progress' }));
  keep('madeForAlice', await mia.post('/tasks', { title: T.madeForAlice, assigneeId: idOf('alice'), status: 'todo' }));
  // Tasks take label ids, not names, so the label is made first (there is no way to delete one, and a stamped name is harmless).
  const made_label = await owner.post('/labels', { name: label });
  keep('alices', await alice.post('/tasks', { title: T.alices, assigneeId: idOf('alice'), status: 'todo', priority: 'low', labels: [made_label.id] }));
  keep('sams', await sam.post('/tasks', { title: T.sams, assigneeId: idOf('sam'), status: 'todo' }));
  keep('handedToMia', await owner.post('/tasks', { title: T.handedToMia, assigneeId: idOf('alice'), status: 'todo' }));
  keep('followLater', await owner.post('/tasks', { title: T.followLater, assigneeId: idOf('alice'), status: 'todo' }));
  await Promise.all([mia.dispose(), owner.dispose(), alice.dispose(), sam.dispose()]);
});

test.afterAll(async () => {
  const owner = await apiAs('owner');
  for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
  await owner.dispose();
});

const column = (page: Page, name: string) => page.getByRole('region', { name });
const cardIn = (scope: Locator | Page, title: string) =>
  scope.getByTestId('task-card').filter({ hasText: title }).filter({ visible: true }).first();
const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const scopeTab = (page: Page, name: 'My tasks' | 'Team tasks' | 'All tasks') => page.getByRole('tab', { name, exact: true });

/**
 * The board on All tasks, by address and, should the address not be read, by
 * the tab, so each test fails on what it is about rather than on the default
 * scope (which "the board opens on All tasks with yours on top" pins).
 */
async function openBoard(page: Page) {
  await openTasks(page, '?tab=board&scope=all');
  await scopeTab(page, 'All tasks').click();
  await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
  await expect(cardIn(page, T.alices)).toBeVisible();
}

/** The number a wide column's header shows next to its title. */
async function headCount(region: Locator): Promise<number> {
  const head = (await region.locator(':scope > div').first().innerText()).replace(/\s+/g, ' ');
  const n = head.match(/(\d+)\s*$/);
  if (!n) throw new Error(`no count in the column header "${head}"`);
  return Number(n[1]);
}

/** Every wide column's header count is the number of cards drawn in it. */
async function expectCountsMatchCards(page: Page) {
  for (const name of ['To Do', 'In Progress', 'In Review', 'Blocked', 'Done']) {
    const region = column(page, name);
    await expect(async () => {
      expect(await headCount(region), `${name}: the count is the cards shown`).toBe(await region.getByTestId('task-card').count());
    }).toPass({ timeout: 15_000 });
  }
}

async function pick(page: Page, combobox: string, option: string) {
  await page.getByRole('combobox', { name: combobox }).filter({ visible: true }).click();
  await page.getByRole('option', { name: option, exact: true }).click();
}

test.describe('my tasks first on the board', () => {
  test('the board opens on All tasks with yours on top', async ({ as }) => {
    const { page } = await as('mia');
    // Nothing remembered on this device, and no scope in the address.
    await openTasks(page, '?tab=board');
    await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('combobox', { name: 'Which of my tasks' })).toHaveCount(0);

    const todo = column(page, 'To Do');
    await expect(cardIn(todo, T.mine)).toBeVisible();
    await expect(todo.getByRole('separator').filter({ hasText: 'Everyone else' })).toHaveCount(1);
    await expect(async () => {
      expectYoursFirst(await entriesIn(todo), {
        yours: [T.mine, T.followed],
        others: [T.madeForAlice, T.alices, T.sams],
      });
    }).toPass({ timeout: 15_000 });
  });

  test('your cards say why they are yours, in words', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const todo = column(page, 'To Do');

    await expect(cardIn(todo, T.mine).getByTestId('task-mine')).toHaveText(['Assigned to you']);
    await expect(cardIn(todo, T.followed).getByTestId('task-mine')).toHaveText(['Following']);
    // The chip comes first in the card's chip row, before the priority.
    const chipBeforePriority = await cardIn(todo, T.mine).evaluate((card) => {
      const chip = card.querySelector('[data-testid="task-mine"]');
      const priority = Array.from(card.querySelectorAll('*')).find((e) => e.children.length === 0 && e.textContent?.trim() === 'high');
      return !!chip && !!priority && !!(chip.compareDocumentPosition(priority) & Node.DOCUMENT_POSITION_FOLLOWING);
    });
    expect(chipBeforePriority, '"Assigned to you" comes before the priority').toBe(true);

    // A screen reader hears it after the title.
    await expect(todo.getByRole('link', { name: new RegExp(escape(T.mine)) })).toHaveAccessibleDescription(/Assigned to you/);
    await expect(todo.getByRole('link', { name: new RegExp(escape(T.followed)) })).toHaveAccessibleDescription(/Following/);

    for (const title of [T.madeForAlice, T.alices, T.sams]) {
      await expect(cardIn(todo, title).getByTestId('task-mine'), `${title} is not Mia's`).toHaveCount(0);
    }
  });

  test('your cards are striped and tinted, and nothing shifts', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const todo = column(page, 'To Do');

    const mine = await expectStripedAndTinted(cardIn(todo, T.mine), T.mine);
    await expectStripedAndTinted(cardIn(todo, T.followed), T.followed);
    for (const title of [T.madeForAlice, T.alices, T.sams]) await expectPlain(cardIn(todo, title), title, mine);

    // Both made by Mia, so neither carries an unread dot: the titles start at the same x.
    const theirs = await lookOf(cardIn(todo, T.madeForAlice));
    expect(Math.abs(mine.titleLeft - theirs.titleLeft), 'the title of your card lines up with the title of another').toBeLessThanOrEqual(0.5);
  });

  for (const theme of ['light', 'dark'] as const) {
    test(`yours reads clearly in light and dark (${theme})`, async ({ as }) => {
      const { page } = await as('mia', { theme });
      await openBoard(page);
      const todo = column(page, 'To Do');
      await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /\bdark\b/ : /^(?!.*\bdark\b).*$/);

      for (const title of [T.mine, T.followed]) {
        const look = await expectStripedAndTinted(cardIn(todo, title), `${title} (${theme})`);
        expect(look.chipContrast.length, `${title}: has its chip`).toBeGreaterThan(0);
        for (const chip of look.chipContrast) {
          expect(chip.ratio, `${theme}: "${chip.text}" on its chip`).toBeGreaterThanOrEqual(4.5);
        }
        for (const text of look.mutedContrast) {
          expect(text.ratio, `${theme}: muted "${text.text}" on the tinted card`).toBeGreaterThanOrEqual(4.5);
        }
        expect(look.stripe!.againstCard, `${theme}: the stripe against the card`).toBeGreaterThanOrEqual(3);
        expect(look.stripe!.againstColumn, `${theme}: the stripe against the column`).toBeGreaterThanOrEqual(3);
      }
      // The description, the assignee and the due date are muted text, and each was measured.
      const mine = await lookOf(cardIn(todo, T.mine));
      expect(mine.mutedContrast.map((m) => m.text).join(' | ')).toContain('muted text');

      await page.screenshot({ path: `test-results/mine-first-${theme}.png` });
    });
  }

  test('filters narrow both groups and keep yours first', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const todo = column(page, 'To Do');

    // A word in one of hers and one of Alice's: only those, hers first.
    await page.getByRole('textbox', { name: 'Search tasks' }).filter({ visible: true }).fill(word);
    await expect(todo.getByTestId('task-card')).toHaveCount(2);
    expectYoursFirst(await entriesIn(todo), { yours: [T.mine], others: [T.alices] });
    await expectCountsMatchCards(page);

    // High priority: only hers is left, so no divider.
    await pick(page, 'Filter by priority', 'High');
    await expect(todo.getByTestId('task-card')).toHaveCount(1);
    await expect(cardIn(todo, T.mine)).toBeVisible();
    expectNoDivider(await entriesIn(todo));
    await expectCountsMatchCards(page);
    await pick(page, 'Filter by priority', 'Any priority');

    // Alice's label: only hers is left.
    await pick(page, 'Filter by label', label);
    await expect(todo.getByTestId('task-card')).toHaveCount(1);
    await expect(cardIn(todo, T.alices)).toBeVisible();
    expectNoDivider(await entriesIn(todo));
    await expectCountsMatchCards(page);
    await pick(page, 'Filter by label', 'All labels');

    // No due date: Mia's has one, so only Alice's is left.
    await pick(page, 'Filter by due date', 'No due date');
    await expect(todo.getByTestId('task-card')).toHaveCount(1);
    await expect(cardIn(todo, T.alices)).toBeVisible();
    expectNoDivider(await entriesIn(todo));
    await expectCountsMatchCards(page);
    await pick(page, 'Filter by due date', 'Any due date');

    // And back to both, hers first again.
    await expect(todo.getByTestId('task-card')).toHaveCount(2);
    expectYoursFirst(await entriesIn(todo), { yours: [T.mine], others: [T.alices] });
  });

  test('the list layout puts yours first too', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    await page.getByRole('group', { name: 'Layout' }).getByRole('button', { name: 'list' }).click();
    await expect(column(page, 'To Do')).toHaveCount(0);
    const board = page.locator('body');
    await expect(async () => {
      // One list across every status: an in-progress card of hers is above everybody's to-do.
      expectYoursFirst(await entriesIn(board), {
        yours: [T.mine, T.followed],
        others: [T.madeForAlice, T.alices, T.sams],
      });
      const entries = await entriesIn(board);
      const divider = entries.findIndex((e) => e.kind === 'divider');
      const hers = entries.findIndex((e) => e.kind === 'card' && e.text.includes(T.miaInProgress));
      expect(hers, 'her in-progress task is among hers').toBeLessThan(divider);
    }).toPass({ timeout: 15_000 });
  });

  test('Team tasks puts yours first too', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    await scopeTab(page, 'Team tasks').click();
    await expect(scopeTab(page, 'Team tasks')).toHaveAttribute('aria-selected', 'true');
    const todo = column(page, 'To Do');
    // Sam is not on Mia's teams.
    await expect(cardIn(todo, T.sams)).toHaveCount(0);
    await expect(cardIn(todo, T.followed)).toBeVisible();
    await expect(cardIn(todo, T.followed).getByTestId('task-mine')).toHaveText(['Following']);
    await expectStripedAndTinted(cardIn(todo, T.followed), T.followed);
    await expect(async () => {
      expectYoursFirst(await entriesIn(todo), { yours: [T.followed], others: [T.madeForAlice, T.alices] });
    }).toPass({ timeout: 15_000 });
  });

  test('becoming yours moves a card up, and letting go moves it back', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const todo = column(page, 'To Do');
    await expect(cardIn(todo, T.handedToMia)).toBeVisible();
    expectYoursFirst(await entriesIn(todo), { yours: [T.mine], others: [T.handedToMia, T.followLater] });

    // The owner hands it to Mia: up it comes, without her reloading.
    const owner = await apiAs('owner');
    await owner.patch(`/tasks/${ids.handedToMia}`, { assigneeId: idOf('mia') });
    await owner.dispose();
    await expect(cardIn(todo, T.handedToMia).getByTestId('task-mine')).toHaveText(['Assigned to you'], { timeout: 20_000 });
    await expect(async () => {
      expectYoursFirst(await entriesIn(todo), { yours: [T.handedToMia], others: [T.followLater] });
    }).toPass({ timeout: 15_000 });

    // She follows another from its page and comes back: up it comes.
    await todo.getByRole('link', { name: new RegExp(escape(T.followLater)) }).click();
    await expect(page).toHaveURL(new RegExp(`/tasks/${ids.followLater}$`));
    await page.getByRole('button', { name: 'Follow this task' }).click();
    await expect(page.getByRole('button', { name: 'Stop following' })).toBeVisible();
    await page.goBack();
    await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
    await expect(cardIn(todo, T.followLater).getByTestId('task-mine')).toHaveText(['Following']);
    await expect(async () => {
      expectYoursFirst(await entriesIn(todo), { yours: [T.followLater], others: [T.alices] });
    }).toPass({ timeout: 15_000 });

    // She stops following it: back among everybody else's.
    await todo.getByRole('link', { name: new RegExp(escape(T.followLater)) }).click();
    await page.getByRole('button', { name: 'Stop following' }).click();
    await expect(page.getByRole('button', { name: 'Follow this task' })).toBeVisible();
    await page.goBack();
    await expect(cardIn(todo, T.followLater)).toBeVisible();
    await expect(cardIn(todo, T.followLater).getByTestId('task-mine')).toHaveCount(0);
    await expect(async () => {
      expectYoursFirst(await entriesIn(todo), { yours: [T.mine], others: [T.followLater] });
    }).toPass({ timeout: 15_000 });
  });

  test('a card of yours keeps its look while dragged and lands among yours', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    await cardIn(column(page, 'To Do'), T.dragMe).scrollIntoViewIfNeeded();
    const from = await cardIn(column(page, 'To Do'), T.dragMe).boundingBox();
    const to = await column(page, 'In Progress').boundingBox();
    if (!from || !to) throw new Error('board not drawn');

    await page.mouse.move(from.x + 40, from.y + 20);
    await page.mouse.down();
    await page.mouse.move(from.x + 60, from.y + 30, { steps: 4 });
    await page.mouse.move(to.x + to.width / 2, to.y + 120, { steps: 12 });
    await expect(column(page, 'In Progress')).toHaveAttribute('data-drop-over', '');

    // The preview under the pointer is the card that is not in a column.
    const preview = page
      .locator('[data-testid="task-card"]:not([aria-roledescription="draggable"] [data-testid="task-card"])')
      .filter({ hasText: T.dragMe });
    await expect(preview).toBeVisible();
    await expect(preview.getByTestId('task-mine')).toHaveText(['Assigned to you']);
    await expectStripedAndTinted(preview, 'the drag preview');

    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/api/tasks/${ids.dragMe}`));
    await page.mouse.up();
    expect((await saved).ok()).toBe(true);

    const inProgress = column(page, 'In Progress');
    await expect(cardIn(inProgress, T.dragMe)).toBeVisible();
    await expect(async () => {
      expectYoursFirst(await entriesIn(inProgress), { yours: [T.dragMe], others: [] });
      const entries = await entriesIn(inProgress);
      expect(entries.some((e) => e.kind === 'card' && e.chips.length === 0), 'somebody else is in progress too').toBe(true);
    }).toPass({ timeout: 15_000 });
  });

  test('the scope you pick is kept, and the address wins', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);

    await scopeTab(page, 'My tasks').click();
    await expect(scopeTab(page, 'My tasks')).toHaveAttribute('aria-selected', 'true');
    await expect(page).toHaveURL(/[?&]scope=mine\b/);

    // Kept on this device: the board without a scope in its address opens on it again.
    await openTasks(page, '?tab=board');
    await expect(scopeTab(page, 'My tasks')).toHaveAttribute('aria-selected', 'true');
    await page.reload();
    await expect(scopeTab(page, 'My tasks')).toHaveAttribute('aria-selected', 'true');

    // The address wins over what is remembered.
    await openTasks(page, '?tab=board&scope=all');
    await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
    await openTasks(page, '?tab=board&scope=team');
    await expect(scopeTab(page, 'Team tasks')).toHaveAttribute('aria-selected', 'true');
  });

  test('picking a scope does not add a history entry', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const before = await page.evaluate(() => history.length);
    await scopeTab(page, 'My tasks').click();
    await expect(page).toHaveURL(/[?&]scope=mine\b/);
    await scopeTab(page, 'All tasks').click();
    await expect(page).toHaveURL(/[?&]scope=all\b/);
    expect(await page.evaluate(() => history.length), 'two picks, no new entries').toBe(before);
  });

  test('a Team tasks link is not trusted for somebody who manages nobody, even while the dashboard loads', async ({ as }) => {
    const { page } = await as('sam');
    const teamAsked: string[] = [];
    page.on('request', (r) => {
      const url = new URL(r.url());
      if (url.pathname === '/api/tasks' && url.searchParams.get('scope') === 'team') teamAsked.push(r.url());
    });
    // Hold the dashboard back, so the page is in the "not known yet" state for a while.
    await page.route('**/tasks/dashboard**', async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1500));
      await route.continue();
    });
    await openTasks(page, '?tab=board&scope=team');
    await expect(scopeTab(page, 'Team tasks')).toHaveCount(0);
    await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
    await expect(cardIn(page, T.alices)).toBeVisible();
    await expect(scopeTab(page, 'Team tasks')).toHaveCount(0);
    expect(teamAsked, 'no scope=team request was sent').toEqual([]);
  });

  test('the Everyone else divider sits evenly between the cards around it', async ({ as }) => {
    const { page } = await as('mia');
    await openBoard(page);
    const divider = column(page, 'To Do').getByRole('separator').filter({ hasText: 'Everyone else' });
    await expect(divider).toHaveCount(1);
    const gaps = await divider.evaluate((el) => {
      const above = el.previousElementSibling!.getBoundingClientRect();
      const below = el.nextElementSibling!.getBoundingClientRect();
      const line = el.querySelector('span')!.getBoundingClientRect();
      const middle = line.top + line.height / 2; // the rule itself, not the box around it
      return { above: middle - above.bottom, below: below.top - middle };
    });
    expect(Math.abs(gaps.above - gaps.below), `above ${gaps.above}px, below ${gaps.below}px`).toBeLessThanOrEqual(1);
  });

  test('the Tasks tab opens on the Board, and Overview is a tab away', async ({ as }) => {
    for (const who of ['alice', 'mia'] as const) {
      const { page } = await as(who);
      await openTasks(page);
      const views = page.getByRole('tablist', { name: 'Task views' });
      await expect(views.getByRole('tab', { name: 'Board' })).toHaveAttribute('aria-selected', 'true');
      await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
      await expect(cardIn(page, T.alices)).toBeVisible();
      if (who === 'mia') {
        await expect(async () => {
          expectYoursFirst(await entriesIn(column(page, 'To Do')), { yours: [T.mine], others: [T.alices] });
        }).toPass({ timeout: 15_000 });
        await expect(cardIn(column(page, 'To Do'), T.mine).getByTestId('task-mine')).toHaveText(['Assigned to you']);
      }

      // Overview is still there, a click away.
      await views.getByRole('tab', { name: 'Overview' }).click();
      await expect(views.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
      await expect(page).toHaveURL(/[?&]tab=overview\b/);
      await expect(page.getByText('Pending').first()).toBeVisible();
    }
  });
});

test.describe('my tasks first on a phone', () => {
  test('on a phone yours come first, and nothing scrolls sideways', async ({ as }) => {
    const { page } = await as('mia', { phone: 'android' });
    // The Tasks tab itself, with no query: it lands on the Board.
    await openTasks(page);
    await expect(page.getByRole('tablist', { name: 'Task views' }).getByRole('tab', { name: 'Board' })).toHaveAttribute('aria-selected', 'true');
    await expect(scopeTab(page, 'All tasks')).toHaveAttribute('aria-selected', 'true');
    // All tasks has no filters of its own, so no extra row.
    await expect(page.getByRole('combobox', { name: 'Which of my tasks' }).filter({ visible: true })).toHaveCount(0);
    await expect(page.getByRole('combobox', { name: 'Filter by person' }).filter({ visible: true })).toHaveCount(0);

    await expect(page.getByRole('button', { name: /^To Do/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(cardIn(page, T.mine)).toBeVisible();
    const board = page.locator('body');
    await expect(async () => {
      expectYoursFirst(await entriesIn(board), { yours: [T.mine, T.followed], others: [T.madeForAlice, T.alices, T.sams] });
    }).toPass({ timeout: 15_000 });
    await expectStripedAndTinted(cardIn(page, T.mine), `${T.mine} on a phone`);
    await expectStripedAndTinted(cardIn(page, T.followed), `${T.followed} on a phone`);
    await expect(cardIn(page, T.mine).getByTestId('task-mine')).toHaveText(['Assigned to you']);
    await expect(page.getByRole('separator').filter({ hasText: 'Everyone else' }).filter({ visible: true })).toHaveCount(1);

    const sideways = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(sideways, 'the page does not scroll sideways').toBeLessThanOrEqual(0);
    await page.screenshot({ path: 'test-results/mine-first-phone.png' });

    // Another column, ordered the same way.
    await page.getByRole('button', { name: /^In Progress/ }).click();
    await expect(cardIn(page, T.miaInProgress)).toBeVisible();
    await expect(async () => {
      const entries = await entriesIn(board);
      expectYoursFirst(entries, { yours: [T.miaInProgress], others: [] });
      expect(entries.some((e) => e.kind === 'card' && e.chips.length === 0), 'somebody else is in progress too').toBe(true);
    }).toPass({ timeout: 15_000 });

    // Each pill counts its whole column, not only yours.
    for (const name of ['To Do', 'In Progress', 'In Review', 'Blocked', 'Done']) {
      const pill = page.getByRole('button', { name: new RegExp(`^${name}`) });
      await pill.click();
      await expect(pill).toHaveAttribute('aria-pressed', 'true');
      await expect(async () => {
        const shown = (await entriesIn(board)).filter((e) => e.kind === 'card').length;
        const count = Number(((await pill.innerText()).match(/(\d+)\s*$/) ?? [])[1]);
        expect(count, `${name}: the pill counts every card in the column`).toBe(shown);
      }).toPass({ timeout: 15_000 });
    }
  });
});
