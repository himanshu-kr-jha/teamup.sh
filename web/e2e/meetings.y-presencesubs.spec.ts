import type { Locator, Page, WebSocket } from '@playwright/test';
import { expect, test, localDay } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// Presence without everybody reading everybody (docs/PRESENCE.md): a tab says
// which people it shows, the server sends it their changes only, each with the
// status to show, and nothing reads the whole organization again.

const SHOTS = 'test-results/presencesubs';
const dotIn = (scope: Locator) => scope.getByRole('img', { name: /^(Available|Busy|Away|On leave)/ });
const listDot = (page: Page, conversationId: string) => dotIn(page.locator(`[data-conversation="${conversationId}"]`));
// The dot sits on the person's photo, beside the name in the conversation's header.
const headerDot = (page: Page, name: RegExp) =>
  dotIn(page.locator('header').filter({ has: page.getByRole('heading', { level: 2, name }) }));

/** Every presence frame a page's socket receives, as the people each names. */
function presenceFrames(page: Page) {
  const people: Array<{ userId: string; status: string }> = [];
  const listen = (ws: WebSocket) =>
    ws.on('framereceived', ({ payload }) => {
      try {
        const msg = JSON.parse(String(payload));
        if (msg.type === 'presence.batch') people.push(...(msg.payload?.people ?? []));
        if (msg.type === 'presence.changed') people.push(msg.payload);
      } catch {
        /* not JSON */
      }
    });
  page.on('websocket', listen);
  return { about: (userId: string) => people.filter((p) => p.userId === userId) };
}

/** Requests for the whole organization's availability, which nothing should make any more. */
function wholeOrgReads(page: Page) {
  let n = 0;
  page.on('request', (r) => {
    if (r.method() === 'GET' && new URL(r.url()).pathname === '/api/presence/availability') n++;
  });
  return () => n;
}

test.describe('presence follows the people a page shows', () => {
  test('somebody coming and going shows in the conversation list, with no whole-organization read, and a second tab says nothing', async ({ as }) => {
    const olivia = await apiAs('owner');
    const room = await olivia.post('/channels/direct', { userId: idOf('pat') });
    await olivia.dispose();

    const owner = await as('owner');
    const reads = wholeOrgReads(owner.page);
    const frames = presenceFrames(owner.page);
    await owner.page.goto('/chat');
    const dot = listDot(owner.page, room.id);
    await expect(dot).toHaveAccessibleName(/^Away/, { timeout: 15_000 });

    const pat = await as('pat');
    await pat.page.goto('/chat');
    await expect(dot).toHaveAccessibleName(/^Available/, { timeout: 15_000 });
    await owner.page.screenshot({ path: `${SHOTS}/list-available.png` });

    // Pat opens a second tab: nothing about Pat reaches Olivia.
    const heard = frames.about(idOf('pat')).length;
    const second = await pat.context.newPage();
    await second.goto('/chat');
    await expect(second.getByRole('button', { name: 'Your account' })).toBeVisible();
    await owner.page.waitForTimeout(3_000);
    expect(frames.about(idOf('pat')).length, "Pat's second tab was announced").toBe(heard);
    await second.close();

    // Pat leaves altogether: once the grace period is over, Away, without a reload.
    await pat.page.close({ runBeforeUnload: true });
    await pat.context.close();
    await expect(dot).toHaveAccessibleName(/^Away/, { timeout: 30_000 });
    const patFrames = frames.about(idOf('pat'));
    const last = patFrames[patFrames.length - 1];
    expect(last?.status, 'the frame carries the status to show').toBe('away');

    expect(reads(), 'the whole organization was never read').toBe(0);
  });

  test('a status chosen, and leave added by a manager, show in the conversation header without a reload', async ({ as }) => {
    const sam = await apiAs('sam');
    const room = await sam.post('/channels/direct', { userId: idOf('owner') });
    const note = `On the quote ${Date.now() % 10_000}`;
    const max = await apiAs('max');
    let leaveId: string | undefined;
    try {
      const owner = await as('owner');
      const reads = wholeOrgReads(owner.page);
      await owner.page.goto(`/chat/${room.id}`);
      const dot = headerDot(owner.page, /Sam Sales/);
      // Somebody not connected reads as away whatever they chose, so Sam is here.
      const samTab = await as('sam');
      await samTab.page.goto('/chat');
      await expect(dot).toHaveAccessibleName(/^Available/, { timeout: 15_000 });

      await sam.put('/presence/availability', { status: 'busy', note, today: localDay(0) });
      await expect(dot).toHaveAccessibleName(new RegExp(`^Busy - ${note}`), { timeout: 10_000 });
      const colour = await dot.evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(colour, 'the busy dot is red').toMatch(/rgb\((2[0-9]{2}), ([0-9]{1,2}), ([0-9]{1,2})\)/);
      await expect(listDot(owner.page, room.id)).toHaveAccessibleName(new RegExp(`^Busy - ${note}`));
      await owner.page.screenshot({ path: `${SHOTS}/header-busy.png` });

      // His manager records a day off for him today: on leave, at once.
      const leave = await max.post('/leave', { userId: idOf('sam'), startsOn: localDay(0), endsOn: localDay(0), note: 'A day off' });
      leaveId = leave.id;
      await expect(dot).toHaveAccessibleName(/^On leave/, { timeout: 10_000 });
      await expect(owner.page.getByText(/^On leave, /).first()).toBeVisible();

      await max.del(`/leave/${leave.id}`);
      leaveId = undefined;
      await expect(dot).not.toHaveAccessibleName(/^On leave/, { timeout: 10_000 });

      expect(reads(), 'the whole organization was never read').toBe(0);
    } finally {
      if (leaveId) await max.del(`/leave/${leaveId}`).catch(() => undefined);
      await sam.put('/presence/availability', { status: 'available', today: localDay(0) });
      await Promise.all([sam.dispose(), max.dispose()]);
    }
  });

  test('somebody in a call reads as busy while it lasts', async ({ as }) => {
    const olivia = await apiAs('owner');
    const toPat = await olivia.post('/channels/direct', { userId: idOf('pat') });
    await olivia.dispose();
    const patApi = await apiAs('pat');
    const room = await patApi.post('/channels/direct', { userId: idOf('alice') });
    await patApi.dispose();

    const owner = await as('owner');
    await owner.page.goto('/chat');
    const dot = listDot(owner.page, toPat.id);
    const alice = await as('alice');
    const pat = await as('pat');
    await pat.page.goto(`/chat/${room.id}`);
    await expect(dot).toHaveAccessibleName(/^Available/, { timeout: 15_000 });

    await pat.page.getByRole('button', { name: 'Start a call', exact: true }).click();
    const ring = alice.page.getByRole('dialog').filter({ hasText: /^Incoming call/ });
    await expect(ring).toBeVisible({ timeout: 20_000 });
    await ring.getByRole('button', { name: 'Answer' }).click();
    await expect(dot).toHaveAccessibleName(/^Busy/, { timeout: 20_000 });

    await pat.page.getByRole('button', { name: 'Leave the call' }).first().click();
    await expect(dot).toHaveAccessibleName(/^Available/, { timeout: 20_000 });
  });

  test('a page asks only for the people it shows', async ({ as }) => {
    const owner = await as('owner');
    const asked: string[][] = [];
    owner.page.on('request', (r) => {
      if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/presence/availability/lookup') {
        asked.push(JSON.parse(r.postData() ?? '{}').ids ?? []);
      }
    });
    const subscribed: string[][] = [];
    owner.page.on('websocket', (ws) =>
      ws.on('framesent', ({ payload }) => {
        try {
          const msg = JSON.parse(String(payload));
          if (msg.type === 'presence.subscribe') subscribed.push(msg.payload.userIds);
        } catch {
          /* not JSON */
        }
      })
    );
    const pat = await apiAs('pat');
    const room = await pat.post('/channels/direct', { userId: idOf('owner') });
    await pat.dispose();
    await owner.page.goto(`/chat/${room.id}`);
    await expect(headerDot(owner.page, /Pat Platform/)).toBeVisible();
    // The subscription settles a moment after the page draws: Pat, and Olivia
    // herself for the header.
    const latest = () => subscribed[subscribed.length - 1] ?? [];
    await expect.poll(() => latest().includes(idOf('pat')) && latest().includes(idOf('owner')), { timeout: 10_000 }).toBe(true);
    // Nobody is looked up who is not shown.
    const everShown = new Set(subscribed.flat());
    expect(asked.flat().filter((id) => !everShown.has(id))).toEqual([]);
  });
});
