import { expect, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { PEOPLE } from './support/people';

/**
 * Addresses the app does not have. /admin, the Organization screen's old name,
 * once drew a blank dark page with no way out; so did any mistyped address.
 */
test('the old /admin address opens Organization, keeping the tab it asked for', async ({ as }) => {
  const { page } = await as('owner');
  await page.goto('/admin?tab=roles');
  await expect(page).toHaveURL(/\/organization\?tab=roles$/);
  await expect(page.getByRole('heading', { name: 'Organization', level: 1 })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Roles' })).toHaveAttribute('aria-selected', 'true');

  // Somebody who may not administer still ends up somewhere, not on a blank page.
  const alice = await as('alice');
  await alice.page.goto('/admin');
  await expect(alice.page).toHaveURL(/\/chat/);
});

test('an unknown address says so inside the app, with a way home, also on a phone', async ({ as }) => {
  const { page } = await as('alice', { width: 375, height: 812, theme: 'dark', phone: 'iphone' });
  await page.goto('/no/such/page-anywhere-in-teamup');
  await expect(page.getByRole('heading', { name: 'Page not found', level: 1 })).toBeVisible();
  await expect(page.getByText('/no/such/page-anywhere-in-teamup')).toBeVisible();
  // The app's own frame is there: the bar across the top and the tabs along the bottom.
  await expect(page.getByRole('banner').getByRole('link', { name: 'Home' })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Sections', exact: true })).toBeVisible();
  expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);

  await page.getByRole('link', { name: 'Go to TeamUp home' }).click();
  await expect(page).toHaveURL(/\/chat/);
});

test('signed out, an unknown address goes to sign-in and then to the page that says so', async ({ as }) => {
  const { page } = await as('alice', { signedOut: true });
  await page.goto('/definitely-not-a-page');
  await expect(page).toHaveURL(/\/login/);
  await page.getByLabel('Email').fill(PEOPLE.alice.email);
  await page.getByLabel('Password').fill(PEOPLE.alice.password);
  await page.getByRole('button', { name: /^sign in$/i }).click();
  await expect(page.getByRole('heading', { name: 'Page not found', level: 1 })).toBeVisible();
});
