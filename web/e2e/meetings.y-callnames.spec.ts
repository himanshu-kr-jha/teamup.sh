import type { Locator, Page } from '@playwright/test';
import { expect, test, type Session, type SessionOptions } from './support/fixtures';
import { PEOPLE } from './support/people';
import { apiAs, idOf, joinCall, standbyId } from './support/meetings';

// Calls are named for whoever looks at them (decision 66). A call from a direct
// message used to be saved with the conversation's name as the caller saw it, so
// the person called saw their own name over it, and a call from the Calls page
// with no title was "Untitled Call".

const SHOTS = 'test-results/callnames';
const heading = (page: Page) => page.getByTestId('call-heading');
const callName = (page: Page) => page.getByTestId('call-name');
const leave = (page: Page) => page.getByRole('button', { name: 'Leave the call' }).first();

/** Whether a piece of text is shown whole, not cut short with an ellipsis. */
const whole = (locator: Locator) => locator.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);
/** Whether it is cut short with an ellipsis and stays on one line inside its box. */
const truncatedCleanly = (locator: Locator) =>
  locator.evaluate((el) => {
    const style = getComputedStyle(el);
    const box = el.getBoundingClientRect();
    const lineHeight = parseFloat(style.lineHeight) || parseFloat(style.fontSize) * 1.5;
    return el.scrollWidth > el.clientWidth && style.textOverflow === 'ellipsis' && box.height <= lineHeight + 2;
  });
/** Nothing on the page is wider than the screen. */
const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

test.describe('what a call is called', () => {
  test('Olivia calls Pat from their conversation: each sees "Call with" the other, and a rename reaches Pat at once', async ({ as }) => {
    test.setTimeout(150_000);
    const owner = await apiAs('owner');
    const room = await owner.post('/channels/direct', { userId: idOf('pat') });
    const olivia = await as('owner');
    const pat = await as('pat', { phone: 'android', theme: 'dark', width: 375, height: 812 });
    await pat.page.goto('/chat');

    await olivia.page.goto(`/chat/${room.id}`);
    await olivia.page.getByRole('button', { name: 'Start a call', exact: true }).click();

    // The ring says who is calling, and what Pat calls the call: never Pat's own name.
    const ring = pat.page.getByRole('dialog').filter({ hasText: /^Incoming call/ });
    await expect(ring).toBeVisible({ timeout: 20_000 });
    await expect(ring.getByTestId('incoming-call-name')).toHaveText(`Call with ${PEOPLE.owner.name}`);
    await expect(ring).not.toContainText(PEOPLE.pat.name);
    await pat.page.waitForTimeout(300); // the dialog's opening animation
    await pat.page.screenshot({ path: `${SHOTS}/ring-phone-dark.png` });

    // Olivia, still ringing, sees Pat's name, and so does her browser tab.
    await expect(callName(olivia.page)).toHaveText(`Call with ${PEOPLE.pat.name}`, { timeout: 20_000 });
    await expect(olivia.page).toHaveTitle(`Call with ${PEOPLE.pat.name} - TeamUp`);

    await ring.getByRole('button', { name: 'Answer' }).click();
    await expect(leave(pat.page)).toBeVisible({ timeout: 30_000 });
    await expect(callName(pat.page)).toHaveText(`Call with ${PEOPLE.owner.name}`, { timeout: 20_000 });
    await expect(heading(pat.page)).toHaveAttribute('data-people', '2', { timeout: 20_000 });
    await expect(pat.page).toHaveTitle(`Call with ${PEOPLE.owner.name} - TeamUp`);
    for (const line of await heading(pat.page).locator('span').all()) {
      expect(await whole(line), `"${await line.textContent()}" is shown whole at 375px`).toBe(true);
    }
    await pat.page.screenshot({ path: `${SHOTS}/dm-bar-phone-dark.png` });
    await olivia.page.screenshot({ path: `${SHOTS}/dm-bar-desktop-light.png` });

    // Pat did not start the call, so the name is not a button for Pat.
    await expect(pat.page.getByRole('button', { name: /Rename the call/ })).toHaveCount(0);

    // Olivia started it, so she can rename it from its name.
    const renamed = `Budget review ${Date.now() % 10_000}`;
    await olivia.page.getByRole('button', { name: /Rename the call/ }).click();
    const dialog = olivia.page.getByRole('dialog', { name: 'Rename the call' });
    await expect(dialog.getByLabel('Name')).toHaveValue(`Call with ${PEOPLE.pat.name}`);
    await dialog.getByLabel('Name').fill('   ');
    await expect(dialog.getByRole('button', { name: 'Rename' })).toBeDisabled();
    await dialog.getByLabel('Name').fill(`  ${renamed}  `);
    await dialog.getByRole('button', { name: 'Rename' }).click();
    await expect(dialog).toBeHidden();
    await expect(callName(olivia.page)).toHaveText(renamed);

    // Pat hears it without doing anything, and is told who did it.
    await expect(callName(pat.page)).toHaveText(renamed, { timeout: 10_000 });
    await expect(
      pat.page.getByText(`${PEOPLE.owner.name} renamed the call to “${renamed}”.`, { exact: true })
    ).toBeVisible();
    await expect(pat.page).toHaveTitle(`${renamed} - TeamUp`);

    // The log keeps it.
    await olivia.page.getByRole('button', { name: 'Show the call log' }).click();
    const log = olivia.page.getByRole('dialog', { name: 'Call log' });
    await expect(log.getByText(`${PEOPLE.owner.name} renamed the call to “${renamed}”`)).toBeVisible({ timeout: 15_000 });
    await expect(log).toContainText(`${renamed}: everything that happened`);
    await olivia.page.keyboard.press('Escape');

    await leave(pat.page).click();
    await leave(olivia.page).click();

    // And so do the calls lists afterwards, for both of them.
    for (const page of [olivia.page, pat.page]) {
      await page.goto('/calls');
      await expect(page.getByTestId('call-name').filter({ hasText: renamed })).toBeVisible({ timeout: 15_000 });
      await expect(page.getByText('Untitled Call')).toHaveCount(0);
    }
    await owner.dispose();
  });

  test('a call from a channel is "#channel call" for everybody', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const name = `design-${Date.now() % 100_000}`;
    const channel = await owner.post('/channels', { type: 'group', name });
    await owner.post(`/channels/${channel.id}/members`, { userId: idOf('alice') });
    const olivia = await as('owner');
    const alice = await as('alice');
    await alice.page.goto('/chat');

    await olivia.page.goto(`/chat/${channel.id}`);
    await olivia.page.getByRole('button', { name: 'Start a call', exact: true }).click();
    await expect(callName(olivia.page)).toHaveText(`#${name} call`, { timeout: 20_000 });

    const ring = alice.page.getByRole('dialog').filter({ hasText: /^Incoming call/ });
    await expect(ring).toBeVisible({ timeout: 20_000 });
    await expect(ring.getByTestId('incoming-call-name')).toHaveText(`#${name} call`);
    await ring.getByRole('button', { name: 'Answer' }).click();
    await expect(callName(alice.page)).toHaveText(`#${name} call`, { timeout: 20_000 });
    await olivia.page.screenshot({ path: `${SHOTS}/channel-bar-desktop-light.png` });

    await leave(alice.page).click();
    await leave(olivia.page).click();
    await alice.page.goto('/calls');
    await expect(alice.page.getByTestId('call-name').filter({ hasText: `#${name} call` }).first()).toBeVisible({ timeout: 15_000 });
    await owner.dispose();
  });

  test('a call from the Calls page with no name is named after its people, and a long name truncates cleanly', async ({ as }) => {
    test.setTimeout(150_000);
    const owner = await apiAs('owner');
    // What the Start a call dialog sends with its title left empty.
    const call = await owner.post('/calls', {
      callType: 'video',
      invitees: [idOf('alice'), idOf('max'), idOf('pat'), idOf('sam')],
    });
    try {
      expect(call.title, 'nothing is saved as its title').toBeUndefined();
      expect(call.displayTitle).toBe(`Call with ${PEOPLE.alice.name}, ${PEOPLE.max.name} and 2 others`);

      // Alice sees whoever started it first, and not herself.
      const alice = await as('alice', { theme: 'dark' });
      await alice.page.goto('/calls');
      const aliceSees = `Call with ${PEOPLE.owner.name}, ${PEOPLE.max.name} and 2 others`;
      // It is still ringing her, and the ring says the same name.
      const ring = alice.page.getByRole('dialog').filter({ hasText: /^Incoming video call/ });
      await expect(ring.getByTestId('incoming-call-name')).toHaveText(aliceSees, { timeout: 20_000 });
      await alice.page.screenshot({ path: `${SHOTS}/ring-group-desktop-dark.png` });
      await ring.getByRole('button', { name: 'Decline' }).click();
      await expect(ring).toBeHidden();
      await expect(alice.page.getByTestId('call-name').filter({ hasText: aliceSees }).first()).toBeVisible({ timeout: 15_000 });
      // Searching for a person finds the calls named after them.
      await alice.page.getByPlaceholder(/Search/).first().fill('Max Man');
      await expect(alice.page.getByTestId('call-name').filter({ hasText: aliceSees }).first()).toBeVisible();
      await alice.page.screenshot({ path: `${SHOTS}/calls-list-desktop-dark.png` });

      // A name of the longest kind, on a phone and in the corner window.
      const olivia = await as('owner', { phone: 'iphone', width: 375, height: 812 });
      await joinCall(olivia.page, call.id);
      await expect(callName(olivia.page)).toHaveText(`Call with ${PEOPLE.alice.name}, ${PEOPLE.max.name} and 2 others`, {
        timeout: 20_000,
      });
      const long = `Quarterly planning with the platform, sales and design teams about the roadmap for next year ${Date.now() % 1000}`.slice(0, 120);
      // On a phone the options are under More (PhoneCall board).
      await olivia.page.getByRole('button', { name: 'More call controls' }).click();
      await olivia.page.getByTestId('call-more-sheet').getByRole('button', { name: 'More call options' }).click();
      await olivia.page.getByRole('menuitem', { name: 'Rename the call' }).click();
      const dialog = olivia.page.getByRole('dialog', { name: 'Rename the call' });
      await dialog.getByLabel('Name').fill(long);
      await expect(dialog.getByText(`${[...long].length}/120`)).toBeVisible();
      await olivia.page.screenshot({ path: `${SHOTS}/rename-dialog-phone-light.png` });
      await dialog.getByRole('button', { name: 'Rename' }).click();
      await expect(dialog).toBeHidden();

      const shown = callName(olivia.page).locator('span').first();
      await expect(shown).toHaveText(long);
      expect(await truncatedCleanly(shown), 'a long name is cut short on one line at 375px').toBe(true);
      expect(await noSideways(olivia.page), 'nothing goes off the side of the screen').toBe(true);
      await expect(olivia.page.getByRole('button', { name: 'Leave the call' }).first()).toBeInViewport();
      await olivia.page.screenshot({ path: `${SHOTS}/long-bar-phone-light.png` });

      await olivia.page.getByRole('button', { name: 'Minimise the call' }).click();
      const corner = olivia.page.getByTestId('call-window');
      await expect(corner).toBeVisible();
      const cornerName = corner.getByTestId('call-name');
      await expect(cornerName).toHaveText(long);
      expect(await truncatedCleanly(cornerName), 'cut short in the corner window too').toBe(true);
      await expect(corner.getByRole('button', { name: 'Leave the call' })).toBeInViewport();
      await olivia.page.screenshot({ path: `${SHOTS}/long-corner-phone-light.png` });

      // The same in the dark, on a laptop's corner window.
      const oliviaLaptop = await as('owner', { theme: 'dark' });
      await oliviaLaptop.page.goto('/calls');
      await expect(oliviaLaptop.page.getByTestId('call-name').filter({ hasText: long })).toBeVisible({ timeout: 15_000 });
      await oliviaLaptop.page.screenshot({ path: `${SHOTS}/long-calls-list-desktop-dark.png` });

      await corner.getByRole('button', { name: 'Leave the call' }).click();
    } finally {
      // Ended whatever happened: left ringing, it would ring Alice in the next
      // spec as soon as she signs in.
      await owner.post(`/calls/${call.id}/end`).catch(() => {});
      await owner.dispose();
    }
  });
});

// product-gaps-dec section 6: a guest already in a call sees it renamed, from a
// LiveKit data packet the server sends into the room. Written before the build.
test.describe('a guest in the call sees it renamed', () => {
  /** The organizer's call with a guest in it, by the direct link. */
  async function callWithAGuest(
    as: (who: 'owner' | 'sam', options?: SessionOptions) => Promise<Session>,
    guestOptions: SessionOptions = {}
  ) {
    const owner = await apiAs('owner');
    const call = await owner.post('/calls', { title: `Guest rename ${Date.now() % 100_000}`, callType: 'video', invitees: [await standbyId()] });
    const olivia = await as('owner');
    await joinCall(olivia.page, call.id);
    const link = await owner.put(`/calls/${call.id}/guest-link`, { enabled: true });
    const guest = await as('sam', { signedOut: true, ...guestOptions });
    await guest.page.goto(link.directPath);
    await guest.page.getByLabel('Your name').fill('Gail Guest');
    await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
    await expect(guest.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
    await expect(guest.page.getByText(call.displayTitle ?? call.title, { exact: false }).first()).toBeVisible();
    return { owner, call, olivia, guest };
  }
  const guestBarName = (page: Page) => page.getByTestId('call-heading');

  test('a guest in the call sees it renamed at once', async ({ as }) => {
    test.setTimeout(120_000);
    const { owner, call, guest } = await callWithAGuest(as);
    try {
      const renamed = `Renamed for guests ${Date.now() % 10_000}`;
      await owner.put(`/calls/${call.id}/title`, { title: renamed });
      await expect(guestBarName(guest.page)).toContainText(renamed, { timeout: 2_000 });
    } finally {
      await owner.post(`/calls/${call.id}/end`).catch(() => undefined);
      await owner.dispose();
    }
  });

  test('a guest who missed a rename while reconnecting catches up', async ({ as }) => {
    test.setTimeout(150_000);
    const { owner, call, guest } = await callWithAGuest(as);
    try {
      await guest.context.setOffline(true);
      const renamed = `Renamed while away ${Date.now() % 10_000}`;
      await owner.put(`/calls/${call.id}/title`, { title: renamed });
      await guest.page.waitForTimeout(3_000);
      await guest.context.setOffline(false);
      await expect(guestBarName(guest.page)).toContainText(renamed, { timeout: 45_000 });
      // The browser reports the requests that failed while it was offline, and LiveKit's
      // client, reconnecting, can try to renegotiate a moment before its signal connection
      // is back ("cannot send signal request before connected"); it sends it once it is.
      // The rename can show before LiveKit has finished reconnecting, and that notice then
      // came after the filter below, while the test ended (CI, 24 December). The guest
      // leaves first, so that nothing is still reconnecting once the filter has run.
      await guest.page.getByRole('button', { name: 'Leave the call' }).click();
      await expect(guest.page.getByTestId('guest-notice')).toContainText('You left the meeting.', { timeout: 20_000 });
      // A reconnect still in flight as the guest leaves can fail a moment later, after
      // the filter below had already run (29 December, a busy machine): it settles first.
      await guest.page.waitForTimeout(2_000);
      // Coming back online, LiveKit's client can also be handed the answer to an offer
      // it made before the drop, after it has already settled the connection again; it
      // logs "unable to set answer" and its own promise throws "Called in wrong state:
      // stable", and the call carries on (CI, 25 December). And a reconnect it tries while
      // the guest is still offline fails with "Websocket closed before the connection
      // opened" before the one that works (1 run in 5 locally, 28 December). Only these
      // exact notices go.
      guest.problems.splice(
        0,
        guest.problems.length,
        ...guest.problems.filter(
          (p) =>
            !/ERR_INTERNET_DISCONNECTED|net::ERR_|cannot send signal request before connected|\[console\] unable to set answer |Failed to set remote answer sdp: Called in wrong state: stable|\[console\] Websocket closed before the connection opened /.test(p)
        )
      );
    } finally {
      await owner.post(`/calls/${call.id}/end`).catch(() => undefined);
      await owner.dispose();
    }
  });

  test("a long rename on a guest's phone, dark", async ({ as }) => {
    test.setTimeout(120_000);
    const { owner, call, guest } = await callWithAGuest(as, { phone: 'android', theme: 'dark', width: 375, height: 812 });
    try {
      const long = `Quarterly planning with the platform, sales and design teams about the roadmap for next year ${Date.now() % 1000}`.slice(0, 120);
      await owner.put(`/calls/${call.id}/title`, { title: long });
      const shown = guestBarName(guest.page);
      await expect(shown).toContainText(long.slice(0, 40), { timeout: 5_000 });
      expect(await truncatedCleanly(shown), 'cut short on one line at 375px').toBe(true);
      await expect(guest.page.getByText('You are a guest')).toBeHidden();
      await expect(guest.page.getByRole('button', { name: 'More call options' })).toBeInViewport();
      expect(await noSideways(guest.page), 'nothing goes off the side of the screen').toBe(true);
      await guest.page.screenshot({ path: `${SHOTS}/guest-long-rename-phone-dark.png` });
    } finally {
      await owner.post(`/calls/${call.id}/end`).catch(() => undefined);
      await owner.dispose();
    }
  });
});
