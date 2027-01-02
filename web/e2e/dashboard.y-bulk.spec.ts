import { expect, openTasks, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Select several in the list and act on them together (the Tasks board's bar:
// Status, Assign, Labels, Move, Delete). The server changes one task per
// request, so the bar asks for each and says how many it changed.

const stamp = String(Date.now()).replace(/\d/g, (d) => 'abcdefghij'[Number(d)]);
const word = `okapi${stamp}`;
const blockedWord = `tapir${stamp}`;
const made: string[] = [];
// Tasks a test makes for itself, cleaned up with the rest.
const extra: string[] = [];

test.beforeAll(async () => {
  const owner = await apiAs('owner');
  for (const title of [`${word} one`, `${word} two`, `${word} three`, `${blockedWord} four`, `${blockedWord} five`]) {
    made.push((await owner.post('/tasks', { title, status: 'todo', assigneeId: idOf('alice') })).id);
  }
  await owner.dispose();
});

test.afterAll(async () => {
  const owner = await apiAs('owner');
  for (const id of [...made, ...extra]) await owner.del(`/tasks/${id}`).catch(() => {});
  await owner.dispose();
});

test('picked in the list, several tasks move to a status and are deleted together', async ({ as }) => {
  const { page } = await as('owner', { width: 1280, height: 800 });
  await openTasks(page, '?view=all');
  await page.getByRole('radiogroup', { name: 'Layout' }).first().getByRole('radio', { name: 'List' }).click();
  await page.getByRole('textbox', { name: 'Search tasks' }).fill(word);
  const boxes = page.getByTestId('task-select');
  await expect(boxes).toHaveCount(3);

  await boxes.nth(0).check();
  await boxes.nth(1).check();
  const bar = page.getByRole('toolbar', { name: '2 selected' });
  await expect(bar).toBeVisible();
  await expect(bar).toContainText('2 selected');

  // Status, by its letter.
  await page.keyboard.press('s');
  await page.getByRole('menuitem', { name: 'Done' }).click();
  await expect(page.getByText('Moved to Done: 2 tasks.', { exact: true })).toBeVisible();
  await expect(bar).toHaveCount(0);
  const owner = await apiAs('owner');
  const statuses = await Promise.all(made.map(async (id) => (await owner.get(`/tasks/${id}`)).status));
  expect(statuses.filter((s) => s === 'done')).toHaveLength(2);

  // Esc lets go; then two more, deleted.
  await boxes.nth(0).check();
  await expect(page.getByTestId('bulk-bar')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('bulk-bar')).toHaveCount(0);
  await boxes.nth(1).check();
  await boxes.nth(2).check();
  await page.getByTestId('bulk-bar').getByRole('button', { name: /^Delete/ }).click();
  const confirm = page.getByRole('dialog', { name: 'Delete these 2 tasks?' });
  await confirm.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('Deleted 2 tasks', { exact: true })).toBeVisible();
  await expect(boxes).toHaveCount(1);
  await owner.dispose();
});

test('deleted tasks come back with Undo, with their comments', async ({ as }) => {
  const owner = await apiAs('owner');
  const title = `${word} undo`;
  const id = (await owner.post('/tasks', { title, status: 'todo' })).id as string;
  extra.push(id);
  await owner.post(`/tasks/${id}/comments`, { content: 'kept through undo' });
  const { page } = await as('owner', { width: 1280, height: 800 });
  await openTasks(page, '?view=all');
  await page.getByRole('radiogroup', { name: 'Layout' }).first().getByRole('radio', { name: 'List' }).click();
  await page.getByRole('textbox', { name: 'Search tasks' }).fill(`${word} undo`);
  const boxes = page.getByTestId('task-select');
  await expect(boxes).toHaveCount(1);
  await boxes.nth(0).check();
  await page.getByTestId('bulk-bar').getByRole('button', { name: /^Delete/ }).click();
  await page.getByRole('dialog', { name: 'Delete this task?' }).getByRole('button', { name: 'Delete' }).click();
  const toast = page.locator('li[role="status"]').filter({ hasText: `Deleted "${title}"` });
  await expect(toast).toBeVisible();
  await expect(boxes).toHaveCount(0);
  await toast.getByRole('button', { name: 'Undo' }).click();
  await expect(boxes).toHaveCount(1);
  const back = await owner.get(`/tasks/${id}`);
  expect(back.title).toBe(title);
  const comments = await owner.get(`/tasks/${id}/comments`);
  expect(comments.comments.map((c: { content: string }) => c.content)).toContain('kept through undo');
  await owner.dispose();
});

test('several tasks marked Blocked together are asked the reason once, and each keeps it', async ({ as }) => {
  const { page } = await as('owner', { width: 1280, height: 800 });
  await openTasks(page, '?view=all');
  await page.getByRole('radiogroup', { name: 'Layout' }).first().getByRole('radio', { name: 'List' }).click();
  await page.getByRole('textbox', { name: 'Search tasks' }).fill(blockedWord);
  const boxes = page.getByTestId('task-select');
  await expect(boxes).toHaveCount(2);
  await boxes.nth(0).check();
  await boxes.nth(1).check();

  await page.getByTestId('bulk-bar').getByRole('button', { name: /^Status/ }).click();
  await page.getByRole('menuitem', { name: 'Blocked' }).click();
  const dialog = page.getByRole('dialog', { name: 'Mark blocked' });
  await expect(dialog).toContainText('Say what these 2 tasks are waiting for.');
  await dialog.getByLabel('Blocked on', { exact: true }).fill('Waiting for the vendor');
  await dialog.getByRole('button', { name: 'Mark blocked' }).click();
  await expect(page.getByText('Moved to Blocked: 2 tasks.', { exact: true })).toBeVisible();

  const owner = await apiAs('owner');
  for (const id of made.slice(3)) {
    const t = await owner.get(`/tasks/${id}`);
    expect(t.status).toBe('blocked');
    expect(t.blockedOn?.note).toBe('Waiting for the vendor');
  }
  await owner.dispose();
});
