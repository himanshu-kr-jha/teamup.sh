import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';

// product-gaps-dec QA, gaps found by reading the diff that the written acceptance tests do not cover.

const stamp = () => `${Date.now() % 1_000_000}`;

function seedMessage(channel: string, author: string, content: string, daysAgo: number): string {
  const at = `date_trunc('day', NOW()) - interval '${daysAgo} days' + interval '12 hours'`;
  return sql(`
    WITH m AS (
      INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
      SELECT org_id, '${channel}', '${author}', '${content.replace(/'/g, "''")}', ${at}
      FROM channels WHERE id = '${channel}'
      RETURNING id)
    SELECT id FROM m`);
}

test.describe('reading history from a found message', () => {
  test('a message the reader sends while reading history is not lost from view', async ({ as }) => {
    const ch = readState().channelId;
    const word = `okapi${stamp()}`;
    const old = seedMessage(ch, idOf('pat'), `${word} written long ago`, 6);
    // Enough on the old day and the days after it that the stretch scrolls, so it is not filled up to the newest by itself.
    for (let i = 0; i < 40; i++) seedMessage(ch, idOf(i % 2 ? 'pat' : 'owner'), `${word} filler ${i} ${'padding '.repeat(30)}`, i < 20 ? 6 : 5 - (i % 4));
    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${ch}?message=${old}`);
    await expect(page.locator('[data-found="true"]').filter({ hasText: word })).toBeVisible();
    await expect(page.getByRole('button', { name: /Jump to the newest/ })).toBeVisible();

    const mine = `my own reply ${stamp()}`;
    await page.getByRole('textbox', { name: /Message/ }).fill(mine);
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    // Either the list goes to the newest and shows it, or it shows it where it is: it must not vanish.
    await expect(page.getByText(mine).first(), 'what I just sent is on screen').toBeVisible({ timeout: 5_000 });
  });
});

test.describe('team rows on a phone', () => {
  test('the rest of a team row sits behind a menu, and Rename works from it', async ({ as }) => {
    const owner = await apiAs('owner');
    const team = await owner.post('/teams', { name: `Phoneteam ${stamp()}`, description: '' });
    try {
      const olivia = await as('owner', { width: 375, height: 812, phone: 'android' });
      const page = olivia.page;
      await page.goto('/organization');
      await page.getByRole('tab', { name: 'Teams' }).click();
      const row = page.getByText(team.name, { exact: true }).first().locator('xpath=../..');
      await row.scrollIntoViewIfNeeded();
      // Two buttons and the menu fit one line.
      const heights = await Promise.all(
        ['Add member', 'Members'].map(async (n) => (await row.getByRole('button', { name: n, exact: true }).boundingBox())!.y)
      );
      expect(heights[0]).toBe(heights[1]);
      expect(await row.getByRole('button', { name: 'Rename', exact: true }).count()).toBe(0);
      await row.getByRole('button', { name: `More for the team ${team.name}` }).click();
      await page.getByRole('menuitem', { name: 'Rename' }).click();
      await expect(page.getByRole('dialog')).toBeVisible();
      await expect(page.getByRole('dialog').getByLabel('Name')).toHaveValue(team.name);
    } finally {
      await owner.del(`/teams/${team.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });
});
