import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { readState } from './support/people';

// The search box in the top bar finds people, groups, messages, files and
// tasks, in sections, as WhatsApp's search does (owner, 27 Dec 2026). People
// typed a colleague's name into it and found nothing, as it searched messages
// and files only.
//
// What the box offers for these to find it:
// - the input is a combobox named "Search people, groups, messages, files and tasks";
// - its results are a listbox named "Search results", with a group per section
//   (People, Groups, Messages, Files, Tasks) holding options;
// - the last option is "See all messages for “...”".

const SHOTS = 'test-results/topsearch';
const stamp = () => `${Date.now() % 1_000_000}${Math.floor(Math.random() * 100)}`;
const LABEL = 'Search people, groups, messages, files and tasks';

/** The box in the top bar, on a laptop or (opened) on a phone. */
// The frame's search: in the sidebar on a computer, across the top on a phone.
const box = (page: Page) => page.locator(':is(header, aside[aria-label="Main navigation"]) input[type="search"]');
const results = (page: Page) => page.getByRole('listbox', { name: 'Search results' });
const section = (page: Page, name: string) => results(page).getByRole('group', { name });
const option = (scope: Page | Locator, name: string | RegExp) => scope.getByRole('option', { name });

/** Nothing on the page is wider than the screen. */
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

test.describe('the top-bar search finds people, groups, messages, files and tasks', () => {
  test('a colleague typed by name opens the chat with them', async ({ as }) => {
    // Sam and Ann have never talked, so the chat is made when Sam picks her.
    const sam = await as('sam');
    const page = sam.page;
    await page.goto('/calls');
    // More than "Ann": other specs leave many an Ann behind in a shared database.
    await box(page).fill('Ann Id');
    const ann = option(section(page, 'People'), /Ann Idle/);
    await expect(ann).toBeVisible();
    await page.screenshot({ path: `${SHOTS}/people-laptop.png` });
    await ann.click();
    await expect(page).toHaveURL(/\/chat\/[0-9a-f-]{36}$/);
    await expect(page.locator('h2').filter({ hasText: 'Ann Idle' })).toBeVisible();
    await expect(results(page)).toHaveCount(0);

    // The same chat the second time, found by her email, not a new one.
    const first = page.url();
    await page.goto('/calls');
    await box(page).fill('ann@e2e');
    await option(section(page, 'People'), /Ann Idle/).click();
    await expect(page).toHaveURL(first);
  });

  test('the box says what it finds, and lists yourself only as your own chat', async ({ as }) => {
    const { page } = await as('alice');
    await page.goto('/calls');
    await expect(page.getByRole('combobox', { name: LABEL })).toBeVisible();
    await box(page).fill('Alice');
    await expect(results(page)).toBeVisible();
    // Not as somebody to start a chat with; as "You", the chat with yourself.
    await expect(option(section(page, 'People'), /^Alice Archer$/)).toHaveCount(0);
    await expect(option(section(page, 'People'), /^Alice Archer \(You\)/)).toHaveCount(1);
  });

  test('a group is found by its name, with its unread count', async ({ as }) => {
    const owner = await apiAs('owner');
    const name = `kestrel-room-${stamp()}`;
    const room = await owner.post('/channels', { type: 'group', name });
    await owner.post(`/channels/${room.id}/members`, { userId: idOf('pat') });
    const pat = await apiAs('pat');
    await pat.post(`/channels/${room.id}/messages`, { content: 'anyone about?' });
    await pat.post(`/channels/${room.id}/messages`, { content: 'second one' });

    const { page } = await as('owner');
    await page.goto('/calls');
    await box(page).fill('kestrel');
    const found = option(section(page, 'Groups'), new RegExp(name));
    await expect(found).toBeVisible();
    await expect(found).toContainText('2');
    await found.click();
    await expect(page).toHaveURL(new RegExp(`/chat/${room.id}$`));
    await owner.dispose();
    await pat.dispose();
  });

  test('a task is found by its key and opens', async ({ as }) => {
    const alice = await apiAs('alice');
    const title = `Rewire the heron gauge ${stamp()}`;
    const task = await alice.post('/tasks', { title, assigneeId: idOf('alice') });
    expect(task.key, 'tasks have keys').toBeTruthy();

    const { page } = await as('alice');
    await page.goto('/calls');
    await box(page).fill(task.key);
    const found = option(section(page, 'Tasks'), new RegExp(title));
    await expect(found).toBeVisible();
    await expect(found).toContainText(task.key);
    await found.click();
    await expect(page).toHaveURL(new RegExp(`/tasks/${task.id}`));
    await alice.dispose();
  });

  test('arrow keys move through every section and Enter opens the one chosen', async ({ as }) => {
    const { page } = await as('owner');
    await page.goto('/calls');
    const input = page.getByRole('combobox', { name: LABEL });
    // More than "Mia": the Mail specs leave a Mia Mailadmin in the shared database, first in line.
    await input.fill('Mia Man');
    const mia = option(section(page, 'People'), /Mia Manager/);
    await expect(mia).toBeVisible();
    // Nothing is chosen until an arrow is pressed.
    await expect(results(page).locator('[role="option"][aria-selected="true"]')).toHaveCount(0);
    await input.press('ArrowDown');
    await expect(mia).toHaveAttribute('aria-selected', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', (await mia.getAttribute('id'))!);
    // Up from the first goes round to the last, the search page.
    await input.press('ArrowUp');
    await expect(option(results(page), /See all messages/)).toHaveAttribute('aria-selected', 'true');
    await input.press('ArrowDown');
    await input.press('Enter');
    await expect(page).toHaveURL(/\/chat\/[0-9a-f-]{36}$/);
    await expect(page.locator('h2').filter({ hasText: 'Mia Manager' })).toBeVisible();

    // With nothing chosen, Enter is the search page, as before.
    await input.fill('Mia Man');
    await expect(mia).toBeVisible();
    await input.press('Enter');
    await expect(page).toHaveURL(/\/search\?q=Mia(\+|%20)Man$/);

    // Escape closes it.
    await input.fill('Mia');
    await expect(results(page)).toBeVisible();
    await input.press('Escape');
    await expect(results(page)).toHaveCount(0);
  });

  test('messages and files are still found, after people and groups', async ({ as }) => {
    const word = `marmot${stamp()}`;
    const owner = await apiAs('owner');
    const { channelId } = readState();
    await owner.post(`/channels/${channelId}/messages`, { content: `the ${word} report is ready` });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${channelId}`);
    await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({ name: `${word}-notes.txt`, mimeType: 'text/plain', buffer: Buffer.from('notes') });
    await expect(page.getByText(/Attached\. Press Send to share/)).toBeVisible({ timeout: 30_000 });
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(page.getByText(`${word}-notes.txt`).last()).toBeVisible();

    await page.goto('/calls');
    await box(page).fill(word);
    await expect(option(section(page, 'Messages'), new RegExp(`${word} report`))).toBeVisible();
    await expect(option(section(page, 'Files'), new RegExp(`${word}-notes.txt`))).toBeVisible();
    // The sections come in their order.
    const names = await results(page).getByRole('group').evaluateAll((gs) => gs.map((g) => document.getElementById(g.getAttribute('aria-labelledby') ?? '')?.textContent));
    expect(names.indexOf('Messages')).toBeLessThan(names.indexOf('Files'));
    await option(section(page, 'Messages'), new RegExp(`${word} report`)).click();
    await expect(page).toHaveURL(new RegExp(`/chat/${channelId}\\?message=`));
    await owner.dispose();
  });

  test('on a phone the box opens across the header and finds people', async ({ as }) => {
    const { page } = await as('alice', { phone: 'iphone' });
    await page.goto('/chat');
    await page.locator('header').getByRole('button', { name: LABEL }).click();
    const input = page.getByRole('combobox', { name: LABEL });
    await expect(input).toBeFocused();
    await input.fill('Pat');
    const pat = option(section(page, 'People'), /Pat Platform/);
    await expect(pat).toBeVisible();
    expect(await noSideways(page)).toBe(true);
    await page.screenshot({ path: `${SHOTS}/people-phone.png` });
    await pat.click();
    await expect(page).toHaveURL(/\/chat\/[0-9a-f-]{36}$/);
    await expect(input).toBeHidden();
  });

  test('the results, dark, on a laptop and a phone', async ({ as }) => {
    const owner = await apiAs('owner');
    const word = `pelican${stamp()}`;
    const room = await owner.post('/channels', { type: 'group', name: `pelican-${stamp()}` });
    await owner.post(`/channels/${readState().channelId}/messages`, { content: `the ${word} plan for Pat` });
    await owner.post('/tasks', { title: `Pelican ${word} launch`, assigneeId: idOf('pat') });

    const laptop = await as('owner', { theme: 'dark' });
    await laptop.page.goto('/calls');
    await box(laptop.page).fill('pelican');
    await expect(option(section(laptop.page, 'Groups'), new RegExp(room.name))).toBeVisible();
    await expect(section(laptop.page, 'Messages')).toBeVisible();
    await expect(section(laptop.page, 'Tasks')).toBeVisible();
    await laptop.page.screenshot({ path: `${SHOTS}/sections-laptop-dark.png` });

    const phone = await as('owner', { phone: 'android', theme: 'dark' });
    await phone.page.goto('/chat');
    await phone.page.locator('header').getByRole('button', { name: LABEL }).click();
    await box(phone.page).fill('pelican');
    await expect(section(phone.page, 'Tasks')).toBeVisible();
    expect(await noSideways(phone.page)).toBe(true);
    await phone.page.screenshot({ path: `${SHOTS}/sections-phone-dark.png` });
    await owner.dispose();
  });
});
