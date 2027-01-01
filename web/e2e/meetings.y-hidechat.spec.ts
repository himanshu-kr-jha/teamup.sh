import { mkdirSync } from 'node:fs';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Hiding a conversation (owner, 31 Dec 2026): Pat takes his conversation with
// Alice out of his list. Alice notices nothing; her next message brings it back
// for him, live, with its badge. Against the real stack.

const shots = process.env.E2E_SHOTS_DIR ?? 'e2e-shots';

test.describe('hiding a conversation', () => {
  test('hide a conversation, see it gone, and see it come back when the other person writes', async ({ as }) => {
    mkdirSync(shots, { recursive: true });
    const patApi = await apiAs('pat');
    const aliceApi = await apiAs('alice');
    const dm = await patApi.post<{ id: string }>('/channels/direct', { userId: idOf('alice') });
    // Opening the person shows the conversation, whatever an earlier run left.
    await aliceApi.post(`/channels/${dm.id}/messages`, { content: `before hiding ${Date.now()}` });

    const hiddenForPat = async () => {
      const list = (await patApi.get<{ channels: Array<{ id: string; hidden?: boolean }> }>('/channels')).channels;
      return list.find((c) => c.id === dm.id)?.hidden ?? false;
    };

    const pat = await as('pat', { width: 1280, height: 800 });
    // Pat's other device, which follows what he does on this one.
    const patPhone = await as('pat', { phone: 'android', width: 360, height: 760 });
    const page = pat.page;
    await page.goto('/chat');
    await patPhone.page.goto('/chat');

    const people = page.getByRole('group', { name: 'Direct messages' });
    const rowButton = people.locator(`[data-conversation="${dm.id}"]`);
    await expect(rowButton).toContainText('Alice Archer');
    const row = rowButton.locator('..');
    const actions = row.getByRole('button', { name: 'Conversation actions' });

    // The ⋯ waits out of sight in its own place, so nothing moves when it shows.
    await expect(actions).toHaveCSS('opacity', '0');
    const before = await rowButton.boundingBox();
    await rowButton.hover();
    await expect(actions).toHaveCSS('opacity', '1');
    expect(await rowButton.boundingBox()).toEqual(before);
    await page.screenshot({ path: `${shots}/hide-chat__1280__hover__light.png` });

    await actions.click();
    const hide = page.getByRole('menuitem', { name: 'Hide conversation' });
    await expect(hide).toBeVisible();
    await page.screenshot({ path: `${shots}/hide-chat__1280__menu__light.png` });
    await hide.click();

    await expect(rowButton).toHaveCount(0);
    const toast = page.locator('li[role="status"]').filter({ hasText: 'Conversation hidden' });
    await expect(toast).toBeVisible();
    await page.screenshot({ path: `${shots}/hide-chat__1280__toast__light.png` });
    // Gone from his other device too, and the server says so; nothing changed for Alice.
    await expect(patPhone.page.locator(`[data-conversation="${dm.id}"]`)).toHaveCount(0);
    await expect.poll(hiddenForPat).toBe(true);
    const hers = (await aliceApi.get<{ channels: Array<{ id: string; hidden?: boolean }> }>('/channels')).channels;
    expect(hers.find((c) => c.id === dm.id)?.hidden).toBeFalsy();

    // Undo puts it straight back.
    await toast.getByRole('button', { name: 'Undo' }).click();
    await expect(rowButton).toBeVisible();

    // Right-click opens the same menu; hidden again, this time from the keyboard.
    await rowButton.click({ button: 'right' });
    await expect(hide).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(rowButton).toHaveCount(0);
    // The row goes at once; Alice writes once the server has it hidden too,
    // or her message would be one from before the hide.
    await expect.poll(hiddenForPat).toBe(true);

    // Alice writes: it comes back for Pat by itself, with its badge.
    const text = `are you there? ${Date.now()}`;
    await aliceApi.post(`/channels/${dm.id}/messages`, { content: text });
    await expect(rowButton).toBeVisible();
    // Its badge counts what he has not read, from before he hid it too (9+ once
    // reruns against the same database have left more).
    await expect(rowButton).toHaveText(/Alice Archer([1-9]|9\+)$/);
    await expect(patPhone.page.locator(`[data-conversation="${dm.id}"]`)).toBeVisible();
    await rowButton.click();
    await expect(page.locator('div.group', { hasText: text }).last()).toBeVisible();

    // Hiding the conversation that is open leaves nothing open.
    await rowButton.hover();
    await actions.click();
    await hide.click();
    await expect(page).toHaveURL(/\/chat$/);
    await expect(page.getByTestId('no-conversation')).toBeVisible();
    await expect(rowButton).toHaveCount(0);

    // A link to it, as a found message is, opens it and brings it back.
    await page.goto(`/chat/${dm.id}`);
    await expect(rowButton).toBeVisible();
    await expect.poll(hiddenForPat).toBe(false);

    // On a phone there is no hover: the ⋯ is there to tap.
    const phoneRow = patPhone.page.locator(`[data-conversation="${dm.id}"]`).locator('..');
    await expect(phoneRow.getByRole('button', { name: 'Conversation actions' })).toHaveCSS('opacity', '1');
    await patPhone.page.screenshot({ path: `${shots}/hide-chat__360__light.png` });
    await patPhone.page.evaluate(() => document.documentElement.classList.add('dark'));
    await phoneRow.getByRole('button', { name: 'Conversation actions' }).tap();
    await expect(patPhone.page.getByRole('menuitem', { name: 'Hide conversation' })).toBeVisible();
    await patPhone.page.waitForTimeout(400); // colours fade
    await patPhone.page.screenshot({ path: `${shots}/hide-chat__360__menu__dark.png` });
    await patPhone.page.keyboard.press('Escape');

    await page.evaluate(() => document.documentElement.classList.add('dark'));
    await page.getByRole('link', { name: 'Conversations' }).click();
    await rowButton.hover();
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${shots}/hide-chat__1280__hover__dark.png` });
    await rowButton.focus();
    await page.keyboard.press('Tab');
    await expect(actions).toBeFocused();
    await expect(actions).toHaveCSS('opacity', '1');
    await page.screenshot({ path: `${shots}/hide-chat__1280__focus__dark.png` });

    await patApi.dispose();
    await aliceApi.dispose();
  });

  test('on a second device with a slow connection, a message brings it back and it stays back', async ({ as }) => {
    // Pat's phone re-reads his list when he hides the conversation on the laptop.
    // On a slow connection that read, answered while it was still hidden, is on
    // its way when Alice writes, and landing after her message it hid the
    // conversation again (CI, 1 January 2027).
    const patApi = await apiAs('pat');
    const aliceApi = await apiAs('alice');
    const dm = await patApi.post<{ id: string }>('/channels/direct', { userId: idOf('alice') });
    await aliceApi.post(`/channels/${dm.id}/messages`, { content: `before hiding ${Date.now()}` });

    const phone = await as('pat', { phone: 'android', width: 360, height: 760 });
    await phone.page.goto('/chat');
    const row = phone.page.locator(`[data-conversation="${dm.id}"]`);
    await expect(row).toBeVisible();

    // From here every read of the list is answered at once and delivered 1.5 s later.
    let reads = 0;
    await phone.page.route(/\/api\/channels(\?.*)?$/, async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      reads++;
      const response = await route.fetch();
      await new Promise((r) => setTimeout(r, 1500));
      await route.fulfill({ response }).catch(() => {});
    });

    await patApi.post(`/channels/${dm.id}/hide`, {});
    await expect.poll(() => reads).toBeGreaterThan(0);
    await new Promise((r) => setTimeout(r, 300));
    await aliceApi.post(`/channels/${dm.id}/messages`, { content: `are you there? ${Date.now()}` });

    await expect(row).toBeVisible();
    // Past the late answer, and whatever was read again after it.
    await phone.page.waitForTimeout(4000);
    await expect(row).toBeVisible();
    await expect(row).toHaveText(/Alice Archer([1-9]|9\+)$/);

    await patApi.dispose();
    await aliceApi.dispose();
  });
});
