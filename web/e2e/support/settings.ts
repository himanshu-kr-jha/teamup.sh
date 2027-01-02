import type { Page } from '@playwright/test';
import { expect } from './fixtures';

/**
 * The grouped list on the left of Settings and Organization (on a phone, the
 * list page itself). Every section is a link in it; the open one is marked
 * aria-current="page".
 */
export const settingsNav = (page: Page) => page.getByRole('navigation', { name: 'Settings sections' });

/** One section's link in that list, by its exact name. */
export const sectionLink = (page: Page, name: string) => settingsNav(page).getByRole('link', { name, exact: true });

/** A person's row on Organization > Members (a card on a phone), found by any text in it such as their email. */
export const memberRow = (page: Page, text: string) =>
  page.getByRole('list', { name: 'Members' }).getByRole('listitem').filter({ hasText: text });

/** The menu at the end of a member's row, which holds what can be done to them. */
export const memberMenuButton = (page: Page, name: string) => page.getByRole('button', { name: `Actions for ${name}`, exact: true });

/** Opens a member's row menu by their name and picks one action: Edit, Assign role, Reset password, Recovery email or Deactivate…. */
export async function memberAction(page: Page, name: string, action: string) {
  const menu = memberMenuButton(page, name);
  await menu.scrollIntoViewIfNeeded();
  await menu.click();
  await page.getByRole('menuitem', { name: action, exact: true }).click();
}

/**
 * The open section is this one: its title is the page heading, and, where the
 * list is on screen beside it (not on a phone), its link is the current page.
 */
export async function expectSection(page: Page, name: string) {
  await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
  if (await settingsNav(page).isVisible()) await expect(sectionLink(page, name)).toHaveAttribute('aria-current', 'page');
}

/**
 * Moves to one of Organization, Mail's sub-pages without leaving the page: on a laptop they are
 * links under Mail in the settings list (MailAdmin board), on a phone a row of tabs.
 */
export async function toMailSubPage(page: Page, name: string) {
  const link = page.getByRole('list', { name: 'Mail sections' }).getByRole('link', { name, exact: true });
  const tab = page.getByRole('tablist', { name: 'Mail sections' }).getByRole('tab', { name, exact: true });
  await expect(link.or(tab)).toBeVisible();
  if (await link.isVisible()) {
    await link.click();
    await expect(link).toHaveAttribute('aria-current', 'page');
  } else {
    await tab.click();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
  }
}
