import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, iso, sql } from './support/meetings';

// A guest (in a meeting by its link, with no account) survives a refresh as a
// member does: straight back in as the same guest, with the microphone as it
// was, and the organizer sees one guest, not two. Back asks before leaving.
// Leaving on purpose, or being removed, is not undone by a reload.

const minutesFromNow = (m: number) => new Date(Date.now() + m * 60_000);
const inACall = (page: Page) => page.getByRole('button', { name: 'Leave the call' });
const guestLeave = (page: Page) => page.getByRole('button', { name: 'Leave', exact: true });
const prejoinForm = (page: Page) => page.getByRole('form', { name: 'Join the meeting' });
const JOIN = /\/api\/guest\/[^/]+\/join$/;

/** Holds back the guest's join, so the moment the page says it is reconnecting can be seen. */
async function slowJoin(page: Page, ms: number) {
  await page.route(JOIN, async (route) => {
    await new Promise((r) => setTimeout(r, ms));
    await route.continue();
  });
}

test.describe('a guest whose page is refreshed', () => {
  test('goes straight back in as the same guest, Back asks first, and leaving or being removed is not undone', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const title = `Guest refresh ${Date.now()}`;
    const created = await owner.post('/meetings', {
      title,
      startsAt: iso(minutesFromNow(1)),
      endsAt: iso(minutesFromNow(31)),
      inviteeIds: [],
    });
    const id = created.meeting.id as string;
    const link = await owner.put(`/calls/${id}/guest-link`, { enabled: true });

    const olivia = await as('owner');
    await olivia.page.goto(`/calls/${id}`);
    await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
    await expect(inACall(olivia.page)).toBeVisible({ timeout: 30_000 });

    const guest = await as('sam', { signedOut: true });
    await guest.page.goto(link.directPath);
    await guest.page.getByLabel('Your name').fill('Pat Partner');
    await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
    await expect(guestLeave(guest.page)).toBeVisible({ timeout: 30_000 });
    const tile = olivia.page.getByText('Pat Partner (guest)', { exact: true });
    await expect(tile).toHaveCount(1, { timeout: 20_000 });

    // The microphone off, to see it come back off.
    await guest.page.getByRole('button', { name: 'Turn your microphone off' }).click();
    await expect(guest.page.getByRole('button', { name: 'Turn your microphone on' })).toBeVisible({ timeout: 20_000 });

    // A reload: "Reconnecting", never the page before the meeting, and back in.
    await slowJoin(guest.page, 2500);
    await guest.page.reload();
    await expect(guest.page.getByTestId('guest-reconnecting').first()).toBeVisible();
    await expect(prejoinForm(guest.page)).toHaveCount(0);
    await expect(guestLeave(guest.page)).toBeVisible({ timeout: 30_000 });
    await expect(prejoinForm(guest.page)).toHaveCount(0);
    await expect(guest.page.getByRole('button', { name: 'Turn your microphone on' })).toBeVisible({ timeout: 20_000 });
    await expect(guest.page.getByText('Pat Partner (guest) (you)')).toBeVisible({ timeout: 20_000 });
    await expect(guest.page.getByTestId('guest-reconnecting')).toHaveCount(0, { timeout: 20_000 });
    await guest.page.unroute(JOIN);
    // The organizer sees one guest, the same one, and the server has one on record.
    await expect(tile).toHaveCount(1, { timeout: 20_000 });
    await olivia.page.waitForTimeout(3000);
    await expect(tile).toHaveCount(1);
    expect(sql(`SELECT COUNT(*) FROM call_guests WHERE call_id = '${id}'`)).toBe('1');

    // Back asks first; staying keeps the meeting going.
    await guest.page.evaluate(() => window.history.back());
    const confirm = guest.page.getByTestId('guest-leave-confirm');
    await expect(confirm).toBeVisible();
    await expect(confirm.getByRole('heading', { name: 'Leave the meeting?' })).toBeVisible();
    await confirm.getByRole('button', { name: 'Stay' }).click();
    await expect(confirm).toHaveCount(0);
    await expect(guestLeave(guest.page)).toBeVisible();
    await expect(tile).toHaveCount(1);
    // And asks again the next time.
    await guest.page.evaluate(() => window.history.back());
    await expect(confirm).toBeVisible();
    await confirm.getByRole('button', { name: 'Stay' }).click();
    await expect(confirm).toHaveCount(0);

    // Leaving on purpose is not undone by a reload: the page before the meeting, as this guest.
    await guestLeave(guest.page).click();
    await expect(guest.page.getByTestId('guest-notice')).toContainText('You left the meeting.');
    await expect(tile).toHaveCount(0, { timeout: 20_000 });
    await guest.page.reload();
    await expect(guest.page.getByTestId('guest-rejoin')).toContainText('Pat Partner');
    await expect(guest.page.getByTestId('guest-reconnecting')).toHaveCount(0);
    await expect(guestLeave(guest.page)).toHaveCount(0);
    await guest.page.waitForTimeout(3000);
    await expect(guestLeave(guest.page)).toHaveCount(0);
    await expect(tile).toHaveCount(0);

    // In again, then removed while the page reloads: told so, not let back in.
    await guest.page.getByRole('button', { name: 'Join again' }).click();
    await expect(guestLeave(guest.page)).toBeVisible({ timeout: 30_000 });
    await expect(tile).toHaveCount(1, { timeout: 20_000 });
    await slowJoin(guest.page, 4000);
    await guest.page.reload();
    await expect(guest.page.getByTestId('guest-reconnecting').first()).toBeVisible();
    const guestId = sql(`SELECT id FROM call_guests WHERE call_id = '${id}' AND name = 'Pat Partner'`);
    await owner.post(`/calls/${id}/guests/${guestId}/remove`, {});
    await expect(guest.page.getByTestId('guest-notice')).toContainText('The organizer removed you from the meeting.', { timeout: 20_000 });
    await expect(guest.page.getByRole('button', { name: 'Join again' })).toHaveCount(0);
    await expect(tile).toHaveCount(0);
    expect(sql(`SELECT COUNT(*) FROM call_guests WHERE call_id = '${id}'`)).toBe('1');
    // The refused rejoin is the 403 the browser logs as a failed load; it is the
    // answer this step expects, so it is not counted as a problem with the page.
    guest.problems.splice(0, guest.problems.length, ...guest.problems.filter((p) => !/status of 403 .*\/api\/guest\/[^/]+\/join/.test(p)));
    await guest.page.unroute(JOIN);

    await olivia.page.getByRole('button', { name: 'Leave the call' }).click();
    await owner.dispose();
  });
});
