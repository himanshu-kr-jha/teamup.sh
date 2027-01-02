import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, at, idOf, iso, joinCall, leaveCall, standbyId, callRow } from './support/meetings';
import { PEOPLE, readState } from './support/people';

// product-gaps-dec section 3: the calls list by channel, who started each
// call, and fresh when a call ends.
//
// Written before the build, from the spec alone. What the page has to offer
// for these to find it: a filter whose accessible name says "channel" (a
// select or a combobox) with "All conversations" and the reader's channels,
// and, beside the chosen call, a muted line "Started by ..." or "Organized by ..."
// (the rows follow the Past calls board: a name, a time line and the faces).

const SHOTS = 'test-results/callslist';
const stamp = () => `${Date.now() % 1_000_000}`;
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

const channelFilter = (page: Page) => page.getByRole('combobox', { name: /channel/i });
const statusFilter = (page: Page) => page.getByRole('combobox', { name: 'Filter calls by status' });
// Found by test id rather than by role: while somebody is being rung, the ring is a
// modal dialog and the list behind it is hidden from the accessibility tree.
const heading = (page: Page, name: string) => page.getByTestId('call-name').filter({ hasText: name });
/** A call's row in Past calls: its name, its status and its lines. */
const card = (page: Page, name: string) => callRow(page, name).first();
/**
 * Who is behind a call, as the call opened beside the list says it. Opened by
 * its address: while the reader is being rung, the ring covers the list.
 */
async function starterOf(page: Page, id: string) {
  await page.goto(`/meetings/calls?call=${id}`);
  return page.getByTestId('call-detail').getByTestId('call-starter');
}

/** Picks an option of a filter, whether it is drawn as a native select or as a list. */
async function choose(page: Page, control: Locator, option: string) {
  if ((await control.evaluate((el) => el.tagName)) === 'SELECT') {
    await control.selectOption({ label: option });
    return;
  }
  await control.click();
  await page.getByRole('option', { name: option, exact: true }).click();
}

/** A call in the channel, or to the invitees; with neither, to Quinn Standby, who never answers. */
async function callIn(api: Awaited<ReturnType<typeof apiAs>>, title: string, channelId?: string, invitees: string[] = []) {
  if (!channelId && invitees.length === 0) invitees = [await standbyId()];
  return api.post('/calls', { title, callType: 'video', channelId, invitees });
}

test.describe('the calls list', () => {
  test('the calls list narrows to one channel and keeps it in the address', async ({ as }) => {
    const owner = await apiAs('owner');
    const seeded = readState().channelId;
    const second = await owner.post('/channels', { type: 'group', name: `calls-second-${stamp()}` });
    // Somebody else in it, or a call there would hold only its caller and is refused.
    await owner.post(`/channels/${second.id}/members`, { userId: await standbyId() });
    const here = `Seeded channel call ${stamp()}`;
    const there = `Second channel call ${stamp()}`;
    const a = await callIn(owner, here, seeded);
    const b = await callIn(owner, there, second.id);
    await owner.post(`/calls/${a.id}/end`);
    await owner.post(`/calls/${b.id}/end`);

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto('/calls');
    await expect(heading(page, here)).toBeVisible();
    await expect(heading(page, there)).toBeVisible();

    await choose(page, channelFilter(page), 'e2e-room');
    await expect(heading(page, here)).toBeVisible();
    await expect(heading(page, there)).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${seeded}`));

    await page.reload();
    await expect(heading(page, here)).toBeVisible();
    await expect(heading(page, there)).toHaveCount(0);

    await choose(page, channelFilter(page), 'All conversations');
    await expect(heading(page, there)).toBeVisible();
    await expect(page).not.toHaveURL(/[?&]channel=/);

    // An id the reader cannot read is treated as all conversations.
    await page.goto('/calls?channel=00000000-0000-0000-0000-000000000000');
    await expect(heading(page, there)).toBeVisible();
    await owner.dispose();
  });

  test('each call says who started it', async ({ as }) => {
    const pat = await apiAs('pat');
    const owner = await apiAs('owner');
    const title = `Pat's call ${stamp()}`;
    const call = await callIn(pat, title, undefined, [idOf('owner')]);
    const meeting = `Olivia's meeting ${stamp()}`;
    const planned = await owner.post('/meetings', { title: meeting, startsAt: iso(at(2, 10)), endsAt: iso(at(2, 11)), inviteeIds: [idOf('pat')] });
    try {
      const olivia = await as('owner');
      await olivia.page.goto('/calls');
      await expect(card(olivia.page, title)).toBeAttached();
      await expect(await starterOf(olivia.page, call.id)).toHaveText(`Started by ${PEOPLE.pat.name}`);
      await expect(await starterOf(olivia.page, planned.meeting.id)).toHaveText('Organized by you');

      const patSession = await as('pat');
      await patSession.page.goto('/calls');
      await expect(await starterOf(patSession.page, call.id)).toHaveText('Started by you');
      await expect(await starterOf(patSession.page, planned.meeting.id)).toHaveText(`Organized by ${PEOPLE.owner.name}`);
    } finally {
      await pat.post(`/calls/${call.id}/end`).catch(() => undefined);
      await Promise.all([pat.dispose(), owner.dispose()]);
    }
  });

  test('leaving a call shows it ended on the list at once', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const title = `Short call ${stamp()}`;
    // A call to Pat, who comes and goes first: nobody calls only themselves, and a
    // call nobody answered would turn into a message instead.
    const call = await callIn(owner, title, undefined, [idOf('pat')]);
    try {
      const pat = await as('pat');
      await joinCall(pat.page, call.id);
      const olivia = await as('owner');
      const page = olivia.page;
      // Seen once while it runs, so a cached list is what she comes back to.
      await page.goto('/calls');
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/active/i);

      await joinCall(page, call.id);
      const patTile = page.locator(`[data-testid="participant-tile"][data-person="${idOf('pat')}"]`);
      await expect(patTile.first()).toBeVisible({ timeout: 30_000 });
      await leaveCall(pat.page);
      // Olivia is the last out once she sees Pat go, and so ends the call.
      await expect(patTile).toHaveCount(0, { timeout: 30_000 });
      await leaveCall(page);
      await expect(page).toHaveURL(/\/calls$/);
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/ended/i, { timeout: 2_000 });
      // Its time line gives the time it ran: "Today 11:00 – 11:42 AM".
      await expect(card(page, title)).toContainText(/Today \d{1,2}:\d\d( [AP]M)? – \d{1,2}:\d\d [AP]M/, { timeout: 2_000 });
    } finally {
      await owner.post(`/calls/${call.id}/end`).catch(() => undefined);
      await owner.dispose();
    }
  });

  test('a call ended elsewhere turns to ended on an open list', async ({ as }) => {
    const pat = await apiAs('pat');
    const title = `Ended elsewhere ${stamp()}`;
    const call = await callIn(pat, title, undefined, [idOf('owner')]);
    try {
      const olivia = await as('owner');
      const page = olivia.page;
      // Olivia is in the call (as the spec says), so it is answered and ends as "ended",
      // not "Missed", which is what a call nobody joined ends as.
      await joinCall(page, call.id);
      await page.goto('/calls');
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/active/i);

      await pat.post(`/calls/${call.id}/end`);
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/ended/i, { timeout: 10_000 });
    } finally {
      await pat.post(`/calls/${call.id}/end`).catch(() => undefined);
      await pat.dispose();
    }
  });

  test('a channel call ends on the list of somebody who was not in it', async ({ as }) => {
    const pat = await apiAs('pat');
    const title = `Channel call Sam missed ${stamp()}`;
    const sam = await as('sam');
    const page = sam.page;
    // Sam's socket never hears call.ended, as somebody never in the call does not:
    // only the list's own refresh can show it.
    await page.routeWebSocket(/\/ws$/, (ws) => {
      const server = ws.connectToServer();
      server.onMessage((m) => {
        if (!String(m).includes('call.ended')) ws.send(m);
      });
      ws.onMessage((m) => server.send(m));
    });
    await page.clock.install();
    await page.goto('/calls');
    const call = await callIn(pat, title, readState().channelId);
    try {
      await page.reload();
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/active/i);
      await pat.post(`/calls/${call.id}/end`);
      await page.clock.runFor(35_000);
      await expect(card(page, title).getByTestId('call-status')).toHaveText(/ended/i, { timeout: 5_000 });
    } finally {
      await pat.post(`/calls/${call.id}/end`).catch(() => undefined);
      await pat.dispose();
    }
  });

  test('the calls list filters on a phone, dark', async ({ as }) => {
    const owner = await apiAs('owner');
    const seeded = readState().channelId;
    const pat = await apiAs('pat');
    const title = `Phone list call ${stamp()}`;
    const call = await callIn(pat, title, seeded, [idOf('owner')]);
    await pat.post(`/calls/${call.id}/end`);

    const phone = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
    const page = phone.page;
    await page.goto(`/calls?channel=${seeded}`);
    await expect(heading(page, title)).toBeVisible();
    const header = await page.getByRole('heading', { name: 'Meetings', level: 1 }).boundingBox();
    const [s, c] = [await statusFilter(page).boundingBox(), await channelFilter(page).boundingBox()];
    expect(s && c, 'both filters are on screen').toBeTruthy();
    expect(Math.abs(s!.y - c!.y), 'both filters on one row').toBeLessThanOrEqual(4);
    expect(s!.y, 'under the header').toBeGreaterThan(header!.y + header!.height);
    for (const box of [s!, c!]) {
      expect(box.width, 'each about half the width').toBeGreaterThan(375 * 0.35);
      expect(box.x + box.width).toBeLessThanOrEqual(375);
    }
    await expect(page.getByRole('button', { name: 'Call now' })).toBeInViewport();
    expect(await noSideways(page)).toBe(true);
    await page.screenshot({ path: `${SHOTS}/filters-phone-dark.png` });

    const desk = await as('owner', { theme: 'dark' });
    await desk.page.goto('/calls');
    const line = await starterOf(desk.page, call.id);
    await expect(line).toHaveText(`Started by ${PEOPLE.pat.name}`);
    await expect(line).toBeVisible();
    const colours = await line.evaluate((el) => {
      const probe = document.createElement('span');
      probe.className = 'text-muted-foreground';
      document.body.appendChild(probe);
      const want = getComputedStyle(probe).color;
      probe.remove();
      return { got: getComputedStyle(el).color, want };
    });
    expect(colours.got, 'the started-by line is muted').toBe(colours.want);
    await desk.page.screenshot({ path: `${SHOTS}/list-desktop-dark.png` });
    await Promise.all([owner.dispose(), pat.dispose()]);
  });
});
