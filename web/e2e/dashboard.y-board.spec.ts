import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// The calmer board (the owner's choices A, B, C, D, G and H of 29 December
// 2026, and .scratch/project-filter): ready-made and saved views, one Filter
// button with chips, the project filter, Reports on their own page, where each
// person starts, and the board's keys.
//
// Other specs share the seeded organization, so everything here is found by
// this run's own stamped titles and project keys.

const stamp = Date.now();
const letters = (n: number) =>
  String(n)
    .split('')
    .map((d) => 'ABCDEFGHIJ'[Number(d)])
    .join('');
const KEY_A = `Q${letters(stamp % 1_000_000)}`;
const KEY_B = `W${letters(stamp % 1_000_000)}`;
const T = {
  // No title is a part of another: a card is found by the text it holds.
  inA: `Alpha low ${stamp}`,
  inAHigh: `Alpha high ${stamp}`,
  inB: `Beta work ${stamp}`,
  none: `Projectless ${stamp}`,
  aliceOwn: `Alice's own ${stamp}`,
};
const projectIds: Record<string, string> = {};

test.beforeAll(async () => {
  const owner = await apiAs('owner');
  projectIds.a = (await owner.post('/projects', { name: `Alpha ${stamp}`, key: KEY_A })).id;
  projectIds.b = (await owner.post('/projects', { name: `Beta ${stamp}`, key: KEY_B })).id;
  await owner.post('/tasks', { title: T.inA, assigneeId: idOf('alice'), projectId: projectIds.a, priority: 'low' });
  await owner.post('/tasks', { title: T.inAHigh, assigneeId: idOf('pat'), projectId: projectIds.a, priority: 'high' });
  await owner.post('/tasks', { title: T.inB, assigneeId: idOf('alice'), projectId: projectIds.b, status: 'in_progress' });
  await owner.post('/tasks', { title: T.none, assigneeId: idOf('pat') });
  await owner.post('/tasks', { title: T.aliceOwn, assigneeId: idOf('alice'), projectId: projectIds.b });
  await owner.dispose();
});

const card = (page: Page, title: string) => page.getByTestId('task-card').filter({ hasText: title });
const view = (page: Page, name: RegExp) => page.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name });
const chips = (page: Page) => page.getByTestId('filter-chip');

async function pickFilter(page: Page, field: string, option: string) {
  await page.getByTestId('board-filter').click();
  await page.getByRole('menuitem', { name: new RegExp(`^${field}`) }).click();
  await page.getByRole('option', { name: new RegExp(option) }).click();
}

test.describe('where each person starts', () => {
  test('a member lands on My tasks, a manager on My team grouped by person', async ({ as }) => {
    const alice = await as('alice');
    await alice.page.goto('/tasks');
    await expect(view(alice.page, /^My tasks/)).toHaveAttribute('aria-selected', 'true');
    await expect(view(alice.page, /^My team/)).toHaveCount(0);
    await expect(card(alice.page, T.aliceOwn)).toBeVisible();
    await expect(card(alice.page, T.inAHigh)).toHaveCount(0);

    const mia = await as('mia');
    await mia.page.goto('/tasks');
    await expect(view(mia.page, /^My team/)).toHaveAttribute('aria-selected', 'true');
    // Grouped by person: a column per person on her teams.
    await expect(mia.page.getByRole('region', { name: 'Alice Archer' })).toBeVisible();
    await expect(mia.page.getByRole('region', { name: 'To do' })).toHaveCount(0);
  });

  test('a choice made, or the address, wins over the start', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks');
    await view(page, /^Everything/).click();
    await expect(page).toHaveURL(/view=all/);
    await page.goto('/tasks');
    await expect(view(page, /^Everything/)).toHaveAttribute('aria-selected', 'true');
    await page.goto('/tasks?view=blocked');
    await expect(view(page, /^Blocked/)).toHaveAttribute('aria-selected', 'true');
    // The old scope links still work.
    await page.goto('/tasks?scope=mine');
    await expect(view(page, /^My tasks/)).toHaveAttribute('aria-selected', 'true');
  });
});

test.describe('the Filter button and its chips', () => {
  test('each filter shows as a chip that takes it off, and Clear all takes them all', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks?view=all');
    await expect(card(page, T.inA)).toBeVisible();

    await pickFilter(page, 'Priority', '^High');
    await page.keyboard.press('Escape');
    await expect(chips(page)).toHaveText([/Priority:\s*High/]);
    await expect(page).toHaveURL(/priority=high/);
    await expect(card(page, T.inAHigh)).toBeVisible();
    await expect(card(page, T.inA)).toHaveCount(0);

    await page.getByRole('button', { name: 'Remove priority filter' }).click();
    await expect(chips(page)).toHaveCount(0);
    await expect(card(page, T.inA)).toBeVisible();

    await pickFilter(page, 'Priority', '^Low');
    // Closed between the two, so the second opens on a menu that has settled.
    await expect(async () => {
      if (await page.getByTestId('board-filter').getAttribute('aria-expanded') === 'true') await page.keyboard.press('Escape');
      expect(await page.getByTestId('board-filter').getAttribute('aria-expanded')).not.toBe('true');
    }).toPass();
    await expect(chips(page)).toHaveCount(1);
    await pickFilter(page, 'Due date', 'No due date');
    await page.keyboard.press('Escape');
    await expect(chips(page)).toHaveCount(2);
    await page.getByRole('button', { name: 'Clear all' }).click();
    await expect(chips(page)).toHaveCount(0);
    await expect(page).not.toHaveURL(/priority=/);
  });
});

test.describe('the project filter', () => {
  test('several projects and No project, kept on reload and shared by link', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks?view=all');
    await page.getByTestId('board-filter').click();
    await page.getByRole('menuitem', { name: /^Project/ }).click();
    await page.getByRole('textbox', { name: 'Search project' }).fill(KEY_A);
    await page.getByRole('option', { name: new RegExp(KEY_A) }).click();
    await page.getByRole('textbox', { name: 'Search project' }).fill('');
    await page.getByRole('option', { name: 'No project' }).click();
    await page.keyboard.press('Escape');
    await expect(chips(page)).toHaveText([new RegExp(`Project:\\s*${KEY_A}, No project`)]);
    await expect(card(page, T.inA)).toBeVisible();
    await expect(card(page, T.none)).toBeVisible();
    await expect(card(page, T.inB)).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`projects=${KEY_A}%2Cnone|projects=${KEY_A},none`));

    // Kept on this device: a plain /tasks opens the same board.
    await page.goto('/tasks');
    await expect(chips(page)).toHaveText([new RegExp(`Project:\\s*${KEY_A}, No project`)]);

    // A link with the keys opens it anywhere.
    const other = await as('alice');
    await other.page.goto(`/tasks?view=all&projects=${KEY_B}`);
    await expect(card(other.page, T.inB)).toBeVisible();
    await expect(card(other.page, T.inA)).toHaveCount(0);
    // In progress counts only project B's.
    await expect(other.page.getByRole('region', { name: 'In progress' }).getByTestId('task-card')).toHaveCount(1);
  });

  test('a task made while one project is ticked starts in it', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto(`/tasks?view=all&projects=${KEY_B}`);
    await page.getByRole('button', { name: 'New task' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'New task' });
    await expect(dialog.getByRole('combobox', { name: 'Project' })).toContainText(`Beta ${stamp}`);
  });

  test('View tasks on the Projects page opens the board on that project', async ({ as }) => {
    const { page } = await as('alice');
    // Remembered My tasks would hide most of the project; View tasks shows Everything.
    await page.goto('/tasks?view=mine');
    await page.goto('/projects');
    await page.getByRole('link', { name: `View tasks in Alpha ${stamp}` }).click();
    await expect(page).toHaveURL(new RegExp(`/tasks\\?view=all&projects=${KEY_A}`));
    await expect(view(page, /^Everything/)).toHaveAttribute('aria-selected', 'true');
    await expect(chips(page)).toHaveText([new RegExp(`Project:\\s*${KEY_A}`)]);
    await expect(card(page, T.inAHigh)).toBeVisible();
    await expect(page.getByText(/Showing Everything/).first()).toBeVisible();
  });
});

test.describe('saved views', () => {
  test('save, change, save the change, rename and delete, kept across a reload', async ({ as }) => {
    const { page } = await as('pat');
    await page.goto(`/tasks?view=all&projects=${KEY_A}`);
    await page.getByRole('button', { name: 'Save view' }).click();
    await page.getByRole('textbox', { name: 'Name' }).fill(`Alpha work ${stamp}`);
    await page.getByRole('button', { name: 'Save view' }).last().click();
    const saved = view(page, new RegExp(`Alpha work ${stamp}`));
    await expect(saved).toHaveAttribute('aria-selected', 'true');
    await expect(page).toHaveURL(/view=[0-9a-f-]{36}$/);

    await page.reload();
    await expect(saved).toHaveAttribute('aria-selected', 'true');
    await expect(chips(page)).toHaveText([new RegExp(`Project:\\s*${KEY_A}`)]);
    await expect(page.getByTestId('view-unsaved')).toHaveCount(0);

    // A change not saved yet: a dot, and Save changes keeps it.
    await pickFilter(page, 'Priority', '^High');
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('view-unsaved')).toBeVisible();
    await page.getByRole('button', { name: new RegExp(`View Alpha work ${stamp} options`) }).click();
    await page.getByRole('menuitem', { name: 'Save changes' }).click();
    await expect(page.getByTestId('view-unsaved')).toHaveCount(0);
    await page.reload();
    await expect(chips(page)).toHaveCount(2);
    await expect(card(page, T.inAHigh)).toBeVisible();
    await expect(card(page, T.inA)).toHaveCount(0);

    await page.getByRole('button', { name: new RegExp(`View Alpha work ${stamp} options`) }).click();
    await page.getByRole('menuitem', { name: 'Rename' }).click();
    await page.getByRole('textbox', { name: 'Name' }).fill(`Alpha high ${stamp}`);
    await page.getByRole('button', { name: 'Rename' }).click();
    await expect(view(page, new RegExp(`Alpha high ${stamp}`))).toBeVisible();

    await page.getByRole('button', { name: new RegExp(`View Alpha high ${stamp} options`) }).click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    await page.getByRole('button', { name: 'Delete' }).click();
    await expect(view(page, new RegExp(`Alpha high ${stamp}`))).toHaveCount(0);
  });
});

test.describe('reports', () => {
  test('the old tab addresses go to Reports, and the board is one click away', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks?tab=scrum');
    await expect(page).toHaveURL(/\/tasks\/reports\?tab=scrum/);
    await expect(page.getByRole('tablist', { name: 'Reports' }).getByRole('tab', { name: 'Scrum' })).toHaveAttribute('aria-selected', 'true');
    // One row of tabs at a time.
    await expect(page.getByRole('tablist')).toHaveCount(1);
    await page.getByRole('link', { name: 'Board', exact: true }).click();
    await expect(page).toHaveURL(/\/tasks(\?|$)/);
    await expect(page.getByRole('tablist', { name: 'Views' })).toBeVisible();
    await page.goto('/tasks?tab=board');
    await expect(page).not.toHaveURL(/tab=/);
  });

  test('the scrum narrows to one project, in the board’s words', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto(`/tasks/reports?tab=scrum&projects=${KEY_A}`);
    const shown = (text: string) => page.getByText(text).filter({ visible: true });
    await expect(shown(T.inA)).toHaveCount(1);
    await expect(shown(T.inAHigh)).toHaveCount(1);
    await expect(shown(T.inB)).toHaveCount(0);
    await expect(shown(T.none)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Complete scrum' })).toBeDisabled();
    await expect(page.getByText(/in progress/).first()).toBeVisible();
    await expect(page.getByText(/ongoing|pending/)).toHaveCount(0);
  });
});

test.describe('the board’s keys', () => {
  test('F, Shift+V, J, Space for a quick look and Enter, and none of them while typing', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks?view=all');
    await expect(card(page, T.inA)).toBeVisible();

    const search = page.getByRole('textbox', { name: 'Search tasks' });
    await search.click();
    await search.pressSequentially('fjV');
    await page.keyboard.press('Shift+V');
    await expect(search).toHaveValue('fjVV');
    await expect(page.getByRole('menu', { name: 'Filter by' })).toHaveCount(0);
    await expect(page.getByRole('dialog', { name: 'Display options' })).toHaveCount(0);
    await search.fill('');
    await page.locator('body').click({ position: { x: 5, y: 300 } });

    await page.keyboard.press('f');
    await expect(page.getByRole('menu', { name: 'Filter by' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu', { name: 'Filter by' })).toHaveCount(0);
    await page.keyboard.press('Shift+V');
    await expect(page.getByRole('dialog', { name: 'Display options' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog', { name: 'Display options' })).toHaveCount(0);

    await page.keyboard.press('j');
    const focused = page.locator('[data-board-item]:focus');
    await expect(focused).toHaveCount(1);
    await page.keyboard.press('j');
    await page.keyboard.press('k');
    await expect(focused).toHaveCount(1);

    // Space on the focused card opens its quick look beside the board, with
    // the board's own keys quiet while somebody is in it.
    const name = await focused.getAttribute('aria-label');
    const look = page.getByTestId('quick-look');
    await page.keyboard.press('Space');
    await expect(look).toBeVisible();
    await expect(page).toHaveURL(/[?&]peek=/);
    await expect(page).toHaveURL(/[?&]view=all/);
    await page.keyboard.press('j');
    await page.keyboard.press('f');
    await expect(look).toBeFocused();
    await expect(page.getByRole('menu', { name: 'Filter by' })).toHaveCount(0);
    // Esc closes it, and the focus is back on the card.
    await page.keyboard.press('Escape');
    await expect(look).toHaveCount(0);
    await expect(page).not.toHaveURL(/peek=/);
    await expect(focused).toHaveAttribute('aria-label', name ?? '');
    // J moves on, and Space opens the next card; Space again closes it.
    await page.keyboard.press('j');
    const next = await focused.getAttribute('aria-label');
    expect(next).not.toBe(name);
    await page.keyboard.press('Space');
    await expect(look).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(look).toHaveCount(0);
    await expect(focused).toHaveAttribute('aria-label', next ?? '');

    // The card's menu opens it too.
    const nextCard = page.locator(`[data-board-item][aria-label="${next}"]`);
    await nextCard.hover();
    await nextCard.getByRole('button', { name: 'Task actions' }).click();
    await page.getByRole('menuitem', { name: /Quick look/ }).click();
    await expect(look).toBeVisible();
    await look.getByRole('button', { name: 'Close quick look' }).click();
    await expect(look).toHaveCount(0);

    await nextCard.focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/tasks\/[0-9a-f-]{36}$/);
  });

  test('the shortcuts sheet lists the board’s keys', async ({ as }) => {
    const { page } = await as('mia');
    await page.goto('/tasks?view=all');
    await page.locator('body').click({ position: { x: 5, y: 300 } });
    await page.keyboard.press('?');
    const sheet = page.getByTestId('shortcut-sheet');
    await expect(sheet.getByRole('heading', { name: 'Task board' })).toBeVisible();
    await expect(sheet.getByText('Filter the board')).toBeVisible();
    await expect(sheet.getByText('Quick look at the task a card is on')).toBeVisible();
  });
});

test.describe('on a phone', () => {
  // How much of an element its scrolling row leaves hidden, in pixels: 0 is wholly in view.
  const hiddenPart = (page: Page, testId: string | null, selector: string) =>
    page.evaluate(
      ([id, sel]) => {
        const el = (id ? document.querySelector(`[data-testid="${id}"]`) : document.querySelector(sel)) as HTMLElement | null;
        if (!el) return -1;
        let row = el.parentElement as HTMLElement;
        while (row && row.scrollWidth <= row.clientWidth) row = row.parentElement as HTMLElement;
        const r = el.getBoundingClientRect();
        const box = row.getBoundingClientRect();
        return Math.max(0, box.left - r.left) + Math.max(0, r.right - box.right);
      },
      [testId, selector] as const
    );

  test('the chosen view is always wholly in view, and every status is one list', async ({ as }) => {
    const { page } = await as('mia', { phone: 'iphone' });
    // The last view, on first paint.
    await page.goto('/tasks?view=all');
    await expect(view(page, /^Everything/)).toHaveAttribute('aria-selected', 'true');
    await expect(view(page, /^Overdue/).getByLabel(/tasks$/)).toBeVisible();
    await expect.poll(() => hiddenPart(page, 'view-all', '')).toBe(0);
    // After switching away to the first and back to the last.
    await view(page, /^My tasks/).click();
    await expect(view(page, /^My tasks/)).toHaveAttribute('aria-selected', 'true');
    await expect.poll(() => hiddenPart(page, 'view-mine', '')).toBe(0);
    await view(page, /^Everything/).click();
    await expect(view(page, /^Everything/)).toHaveAttribute('aria-selected', 'true');
    await expect.poll(() => hiddenPart(page, 'view-all', '')).toBe(0);
    // Every status is one list, in sections, what is moving first.
    const sections = page.getByTestId('phone-section');
    await expect(sections.first()).toBeVisible();
    const names = await sections.evaluateAll((els) => els.map((el) => el.getAttribute('aria-label')));
    const order = ['In progress', 'In review', 'To do', 'Blocked', 'Done'];
    expect(names).toEqual(order.filter((n) => names.includes(n)));
    // One round button holds Filter and Display, as the phone board draws it.
    await page.getByTestId('board-filter').click();
    await page.getByRole('menuitem', { name: 'Display' }).click();
    const display = page.getByRole('dialog', { name: 'Display options' });
    await expect(display).toBeVisible();
    await expect(display.getByRole('combobox', { name: 'Group by' })).toBeVisible();
  });
});
