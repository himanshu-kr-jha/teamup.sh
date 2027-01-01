import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';
import { sectionLink } from './support/settings';

// Screenshots of the search page and a team row, for looking at: SHOTS_PHASE=before|after.
const PHASE = process.env.SHOTS_PHASE || 'after';
const DIR = `../.scratch/product-gaps-dec/qa-shots`;
const stamp = () => `${Date.now() % 1_000_000}`;
const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 375, height: 812, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 375, height: 812, phone: 'android' as const },
];

for (const v of VIEWS) {
  test(`gap shots ${v.tag}`, async ({ as }) => {
    const ch = readState().channelId;
    const owner = await apiAs('owner');
    const word = `quokka${stamp()}`;
    for (let i = 0; i < 6; i++) {
      sql(`INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
           SELECT org_id, '${ch}', '${idOf(i % 2 ? 'owner' : 'pat')}', '${word} message number ${i} with some more words to read', NOW() - interval '${i + 1} days'
           FROM channels WHERE id = '${ch}'`);
    }
    const team = await owner.post('/teams', { name: `Platform ${stamp()}`, description: 'for screenshots' });
    const olivia = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
    const page = olivia.page;
    try {
      await page.goto(`/search?q=${word}`);
      await expect(page.getByRole('list', { name: 'Search results' })).toBeVisible();
      await page.screenshot({ path: `${DIR}/${PHASE}-${v.tag}-search-page.png` });
      await page.goto('/organization');
      await sectionLink(page, 'Teams').click();
      const row = page.getByText(team.name, { exact: true }).first().locator('xpath=../..');
      await row.scrollIntoViewIfNeeded();
      await page.screenshot({ path: `${DIR}/${PHASE}-${v.tag}-team-row.png` });
    } finally {
      await owner.del(`/teams/${team.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });
}
