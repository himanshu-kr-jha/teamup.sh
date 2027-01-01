import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 10, slice 10e: "Download my mail" (.scratch/mail/spec.md
// section 10, "Export"; criterion IE-29, the words and test ids in
// .scratch/mail/stage-10-test-contract.md). The administrator's export, IE-30,
// is slice 10f's.
//
// As the other mail specs, the server under test talks to the test mail engine
// and asks cmd/fakedns for DNS. Mail is delivered over SMTP, the download is
// built by the server's worker into the test bucket and saved by the browser.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-export.test`;
const STAMP = Date.now().toString(36);

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-export-${name}.png`, fullPage: true });
const section = (page: Page) => page.getByTestId('mail-export-section');
const card = (page: Page) => page.getByTestId('mail-export');
/** The list of folders a person may choose. */
const folderList = (page: Page) => page.getByTestId('mail-export-folders');

async function openSettingsMail(page: Page) {
  await page.goto('/settings?tab=mail');
  await expect(page.getByTestId('mail-card')).toBeVisible();
  await section(page).scrollIntoViewIfNeeded();
}

/** The names of the files in a zip, read from its local headers. */
function zipNames(data: Buffer): string[] {
  const names: string[] = [];
  for (let at = data.indexOf('PK\x03\x04', 0, 'latin1'); at >= 0; at = data.indexOf('PK\x03\x04', at + 4, 'latin1')) {
    const len = data.readUInt16LE(at + 26);
    const extra = data.readUInt16LE(at + 28);
    if (at + 30 + len > data.length || extra > 4096) continue;
    names.push(data.toString('utf8', at + 30, at + 30 + len));
  }
  return names;
}

test.describe('TeamUp Mail stage 10: download my mail', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId = '';
  let ashaTo = '';
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(180_000);
    ashaId = await ensureMember(ASHA);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId]);
    const asha = await apiAs(ASHA);
    try {
      await expect.poll(async () => (await asha.get<{ on: boolean }>('/mail/me')).on).toBe(true);
      ashaTo = (await asha.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
      await clearMail([ashaId]);
      for (const n of [1, 2]) await deliver({ to: ashaTo, subject: `Export check ${STAMP} ${n}`, text: `A message to keep, number ${n}.` });
      await expect
        .poll(async () => (await asha.get<{ folders: Array<{ path: string; messages: number }> }>('/mail/exports/folders')).folders.find((f) => f.path === 'Inbox')?.messages, {
          timeout: 45_000,
        })
        .toBe(2);
    } finally {
      await asha.dispose();
    }
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Leave the server as other specs expect it: no mail, no mailboxes, no domain.
    sql(`DELETE FROM mail_exports WHERE requested_by = '${ashaId}'`);
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  test('IE-29: Prepare download, Ready with the size and the day it is deleted, Download saves a .zip named for the folders, Delete removes the card', async ({
    as,
  }) => {
    const { page } = await as(ASHA);
    await openSettingsMail(page);
    await expect(card(page)).toHaveCount(0);
    // The section's title is the settings section's heading, with the download under it.
    await expect(page.getByRole('region', { name: 'Download my mail' }).getByTestId('mail-export-section')).toBeVisible();
    await shot(page, 'laptop-light-ask');

    await section(page).getByRole('button', { name: 'Prepare download' }).click();
    await expect(card(page)).toBeVisible();
    await expect(card(page)).toHaveAttribute('data-state', 'ready', { timeout: 60_000 });
    await expect(card(page)).toContainText('Ready');
    await expect(card(page)).toContainText('2 messages');
    await expect(card(page)).toContainText(/\d(\.\d)? ?(KB|MB|bytes)/);
    await expect(card(page)).toContainText(/Deleted on .+\d{4}/);
    await expect(section(page).getByRole('button', { name: 'Prepare download' })).toBeEnabled();
    await shot(page, 'laptop-light-ready');

    const [saved] = await Promise.all([page.waitForEvent('download'), card(page).getByRole('button', { name: 'Download' }).click()]);
    expect(saved.suggestedFilename()).toMatch(new RegExp(`^${ashaTo.replace(/[.+]/g, '\\$&')}-mail-\\d{4}-\\d{2}-\\d{2}\\.zip$`));
    const path = await saved.path();
    const names = zipNames(readFileSync(path));
    expect(names).toContain('Inbox.mbox');
    expect(names).toContain('manifest.json');
    expect(names.filter((n) => /spam|junk/i.test(n))).toEqual([]);
    expect(Number(sql(`SELECT count(*) FROM audit_logs WHERE action = 'mail.export_downloaded' AND user_id = '${ashaId}'`))).toBeGreaterThanOrEqual(1);

    await card(page).getByRole('button', { name: 'Delete' }).click();
    await expect(card(page)).toHaveCount(0);
    expect(Number(sql(`SELECT count(*) FROM mail_exports WHERE requested_by = '${ashaId}' AND state = 'deleted'`))).toBe(1);
  });

  test('IE-29: only the folders chosen are in the zip', async ({ as }) => {
    const { page } = await as(ASHA);
    await openSettingsMail(page);
    const ask = section(page).getByRole('button', { name: 'Prepare download' });
    await section(page).getByLabel('Only some folders').check();
    // Nothing chosen yet: it cannot be asked for, and says why.
    await expect(ask).toBeDisabled();
    await expect(section(page)).toContainText('Choose at least one folder.');
    const list = folderList(page);
    await expect(list).toBeVisible();
    await expect(list).not.toContainText(/spam|junk/i);
    await list.getByLabel(/^Inbox/).check();
    await expect(ask).toBeEnabled();
    await shot(page, 'laptop-light-choose');
    await ask.click();
    await expect(card(page)).toHaveAttribute('data-state', 'ready', { timeout: 60_000 });
    const [saved] = await Promise.all([page.waitForEvent('download'), card(page).getByRole('button', { name: 'Download' }).click()]);
    expect(zipNames(readFileSync(await saved.path())).sort()).toEqual(['Inbox.mbox', 'manifest.json']);
  });

  test('IE-29: the card on a phone and in the dark', async ({ as }) => {
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme });
      await openSettingsMail(phone.page);
      if ((await card(phone.page).count()) === 0) {
        await section(phone.page).getByRole('button', { name: 'Prepare download' }).click();
      }
      await expect(card(phone.page)).toHaveAttribute('data-state', 'ready', { timeout: 60_000 });
      await section(phone.page).scrollIntoViewIfNeeded();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-ready`);
      await section(phone.page).getByLabel('Only some folders').check();
      await expect(folderList(phone.page)).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-choose`);
    }
    const dark = await as(ASHA, { theme: 'dark' });
    await openSettingsMail(dark.page);
    await expect(card(dark.page)).toHaveAttribute('data-state', 'ready');
    await shot(dark.page, 'laptop-dark-ready');
  });
});
