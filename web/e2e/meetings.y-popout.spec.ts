import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, createCall, idOf, joinCall } from './support/meetings';

// Asked for on 3 December: a call minimised, or left behind when you start
// presenting another tab, floats over the other tabs and apps in a window of its
// own, where it can still be seen and run. And a ring says who is in the call
// already, with their faces, as people come.

const inTab = (page: Page) => page.getByTestId('popped-out-note');

/** Presses Pop out and returns the floating window, which Playwright sees as a page of its own. */
async function popOut(page: Page): Promise<Page> {
  const [pip] = await Promise.all([page.context().waitForEvent('page'), page.getByRole('button', { name: 'Pop out the call' }).click()]);
  await expect(pip.getByTestId('call-popout')).toBeVisible();
  return pip;
}

// Pressing a button in the floating window that closes it: the window can be
// gone before Playwright hears back from the click, which it then reports as
// "Target page, context or browser has been closed". The close is what the
// test waits for, so only that one error is let through.
async function clickToClose(pip: Page, name: string) {
  await Promise.all([
    pip.waitForEvent('close'),
    pip
      .getByRole('button', { name })
      .click()
      .catch((err: unknown) => {
        if (!String(err).includes('has been closed')) throw err;
      }),
  ]);
}

// A picture of the floating window without waiting for its fonts. With any
// context.route in place (the fixtures route sign-in), Playwright never lets a
// Document Picture-in-Picture window's own requests finish, so the font it asks
// for stays loading, document.fonts.ready never settles, and a plain screenshot
// waits until it times out. Outside Playwright the window loads the font at once
// (checked on 2 January 2027 with a bare page, with and without a route).
async function shotOfFloating(pip: Page, path: string) {
  const before = process.env.PW_TEST_SCREENSHOT_NO_FONTS_READY;
  process.env.PW_TEST_SCREENSHOT_NO_FONTS_READY = '1';
  try {
    await pip.screenshot({ path });
  } finally {
    if (before === undefined) delete process.env.PW_TEST_SCREENSHOT_NO_FONTS_READY;
    else process.env.PW_TEST_SCREENSHOT_NO_FONTS_READY = before;
  }
}

async function allGone(api: Awaited<ReturnType<typeof apiAs>>, callId: string) {
  await expect
    .poll(async () => (await api.get(`/calls/${callId}`)).status, { message: 'the call to be over', timeout: 60_000 })
    .toBe('ended');
}

test.describe('the call in its own floating window', () => {
  test('pops out with its people and its buttons, comes back, and leaving there leaves', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Popout ${Date.now()}`, [idOf('alice')]);
    const olivia = await as('owner');
    await joinCall(olivia.page, call.id);
    const alice = await as('alice');
    await joinCall(alice.page, call.id);
    await expect(olivia.page.getByText('Alice Archer', { exact: true }).first()).toBeVisible({ timeout: 20_000 });

    // From the full call.
    let pip = await popOut(olivia.page);
    const floating = pip.getByTestId('call-popout');
    await expect(floating.getByTestId('call-name')).toHaveText(call.title);
    await expect(floating.getByText('2 in call')).toBeVisible();
    await expect(floating.getByText('Alice', { exact: true }).first()).toBeVisible({ timeout: 20_000 });
    // Dressed like the app, not left as a bare page.
    expect(await floating.evaluate((el) => getComputedStyle(el).backgroundColor)).not.toBe('rgba(0, 0, 0, 0)');
    await expect(pip).toHaveTitle(call.title);
    // The tab says where the call went, and holds no second copy of it.
    await expect(inTab(olivia.page)).toContainText('The call is in its own window');
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' })).toHaveCount(0);

    // Its buttons work there: the microphone turns over, and stays so in the tab.
    const mic = floating.getByRole('button', { name: /^Turn your microphone (on|off)$/ });
    const before = await mic.getAttribute('aria-label');
    const after = before === 'Turn your microphone off' ? 'Turn your microphone on' : 'Turn your microphone off';
    await mic.click();
    await expect(floating.getByRole('button', { name: after })).toBeVisible();
    // At the size it opens at: a headless browser draws it as big as a page.
    await pip.setViewportSize({ width: 360, height: 270 });
    await expect(floating.getByRole('button', { name: 'Leave the call' })).toBeInViewport();
    await shotOfFloating(pip, 'test-results/call-popout.png');
    await olivia.page.screenshot({ path: 'test-results/call-popout-tab.png' });

    // Brought back from the tab: the window closes and the call is in the tab again.
    await Promise.all([pip.waitForEvent('close'), inTab(olivia.page).getByRole('button', { name: 'Bring the call back here' }).click()]);
    await expect(olivia.page.getByRole('button', { name: 'Minimise the call' })).toBeVisible();
    await expect(olivia.page.getByRole('button', { name: after })).toBeVisible();

    // Closed with the window's own close button: the same.
    pip = await popOut(olivia.page);
    await pip.close();
    await expect(olivia.page.getByRole('button', { name: 'Minimise the call' })).toBeVisible();

    // From the corner window, on another page.
    await olivia.page.getByRole('button', { name: 'Minimise the call' }).click();
    await expect(olivia.page.getByTestId('call-window')).toBeVisible();
    pip = await popOut(olivia.page);
    await expect(olivia.page.getByTestId('call-window')).toHaveCount(0);
    await expect(inTab(olivia.page)).toBeVisible();
    // Expand in the floating window brings the whole call back to the tab.
    await clickToClose(pip, 'Expand the call');
    await expect(olivia.page).toHaveURL(new RegExp(`/calls/${call.id}`));
    await expect(olivia.page.getByRole('button', { name: 'Minimise the call' })).toBeVisible();

    // Leaving from the floating window leaves the call, and the window goes with it.
    pip = await popOut(olivia.page);
    await clickToClose(pip, 'Leave the call');
    await expect(inTab(olivia.page)).toHaveCount(0);
    await expect(alice.page.getByText('Olivia Owner', { exact: true })).toHaveCount(0, { timeout: 20_000 });
    await alice.page.getByRole('button', { name: 'Leave the call' }).first().click();
    await allGone(owner, call.id);
    await owner.dispose();
  });

  test('opens by itself when the tab is left during a call, and not once the call is over', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Auto popout ${Date.now()}`, [idOf('alice')]);
    const olivia = await as('owner');
    // Chrome calls this handler when you switch tabs during a call. A headless
    // browser has no tabs to switch, so the test keeps it to call itself.
    await olivia.page.addInitScript(() => {
      const session = navigator.mediaSession;
      const set = session.setActionHandler.bind(session);
      session.setActionHandler = (action: MediaSessionAction, handler: MediaSessionActionHandler | null) => {
        if ((action as string) === 'enterpictureinpicture') (window as any).__enterPip = handler;
        return set(action, handler);
      };
    });
    await joinCall(olivia.page, call.id);
    await expect.poll(() => olivia.page.evaluate(() => typeof (window as any).__enterPip)).toBe('function');

    // Chrome lets the handler open the window without a click; a test has to give it one.
    await olivia.page.evaluate(() => document.addEventListener('pointerup', () => (window as any).__enterPip(), { once: true }));
    const [pip] = await Promise.all([olivia.page.context().waitForEvent('page'), olivia.page.getByTestId('call-heading').click()]);
    await expect(pip.getByTestId('call-popout')).toBeVisible();
    await expect(inTab(olivia.page)).toBeVisible();

    await clickToClose(pip, 'Leave the call');
    await expect.poll(() => olivia.page.evaluate(() => (window as any).__enterPip)).toBeNull();
    await allGone(owner, call.id);
    await owner.dispose();
  });
});

test.describe('the call on a phone', () => {
  test('offers no Pop out, which a phone cannot do, and leaves the name room', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Phone popout ${Date.now()}`, [idOf('alice')]);
    const olivia = await as('owner');
    await olivia.page.setViewportSize({ width: 375, height: 740 });
    await joinCall(olivia.page, call.id);
    await expect(olivia.page.getByRole('button', { name: 'Minimise the call' })).toBeVisible();
    await expect(olivia.page.getByRole('button', { name: 'Pop out the call' })).toBeHidden();
    await olivia.page.getByRole('button', { name: 'Leave the call' }).first().click();
    await allGone(owner, call.id);
    await owner.dispose();
  });
});

test.describe('a ring into a call that people are in', () => {
  test('shows who is in it already, and whoever comes in while it rings', async ({ as }) => {
    test.setTimeout(150_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, '', [idOf('alice'), idOf('pat')]);
    try {
      const olivia = await as('owner');
      await joinCall(olivia.page, call.id);

      const alice = await as('alice');
      await alice.page.goto('/calls');
      const ring = alice.page.getByRole('dialog').filter({ hasText: /^Incoming video call/ });
      await expect(ring).toContainText('Olivia Owner is calling.', { timeout: 20_000 });
      // Only Olivia, who is calling: the ring says so already.
      await expect(ring.getByRole('status', { name: 'Who is in the call' })).toHaveCount(0);

      const pat = await as('pat');
      await joinCall(pat.page, call.id);
      const whoIsIn = ring.getByRole('status', { name: 'Who is in the call' });
      await expect(whoIsIn.locator('p')).toHaveText('Olivia and Pat are in the call', { timeout: 20_000 });
      // A face each.
      await expect(whoIsIn.locator(':scope > div > *')).toHaveCount(2);
      await alice.page.screenshot({ path: 'test-results/ring-who-is-in.png' });

      await ring.getByRole('button', { name: 'Decline' }).click();
      await expect(ring).toBeHidden();
      await pat.page.getByRole('button', { name: 'Leave the call' }).first().click();
      await olivia.page.getByRole('button', { name: 'Leave the call' }).first().click();
    } finally {
      // Ended whatever happened, so it does not ring anybody in the next test.
      await owner.post(`/calls/${call.id}/end`).catch(() => {});
      await owner.dispose();
    }
  });
});
