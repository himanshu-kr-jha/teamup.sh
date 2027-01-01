import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';
import { sectionLink } from './support/settings';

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
  test('the actions of a team row take two lines, not three', async ({ as }) => {
    const owner = await apiAs('owner');
    const team = await owner.post('/teams', { name: `Phoneteam ${stamp()}`, description: '' });
    try {
      const olivia = await as('owner', { width: 375, height: 812, phone: 'android' });
      const page = olivia.page;
      await page.goto('/organization');
      await sectionLink(page, 'Teams').click();
      const row = page.getByText(team.name, { exact: true }).first().locator('xpath=../..');
      await row.scrollIntoViewIfNeeded();
      const tops = new Set<number>();
      for (const name of ['Rename', 'Set manager', 'Move', 'Add member', 'Members', `Delete the team ${team.name}`]) {
        const box = await row.getByRole('button', { name, exact: true }).boundingBox();
        expect(box, `${name} is on screen`).not.toBeNull();
        expect(box!.x + box!.width).toBeLessThanOrEqual(375);
        tops.add(Math.round(box!.y));
      }
      // The icon buttons share a line, and the words and the bin share the next.
      expect(tops.size).toBeLessThanOrEqual(2);
    } finally {
      await owner.del(`/teams/${team.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });
});
