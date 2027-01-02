import { mkdirSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, followWorkAddresses, settled, test } from './support/fixtures';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// Screenshots of Drive, Mail and Settings beside their design boards. Not part of
// the suite: it runs only with RV2_SHOTS=1.
test.skip(!process.env.RV2_SHOTS, 'screenshots only on request');

const OUT = process.env.RV2_SHOTS_DIR ?? path.resolve('rv2-shots');
mkdirSync(OUT, { recursive: true });

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-shots.test`;
const WIDTHS = [
  { name: '360', width: 360, height: 780 },
  { name: '768', width: 768, height: 1024 },
  { name: '1280', width: 1280, height: 800 },
] as const;
const THEMES = ['light', 'dark'] as const;

const shot = async (page: Page, name: string) => {
  await page.waitForTimeout(500);
  await settled(page);
  await page.screenshot({ path: path.join(OUT, `${name}.png`) });
};

async function upload(api: Api, parentId: string, name: string, bytes: Buffer, contentType: string) {
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

test.describe('rv2 drive, mail and settings shots', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });
  let mia: Api;
  let ashaId: string;
  let ashaTo = '';

  test.beforeAll(async () => {
    test.setTimeout(300_000);
    ashaId = await ensureMember(ASHA);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    await mailboxesReady([ashaId]);
    const asha = await apiAs(ASHA);
    await expect.poll(async () => (await asha.get<{ on: boolean }>('/mail/me')).on).toBe(true);
    ashaTo = (await asha.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
    await clearMail([ashaId]);
    const mails = [
      { from: { name: 'Bank of Kolkata', address: 'alerts@bank.test' }, subject: 'Statement for December', text: 'Your account statement for December is ready.' },
      { from: { name: 'Neha Joshi', address: 'neha@outside.test' }, subject: 'Guest access for the January demo', text: 'Could you add me as a guest for the demo?' },
      { from: { name: 'Sam Okafor', address: 'sam@outside.test' }, subject: 'New icons for the sidebar', text: 'Five icons in the pack, all on a 24 pixel grid.' },
      { from: { name: 'Pat Lee', address: 'pat@outside.test' }, subject: 'Re: certificates on the Mumbai server', text: 'Renewed for another year.' },
      { from: { name: 'AWS Billing', address: 'billing@aws.test' }, subject: 'Your December invoice is ready', text: 'Amount due is shown in the attached invoice.', attachments: [{ name: 'invoice.pdf', type: 'application/pdf', content: Buffer.from('%PDF-1.4 fake') }] },
      {
        from: { name: 'Mia Kapoor', address: 'mia@outside.test' },
        subject: 'Release 2.14 notes for customers',
        text: 'Hi Asha,\n\nFinal draft is attached. I added a short section on low connection mode and the new big call layouts. Can you check the call part before 4? The rest is ready to send to customers.\n\nThanks,\nMia',
        attachments: [{ name: 'Release notes 2.14.pdf', type: 'application/pdf', content: Buffer.from('%PDF-1.4 fake notes') }],
      },
    ];
    for (const m of mails) await deliver({ to: ashaTo, ...m });
    // Drive: a folder and a few files.
    const myFiles = (await asha.get('/drive/spaces')).myFiles as string;
    const view = await asha.get(`/drive/folders/${myFiles}`);
    const have = JSON.stringify(view);
    if (!have.includes('Call checks.xlsx')) {
      if (!have.includes('Screenshots')) await asha.post('/drive/folders', { parentId: myFiles, name: 'Screenshots' });
      await upload(asha, myFiles, 'Release notes 2.14.pdf', Buffer.from('%PDF-1.4 notes'), 'application/pdf');
      await upload(asha, myFiles, 'Call checks.xlsx', Buffer.from('xlsx'), 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet');
      await upload(asha, myFiles, 'deploy-2026-12-30.log', Buffer.from('log line'), 'text/plain');
    }
    await asha.dispose();
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    await clearMail([ashaId]).catch(() => undefined);
    await turnMailboxesOff(mia).catch(() => undefined);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  for (const size of WIDTHS) {
    for (const theme of THEMES) {
      test(`shots at ${size.name} ${theme}`, async ({ as }) => {
        test.setTimeout(240_000);
        const { page } = await as(ASHA, { width: size.width, height: size.height, theme });
        const tag = `${size.name}-${theme}`;
        await page.goto('/mail');
        await expect(page.getByTestId('mail-thread').first()).toBeVisible({ timeout: 30_000 });
        await shot(page, `mail-list-${tag}`);
        await page.getByTestId('mail-thread').filter({ hasText: 'Release 2.14' }).click();
        await expect(page.getByTestId('mail-conversation')).toBeVisible();
        await shot(page, `mail-read-${tag}`);
        if (size.width < 768) {
          await page.goto('/mail');
          const picker = page.getByRole('button', { name: /Inbox/ }).first();
          if (await picker.isVisible().catch(() => false)) {
            await picker.click();
            await shot(page, `mail-folders-${tag}`);
            await page.keyboard.press('Escape');
          }
        }
        await page.goto('/mail');
        await page.getByRole('button', { name: /New email|Write/ }).first().click();
        await page.waitForTimeout(600);
        await page.getByPlaceholder('Subject').fill('Contract review notes');
        await shot(page, `mail-compose-${tag}`);
        await page.keyboard.press('Escape');
        await page.goto('/settings?tab=mail');
        await shot(page, `mail-settings-${tag}`);
        await page.goto('/drive');
        await expect(page.getByTestId('drive-row').first()).toBeVisible({ timeout: 20_000 });
        await shot(page, `drive-${tag}`);
        await page.getByRole('button', { name: /^New/ }).first().click();
        await shot(page, `drive-new-${tag}`);
        await page.keyboard.press('Escape');
        await page.goto('/drive/conversations');
        await shot(page, `drive-conversations-${tag}`);
        await page.goto('/settings');
        await shot(page, `settings-${tag}`);
      });
    }
  }

  for (const [w, h, theme] of [[1280, 800, 'light'], [1280, 800, 'dark'], [360, 780, 'light']] as const) {
    test(`admin pages at ${w} ${theme}`, async ({ as }) => {
      const { page } = await as('owner', { width: w, height: h, theme });
      await page.goto('/organization?tab=mail');
      await shot(page, `mail-admin-${w}-${theme}`);
      await page.goto('/organization');
      await shot(page, `organization-${w}-${theme}`);
    });
  }
});
