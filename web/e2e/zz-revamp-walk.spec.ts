import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { expect, settled, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { apiAs, createCall, idOf } from './support/meetings';

/**
 * Round one of the new look, ticket 14: every main screen at a phone, a tablet
 * and a laptop width, light and dark, has to pass the cheap layout checks
 * (nothing scrolls sideways, nothing runs off the screen), and the main jobs
 * can be done with only the keyboard. The shots are for the person who reads them.
 */

const OUT = process.env.E2E_SHOTS_DIR ? path.join(process.env.E2E_SHOTS_DIR, 'revamp') : path.resolve('revamp-walk');
mkdirSync(OUT, { recursive: true });

const SCREENS: { id: string; path: string }[] = [
  { id: 'activity', path: '/activity' },
  { id: 'chat', path: '/chat' },
  { id: 'mail', path: '/mail' },
  { id: 'meetings', path: '/meetings' },
  { id: 'past-calls', path: '/meetings/calls' },
  { id: 'tasks', path: '/tasks' },
  { id: 'drive', path: '/drive' },
  { id: 'settings', path: '/settings' },
  { id: 'organization', path: '/organization' },
];
const WIDTHS = [
  { name: '360', width: 360, height: 780 },
  { name: '768', width: 768, height: 1024 },
  { name: '1280', width: 1280, height: 800 },
] as const;
const THEMES = ['light', 'dark'] as const;

for (const size of WIDTHS) {
  for (const theme of THEMES) {
    test(`every main screen at ${size.name} wide, ${theme}, fits the screen`, async ({ as }) => {
      test.setTimeout(180_000);
      const { page } = await as('owner', { width: size.width, height: size.height, theme });
      const found: string[] = [];
      for (const screen of SCREENS) {
        await page.goto(screen.path);
        await expect(page.getByRole('main')).toBeVisible();
        await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*\bdark\b)/);
        // Loading rows and late banners have had their moment.
        await page.waitForTimeout(700);
        await settled(page);
        await page.screenshot({ path: path.join(OUT, `${screen.id}__${size.name}__${theme}.png`) });
        const report = await layoutProblems(page, { phone: size.width < 768 });
        found.push(...report.problems.map((p) => `${screen.id}: ${p}`));
      }
      writeFileSync(path.join(OUT, `layout__${size.name}__${theme}.txt`), `${found.join('\n') || 'none'}\n`);
      expect(found, 'layout problems').toEqual([]);
    });
  }
}

/** Presses Tab until the thing has the focus, as somebody without a mouse would. */
async function tabTo(page: Page, target: Locator, most = 120) {
  for (let i = 0; i < most; i++) {
    if (await target.evaluate((el) => el === document.activeElement).catch(() => false)) return;
    await page.keyboard.press('Tab');
  }
  await expect(target, `reached with Tab within ${most} presses`).toBeFocused();
}

test.describe('the main jobs with only the keyboard', () => {
  test('send a message', async ({ as }) => {
    const alice = await apiAs('alice');
    const dm = await alice.post('/channels/direct', { userId: idOf('owner') });
    await alice.dispose();
    const { page } = await as('owner');
    await page.goto(`/chat/${dm.id}`);
    const box = page.getByRole('textbox', { name: 'Message', exact: true });
    await expect(box).toBeVisible();
    await tabTo(page, box);
    const words = `Sent with the keys ${Date.now() % 100_000}`;
    await page.keyboard.type(words);
    await page.keyboard.press('Enter');
    await expect(page.getByRole('main').getByText(words, { exact: true })).toBeVisible();
    await expect(box).toHaveValue('');
  });

  test('create a task', async ({ as }) => {
    const { page } = await as('owner');
    await page.goto('/tasks');
    const button = page.getByRole('button', { name: 'New task', exact: true });
    await expect(button).toBeVisible();
    await tabTo(page, button);
    // The focus ring is drawn, so somebody can see where they are.
    expect(await button.evaluate((el) => getComputedStyle(el).boxShadow !== 'none' || getComputedStyle(el).outlineStyle !== 'none')).toBe(true);
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'New task' });
    await expect(dialog).toBeVisible();
    const title = `Keyboard task ${Date.now() % 100_000}`;
    await expect(dialog.getByLabel('Title')).toBeFocused();
    await page.keyboard.type(title);
    await tabTo(page, dialog.getByRole('button', { name: 'Create task' }), 40);
    await page.keyboard.press('Enter');
    await expect(dialog).toBeHidden();
    // Made, whichever saved view the board is on.
    const owner = await apiAs('owner');
    await expect
      .poll(async () => JSON.stringify(await owner.get(`/tasks?search=${encodeURIComponent(title)}`)))
      .toContain(title);
    await owner.dispose();
  });

  test('join a call and leave it', async ({ as }) => {
    test.setTimeout(90_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Keys only ${Date.now()}`, [idOf('alice')]);
    await owner.dispose();
    const { page } = await as('owner');
    await page.goto(`/calls/${call.id}`);
    const leave = page.getByRole('button', { name: 'Leave the call' }).first();
    const join = page.getByRole('button', { name: /^Join( now)?$/ });
    await expect(leave.or(join).first()).toBeVisible({ timeout: 30_000 });
    if (await join.isVisible()) {
      await tabTo(page, join, 60);
      await page.keyboard.press('Enter');
    }
    await expect(leave).toBeVisible({ timeout: 30_000 });
    await tabTo(page, leave, 60);
    await page.keyboard.press('Enter');
    await expect(leave).toBeHidden({ timeout: 20_000 });
  });
});
