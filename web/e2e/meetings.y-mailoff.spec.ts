import type { Page } from '@playwright/test';
import { expect, followWorkAddresses, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { apiAs } from './support/meetings';

// "Mail off": a server without the mail engine (TEAMUP_MAIL_ENGINE_URL empty)
// shows no Mail anywhere and answers every Mail route with one clear error.
//
// The same file runs on both kinds of server. Against the usual test server
// (Mail on) only the last test runs; against one started without the engine
//   E2E_MAIL_OFF=1 web/e2e/run.sh meetings.y-mailoff
// the others do, and the last one is skipped.

const MAIL_OFF_SENTENCE = 'TeamUp Mail is not installed on this server.';
const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-off-${name}.png`, fullPage: true });

/** What /auth/me says this server runs. */
async function mailIsOn(): Promise<boolean> {
  const owner = await apiAs('owner');
  try {
    const res = await owner.ctx.get('/api/auth/me');
    const body = await res.json();
    return body.features?.mail === true;
  } finally {
    await owner.dispose();
  }
}

/** Every request the page makes to Mail's API while the test runs. */
function watchMailRequests(page: Page): string[] {
  const seen: string[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (pathname.startsWith('/api/mail/')) seen.push(`${r.method()} ${pathname}`);
  });
  return seen;
}

test.describe('Mail off', () => {
  // Earlier Mail specs may have turned mailboxes on, and then people sign in with their work address.
  followWorkAddresses();
  let mailOn = true;
  test.beforeAll(async () => {
    mailOn = await mailIsOn();
  });

  test('an administrator sees no Mail tab in Organization, and the Email tab stays', async ({ as }) => {
    test.skip(mailOn, 'this server runs Mail');
    const { page } = await as('owner');
    const mailRequests = watchMailRequests(page);
    await page.goto('/organization');
    const tabs = page.getByRole('tablist', { name: 'Organization sections' });
    await expect(tabs.getByRole('tab', { name: 'Members' })).toBeVisible();
    // Email is the outgoing SMTP for invites and notifications, which this server still needs.
    await expect(tabs.getByRole('tab', { name: 'Email', exact: true })).toBeVisible();
    await expect(tabs.getByRole('tab', { name: 'Mail', exact: true })).toHaveCount(0);

    // The tabs sit one after another with no hole where Mail used to be: Storage
    // is followed by Meeting notes at the same spacing as any two neighbours.
    const boxes = await tabs.getByRole('tab').evaluateAll((els) => els.map((e) => ({ name: (e.textContent ?? '').trim(), ...JSON.parse(JSON.stringify(e.getBoundingClientRect())) })));
    const gaps = boxes.slice(1).map((b, i) => Math.round(b.left - (boxes[i].left + boxes[i].width)));
    expect(new Set(gaps).size, `tab gaps ${gaps.join(', ')} for ${boxes.map((b) => b.name).join(' | ')}`).toBe(1);

    // Asking for the Mail tab by its link lands on the first tab, not on an empty page.
    await page.goto('/organization?tab=mail');
    await expect(tabs.getByRole('tab', { name: 'Members' })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByTestId('mail-not-installed')).toHaveCount(0);

    await page.getByRole('tab', { name: 'Email', exact: true }).click();
    await expect(page.getByLabel('Mail server')).toBeVisible();
    // The highlighted pill is the tab whose panel is on screen.
    await expect(tabs.getByRole('tab', { selected: true })).toHaveText('Email');
    await expect(tabs.getByRole('tab', { selected: true })).toHaveCount(1);
    // The pill fades in over 150 ms; the picture waits for it.
    await page.waitForTimeout(400);
    await shot(page, 'organization');
    expect((await layoutProblems(page)).problems).toEqual([]);
    expect(mailRequests, 'the page asked Mail for something on a server without it').toEqual([]);
  });

  test('nothing in the app offers Mail: navigation, settings, shortcuts, What is new', async ({ as }) => {
    test.skip(mailOn, 'this server runs Mail');
    const { page } = await as('owner', { whatsNew: true });
    const mailRequests = watchMailRequests(page);
    await page.goto('/chat');
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav).toBeVisible();
    await expect(nav.getByRole('link', { name: /^Mail/ })).toHaveCount(0);
    await shot(page, 'navigation');

    await page.goto('/settings');
    await expect(page.getByRole('tab', { name: 'Profile' })).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toHaveCount(0);
    await page.goto('/settings?tab=mail');
    await expect(page.getByRole('tab', { name: 'Profile' })).toHaveAttribute('aria-selected', 'true');
    await shot(page, 'settings');

    // The route itself: no Mail screen, no empty frame.
    await page.goto('/mail');
    await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Mail', exact: true })).toHaveCount(0);

    // What's new does not announce Mail to people who cannot use it.
    await page.goto('/whats-new');
    await expect(page.getByRole('heading', { name: /What.s new in TeamUp/ })).toBeVisible();
    const changes = page.getByTestId('whats-new-change');
    await expect(changes.first()).toBeVisible();
    // (The guest list entry is about meetings and only mentions a mailbox in passing.)
    await expect(changes.filter({ hasText: /mailbox|TeamUp Mail/i }).filter({ hasNotText: 'Guests see who else is invited' })).toHaveCount(0);
    // No release is headed "TeamUp Mail" here; the 1 January one is about meeting guests.
    await expect(page.getByTestId('whats-new-release').getByRole('heading', { level: 2, name: /mail/i })).toHaveCount(0);
    await expect(page.getByRole('heading', { level: 2, name: 'Meeting guests' })).toBeVisible();
    await shot(page, 'whats-new');

    expect(mailRequests, 'the page asked Mail for something on a server without it').toEqual([]);
  });

  test('the Mail API answers one clear error, 404 with the code mail_off', async () => {
    test.skip(mailOn, 'this server runs Mail');
    const owner = await apiAs('owner');
    try {
      const routes: Array<['get' | 'post' | 'put', string]> = [
        ['get', '/api/mail/me'],
        ['get', '/api/mail/boxes'],
        ['get', '/api/mail/admin/settings'],
        ['get', '/api/mail/admin/domains'],
        ['get', '/api/mail/admin/mailboxes'],
        ['get', '/api/mail/imports'],
        ['get', '/api/mail/exports'],
      ];
      for (const [method, path] of routes) {
        const res = await owner.ctx[method](path, method === 'get' ? {} : { data: {} });
        expect(res.status(), `${method.toUpperCase()} ${path}`).toBe(404);
        const body = await res.json();
        expect(body, `${method.toUpperCase()} ${path}`).toMatchObject({ code: 'mail_off', installed: false, error: MAIL_OFF_SENTENCE });
      }
      // The Add member dialog asks for a proposed work address; without Mail it is simply not on.
      const proposal = await owner.ctx.post('/api/mail/new-member-address', { data: { name: 'Zed' } });
      expect((await proposal.json()).on).toBe(false);
      // Outgoing SMTP for invites and notifications is not Mail, and is still there.
      expect(await owner.status('get', '/org/mail')).toBe(200);
    } finally {
      await owner.dispose();
    }
  });

  for (const look of [
    { name: 'laptop-light', width: 1280, theme: 'light' as const },
    { name: 'laptop-dark', width: 1280, theme: 'dark' as const },
    { name: 'phone-light', width: 390, theme: 'light' as const, phone: 'iphone' as const },
    { name: 'phone-dark', width: 390, theme: 'dark' as const, phone: 'iphone' as const },
  ]) {
    test(`the tab bars scroll, say there is more, and show the chosen tab (${look.name})`, async ({ as }) => {
      test.skip(mailOn, 'this server runs Mail');
      const { page } = await as('owner', { width: look.width, theme: look.theme, phone: look.phone });
      for (const [path, label, last] of [
        ['/organization', 'Organization sections', 'System'],
        ['/settings', 'Settings sections', ''],
      ] as const) {
        await page.goto(path);
        const tabs = page.getByRole('tablist', { name: label });
        await expect(tabs).toBeVisible();
        const sideways = await tabs.evaluate((el) => el.scrollWidth > el.clientWidth + 1);
        if (sideways) {
          // Cut off at the right: a fade says so, and the bar can be scrolled there.
          await expect(page.getByTestId('tabs-more-right')).toBeVisible();
          await expect(page.getByTestId('tabs-more-left')).toHaveCount(0);
        }
        await shot(page, `${path.slice(1)}-tabs-${look.name}`);
        if (last) {
          // The last tab, chosen by its link: the bar scrolls it wholly into view and the fade moves to the other end.
          await page.goto(`${path}?tab=system`);
          const chosen = tabs.getByRole('tab', { name: last, exact: true });
          await expect(chosen).toHaveAttribute('aria-selected', 'true');
          await page.waitForTimeout(400);
          const inside = await chosen.evaluate((el) => {
            const strip = el.parentElement!.getBoundingClientRect();
            const box = el.getBoundingClientRect();
            return box.left >= strip.left - 1 && box.right <= strip.right + 1;
          });
          expect(inside, `${last} is wholly in view`).toBe(true);
          if (sideways) await expect(page.getByTestId('tabs-more-left')).toBeVisible();
          await shot(page, `${path.slice(1)}-tabs-last-${look.name}`);
        }
        expect((await layoutProblems(page, { phone: !!look.phone })).problems).toEqual([]);
      }
      await page.goto('/whats-new');
      await expect(page.getByRole('heading', { level: 2, name: 'Meeting guests' })).toBeVisible();
      await shot(page, `whats-new-${look.name}`);
    });
  }

  test('with Mail on, the Mail tab is there and /auth/me says so', async ({ as }) => {
    test.skip(!mailOn, 'this server does not run Mail');
    const { page } = await as('owner');
    await page.goto('/organization');
    const tabs = page.getByRole('tablist', { name: 'Organization sections' });
    await expect(tabs.getByRole('tab', { name: 'Mail', exact: true })).toBeVisible();
    await expect(tabs.getByRole('tab', { name: 'Email', exact: true })).toBeVisible();
    await page.goto('/organization?tab=mail');
    await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toHaveAttribute('aria-selected', 'true');
  });
});
