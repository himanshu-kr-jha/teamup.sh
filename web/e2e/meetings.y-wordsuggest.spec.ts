import type { Page } from '@playwright/test';
import { expect, signIn, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Asked for: the three words a phone offers over its keyboard, on a laptop,
// learned from what the person writes and kept only in their own browser.

const SHOTS = 'test-results/word-suggestions';
const stamp = Date.now();

const box = (page: Page) => page.getByRole('textbox', { name: 'Message', exact: true });
const chips = (page: Page) => page.getByTestId('word-suggestions');
const offered = (page: Page) => chips(page).getByRole('button');
const learned = (page: Page, userId: string) => page.evaluate((id) => localStorage.getItem(`teamup.words.${id}`), userId);

test.describe('word suggestions', () => {
  test.describe.configure({ mode: 'serial' });
  let channelId = '';

  test.beforeAll(async () => {
    const owner = await apiAs('owner');
    channelId = (await owner.post('/channels', { type: 'group', name: `words-${stamp}` })).id;
    await owner.post(`/channels/${channelId}/members`, { userId: idOf('alice') });
    await owner.dispose();
  });
  test.afterAll(async () => {
    const owner = await apiAs('owner');
    await owner.del(`/channels/${channelId}`).catch(() => {});
    await owner.dispose();
  });

  const open = async (page: Page) => {
    await page.goto(`/chat/${channelId}`);
    await expect(box(page)).toBeEnabled();
    await box(page).click();
  };
  const send = async (page: Page, text: string) => {
    await page.keyboard.type(text);
    await page.keyboard.press('Enter');
    await expect(box(page)).toHaveValue('');
    await expect(page.locator('[data-testid="message"][data-state="sending"]')).toHaveCount(0);
  };

  test('Tab, Down, a click, Esc and Enter each do what they say', async ({ as }) => {
    const { page } = await as('owner');
    await open(page);

    // Nothing in the box moves as they come and go.
    const top = (await box(page).boundingBox())!.y;
    await page.keyboard.type('Can you plea');
    await expect(offered(page)).toHaveText([/^please/]);
    expect((await box(page).boundingBox())!.y).toBe(top);
    await page.keyboard.press('Tab');
    await expect(box(page)).toHaveValue('Can you please ');
    await expect(box(page)).toBeFocused();
    // What usually comes next is offered straight away.
    await expect(offered(page).first()).toContainText('check');
    await page.screenshot({ path: `${SHOTS}/next-word.png` });

    // A full stop takes the place of the space that came with the word.
    await page.keyboard.type('sha');
    await page.keyboard.press('Tab');
    await page.keyboard.type('.');
    await expect(box(page)).toHaveValue(/share\.$/i);
    // Ctrl+Z takes it back, as any typing.
    await page.keyboard.press('ControlOrMeta+z');
    await expect(box(page)).not.toHaveValue(/share\.$/i);
    await box(page).fill('');

    // Down marks the next one, and Tab takes the marked one.
    await page.keyboard.type('th');
    await expect(offered(page)).toHaveCount(3);
    const second = (await offered(page).nth(1).innerText()).trim().split(/\s/)[0];
    await page.keyboard.press('ArrowDown');
    await page.screenshot({ path: `${SHOTS}/second-marked.png` });
    await page.keyboard.press('Tab');
    await expect(box(page)).toHaveValue(`${second} `);
    await box(page).fill('');

    // A click takes one, and typing carries on from it.
    await page.keyboard.type('th');
    const third = (await offered(page).nth(2).innerText()).trim().split(/\s/)[0];
    await offered(page).nth(2).click();
    await page.keyboard.type('ok');
    await expect(box(page)).toHaveValue(`${third} ok`);
    await box(page).fill('');

    // Esc puts them away for this word, without closing the conversation, and they come back for the next.
    await page.keyboard.type('plea');
    await expect(chips(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(chips(page)).toBeHidden();
    await expect(page).toHaveURL(new RegExp(channelId));
    await page.keyboard.type('s');
    await expect(chips(page)).toBeHidden();
    await page.keyboard.type('e plea');
    await expect(chips(page)).toBeVisible();

    // Enter sends what was written, not what was offered.
    await page.keyboard.press('Enter');
    await expect(page.getByTestId('message').filter({ hasText: /^please plea$/ })).toBeVisible();

    // Naming somebody has the box to itself.
    await page.keyboard.type('@Ali');
    await expect(page.getByRole('listbox', { name: 'People to mention' })).toBeVisible();
    await expect(chips(page)).toBeHidden();
    await page.keyboard.press('Escape');
    await box(page).fill('');

    // With nothing offered, Tab leaves the box as it always did.
    await page.keyboard.type('zzqx');
    await expect(chips(page)).toBeHidden();
    await page.keyboard.press('Tab');
    await expect(box(page)).not.toBeFocused();
  });

  test('learns from sent messages, in threads too, and keeps it after signing out for that person alone', async ({ as }) => {
    const { page } = await as('owner');
    const me = idOf('owner');
    await open(page);
    await page.keyboard.type('plint');
    await expect(chips(page)).toBeHidden();
    await box(page).fill('');

    const requests: string[] = [];
    page.on('request', (r) => requests.push(`${r.url()} ${r.postData() ?? ''}`));
    await send(page, 'Check the Zentrix plinth');
    await send(page, 'the plinth from Zentrix');
    await send(page, 'the password is sesamoid, sesamoid');
    await page.keyboard.type('ask about zent');
    await expect(offered(page)).toHaveText([/^Zentrix/]);
    await page.keyboard.press('Tab');
    await page.keyboard.type('pli');
    await expect(offered(page).first()).toContainText('plinth');
    await box(page).fill('');
    await page.keyboard.type('sesam');
    await expect(chips(page)).toBeHidden();
    await box(page).fill('');
    expect(await learned(page, me)).toContain('plinth');
    expect(await learned(page, me)).not.toContain('sesamoid');
    // Never sent anywhere but as the messages themselves.
    expect(requests.filter((r) => /plinth/.test(r) && !/\/messages/.test(r))).toEqual([]);

    // A thread's box offers and learns the same.
    await page.getByText('the plinth from Zentrix').hover();
    await page.getByRole('button', { name: 'Message actions' }).nth(-2).click();
    await page.getByRole('menuitem', { name: 'Reply in thread' }).click();
    const reply = page.getByRole('textbox', { name: 'Reply in thread' });
    // The menu hands focus back as it closes, and the box then takes it.
    await expect(page.getByRole('menu')).toHaveCount(0);
    await expect(reply).toBeFocused();
    await page.waitForTimeout(500);
    await reply.click();
    await page.keyboard.type('the pli');
    await expect(offered(page).first()).toContainText('plinth');
    await page.screenshot({ path: `${SHOTS}/thread.png` });
    await page.keyboard.press('Tab');
    await expect(reply).toHaveValue('the plinth ');
    await page.keyboard.press('Enter');
    await expect(reply).toHaveValue('');
    await expect(page.getByTestId('message').filter({ hasText: /^the plinth$/ })).toBeVisible();

    // Signing out leaves it, for this person alone: somebody else on this browser is not offered it.
    const signOut = async () => {
      await page.getByRole('button', { name: 'User menu' }).click();
      await page.getByRole('menuitem', { name: 'Log out' }).click();
      await expect(page).toHaveURL(/\/login/);
    };
    await signOut();
    expect(await learned(page, me)).toContain('plinth');
    await signIn(page, 'alice');
    await open(page);
    await page.keyboard.type('the plint');
    await expect(box(page)).toHaveValue('the plint');
    await expect(chips(page)).toBeHidden();
    await box(page).fill('');
    await signOut();
    await signIn(page, 'owner');
    await open(page);
    await page.keyboard.type('the plint');
    await expect(offered(page).first()).toContainText('plinth');
    await box(page).fill('');
  });

  test('Settings turns them off and clears what was learned', async ({ as }) => {
    const { page } = await as('alice');
    await open(page);
    await send(page, 'plinth plinth');
    await page.keyboard.type('plint');
    await expect(chips(page)).toBeVisible();
    await box(page).fill('');

    await page.goto('/settings?tab=appearance');
    await expect(page.getByTestId('learned-words')).toHaveText('1 word learned');
    await page.getByText('Word suggestions', { exact: true }).scrollIntoViewIfNeeded();
    await page.screenshot({ path: `${SHOTS}/settings.png` });
    await page.getByRole('button', { name: 'Clear learned words' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Clear', exact: true }).click();
    await expect(page.getByTestId('learned-words')).toHaveText('Nothing learned yet');
    expect(await learned(page, idOf('alice'))).toBeNull();
    await page.getByRole('switch', { name: 'Word suggestions' }).click();

    await open(page);
    await page.keyboard.type('plea');
    await expect(box(page)).toHaveValue('plea');
    await expect(chips(page)).toBeHidden();
    await page.keyboard.press('Enter');
    await expect(box(page)).toHaveValue('');
    expect(await learned(page, idOf('alice'))).toBeNull();
  });

  test('a phone keeps to its own keyboard', async ({ as }) => {
    const { page } = await as('owner', { phone: 'android' });
    await page.goto(`/chat/${channelId}`);
    await expect(box(page)).toBeEnabled();
    await box(page).click();
    await page.keyboard.type('plea');
    await expect(box(page)).toHaveValue('plea');
    await expect(chips(page)).toBeHidden();
  });
});
