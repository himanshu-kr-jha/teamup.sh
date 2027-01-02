import type { Page } from '@playwright/test';
import { expect, test, openTasks } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';
import { sectionLink } from './support/settings';

// product-gaps-dec QA: screenshots of every changed screen at desktop and 375px, light and dark,
// written to test-results/qa-shots for a person to look at. The assertions only guard against
// sideways scrolling; the looking is by eye.

const DIR = 'test-results/qa-shots';
const stamp = () => `${Date.now() % 1_000_000}`;
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 375, height: 812, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 375, height: 812, phone: 'android' as const },
];

function seed(channel: string, author: string, content: string, daysAgo: number, replyTo?: string): string {
  const at = `date_trunc('day', NOW()) - interval '${daysAgo} days' + interval '12 hours'`;
  return sql(`
    WITH m AS (
      INSERT INTO messages (org_id, channel_id, user_id, content, created_at, reply_to)
      SELECT org_id, '${channel}', '${author}', '${content.replace(/'/g, "''")}', ${at}, ${replyTo ? `'${replyTo}'` : 'NULL'}
      FROM channels WHERE id = '${channel}'
      RETURNING id)
    SELECT id FROM m`);
}

for (const v of VIEWS) {
  test.describe(`qa shots ${v.tag}`, () => {
    test('search, found message, forms, org, teams, calls, tasks', async ({ as }) => {
      test.setTimeout(240_000);
      const ch = readState().channelId;
      const owner = await apiAs('owner');
      const word = `quokka${stamp()}`;
      const root = seed(ch, idOf('pat'), `${word} root from the old days, a message long enough to need a second line when the screen is narrow`, 4);
      seed(ch, idOf('owner'), `${word} reply deep in a thread`, 4, root);
      for (let i = 0; i < 8; i++) seed(ch, idOf(i % 2 ? 'owner' : 'pat'), `${word} message number ${i}`, 2 + (i % 3));
      const task = await owner.post('/tasks', { title: `QA presence task ${stamp()}`, assigneeId: idOf('pat'), dueDate: new Date(Date.now() + 3 * 864e5).toISOString() });
      const throwaway = await owner.post('/teams', { name: `QA team ${stamp()}`, description: 'for screenshots' });
      const olivia = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = olivia.page;
      const shot = async (name: string) => {
        expect(await noSideways(page), `${name}: no sideways scroll`).toBe(true);
        await page.screenshot({ path: `${DIR}/${v.tag}-${name}.png` });
      };
      try {
        // search page and filters
        await page.goto(`/search?q=${word}`);
        await expect(page.getByRole('list', { name: 'Search results' })).toBeVisible();
        await shot('search-page');
        const filters = page.getByRole('button', { name: /^Filters/ });
        if (await filters.isVisible()) {
          await filters.click();
          await expect(page.getByRole('dialog')).toBeVisible();
          await shot('search-filters');
          await page.keyboard.press('Escape');
        }
        await page.goto(`/search?q=${word}&from=2999-01-01`);
        await shot('search-empty-or-error');

        // header box dropdown (a phone has no box in the header, only the search page)
        await page.goto('/chat');
        const box = page.getByRole('combobox', { name: 'Search people, groups, messages, files and tasks' });
        if (await box.isVisible().catch(() => false)) {
          await box.fill(word);
          await page.getByRole('option', { name: /See all messages/ }).waitFor();
          await shot('search-dropdown');
        }

        // found message opens in place, from the search page
        await page.goto(`/search?q=${word}`);
        await page.getByRole('list', { name: 'Search results' }).getByRole('listitem').filter({ hasText: 'root from the old days' }).first().click();
        await expect(page.locator('[data-found="true"]').first()).toBeVisible();
        await page.waitForTimeout(500);
        await shot('found-message');

        // create channel with a taken name
        await page.goto('/chat');
        await page.getByRole('button', { name: 'New conversation' }).click();
        await page.getByRole('menuitem', { name: 'New channel' }).click();
        const dlg = page.getByRole('dialog');
        await dlg.getByLabel('Name').fill('e2e-room');
        await dlg.getByRole('button', { name: /create/i }).last().click();
        await expect(dlg.locator('[aria-invalid="true"]').first()).toBeVisible();
        await shot('channel-taken-name');
        olivia.problems.splice(0, olivia.problems.length, ...olivia.problems.filter((p) => !p.includes('409')));
        await page.keyboard.press('Escape');

        // organization card and team rename
        await page.goto('/organization');
        await sectionLink(page, 'Appearance and logo').click();
        await expect(page.getByRole('heading', { name: 'Organization', exact: true, level: 3 })).toBeVisible();
        await shot('org-appearance');
        // On a phone the list is a page of its own, so the way to Teams is through the address.
        await page.goto('/organization?tab=teams');
        const row = page.getByText(throwaway.name, { exact: true }).first().locator('xpath=../..');
        await row.scrollIntoViewIfNeeded();
        await shot('teams-list');
        await row.getByRole('button', { name: 'Rename', exact: true }).click();
        const rd = page.getByRole('dialog');
        await rd.getByLabel('Name').fill('Engineering');
        await rd.getByRole('button', { name: /^(Rename|Save)$/ }).click();
        await page.waitForTimeout(600);
        await shot('team-rename-dialog');
        await page.keyboard.press('Escape');

        // calls list
        await page.goto('/calls');
        await expect(page.getByRole('combobox', { name: /channel/i })).toBeVisible();
        await shot('calls-list');

        // tasks board and detail
        await openTasks(page, '?tab=board');
        await page.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: /^Everything/ }).click();
        await page.getByTestId('task-card').filter({ hasText: task.title, visible: true }).first().scrollIntoViewIfNeeded();
        await shot('task-board');
        await page.goto(`/tasks/${task.id}`);
        await expect(page.getByTestId('prop-assignee')).toBeVisible();
        await shot('task-detail');
      } finally {
        await owner.del(`/tasks/${task.id}`).catch(() => undefined);
        await owner.del(`/teams/${throwaway.id}`).catch(() => undefined);
        await owner.dispose();
      }
    });
  });
}
