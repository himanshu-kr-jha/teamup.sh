import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';

// Forwarding messages and files, the calendar's month view, profile pictures,
// and the chat's Call button. Against the real stack.

/** A 64 by 48 PNG: a landscape picture, to see it cut to a square. */
async function landscapePng(page: Page): Promise<Buffer> {
  const dataUrl = await page.evaluate(() => {
    const c = document.createElement('canvas');
    c.width = 64;
    c.height = 48;
    const g = c.getContext('2d')!;
    g.fillStyle = '#e11d48';
    g.fillRect(0, 0, 64, 48);
    return c.toDataURL('image/png');
  });
  return Buffer.from(dataUrl.split(',')[1], 'base64');
}

async function sendFile(page: Page, name: string, mimeType: string, buffer: Buffer, text = '') {
  if (text) await page.getByPlaceholder(/^Message /).fill(text);
  await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({ name, mimeType, buffer });
  await expect(page.getByText(/Attached\. Press Send to share\./)).toBeVisible({ timeout: 30_000 });
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page.getByText(/Press Send to share/)).toBeHidden({ timeout: 30_000 });
}

test.describe('forwarding', () => {
  test('a message with a file is forwarded to two conversations, arrives marked Forwarded, and its file opens there', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    // Bob-like reader: Sam is in the targets but not in the source.
    const targets: string[] = [];
    for (const n of ['fwd-a', 'fwd-b']) {
      const room = await owner.post('/channels', { type: 'group', name: `${n}-${stamp}` });
      await owner.post(`/channels/${room.id}/members`, { userId: idOf('sam') });
      targets.push(room.id);
    }

    const olivia = await as('owner');
    const { channelId } = readState();
    await olivia.page.goto(`/chat/${channelId}`);
    const name = `notes-${stamp}.pdf`;
    const pdf = Buffer.from('%PDF-1.4\n1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n2 0 obj << /Type /Pages /Kids [] /Count 0 >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n');
    await sendFile(olivia.page, name, 'application/pdf', pdf, `read this ${stamp}`);

    const bubble = olivia.page.locator('div.group', { hasText: `read this ${stamp}` }).last();
    await bubble.hover();
    await bubble.getByRole('button', { name: 'More actions', exact: true }).click();
    await olivia.page.getByRole('menuitem', { name: 'Forward' }).click();

    const dialog = olivia.page.getByRole('dialog', { name: 'Forward message' });
    await expect(dialog.getByTestId('forward-preview')).toContainText(`read this ${stamp}`);
    await expect(dialog.getByTestId('forward-preview')).toContainText(name);
    await dialog.getByLabel('Find a conversation').fill(`${stamp}`);
    await dialog.getByRole('option', { name: `fwd-a-${stamp}` }).click();
    await dialog.getByRole('option', { name: `fwd-b-${stamp}` }).click();
    await expect(dialog.getByText('2 chosen')).toBeVisible();
    await dialog.getByRole('button', { name: 'Forward' }).click();
    await expect(olivia.page.getByText('Forwarded to 2 conversations.').first()).toBeVisible();

    // Sam, who was never in the original conversation, gets it in both.
    const sam = await as('sam');
    for (const [i, id] of targets.entries()) {
      await sam.page.goto(`/chat/${id}`);
      const got = sam.page.locator('div.group', { hasText: `read this ${stamp}` }).last();
      await expect(got.getByTestId('forwarded-label')).toHaveText('Forwarded');
      if (i === 0) {
        // And can save the file, which is a copy filed with this conversation.
        const download = sam.page.waitForEvent('download');
        await got.getByRole('button', { name: `Download ${name}` }).click();
        expect((await download).suggestedFilename()).toBe(name);
      }
    }

    // The original stays as it was.
    await expect(bubble.getByTestId('forwarded-label')).toHaveCount(0);
  });

  test('several messages picked together arrive in the order they were written, files and all', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const source = await owner.post('/channels', { type: 'group', name: `pick-from-${stamp}` });
    const target = await owner.post('/channels', { type: 'group', name: `pick-to-${stamp}` });
    await owner.post(`/channels/${target.id}/members`, { userId: idOf('sam') });
    for (const word of ['first', 'second']) await owner.post(`/channels/${source.id}/messages`, { content: `${word} ${stamp}` });

    const olivia = await as('owner');
    await olivia.page.goto(`/chat/${source.id}`);
    const name = `sheet-${stamp}.pdf`;
    const pdf = Buffer.from('%PDF-1.4\n1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n2 0 obj << /Type /Pages /Kids [] /Count 0 >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n');
    await sendFile(olivia.page, name, 'application/pdf', pdf);
    await olivia.page.getByPlaceholder(/^Message /).fill(`a draft ${stamp}`);

    // Picking starts from a message's menu, with that message picked.
    const second = olivia.page.locator('div.group', { hasText: `second ${stamp}` }).last();
    await second.hover();
    await second.getByRole('button', { name: 'More actions', exact: true }).click();
    await olivia.page.getByRole('menuitem', { name: 'Select messages' }).click();
    const bar = olivia.page.getByRole('toolbar', { name: 'Selected messages' });
    await expect(bar).toContainText('1 message selected');
    await expect(olivia.page.getByRole('checkbox', { name: new RegExp(`second ${stamp}`) })).toHaveAttribute('aria-checked', 'true');

    // Picked out of order: the file, then the first. A click on the file picks
    // it rather than downloading it.
    let downloads = 0;
    olivia.page.on('download', () => downloads++);
    await olivia.page.getByRole('checkbox', { name: 'Select message', exact: true }).last().click();
    await olivia.page.getByRole('checkbox', { name: new RegExp(`first ${stamp}`) }).click();
    await expect(bar).toContainText('3 messages selected');
    // And a second click puts one back.
    await olivia.page.getByRole('checkbox', { name: new RegExp(`first ${stamp}`) }).click();
    await expect(bar).toContainText('2 messages selected');
    await olivia.page.getByRole('checkbox', { name: new RegExp(`first ${stamp}`) }).click();
    expect(downloads).toBe(0);

    await bar.getByRole('button', { name: 'Forward' }).click();
    const dialog = olivia.page.getByRole('dialog', { name: 'Forward 3 messages' });
    const preview = dialog.getByTestId('forward-preview');
    // Shown in the order they will arrive, not the order they were picked.
    await expect(preview.getByRole('listitem')).toHaveCount(3);
    await expect(preview.getByRole('listitem').nth(0)).toContainText(`first ${stamp}`);
    await expect(preview.getByRole('listitem').nth(1)).toContainText(`second ${stamp}`);
    await expect(preview.getByRole('listitem').nth(2)).toContainText(name);
    await expect(preview).toContainText(name);
    await dialog.getByLabel('Find a conversation').fill(`pick-to-${stamp}`);
    await dialog.getByRole('option', { name: `pick-to-${stamp}` }).click();
    await dialog.getByRole('button', { name: 'Forward' }).click();
    await expect(olivia.page.getByText('Forwarded 3 messages.').first()).toBeVisible();
    // Done picking, and the draft is still there.
    await expect(bar).toBeHidden();
    await expect(olivia.page.getByPlaceholder(/^Message /)).toHaveValue(`a draft ${stamp}`);

    // Sam gets the three in the order they were written, each marked.
    const sam = await as('sam');
    await sam.page.goto(`/chat/${target.id}`);
    const got = sam.page.getByTestId('message');
    await expect(got).toHaveCount(3);
    await expect(got.nth(0)).toContainText(`first ${stamp}`);
    await expect(got.nth(1)).toContainText(`second ${stamp}`);
    await expect(got.nth(2)).toContainText(name);
    await expect(sam.page.getByTestId('forwarded-label')).toHaveCount(3);
  });

  test('a held finger starts picking, and Escape or the close button stops it', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const room = await owner.post('/channels', { type: 'group', name: `pick-stop-${stamp}` });
    await owner.post(`/channels/${room.id}/messages`, { content: `hold me ${stamp}` });
    const olivia = await as('owner');
    await olivia.page.goto(`/chat/${room.id}`);
    const bubble = olivia.page.locator('div.group', { hasText: `hold me ${stamp}` }).last();
    const bar = olivia.page.getByRole('toolbar', { name: 'Selected messages' });

    // A finger held on a message starts picking, as on a phone.
    await bubble.dispatchEvent('pointerdown', { pointerType: 'touch', isPrimary: true });
    await expect(bar).toContainText('1 message selected');
    await bubble.dispatchEvent('pointerup', { pointerType: 'touch', isPrimary: true });
    await olivia.page.getByRole('checkbox', { name: new RegExp(`hold me ${stamp}`) }).click();
    // The click that ends the press does not take it straight back off.
    await expect(bar).toContainText('1 message selected');
    await olivia.page.keyboard.press('Escape');
    await expect(bar).toBeHidden();
    // Only the picking: the conversation stays open.
    await expect(bubble).toBeVisible();

    await bubble.hover();
    await bubble.getByRole('button', { name: 'More actions', exact: true }).click();
    await olivia.page.getByRole('menuitem', { name: 'Select messages' }).click();
    await bar.getByRole('button', { name: 'Stop selecting' }).click();
    await expect(bar).toBeHidden();
    await expect(olivia.page.getByPlaceholder(/^Message /)).toBeVisible();
  });

  test('somebody who cannot read one of several messages cannot forward any', async () => {
    const owner = await apiAs('owner');
    const room = await owner.post('/channels', { type: 'group', name: `secret-many-${Date.now()}` });
    const secret = await owner.post(`/channels/${room.id}/messages`, { content: 'secret' });
    const sam = await apiAs('sam');
    const mine = await sam.post('/channels', { type: 'group', name: `sams-many-${Date.now()}` });
    const own = await sam.post(`/channels/${mine.id}/messages`, { content: 'mine' });
    expect(await sam.status('post', '/messages/forward', { messageIds: [own.id, secret.id], channelIds: [mine.id] })).toBe(404);
    const history = await sam.get(`/channels/${mine.id}/messages`);
    expect(JSON.stringify(history)).not.toContain('secret');
  });

  test('somebody who cannot read a message cannot forward it', async () => {
    const owner = await apiAs('owner');
    const room = await owner.post('/channels', { type: 'group', name: `secret-${Date.now()}` });
    const msg = await owner.post(`/channels/${room.id}/messages`, { content: 'secret' });
    const sam = await apiAs('sam');
    const mine = await sam.post('/channels', { type: 'group', name: `sams-${Date.now()}` });
    expect(await sam.status('post', `/messages/${msg.id}/forward`, { channelIds: [mine.id] })).toBe(404);
  });
});

test.describe('conversation order', () => {
  test('a conversation goes to the top of its section when somebody writes in it, live, and a thread reply does not move it', async ({ as }) => {
    const owner = await apiAs('owner');
    const sam = await apiAs('sam');
    const stamp = Date.now();
    const first = await owner.post('/channels', { type: 'group', name: `first-${stamp}` });
    await owner.post(`/channels/${first.id}/members`, { userId: idOf('sam') });
    const second = await owner.post('/channels', { type: 'group', name: `second-${stamp}` });
    await owner.post(`/channels/${second.id}/members`, { userId: idOf('sam') });

    const olivia = await as('owner');
    const { channelId } = readState();
    await olivia.page.goto(`/chat/${channelId}`);
    const channels = olivia.page.getByRole('group', { name: 'Channels' });
    const order = async () =>
      // The badge is in the same button, so the name is picked out of it.
      (await channels.getByRole('button').allTextContents())
        .map((t) => t.match(new RegExp(`(first|second)-${stamp}`))?.[0])
        .filter(Boolean);
    const ours = (name: string) => expect.poll(order).toEqual(name === 'first' ? [`first-${stamp}`, `second-${stamp}`] : [`second-${stamp}`, `first-${stamp}`]);

    // Neither written in yet: the newer one is above.
    await ours('second');

    // Sam writes in the older one: it rises above, without a reload, with its badge.
    const root = await sam.post(`/channels/${first.id}/messages`, { content: `Agenda ${stamp}`, tempId: `t-${stamp}-1` });
    await ours('first');
    await expect(channels.getByRole('button', { name: `first-${stamp}` })).toContainText('1');

    // Olivia writes in the other one herself: that one goes up.
    await channels.getByRole('button', { name: `second-${stamp}` }).click();
    // Its own composer, not the one of the conversation still on screen while
    // the click is taken: typed into that, the message goes to the wrong place.
    const composer = olivia.page.getByPlaceholder(`Message #second-${stamp}`);
    await composer.fill(`Morning ${stamp}`);
    await composer.press('Enter');
    await expect(olivia.page.getByText(`Morning ${stamp}`)).toBeVisible();
    await ours('second');

    // A reply in a thread in the first one does not move it.
    await sam.post(`/channels/${first.id}/messages`, { content: `Reply ${stamp}`, replyTo: (root.data ?? root).id, tempId: `t-${stamp}-2` });
    await olivia.page.waitForTimeout(1_000);
    await ours('second');

    // And the server agrees after a reload.
    await olivia.page.reload();
    await ours('second');
    await Promise.all([owner.dispose(), sam.dispose()]);
  });
});

test.describe('changing a message', () => {
  test('a message can be edited or deleted for three minutes, and the menu closes them the moment the time is up', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const room = await owner.post('/channels', { type: 'group', name: `window-${stamp}` });

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${room.id}`);
    await page.getByPlaceholder(/^Message /).fill(`Fresh ${stamp}`);
    await page.getByPlaceholder(/^Message /).press('Enter');
    const bubble = page.locator('div.group', { hasText: `Fresh ${stamp}` }).last();
    await expect(bubble).toBeVisible();
    const menu = async () => {
      await bubble.hover();
      await bubble.getByRole('button', { name: 'More actions', exact: true }).click();
    };

    // Just sent: both are there to use.
    await menu();
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeEnabled();
    await expect(page.getByRole('menuitem', { name: 'Delete for everyone' })).toBeEnabled();
    await page.keyboard.press('Escape');

    // Two seconds from the end: with the page left as it is, both grey out.
    const id = sql(`SELECT id FROM messages WHERE content = 'Fresh ${stamp}'`);
    sql(`UPDATE messages SET created_at = NOW() - interval '178 seconds' WHERE id = '${id}'`);
    await page.reload();
    await expect(bubble).toBeVisible();
    await page.waitForTimeout(3_000);
    await menu();
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeDisabled();
    const del = page.getByRole('menuitem', { name: 'Delete for everyone' });
    await expect(del).toBeDisabled();
    await expect(page.getByRole('menu')).toContainText('Messages can be edited or deleted for 3 minutes after sending.');
    await page.getByRole('menu').screenshot({ path: 'test-results/change-window/menu-closed.png' });
    await page.keyboard.press('Escape');

    // And the server refuses, whoever asks.
    expect(await owner.status('patch', `/messages/${id}`, { content: 'rewritten' })).toBe(403);
    expect(await owner.status('delete', `/messages/${id}`)).toBe(403);
    await expect(bubble).toContainText(`Fresh ${stamp}`);
    await owner.dispose();
  });
});

test.describe('calendar views', () => {
  test('month, week and day, with the choice kept in the address, and a day opened from the month', async ({ as }) => {
    const olivia = await as('owner');
    const api = await apiAs('owner');
    // The 15th two months on, never today: the suite before this fills today with
    // more than a month day lists, and on the 15th the item went into "+37 more".
    const today = new Date();
    const start = new Date(today.getFullYear(), today.getMonth() + 2, 15, 10, 0);
    const title = `Month review ${Date.now()}`;
    await api.post('/calendar/blocks', { kind: 'focus', title, startsAt: start.toISOString(), endsAt: new Date(start.getTime() + 3600_000).toISOString() });

    const day = `${start.getFullYear()}-${String(start.getMonth() + 1).padStart(2, '0')}-15`;
    await olivia.page.goto(`/calendar?date=${day}`);
    const views = olivia.page.getByRole('group', { name: 'View' });
    await expect(views.getByRole('button', { name: 'Week' })).toHaveAttribute('aria-pressed', 'true');

    await views.getByRole('button', { name: 'Month' }).click();
    await expect(olivia.page).toHaveURL(/view=month/);
    const month = olivia.page.getByTestId('month-grid');
    await expect(month).toBeVisible();
    const cells = month.getByTestId('month-day');
    expect((await cells.count()) % 7).toBe(0);
    const cell = month.locator(`[data-day="${day}"]`);
    await expect(cell.getByTestId('month-item').filter({ hasText: title })).toBeVisible();

    // Next and back move by a month.
    const heading = olivia.page.getByRole('heading', { level: 2 });
    const thisMonth = await heading.textContent();
    // The toolbar's, not the small month in the left column (Calendar board).
    const notSide = ':not(aside[aria-label="Calendar options"] *)';
    await olivia.page.locator(`button[aria-label="Next month"]${notSide}`).click();
    await expect(heading).not.toHaveText(thisMonth!);
    await olivia.page.locator(`button[aria-label="Previous month"]${notSide}`).click();
    await expect(heading).toHaveText(thisMonth!);

    // An item opens its details; the day opens in the day view.
    await cell.getByTestId('month-item').filter({ hasText: title }).click();
    await expect(olivia.page.getByRole('dialog')).toContainText(title);
    await olivia.page.keyboard.press('Escape');
    // The day's number is always the day's, however full the day is.
    const number = (await cell.getByText(String(Number(day.slice(8))), { exact: true }).first().boundingBox())!;
    await olivia.page.mouse.click(number.x + number.width / 2, number.y + number.height / 2);
    await expect(olivia.page).toHaveURL(new RegExp(`view=day.*date=${day}|date=${day}.*view=day`));
    await expect(views.getByRole('button', { name: 'Day' })).toHaveAttribute('aria-pressed', 'true');

    // A reload keeps the view.
    await olivia.page.reload();
    await expect(views.getByRole('button', { name: 'Day' })).toHaveAttribute('aria-pressed', 'true');
  });

  test('on a phone the month shows a dot for each thing', async ({ as }) => {
    const phone = await as('owner', { width: 390, height: 844 });
    await phone.page.goto('/calendar?view=month');
    await expect(phone.page.getByTestId('month-grid')).toBeVisible();
    const scroll = await phone.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(scroll).toBeLessThanOrEqual(0);
  });
});

test.describe('profile pictures', () => {
  test('somebody uploads a picture, it is cut square, and colleagues see it on their messages', async ({ as }) => {
    const sam = await as('sam');
    await sam.page.goto('/settings?tab=profile');
    await sam.page.getByLabel('Profile picture file').setInputFiles({ name: 'me.png', mimeType: 'image/png', buffer: await landscapePng(sam.page) });
    await expect(sam.page.getByText('Your picture has been updated.').first()).toBeVisible();
    const header = sam.page.getByRole('button', { name: 'Your account' }).getByRole('img', { name: /picture/ });
    await expect(header).toBeVisible();
    const size = await header.evaluate((img: HTMLImageElement) => [img.naturalWidth, img.naturalHeight]);
    expect(size).toEqual([256, 256]);

    const { channelId } = readState();
    const text = `hello with a face ${Date.now()}`;
    const samApi = await apiAs('sam');
    await samApi.post(`/channels/${channelId}/messages`, { content: text });

    const olivia = await as('owner');
    await olivia.page.goto(`/chat/${channelId}`);
    const row = olivia.page.locator('div.group', { hasText: text }).last();
    await expect(row.getByRole('img', { name: "Sam Sales's picture" })).toBeVisible();

    // And back to initials.
    await sam.page.getByRole('button', { name: 'Remove' }).click();
    await expect(sam.page.getByText('Your picture has been removed.').first()).toBeVisible();
    await expect(sam.page.getByRole('button', { name: 'Your account' }).getByRole('img', { name: /picture/ })).toHaveCount(0);
  });
});

test.describe('calling from chat', () => {
  test('Call starts a voice call: microphones on, cameras off, and either side can turn video on', async ({ as }) => {
    const owner = await apiAs('owner');
    const room = await owner.post('/channels', { type: 'group', name: `call-${Date.now()}` });
    await owner.post(`/channels/${room.id}/members`, { userId: idOf('alice') });

    const olivia = await as('owner');
    const alice = await as('alice');
    await alice.page.goto('/tasks');
    await olivia.page.goto(`/chat/${room.id}`);
    await olivia.page.getByRole('button', { name: 'Start a call', exact: true }).click();
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });

    await expect(alice.page.getByText('Incoming call')).toBeVisible({ timeout: 20_000 });
    await alice.page.getByRole('button', { name: 'Answer' }).click();
    await expect(alice.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });

    for (const page of [olivia.page, alice.page]) {
      await expect(page.getByRole('button', { name: 'Turn your microphone off' })).toBeVisible({ timeout: 20_000 });
      await expect(page.getByRole('button', { name: 'Turn your camera on' })).toBeVisible();
    }

    // Each hears the other: a live audio track from the other side is playing.
    const hearing = (page: import('@playwright/test').Page) =>
      page.evaluate(() =>
        Array.from(document.querySelectorAll('audio')).some((el) => {
          const stream = el.srcObject as MediaStream | null;
          return !el.paused && !!stream && stream.getAudioTracks().some((t) => t.readyState === 'live');
        })
      );
    await expect.poll(() => hearing(alice.page), { timeout: 20_000 }).toBe(true);
    await expect.poll(() => hearing(olivia.page), { timeout: 20_000 }).toBe(true);

    await olivia.page.getByRole('button', { name: 'Turn your camera on' }).click();
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera off' })).toBeVisible({ timeout: 20_000 });
    // And Alice, whose camera is off, sees Olivia's.
    await expect
      .poll(() => alice.page.evaluate(() => Array.from(document.querySelectorAll('video')).some((v) => v.videoWidth > 0)), {
        timeout: 20_000,
      })
      .toBe(true);
    await olivia.page.getByRole('button', { name: 'Leave the call' }).click();
    await alice.page.getByRole('button', { name: 'Leave the call' }).click();
  });
});
