import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Task descriptions and comments are often written in Markdown, by people and
// by agents through an API key. They are shown formatted, and the board's
// preview shows the words without the marks.

const DESCRIPTION = [
  '**Wave 1** · Plan: `.scratch/pramiti-rewrite/PLAN.md`, step 5 · Critical path',
  '',
  '**Needs:** nothing, ready to start.',
  '**Unlocks:** step 7.',
  '',
  'Built in full now, because every part signs and reads these bytes, and they must not change twice.',
  '',
  '- Port `contracts.wire`, `closed_sets`, `write_link` to `pramiti.contracts`.',
  '- Add byte size as a signed Artifact field (Q-0090 B).',
  '',
  '**Done when:** the vectors test passes.',
].join('\n');

test.describe('Markdown in tasks', () => {
  const made: string[] = [];
  test.afterAll(async () => {
    const owner = await apiAs('owner');
    for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
    await owner.dispose();
  });

  test('a description written in Markdown is shown formatted, and the board preview without its marks', async ({ as }) => {
    const owner = await apiAs('owner');
    const title = `Markdown task ${Date.now()}`;
    const task = await owner.post('/tasks', { title, description: DESCRIPTION, assigneeId: idOf('owner') });
    made.push(task.id);
    await owner.post(`/tasks/${task.id}/comments`, { content: 'Looks *right* to me, see **step 7**:\n\n1. first\n2. second' });
    await owner.dispose();

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/tasks/${task.id}`);

    const description = page.getByTestId('task-description');
    await expect(description).toBeVisible();
    // No raw marks left in what is shown.
    await expect(description).not.toContainText('**');
    await expect(description).not.toContainText('`');
    await expect(description.locator('strong', { hasText: 'Wave 1' })).toBeVisible();
    await expect(description.locator('strong', { hasText: 'Done when:' })).toBeVisible();
    await expect(description.locator('code', { hasText: '.scratch/pramiti-rewrite/PLAN.md' })).toBeVisible();
    const items = description.locator('ul > li');
    await expect(items).toHaveCount(2);
    await expect(items.first()).toContainText('Port contracts.wire, closed_sets, write_link to pramiti.contracts.');
    await expect(description.locator('p')).toHaveCount(4);
    // A single line break stays a line break.
    await expect(description.locator('p', { hasText: 'Needs:' }).locator('br')).toHaveCount(1);

    // The comment too, with Markdown's *italic*.
    const comment = page.getByText('Looks', { exact: false }).locator('xpath=ancestor-or-self::div[1]');
    await expect(comment.locator('em', { hasText: 'right' })).toBeVisible();
    await expect(comment.locator('strong', { hasText: 'step 7' })).toBeVisible();
    await expect(page.locator('ol > li', { hasText: 'second' })).toBeVisible();

    // A board card with its description shown (a Display choice) has the words, not the marks.
    await page.goto('/tasks?view=all');
    await page.getByTestId('board-display').click();
    await page.getByRole('group', { name: 'Show on cards' }).getByRole('button', { name: 'Description' }).click();
    await page.keyboard.press('Escape');
    const preview = page.getByText(/^Wave 1 · Plan: \.scratch\/pramiti-rewrite\/PLAN\.md, step 5/).locator('visible=true');
    await expect(preview).toBeVisible();
    await expect(page.getByText(/\*\*Wave 1\*\*/)).toHaveCount(0);
  });

  test('editing shows the source, with a preview of how it will look', async ({ as }) => {
    const owner = await apiAs('owner');
    const task = await owner.post('/tasks', { title: `Markdown edit ${Date.now()}`, description: '**bold** start', assigneeId: idOf('owner') });
    made.push(task.id);
    await owner.dispose();

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/tasks/${task.id}`);
    await page.getByRole('button', { name: 'Task actions' }).click();
    await page.getByRole('menuitem', { name: /^Edit description/ }).click();
    const box = page.getByRole('textbox', { name: 'Description' });
    await expect(box).toBeFocused();
    await expect(box).toHaveValue('**bold** start');
    await box.fill('# Heading\n\n- [x] done\n- [ ] not yet');
    const preview = page.getByTestId('markdown-preview');
    await expect(preview.getByRole('heading', { name: 'Heading' })).toBeVisible();
    await expect(preview.getByRole('checkbox')).toHaveCount(2);
    await box.blur();
    await expect(page.getByTestId('task-description').getByRole('heading', { name: 'Heading' })).toBeVisible();
  });
});
