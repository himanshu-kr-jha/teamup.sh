import type { Page } from '@playwright/test';
import { expect, test, openTasks } from './support/fixtures';
import { apiAs, sql } from './support/meetings';
import { BASE_URL } from './support/api';
import { sectionLink } from './support/settings';

// product-gaps-dec section 4: rename the organization from the UI and show
// its subdomain; rename a team from its row.
//
// Written before the build, from the spec alone. What the page has to offer
// for these to find it: on Organization > Appearance a first card headed
// "Organization" with a "Name" field and the subdomain in a code chip, the
// name saved with "Save changes" on the section's one Save bar; on each team row a "Rename" button opening a dialog with Name and
// Description.

const SHOTS = 'test-results/rename';
const stamp = () => `${Date.now() % 1_000_000}`;
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);
// A logo, because the name beside it is only the organization's once it has one.
const LOGO =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

/** The one Save bar of the section, which saves the name with the colour and logo. */
const saveBar = (page: Page) => page.getByRole('region', { name: 'Unsaved changes' });
const orgCard = (page: Page) =>
  page.getByRole('region', { name: 'Appearance and logo', exact: true }).filter({ has: page.getByRole('heading', { name: 'Organization', exact: true }) });
/** A team's row on Organization > Teams: the block holding its name, its lines and its buttons. */
const teamRow = (page: Page, name: string) =>
  page.getByText(name, { exact: true }).first().locator('xpath=../..');

async function openAppearance(page: Page) {
  await page.goto('/organization');
  await sectionLink(page, 'Appearance and logo').click();
  await expect(orgCard(page)).toBeVisible();
}

async function openTeams(page: Page) {
  await page.goto('/organization');
  await sectionLink(page, 'Teams').click();
}

test.describe('renaming the organization', () => {
  test('the organization is renamed from Appearance, and its subdomain is shown', async ({ as, browser }) => {
    const owner = await apiAs('owner');
    const before = (await owner.get('/org')).name as string;
    const subdomain = sql(`SELECT subdomain FROM organizations WHERE id = (SELECT org_id FROM users WHERE email = 'owner@e2e.test')`);
    await owner.ctx.put('/api/org/branding', { data: { color: '', logo: LOGO } });
    const renamed = `Acme Labs ${stamp()}`;
    try {
      const olivia = await as('owner');
      const page = olivia.page;
      await openAppearance(page);
      const card = orgCard(page);
      await expect(card.getByLabel('Name', { exact: true })).toHaveValue(before);
      await expect(card.getByText(subdomain, { exact: true })).toBeVisible();
      await expect(card.getByText('Chosen at setup. It cannot be changed here.')).toBeVisible();

      await card.getByLabel('Name', { exact: true }).fill(`  ${renamed}  `);
      await saveBar(page).getByRole('button', { name: 'Save changes' }).click();
      // Exactly the toast: for a moment the toast library also announces it to screen
      // readers as "Notification Organization renamed.", and a loose match finds both.
      await expect(page.getByText('Organization renamed.', { exact: true })).toBeVisible();
      const nav = page.getByRole('complementary', { name: 'Main navigation' });
      await expect(nav.getByText(renamed, { exact: true })).toBeVisible();

      const stranger = await browser.newContext();
      const login = await stranger.newPage();
      await login.goto(`${BASE_URL}/login`);
      await expect(login.getByText(renamed, { exact: true })).toBeVisible();
      await stranger.close();
    } finally {
      await owner.patch('/org', { name: before });
      await owner.ctx.put('/api/org/branding', { data: { color: '', logo: '' } });
      await owner.dispose();
    }
  });

  test('only whoever holds org.settings sees the organization name', async ({ as }) => {
    const alice = await as('alice');
    const page = alice.page;
    // Whether or not a member may open Organization at all, it offers her neither.
    await page.goto('/organization');
    await page.waitForLoadState('networkidle');
    await expect(sectionLink(page, 'Appearance and logo')).toHaveCount(0);
    await expect(page.getByText('Chosen at setup. It cannot be changed here.')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Organization', exact: true, level: 3 })).toHaveCount(0);
  });
});

test.describe('renaming a team', () => {
  test("a team is renamed from its row, and a taken name is said under the field", async ({ as }) => {
    const owner = await apiAs('owner');
    const first = `Throwaway ${stamp()}`;
    const team = await owner.post('/teams', { name: first });
    const renamed = `Renamed ${stamp()}`;
    try {
      const olivia = await as('owner');
      const page = olivia.page;
      await openTeams(page);
      await teamRow(page, first).getByRole('button', { name: 'Rename', exact: true }).click();
      let dialog = page.getByRole('dialog');
      await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue(first);
      await dialog.getByLabel('Name', { exact: true }).fill(renamed);
      await dialog.getByLabel(/^Description/).fill('Does the renaming');
      await dialog.getByRole('button', { name: /^(Rename|Save)/ }).click();
      await expect(dialog).toBeHidden();
      await expect(teamRow(page, renamed)).toContainText('Does the renaming');
      await expect(page.getByText(first, { exact: true })).toHaveCount(0);

      // The task overview's team filter has the new name. Tasks opens on the
      // board, which shows a team filter only to somebody running two teams.
      await openTasks(page, '?tab=overview');
      await page.getByRole('combobox', { name: 'Filter by team' }).click();
      await page.getByRole('combobox', { name: 'Search teams' }).fill(renamed);
      await expect(page.getByRole('option', { name: renamed })).toBeVisible();
      await page.keyboard.press('Escape');

      // A taken name is said under the field.
      await openTeams(page);
      await teamRow(page, renamed).getByRole('button', { name: 'Rename', exact: true }).click();
      dialog = page.getByRole('dialog');
      const name = dialog.getByLabel('Name', { exact: true });
      await name.fill('Backend');
      await dialog.getByRole('button', { name: /^(Rename|Save)/ }).click();
      await expect(dialog).toBeVisible();
      const message = 'There is already a team called “Backend”.';
      await expect(dialog.getByText(message)).toBeVisible();
      await expect(name).toHaveAttribute('aria-invalid', 'true');
      await expect(dialog.getByRole('alert').filter({ hasText: message })).toHaveCount(0);
      olivia.problems.splice(0, olivia.problems.length, ...olivia.problems.filter((p) => !/status of 409/.test(p)));
    } finally {
      await owner.del(`/teams/${team.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });

  test("a team's manager may rename their teams and no others", async ({ as }) => {
    const mia = await as('mia');
    const page = mia.page;
    await openTeams(page);
    await expect(teamRow(page, 'Backend').getByRole('button', { name: 'Rename', exact: true })).toBeVisible();
    await expect(teamRow(page, 'Platform').getByRole('button', { name: 'Rename', exact: true })).toBeVisible();
    await expect(teamRow(page, 'Sales').getByRole('button', { name: 'Rename', exact: true })).toHaveCount(0);
  });

  test('renaming on a phone, dark', async ({ as }) => {
    const owner = await apiAs('owner');
    const subdomain = sql(`SELECT subdomain FROM organizations WHERE id = (SELECT org_id FROM users WHERE email = 'owner@e2e.test')`);
    const throwaway = await owner.post('/teams', { name: `Phone team ${stamp()}` });
    try {
      const olivia = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
      const page = olivia.page;
      await openAppearance(page);
      const card = orgCard(page);
      const chip = card.getByText(subdomain, { exact: true });
      await expect(chip).toBeVisible();
      const chipLook = await chip.evaluate((el) => {
        const s = getComputedStyle(el);
        return { font: s.fontFamily, color: s.color, bg: s.backgroundColor };
      });
      expect(chipLook.font, 'the subdomain is in a monospace chip').toMatch(/mono/i);
      expect(chipLook.color).not.toBe(chipLook.bg);
      await card.getByLabel('Name', { exact: true }).fill('N'.repeat(100));
      for (const el of [card.getByLabel('Name', { exact: true }), chip, saveBar(page).getByRole('button', { name: 'Save changes' })]) {
        const box = await el.boundingBox();
        expect(box!.x).toBeGreaterThanOrEqual(0);
        expect(box!.x + box!.width).toBeLessThanOrEqual(375);
      }
      expect(await noSideways(page)).toBe(true);
      await page.screenshot({ path: `${SHOTS}/organization-card-phone-dark.png` });

      await openTeams(page);
      await teamRow(page, throwaway.name).getByRole('button', { name: 'Rename', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByLabel('Name', { exact: true }).fill('T'.repeat(100));
      await expect(dialog.getByRole('button', { name: /^(Rename|Save)/ })).toBeInViewport();
      expect(await noSideways(page)).toBe(true);
      await page.screenshot({ path: `${SHOTS}/rename-team-phone-dark.png` });
    } finally {
      await owner.del(`/teams/${throwaway.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });
});
