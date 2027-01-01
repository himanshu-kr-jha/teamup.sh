import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { signOut } from './support/frame';

/**
 * The app frame of round one's new look (tickets 05 and 71), as it draws: the
 * places line up, whichever kind of control each one is. Activity opens the
 * notifications in place for now, so it is a button where the others are
 * links, and once sat 2 pixels off in the sidebar and drew a smaller bell on
 * a phone.
 */

/** Each place's icon and word as drawn: the word is the visible one, not a count or what only a screen reader hears. */
async function boxes(items: Locator) {
  return items.evaluateAll((els) =>
    els.map((el) => {
      const icon = el.querySelector('svg')!.getBoundingClientRect();
      const word = Array.from(el.querySelectorAll('span')).find(
        (s) => s.children.length === 0 && s.textContent?.trim() && !s.closest('[aria-hidden="true"]') && !s.classList.contains('sr-only')
      )!;
      return {
        name: word.textContent!.trim(),
        top: Math.round(word.getBoundingClientRect().top),
        x: Math.round(icon.x),
        y: Math.round(icon.y),
        w: Math.round(icon.width),
        h: Math.round(icon.height),
      };
    })
  );
}

const sidebarPlaces = (page: Page) => page.getByRole('navigation', { name: 'Main', exact: true }).locator(':scope > a, :scope > button');

test('the sidebar’s places start at one edge with icons of one size, Activity too', async ({ as }) => {
  const { page } = await as('alice', { width: 1280, height: 800 });
  await page.goto('/tasks');
  const places = sidebarPlaces(page);
  await expect(places.first()).toBeVisible();
  const icons = await boxes(places);
  // Mail only for somebody with a mailbox, which another spec may have given her.
  const mail = icons.some((i) => i.name === 'Mail') ? ['Mail'] : [];
  expect(icons.map((i) => i.name)).toEqual(['Activity', 'Chat', ...mail, 'Meetings', 'Tasks', 'Drive']);
  expect(new Set(icons.map((i) => i.x)).size, JSON.stringify(icons)).toBe(1);
  expect(new Set(icons.map((i) => `${i.w}x${i.h}`)).size, JSON.stringify(icons)).toBe(1);
});

test('on a phone every tab has an icon of one size and its word on the same line', async ({ as }) => {
  const { page } = await as('alice', { width: 360, height: 760, phone: 'iphone' });
  await page.goto('/tasks');
  const tabs = page.getByRole('navigation', { name: 'Sections', exact: true }).locator('a, button');
  await expect(tabs.first()).toBeVisible();
  const icons = await boxes(tabs);
  // With a mailbox, Mail takes Activity's tab.
  const names = icons.some((i) => i.name === 'Mail') ? ['Chat', 'Mail'] : ['Activity', 'Chat'];
  expect(icons.map((i) => i.name)).toEqual([...names, 'Meetings', 'Tasks', 'More']);
  expect(new Set(icons.map((i) => `${i.w}x${i.h}`)).size, JSON.stringify(icons)).toBe(1);
  expect(new Set(icons.map((i) => i.y)).size, JSON.stringify(icons)).toBe(1);
  expect(new Set(icons.map((i) => i.top)).size, JSON.stringify(icons)).toBe(1);
});

test('the tab names the page, and says plain TeamUp again once signed out', async ({ as }) => {
  const { page } = await as('alice', { width: 1280, height: 800 });
  await page.goto('/tasks');
  await expect(page).toHaveTitle('Tasks - TeamUp');
  await page.goto('/drive');
  await expect(page).toHaveTitle('Drive - TeamUp');
  await signOut(page);
  await expect(page).toHaveURL(/\/login/);
  await expect(page).toHaveTitle('TeamUp');
});
