import type { Page } from '@playwright/test';
import { test, expect } from './support/fixtures';
import { apiAs } from './support/meetings';

// Stand-ups have a tab of their own in Meetings, and a stand-up can be held
// without taking attendance: the owner's decisions of 2 January 2027.

const card = (page: Page, name: string) => page.getByTestId('standing-card').filter({ has: page.getByRole('heading', { name, exact: true }) });

// Screenshots at the three widths, light and dark, only when asked for.
const SHOTS = process.env.STANDUPS_SHOTS ?? '';
const VIEWS = [
  { tag: '1280-light', theme: 'light' as const, width: 1280, height: 800 },
  { tag: '1280-dark', theme: 'dark' as const, width: 1280, height: 800 },
  { tag: '768-light', theme: 'light' as const, width: 768, height: 1024 },
  { tag: '768-dark', theme: 'dark' as const, width: 768, height: 1024 },
  { tag: '360-light', theme: 'light' as const, width: 360, height: 800, phone: 'android' as const },
  { tag: '360-dark', theme: 'dark' as const, width: 360, height: 800, phone: 'android' as const },
];

test('the Stand-ups tab lists the stand-ups, and attendance switches off and back on', async ({ as }) => {
  test.setTimeout(90_000);
  const name = `Coffee chat ${Date.now()}`;
  const owner = await as('owner');
  const page = owner.page;
  await page.goto('/meetings/standups');

  // After Calendar and before Past calls, and the page it opens is the stand-ups.
  const tabs = page.getByRole('navigation', { name: 'Meetings views' }).getByRole('link');
  const labels = (await tabs.allTextContents()).map((t) => t.trim());
  expect(labels.indexOf('Stand-ups')).toBe(labels.indexOf('Calendar') + 1);
  expect(labels.indexOf('Past calls')).toBe(labels.indexOf('Stand-ups') + 1);
  await expect(page.getByRole('link', { name: 'Stand-ups' })).toHaveAttribute('aria-current', 'page');
  const region = page.getByRole('region', { name: 'Stand-ups' });
  await expect(region.getByRole('heading', { name: 'Stand-ups', level: 2, exact: true })).toBeVisible();

  // Made with attendance off: the join window and the camera rule go with it.
  await region.getByRole('button', { name: 'New stand-up' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Name', { exact: true }).fill(name);
  await dialog.getByLabel('Time', { exact: true }).fill('16:00');
  const attendance = dialog.getByRole('switch', { name: /Take attendance/ });
  await expect(attendance).toBeChecked();
  await expect(dialog.getByRole('switch', { name: /Camera must be on/ })).toBeVisible();
  await expect(dialog.getByTestId('attend-window')).toBeVisible();
  await attendance.click();
  await expect(attendance).not.toBeChecked();
  await expect(dialog.getByRole('switch', { name: /Camera must be on/ })).toHaveCount(0);
  await expect(dialog.getByTestId('attend-window')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Create' }).click();
  await expect(dialog).toHaveCount(0);

  const coffee = card(page, name);
  await expect(coffee).toBeVisible();
  await expect(coffee.getByRole('button', { name: `Join ${name}` })).toBeVisible();
  await expect(coffee.getByRole('link', { name: `Attendance for ${name}` })).toHaveCount(0);
  await expect(coffee.getByTestId('attendance-badge')).toHaveCount(0);

  // Past calls no longer carries them.
  await page.getByRole('link', { name: 'Past calls' }).click();
  await expect(page).toHaveURL(/\/meetings\/calls$/);
  await expect(page.getByTestId('standing-card')).toHaveCount(0);
  await page.getByRole('link', { name: 'Stand-ups' }).click();

  // Switched back on, the fields and the Attendance link return.
  await card(page, name).getByRole('button', { name: `Edit ${name}` }).click();
  await expect(dialog.getByRole('switch', { name: /Take attendance/ })).not.toBeChecked();
  await dialog.getByRole('switch', { name: /Take attendance/ }).click();
  await expect(dialog.getByRole('switch', { name: /Camera must be on/ })).toBeVisible();
  await expect(dialog.getByTestId('attend-window')).toBeVisible();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(card(page, name).getByRole('link', { name: `Attendance for ${name}` })).toBeVisible();
  await expect(card(page, name).getByTestId('attendance-badge')).toBeVisible();

  if (SHOTS) {
    for (const v of VIEWS) {
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      await s.page.goto('/meetings/standups');
      await expect(card(s.page, name)).toBeVisible();
      await s.page.waitForTimeout(500);
      await s.page.screenshot({ path: `${SHOTS}/standups-${v.tag}.png` });
      await card(s.page, name).getByRole('button', { name: `Edit ${name}` }).click();
      await s.page.getByRole('dialog').getByRole('switch', { name: /Take attendance/ }).click();
      await s.page.waitForTimeout(300);
      await s.page.screenshot({ path: `${SHOTS}/standups-dialog-off-${v.tag}.png` });
    }
  }

  const api = await apiAs('owner');
  const id = (await api.get('/standing-meetings')).standingMeetings.find((m: any) => m.name === name).id;
  await api.del(`/standing-meetings/${id}`);
  await api.dispose();
});
