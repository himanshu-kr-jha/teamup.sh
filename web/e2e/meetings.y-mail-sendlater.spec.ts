import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { clearMail, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// Send later (MailCompose board): the clock beside Send schedules the message,
// the server keeps it, the Scheduled folder lists it with Cancel and Send now.
// Set up as the stage 4 spec (meetings.y-mail-write): the test mail engine,
// Asha writing to Ravi inside it.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-later.test`;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-later-${name}.png`, fullPage: false });
const unique = (label: string) => `${label} ${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
const field = (page: Page, name: 'To' | 'Subject') => page.getByRole(name === 'Subject' ? 'textbox' : 'combobox', { name, exact: true });
const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const folder = (page: Page, name: string) =>
  page.getByRole('navigation', { name: 'Mail folders' }).getByRole('link', { name: new RegExp(`^${name}\\b`) });
const row = (page: Page, subject: string) => page.getByTestId('scheduled-row').filter({ hasText: subject });

async function openInbox(page: Page) {
  await page.goto('/mail');
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
}

/** Writes a message to `to` and schedules it for tomorrow morning from the clock beside Send. */
async function writeAndSchedule(page: Page, to: string, subject: string) {
  await page.getByRole('button', { name: 'New email', exact: true }).click();
  const panel = page.getByRole('dialog', { name: 'New email' });
  await expect(panel).toBeVisible();
  await field(page, 'To').fill(to);
  await field(page, 'To').press('Enter');
  await field(page, 'Subject').fill(subject);
  await page.getByRole('textbox', { name: 'Message', exact: true }).fill('Going out in the morning.');
  await panel.getByRole('button', { name: 'Send later', exact: true }).click();
  await expect(page.getByRole('menuitem', { name: /Tomorrow morning/ })).toBeVisible();
  await shot(page, 'menu');
  await page.getByRole('menuitem', { name: /Tomorrow morning/ }).click();
  await expect(panel).toBeHidden();
  await expect(page.locator('li[role="status"]').filter({ hasText: 'Scheduled for tomorrow at 08:00' })).toBeVisible();
}

test.describe('Send later', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let raviAddress = '';
  let on = false;

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    on = true;
    await mailboxesReady([ashaId, raviId]);
    const api = await apiAs(RAVI);
    try {
      await expect.poll(async () => (await api.get<{ on: boolean }>('/mail/me')).on).toBe(true);
      raviAddress = (await api.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
    } finally {
      await api.dispose();
    }
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    if (on) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  test.beforeEach(async () => {
    await clearMail([ashaId, raviId]);
  });

  test('a message scheduled from beside Send waits in Scheduled; Cancel leaves it in Drafts, Send now sends it', async ({ as }) => {
    const first = unique('Later');
    const { page } = await as(ASHA);
    await openInbox(page);
    await writeAndSchedule(page, raviAddress, first);

    // It waits in Scheduled, saying when it goes.
    await folder(page, 'Scheduled').click();
    await expect(row(page, first)).toBeVisible();
    await expect(row(page, first)).toContainText('Sends tomorrow at 08:00');
    await expect(row(page, first)).toContainText(raviAddress);
    await shot(page, 'scheduled');

    // Cancel: it leaves Scheduled and is still in Drafts.
    await row(page, first).getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(row(page, first)).toHaveCount(0);
    await expect(page.getByText('Nothing scheduled')).toBeVisible();
    await folder(page, 'Drafts').click();
    await expect(thread(page, first)).toBeVisible({ timeout: 30_000 });

    // Send now: it goes at once and reaches Ravi.
    const second = unique('Now');
    await writeAndSchedule(page, raviAddress, second);
    await folder(page, 'Scheduled').click();
    await row(page, second).getByRole('button', { name: 'Send now', exact: true }).click();
    await expect(row(page, second)).toHaveCount(0);
    await folder(page, 'Sent').click();
    await expect(thread(page, second)).toBeVisible({ timeout: 30_000 });

    const ravi = await as(RAVI);
    await openInbox(ravi.page);
    await expect(thread(ravi.page, second)).toBeVisible({ timeout: 30_000 });
  });

  test('Edit opens a scheduled message; saved again, it keeps its time with the new words', async ({ as }) => {
    const before = unique('Draft words');
    const after = unique('Better words');
    const { page } = await as(ASHA);
    await openInbox(page);
    await writeAndSchedule(page, raviAddress, before);
    await folder(page, 'Scheduled').click();
    await row(page, before).getByRole('button', { name: 'Edit', exact: true }).click();
    const panel = page.getByRole('dialog', { name: 'New email' });
    await expect(field(page, 'Subject')).toHaveValue(before);
    await field(page, 'Subject').fill(after);
    await panel.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(panel).toBeHidden();
    await expect(row(page, after)).toBeVisible({ timeout: 30_000 });
    await expect(row(page, after)).toContainText('Sends tomorrow at 08:00');
    await expect(row(page, before)).toHaveCount(0);
    await shot(page, 'edited');
    // Cancelled, so it does not wait in Scheduled for the tests after this one.
    await row(page, after).getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.getByText('Nothing scheduled')).toBeVisible();
  });

  test('on a phone Scheduled is in the folder picker', async ({ as }) => {
    const { page } = await as(ASHA, { phone: 'android', width: 360, height: 800 });
    await openInbox(page);
    await page.getByTestId('phone-folders').click();
    await page.getByRole('link', { name: 'Scheduled', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Scheduled', exact: true })).toBeVisible();
    await expect(page.getByText('Nothing scheduled')).toBeVisible();
    await shot(page, 'phone-empty');
  });
});
