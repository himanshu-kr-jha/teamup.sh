import { mkdirSync } from 'node:fs';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Threads and mentions as the chat boards draw them (batch A, 2 Jan 2027):
// the Threads button in a conversation's header lists its threads, a thread
// link shows the faces of who answered, and a conversation with an unread
// message naming you has a red count in the list. Against the real stack.

const shots = process.env.E2E_SHOTS_DIR ?? 'e2e-shots';

/** A new group conversation of Pat, Mia and Alice, named so nothing else matches. */
async function newConversation() {
  const patApi = await apiAs('pat');
  const miaApi = await apiAs('mia');
  const aliceApi = await apiAs('alice');
  const name = `threads-${Date.now() % 1_000_000}`;
  const ch = await patApi.post<{ id: string }>('/channels', { type: 'group', name });
  await patApi.post(`/channels/${ch.id}/members`, { userId: idOf('mia') });
  await patApi.post(`/channels/${ch.id}/members`, { userId: idOf('alice') });
  return { patApi, miaApi, aliceApi, name, id: ch.id };
}

test.describe('threads and mentions', () => {
  test('the Threads button lists the conversation’s threads, and a thread link shows who answered', async ({ as }) => {
    mkdirSync(shots, { recursive: true });
    const { patApi, miaApi, aliceApi, name, id } = await newConversation();
    const root = await miaApi.post<{ id: string }>(`/channels/${id}/messages`, { content: `Release 2.14 is on staging ${name}` });
    await aliceApi.post(`/channels/${id}/messages`, { content: 'Ran the call checks.', replyTo: root.id });
    await miaApi.post(`/channels/${id}/messages`, { content: 'Thanks, shipping at 4.', replyTo: root.id });

    const { page } = await as('pat');
    await page.goto(`/chat/${id}`);
    const link = page.getByRole('main').getByRole('button', { name: /2 replies/ });
    await expect(link).toBeVisible();
    // Mia answered last, then Alice: two faces, Mia's first.
    const faces = link.locator('[data-replier]');
    await expect(faces).toHaveCount(2);
    await expect(faces.first()).toHaveAttribute('data-replier', idOf('mia'));

    await page.getByRole('button', { name: 'Threads', exact: true }).click();
    const panel = page.getByRole('complementary', { name: 'Threads' });
    await expect(panel).toBeVisible();
    const row = panel.locator(`[data-thread="${root.id}"]`);
    await expect(row).toContainText(`Release 2.14 is on staging ${name}`);
    await expect(row).toContainText('2 replies');
    await expect(row).toContainText('Mia Manager: Thanks, shipping at 4.');
    await expect(row.locator('[data-thread-unread]')).toHaveText('2 new');
    await page.screenshot({ path: `${shots}/threads-list-laptop.png` });

    // A reply arriving while the list is open moves it.
    await aliceApi.post(`/channels/${id}/messages`, { content: 'One more thing.', replyTo: root.id });
    await expect(row).toContainText('3 replies');

    // Choosing it opens the thread in the list's place.
    await row.getByRole('button').click();
    await expect(page.getByRole('complementary', { name: 'Thread', exact: true })).toBeVisible();
    await expect(panel).toHaveCount(0);
    await expect(page.getByRole('complementary', { name: 'Thread', exact: true })).toContainText('One more thing.');

    // Read now, so the list says nothing is new.
    await page.getByRole('button', { name: 'Close thread' }).click();
    await page.getByRole('button', { name: 'Threads', exact: true }).click();
    await expect(page.getByRole('complementary', { name: 'Threads' }).locator(`[data-thread="${root.id}"] [data-thread-unread]`)).toHaveCount(0);

    await Promise.all([patApi.dispose(), miaApi.dispose(), aliceApi.dispose()]);
  });

  test('an unread message naming you is a red count in the list, live, and reading clears it', async ({ as }) => {
    mkdirSync(shots, { recursive: true });
    const { patApi, miaApi, aliceApi, id } = await newConversation();
    await aliceApi.post(`/channels/${id}/messages`, { content: 'Morning, nothing for anybody.' });

    const { page } = await as('pat');
    await page.goto('/chat');
    const row = page.locator(`[data-conversation="${id}"]`);
    await expect(row).toBeVisible();
    await expect(row.locator('[data-mention-count]')).toHaveCount(0);

    // Live: Alice names Pat, and the plain count gives way to a red one.
    await aliceApi.post(`/channels/${id}/messages`, { content: '@PatPlatform can you look at the deploy?' });
    const red = row.locator('[data-mention-count]');
    await expect(red).toHaveText('1');
    await expect(red).toHaveAccessibleName('1 mention of you');
    await expect(row.locator('[data-unread-count]')).toHaveCount(0);
    await page.screenshot({ path: `${shots}/mention-count-laptop.png` });

    // The server says the same after a reload.
    await page.reload();
    await expect(page.locator(`[data-conversation="${id}"] [data-mention-count]`)).toHaveText('1');

    // Reading the conversation clears it, and it stays cleared.
    await page.locator(`[data-conversation="${id}"]`).click();
    await expect(page.getByText('@PatPlatform can you look at the deploy?').or(page.getByText('can you look at the deploy?')).first()).toBeVisible();
    await expect(page.locator(`[data-conversation="${id}"] [data-mention-count]`)).toHaveCount(0);
    await expect
      .poll(async () => (await patApi.get<{ channels: Array<{ id: string; mentionCount: number }> }>('/channels')).channels.find((c) => c.id === id)?.mentionCount)
      .toBe(0);

    await Promise.all([patApi.dispose(), miaApi.dispose(), aliceApi.dispose()]);
  });

  test('on a phone the Threads button opens the list full screen', async ({ as }) => {
    mkdirSync(shots, { recursive: true });
    const { patApi, miaApi, aliceApi, name, id } = await newConversation();
    const root = await miaApi.post<{ id: string }>(`/channels/${id}/messages`, { content: `Who is on call ${name}?` });
    await aliceApi.post(`/channels/${id}/messages`, { content: 'Me.', replyTo: root.id });

    const phone = await as('pat', { phone: 'android' });
    await phone.page.goto(`/chat/${id}`);
    // The phone board draws the count alone, with an arrow, and no faces.
    const link = phone.page.getByRole('main').getByRole('button', { name: /1 reply/ });
    await expect(link).toBeVisible();
    await expect(link.locator('[data-replier]')).toHaveCount(0);

    await phone.page.getByRole('button', { name: 'Threads', exact: true }).click();
    const panel = phone.page.getByRole('complementary', { name: 'Threads' });
    await expect(panel).toBeVisible();
    const box = await panel.boundingBox();
    expect(box?.width).toBeGreaterThanOrEqual(389);
    await expect(panel.locator(`[data-thread="${root.id}"]`)).toContainText('1 reply');
    await phone.page.screenshot({ path: `${shots}/threads-list-phone.png` });
    await phone.page.getByRole('button', { name: 'Close threads' }).click();
    await expect(panel).toHaveCount(0);

    await Promise.all([patApi.dispose(), miaApi.dispose(), aliceApi.dispose()]);
  });
  test('a mention in a thread stays red after reading the timeline, until the thread is read', async ({ as }) => {
    const { patApi, miaApi, aliceApi, name, id } = await newConversation();
    const other = await patApi.post<{ id: string }>('/channels', { type: 'group', name: `${name}-other` });
    const root = await patApi.post<{ id: string }>(`/channels/${id}/messages`, { content: `Deploy plan ${name}` });
    await aliceApi.post(`/channels/${id}/messages`, { content: '@PatPlatform this needs you', replyTo: root.id });
    await aliceApi.post(`/channels/${id}/messages`, { content: '@PatPlatform and the timeline too' });

    const { page } = await as('pat');
    await page.goto(`/chat/${other.id}`);
    const row = page.locator(`[data-conversation="${id}"]`);
    await expect(row.locator('[data-mention-count]')).toHaveText('2');

    // Reading the timeline reads one of them; the thread's stays.
    await row.click();
    await expect(page.getByRole('main').getByText('and the timeline too')).toBeVisible();
    await page.locator(`[data-conversation="${other.id}"]`).click();
    await expect(row.locator('[data-mention-count]')).toHaveText('1');
    // The server agrees once the read marker, which is sent a moment later, lands.
    await expect
      .poll(async () => (await patApi.get<{ channels: Array<{ id: string; mentionCount: number }> }>('/channels')).channels.find((c) => c.id === id)?.mentionCount)
      .toBe(1);
    await page.reload();
    await expect(page.locator(`[data-conversation="${id}"] [data-mention-count]`)).toHaveText('1');

    // Reading the thread clears it.
    await page.locator(`[data-conversation="${id}"]`).click();
    await page.getByRole('main').getByRole('button', { name: /1 reply/ }).click();
    await expect(page.getByRole('complementary', { name: 'Thread', exact: true })).toContainText('this needs you');
    await expect
      .poll(async () => (await patApi.get<{ channels: Array<{ id: string; mentionCount: number }> }>('/channels')).channels.find((c) => c.id === id)?.mentionCount)
      .toBe(0);
    // A laptop hides the list beside an open thread; closing it brings it back.
    await page.getByRole('button', { name: 'Close thread' }).click();
    await page.locator(`[data-conversation="${other.id}"]`).click();
    await expect(page.locator(`[data-conversation="${id}"] [data-mention-count]`)).toHaveCount(0);

    await Promise.all([patApi.dispose(), miaApi.dispose(), aliceApi.dispose()]);
  });

  for (const [label, opts] of [
    ['dark-768', { theme: 'dark', width: 768, height: 900 }],
    ['dark-1280', { theme: 'dark' }],
    ['dark-phone', { theme: 'dark', phone: 'android' }],
  ] as const) {
    test(`the Threads panel in ${label}`, async ({ as }) => {
      mkdirSync(shots, { recursive: true });
      const { patApi, miaApi, aliceApi, name, id } = await newConversation();
      const root = await miaApi.post<{ id: string }>(`/channels/${id}/messages`, { content: `Release 2.14 is on staging ${name}` });
      await aliceApi.post(`/channels/${id}/messages`, { content: 'Ran the call checks.', replyTo: root.id });
      await miaApi.post(`/channels/${id}/messages`, { content: '@PatPlatform shipping at 4.', replyTo: root.id });

      const { page } = await as('pat', opts as any);
      await page.goto(`/chat/${id}`);
      await page.getByRole('button', { name: 'Threads', exact: true }).click();
      const panel = page.getByRole('complementary', { name: 'Threads' });
      await expect(panel.locator(`[data-thread="${root.id}"]`)).toContainText('2 replies');
      await page.screenshot({ path: `${shots}/threads-list-${label}.png` });

      await Promise.all([patApi.dispose(), miaApi.dispose(), aliceApi.dispose()]);
    });
  }
});
