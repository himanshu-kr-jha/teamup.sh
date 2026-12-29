import { expect, openTasks, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// A task that has been worked on for a while: its comments and history are
// kept short, with the rest a click away. And labels, which could be removed
// but never made: typing one makes it, typing it again finds it, and the board
// can show only the tasks with it.

test.describe('long tasks and labels', () => {
  const made: string[] = [];
  test.afterAll(async () => {
    const owner = await apiAs('owner');
    for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
    await owner.dispose();
  });

  test('a task with many comments and changes shows the latest few and the rest on asking', async ({ as }) => {
    const owner = await apiAs('owner');
    const task = await owner.post('/tasks', { title: `Long task ${Date.now()}`, assigneeId: idOf('alice') });
    made.push(task.id);
    for (let i = 1; i <= 8; i++) await owner.post(`/tasks/${task.id}/comments`, { content: `Comment number ${i}` });
    for (const priority of ['high', 'low', 'urgent', 'medium', 'high', 'low', 'urgent']) {
      await owner.patch(`/tasks/${task.id}`, { priority });
    }
    await owner.dispose();

    const olivia = await as('owner');
    await olivia.page.goto(`/tasks/${task.id}`);

    // Comments: the newest five, and the three before them on asking.
    const comments = olivia.page.getByText(/^Comment number \d$/);
    await expect(comments).toHaveCount(5);
    await expect(comments.last()).toHaveText('Comment number 8');
    await expect(olivia.page.getByText('Comment number 3', { exact: true })).toHaveCount(0);
    await olivia.page.getByRole('button', { name: 'Show 3 earlier comments' }).click();
    await expect(comments).toHaveCount(8);
    await expect(comments.first()).toHaveText('Comment number 1');
    await olivia.page.getByRole('button', { name: 'Show less' }).first().click();
    await expect(comments).toHaveCount(5);

    // History, behind its tab: Olivia's run of changes is one line that opens
    // to each, so nothing is hidden without saying how much.
    await olivia.page.getByRole('tab', { name: /^History/ }).click();
    const history = olivia.page.getByRole('list', { name: 'History' });
    const run = history.getByTestId('history-entry').filter({ hasText: 'changed priority 7 times' });
    await expect(run).toHaveCount(1);
    await run.getByRole('button', { name: '7 changes' }).click();
    await expect(run.getByRole('list', { name: 'Changes' }).getByRole('listitem')).toHaveCount(7);
    await run.getByRole('button', { name: 'Hide the changes' }).click();
    await expect(run.getByRole('list', { name: 'Changes' })).toHaveCount(0);
  });

  test('typing a label makes it, typing it again finds it, and the board shows only the tasks with it', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const name = `Front end ${stamp}`;
    const tagged = await owner.post('/tasks', { title: `Tagged ${stamp}`, assigneeId: idOf('owner') });
    const other = await owner.post('/tasks', { title: `Untagged ${stamp}`, assigneeId: idOf('owner') });
    made.push(tagged.id, other.id);
    await owner.dispose();

    const olivia = await as('owner');
    await olivia.page.goto(`/tasks/${tagged.id}`);
    await olivia.page.getByRole('button', { name: 'Add labels' }).click();
    const picker = olivia.page.getByTestId('label-picker');
    await expect(picker).toContainText('Labels sort tasks into kinds');
    const box = picker.getByLabel('Add a label');
    await box.fill(name);
    await picker.getByRole('button', { name: `Make the label “${name}”` }).click();
    await expect(olivia.page.getByTestId('task-label').filter({ hasText: name })).toBeVisible();
    await expect(box).toHaveValue('');
    await box.press('Escape');

    // On the other task it is offered, in whatever case it is typed, not made twice.
    await olivia.page.goto(`/tasks/${other.id}`);
    await olivia.page.getByRole('button', { name: 'Add labels' }).click();
    const box2 = olivia.page.getByTestId('label-picker').getByLabel('Add a label');
    await box2.fill(name.toUpperCase());
    await expect(olivia.page.getByTestId('label-picker').getByRole('button', { name: /Make the label/ })).toHaveCount(0);
    await box2.press('Escape');
    const check = await apiAs('owner');
    const all = (await check.get('/labels')).labels as Array<{ name: string }>;
    expect(all.filter((l) => l.name.toLowerCase() === name.toLowerCase())).toHaveLength(1);
    await check.dispose();

    // The board narrows to the tasks with it.
    await openTasks(olivia.page, '?tab=board');
    await expect(olivia.page.getByText(new RegExp(`(?<!Un)Tagged ${stamp}`)).filter({ visible: true }).first()).toBeVisible();
    await expect(olivia.page.getByText(`Untagged ${stamp}`).filter({ visible: true }).first()).toBeVisible();
    await olivia.page.getByTestId('board-filter').click();
    await olivia.page.getByRole('menuitem', { name: /^Label/ }).click();
    await olivia.page.getByRole('option', { name }).click();
    await olivia.page.keyboard.press('Escape');
    await expect(olivia.page.getByText(new RegExp(`(?<!Un)Tagged ${stamp}`)).filter({ visible: true }).first()).toBeVisible();
    await expect(olivia.page.getByText(`Untagged ${stamp}`)).toHaveCount(0);
    expect(await olivia.page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  });
});
