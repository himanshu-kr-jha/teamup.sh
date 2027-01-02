import type { Page } from '@playwright/test';
import { expect, settled, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// TeamUp on a phone's home screen: what the browser needs to install it, and
// the app's own offer to, on Android at a tap and on an iPhone by showing how.

/** Stands in for Chrome's offer to install, which a test browser never makes. Returns how often it was used. */
async function offerInstall(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { asked: number };
    w.asked = 0;
    const e = new Event('beforeinstallprompt', { cancelable: true }) as Event & { prompt: () => Promise<void>; userChoice: Promise<{ outcome: string }> };
    e.prompt = async () => {
      w.asked++;
      setTimeout(() => window.dispatchEvent(new Event('appinstalled')), 50);
    };
    e.userChoice = Promise.resolve({ outcome: 'accepted' });
    window.dispatchEvent(e);
  });
}

test.describe('TeamUp as an app on a phone', () => {
  test('the browser is given what it needs to install it, an iPhone included', async ({ request }) => {
    const manifest = await (await request.get('/manifest.webmanifest')).json();
    expect(manifest).toMatchObject({ id: '/', name: 'TeamUp', display: 'standalone', start_url: '/' });
    // A call turned sideways fills the screen.
    expect(manifest.orientation).toBeUndefined();
    for (const icon of manifest.icons) {
      const res = await request.get(icon.src);
      expect(res.status(), icon.src).toBe(200);
      expect(res.headers()['content-type']).toBe('image/png');
    }
    expect(manifest.icons.some((i: { purpose: string }) => i.purpose === 'maskable')).toBe(true);

    const html = await (await request.get('/')).text();
    for (const tag of ['rel="apple-touch-icon"', 'name="apple-mobile-web-app-capable"', 'viewport-fit=cover', 'rel="manifest"']) {
      expect(html, tag).toContain(tag);
    }
    for (const file of ['/apple-touch-icon.png', '/favicon.svg', '/favicon-32.png', '/sw.js']) {
      expect((await request.get(file)).status(), file).toBe(200);
    }
  });

  test('on Android it installs from the suggestion, which then goes, and Settings says it is installed', async ({ as }) => {
    const sam = await as('sam', { phone: 'android' });
    const banner = sam.page.getByTestId('install-banner');
    // Nothing to offer until the browser offers it.
    await sam.page.waitForTimeout(500);
    await expect(banner).toHaveCount(0);

    await offerInstall(sam.page);
    await expect(banner).toBeVisible();
    await expect(banner).toContainText('Get the TeamUp app');
    // Above the bottom navigation, not over it, and on the screen, once it has
    // arrived: part way in, it was measured off to the right.
    await settled(sam.page);
    const bar = await sam.page.getByRole('navigation', { name: 'Sections', exact: true }).boundingBox();
    const box = await banner.boundingBox();
    expect(box!.y + box!.height).toBeLessThanOrEqual(bar!.y);
    expect(box!.x).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width).toBeLessThanOrEqual(390);

    await banner.getByRole('button', { name: 'Install' }).click();
    await expect(banner).toHaveCount(0);
    expect(await sam.page.evaluate(() => (window as unknown as { asked: number }).asked)).toBe(1);

    await sam.page.goto('/settings?tab=profile');
    await expect(sam.page.getByTestId('install-card')).toContainText('TeamUp is installed on this device.');
    expect(sam.problems).toEqual([]);
  });

  test('on an iPhone it shows how, and once put away it stays away; Settings still shows how', async ({ as }) => {
    const alice = await as('alice', { phone: 'iphone' });
    const banner = alice.page.getByTestId('install-banner');
    await expect(banner).toBeVisible({ timeout: 10_000 });
    await banner.getByRole('button', { name: 'Install' }).click();

    const how = alice.page.getByRole('dialog', { name: 'Add TeamUp to your home screen' });
    await expect(how).toBeVisible();
    await expect(how).toContainText('Share');
    await expect(how).toContainText('Add to Home Screen');
    // The steps fit a phone's screen.
    await expect
      .poll(async () => {
        const box = await how.boundingBox();
        return box && box.x >= 0 && box.x + box.width <= 390;
      })
      .toBe(true);
    await alice.page.keyboard.press('Escape');
    await expect(how).toHaveCount(0);
    await expect(banner).toHaveCount(0);

    await alice.page.reload();
    await alice.page.waitForTimeout(1000);
    await expect(banner).toHaveCount(0);

    await alice.page.goto('/settings?tab=profile');
    const card = alice.page.getByTestId('install-card');
    await expect(card).toContainText('Add to Home Screen');
    expect(alice.problems).toEqual([]);
  });

  test('a narrow window on a computer is not asked to install', async ({ as }) => {
    const pat = await as('pat', { width: 390, height: 800 });
    await offerInstall(pat.page);
    await pat.page.waitForTimeout(500);
    await expect(pat.page.getByTestId('install-banner')).toHaveCount(0);
  });
  test('the suggestion takes its own room above the sections, so it covers neither the chat composer nor a task', async ({ as }) => {
    const api = await apiAs('alice');
    const stamp = Date.now();
    const room = await api.post('/channels', { type: 'group', name: `banner-${stamp}` });
    await api.post(`/channels/${room.id}/messages`, { content: 'the last message, just above the composer' });
    const task = await api.post('/tasks', { title: `Banner check ${stamp}`, assigneeId: idOf('alice'), description: 'A task to read on a phone.' });
    await api.dispose();

    /** Nothing of the page is under the suggestion, and the suggestion is not under the sections. */
    const clear = async (page: Page) => {
      const banner = page.getByTestId('install-banner');
      await expect(banner).toBeVisible({ timeout: 10_000 });
      await settled(page);
      const b = (await banner.boundingBox())!;
      const main = (await page.locator('main').boundingBox())!;
      expect(main.y + main.height, 'the page ends above the suggestion').toBeLessThanOrEqual(b.y + 0.5);
      // An open conversation on a phone is the whole screen, with no sections under it (PhoneThread board).
      const sections = page.getByRole('navigation', { name: 'Sections', exact: true });
      if (await sections.isVisible()) {
        const bar = (await sections.boundingBox())!;
        expect(b.y + b.height, 'the suggestion ends above the sections').toBeLessThanOrEqual(bar.y + 0.5);
      } else {
        expect(b.y + b.height, 'the suggestion ends on the screen').toBeLessThanOrEqual(page.viewportSize()!.height + 0.5);
      }
      expect(b.x).toBeGreaterThanOrEqual(0);
      expect(b.x + b.width).toBeLessThanOrEqual(390);
      return b;
    };

    for (const theme of ['light', 'dark'] as const) {
      const alice = await as('alice', { phone: 'iphone', theme });
      const page = alice.page;
      await page.goto(`/chat/${room.id}`);
      const composer = page.getByRole('textbox', { name: 'Message' });
      await expect(composer).toBeVisible();
      const b = await clear(page);
      const typed = (await composer.boundingBox())!;
      expect(typed.y + typed.height, 'the composer is above the suggestion').toBeLessThanOrEqual(b.y);
      // And it can be typed in and sent from without closing the suggestion first.
      await composer.fill(`typed with the suggestion showing, ${theme}`);
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText(`typed with the suggestion showing, ${theme}`)).toBeVisible();
      await page.screenshot({ path: `test-results/install-banner/chat-${theme}.png` });

      await page.goto(`/tasks/${task.id}`);
      await expect(page.getByText(`Banner check ${stamp}`).first()).toBeVisible();
      await clear(page);
      // The end of the task, scrolled to, is above the suggestion too.
      await page.locator('main').evaluate((el) => {
        for (const n of el.querySelectorAll('*')) if (n.scrollHeight > n.clientHeight + 1) n.scrollTop = n.scrollHeight;
      });
      await page.screenshot({ path: `test-results/install-banner/task-${theme}.png` });

      // Put away, the page has the room back.
      const before = (await page.locator('main').boundingBox())!;
      await page.getByTestId('install-banner').getByRole('button', { name: 'Not now' }).click();
      await expect(page.getByTestId('install-banner')).toHaveCount(0);
      await expect.poll(async () => (await page.locator('main').boundingBox())!.height).toBeGreaterThan(before.height);
      expect(alice.problems).toEqual([]);
    }
  });
});
