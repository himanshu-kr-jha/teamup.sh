import type { Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { ensureMember, sql } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// Your own chat (owner, 27 Dec 2026): everybody has a chat with themselves,
// "<name> (You)", pinned at the top of their conversations and found by the
// top-bar search, as WhatsApp's "Message yourself". A file sent there is in
// their Drive too, in "Sent to myself", counted once.
//
// Each test makes its own new person, so their own chat and their Drive start
// empty and no test depends on another.

const SHOTS = 'test-results/selfchat';

/** The box in the top bar, on a laptop. */
// The frame's search: in the sidebar on a computer, across the top on a phone.
const box = (page: Page) => page.locator(':is(header, aside[aria-label="Main navigation"]) input[type="search"]');
const people = (page: Page) => page.getByRole('listbox', { name: 'Search results' }).getByRole('group', { name: 'People' });
const driveRow = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
/** Nothing on the page is wider than the screen. */
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

let serial = 0;

/** A new member of the organization, with a name nobody else has. */
async function newPerson(): Promise<{ person: Person & { key: string }; first: string; id: string }> {
  const stamp = `${Date.now() % 1_000_000}${serial++}`;
  // Letters only: the search matches the start of a word.
  const first = `Wren${stamp.replace(/\d/g, (d) => 'abcdefghij'[Number(d)])}`;
  const person = { key: `self-${stamp}`, name: `${first} Self`, email: `self-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  return { person, first, id };
}

test.describe('your own chat', () => {
  test('found by your own name in the top bar, it keeps a note and a file, and the file is in Drive', async ({ as }) => {
    const { person, first } = await newPerson();
    const { page } = await as(person);
    await page.goto('/calls');

    // Your own name finds you, first among the people.
    await box(page).fill(first);
    const you = people(page).getByRole('option', { name: /\(You\)/ });
    await expect(you).toBeVisible();
    await expect(people(page).getByRole('option').first()).toHaveAccessibleName(/\(You\)/);
    await expect(you).toContainText('Message yourself');
    await page.screenshot({ path: `${SHOTS}/search-you-laptop.png` });
    await you.click();
    await expect(page).toHaveURL(/\/chat\/[0-9a-f-]{36}$/);
    const chatUrl = page.url();
    await expect(page.locator('h2').filter({ hasText: `${person.name} (You)` })).toBeVisible();
    await expect(page.getByText('Notes to yourself, files kept in Drive')).toBeVisible();

    // Nobody to call, nothing to set up.
    await expect(page.getByRole('button', { name: 'Start a call' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Channel details' })).toHaveCount(0);

    // Pinned at the top of the conversations.
    const list = page.locator('aside').getByRole('group');
    await expect(list.first()).toHaveAccessibleName('Your own chat');
    await expect(list.first().getByRole('button')).toContainText(`${person.name} (You)`);

    // A note.
    const composer = page.getByRole('textbox', { name: 'Message' });
    await expect(composer).toHaveAttribute('placeholder', 'Message yourself');
    await composer.fill('buy milk on the way home');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(page.getByText('buy milk on the way home')).toBeVisible();

    // A file.
    const fileName = `${first.toLowerCase()}-receipt.txt`;
    await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({ name: fileName, mimeType: 'text/plain', buffer: Buffer.from('a receipt to keep') });
    await expect(page.getByText(/Attached\. Press Send to share/)).toBeVisible({ timeout: 30_000 });
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(page.getByRole('main').getByText(fileName).first()).toBeVisible();
    await expect(page.getByText('Sending…')).toHaveCount(0);
    await page.screenshot({ path: `${SHOTS}/chat-laptop.png` });

    // The same chat the second time, found by "you".
    await page.goto('/calls');
    await box(page).fill('you');
    await people(page).getByRole('option', { name: /\(You\)/ }).click();
    await expect(page).toHaveURL(chatUrl);

    // In Drive, in "Sent to myself".
    await page.goto('/drive');
    await expect(driveRow(page, 'Sent to myself')).toBeVisible();
    await driveRow(page, 'Sent to myself').getByRole('link', { name: 'Sent to myself', exact: true }).click();
    await expect(page).toHaveURL(/\/drive\/folder\/[0-9a-f-]{36}$/);
    await expect(driveRow(page, fileName)).toBeVisible();
    await page.screenshot({ path: `${SHOTS}/drive-laptop.png` });
  });

  test('the new chat dialog offers you first', async ({ as }) => {
    const { person } = await newPerson();
    const { page } = await as(person);
    await page.goto('/chat');
    await page.getByRole('button', { name: 'New conversation' }).click();
    await page.getByRole('menuitem', { name: 'New chat' }).click();
    const dialog = page.getByRole('dialog', { name: 'New chat' });
    const first = dialog.getByRole('option').first();
    await expect(first).toContainText(`${person.name} (You)`);
    await expect(first).toContainText('Message yourself');
    await first.click();
    await expect(page.locator('h2').filter({ hasText: `${person.name} (You)` })).toBeVisible();
  });

  test('dark, and on a phone', async ({ as }) => {
    const { person, id } = await newPerson();
    const api = await Api.signIn(person.email, person.password);
    const own = await api.post('/channels/direct', { userId: id });
    await api.post(`/channels/${own.id}/messages`, { content: 'the door code is in the blue notebook' });
    await api.dispose();

    const dark = await as(person, { theme: 'dark' });
    await dark.page.goto(`/chat/${own.id}`);
    await expect(dark.page.getByText('the door code is in the blue notebook')).toBeVisible();
    await dark.page.screenshot({ path: `${SHOTS}/chat-laptop-dark.png` });

    const phone = await as(person, { phone: 'iphone', width: 390, height: 844 });
    await phone.page.goto('/chat');
    const pinned = phone.page.locator('aside').getByRole('group').first();
    await expect(pinned).toHaveAccessibleName('Your own chat');
    await phone.page.screenshot({ path: `${SHOTS}/list-phone.png` });
    await pinned.getByRole('button').click();
    await expect(phone.page.getByText('the door code is in the blue notebook')).toBeVisible();
    expect(await noSideways(phone.page)).toBe(true);
    // The line under the name fits a phone whole.
    const subtitle = phone.page.getByText('Notes to yourself, files kept in Drive');
    expect(await subtitle.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await phone.page.screenshot({ path: `${SHOTS}/chat-phone.png` });
  });
  test('a reply in a thread of your own chat can be deleted after three minutes, as the chat itself can', async ({ as }) => {
    const { person, id } = await newPerson();
    const api = await Api.signIn(person.email, person.password);
    const own = await api.post('/channels/direct', { userId: id });
    const root = await api.post(`/channels/${own.id}/messages`, { content: 'packing list for the trip' });
    const reply = await api.post(`/channels/${own.id}/messages`, { content: 'passport and charger', replyTo: root.id });
    await api.dispose();
    // Both written an hour ago: well past the three minutes.
    sql(`UPDATE messages SET created_at = NOW() - interval '1 hour' WHERE id IN ('${root.id}', '${reply.id}')`);

    const { page } = await as(person);
    await page.goto(`/chat/${own.id}`);
    const rootBubble = page.locator('[data-message-id]').filter({ hasText: 'packing list for the trip' }).first();
    await expect(rootBubble).toBeVisible();

    // In the chat itself: deleting is offered, rewriting is not.
    await rootBubble.hover();
    await rootBubble.getByRole('button', { name: 'More actions', exact: true }).click();
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeDisabled();
    await expect(page.getByRole('menuitem', { name: 'Delete', exact: true })).toBeEnabled();
    await page.keyboard.press('Escape');

    // And the same in its thread.
    await rootBubble.getByRole('button', { name: /^1 reply/ }).click();
    const thread = page.getByRole('complementary').filter({ has: page.getByRole('heading', { name: 'Thread', exact: true }) });
    const replyBubble = thread.locator('[data-message-id]').filter({ hasText: 'passport and charger' });
    await expect(replyBubble).toBeVisible();
    await replyBubble.hover();
    await replyBubble.getByRole('button', { name: 'More actions', exact: true }).click();
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeDisabled();
    const del = page.getByRole('menuitem', { name: 'Delete', exact: true });
    await expect(del).toBeEnabled();
    await page.getByRole('menu').screenshot({ path: `${SHOTS}/thread-reply-menu.png` });
    await del.click();
    const confirm = page.getByRole('alertdialog').or(page.getByRole('dialog'));
    if (await confirm.count()) await confirm.getByRole('button', { name: /^Delete/ }).click();
    await expect(thread.getByText('passport and charger')).toHaveCount(0);
    // The thread takes the reply away before the server has answered: wait for it.
    await expect.poll(() => sql(`SELECT deleted_at IS NOT NULL FROM messages WHERE id = '${reply.id}'`)).toBe('t');
  });
});
