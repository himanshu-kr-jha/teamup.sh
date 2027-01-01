import { expect, type Locator, type Page } from '@playwright/test';

/**
 * The app frame of round one's new look: on a computer, the sidebar with the
 * account menu at its foot; on a phone, the tabs along the bottom with More.
 * The account menu's entries (availability, theme, settings, leave, signing
 * out) are in More on a phone.
 */

/** Activity, the notifications: a row of the sidebar, a tab, or the bell in a phone's header. */
export const activity = (page: Page): Locator => page.getByRole('button', { name: /^Activity\b/ });

/** Opens the account menu on a computer, or More on a phone; says which. */
export async function openAccount(page: Page): Promise<'menu' | 'more'> {
  const account = page.getByRole('button', { name: 'Your account' });
  const more = page.getByRole('navigation', { name: 'Sections', exact: true }).getByRole('button', { name: 'More' });
  // Whichever the frame shows, once the page has drawn it.
  await expect(account.or(more).first()).toBeVisible();
  if (await account.isVisible()) {
    await account.click();
    return 'menu';
  }
  await more.click();
  return 'more';
}

/** An entry of the account menu on a computer, or of More on a phone, with the menu open. */
export async function accountEntry(page: Page, name: string | RegExp): Promise<Locator> {
  const where = await openAccount(page);
  if (where === 'menu') return page.getByRole('menuitem', { name });
  const more = page.getByRole('dialog', { name: 'More' });
  return more.getByRole('link', { name }).or(more.getByRole('button', { name }));
}

/** Signs out the way a person does, from the account menu or More. */
export async function signOut(page: Page) {
  await (await accountEntry(page, 'Sign out')).click();
}

/** Opens the dialog for your availability, from the account menu or More. */
export async function openAvailability(page: Page) {
  await (await accountEntry(page, 'Set your availability')).click();
}
