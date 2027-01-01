import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { MAIL_ADMIN, clearMail, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// Virus scanning, stage 11 (.scratch/mail/spec.md section 11, criteria AV-19 to
// AV-22; the test ids, labels and words are in .scratch/mail/stage-11-test-contract.md).
//
// The server under test is given the test services' clamd (web/e2e/run.sh,
// TEAMUP_CLAMD_ADDR), which knows one signature, TeamUp.Test.EICAR, and
// reports it as TeamUp.Test.EICAR.UNOFFICIAL; no milter, since Apply would put
// it in front of the shared test engine for all its mail (the composer's scan
// is Go's own). The files carrying the EICAR test string are made here at run
// time, from two halves, so no file of the repository holds it.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-virus.test`;
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
const SIGNATURE = 'TeamUp.Test.EICAR.UNOFFICIAL';

/** The 68-byte EICAR test string, put together here. */
function eicar(): Buffer {
  return Buffer.from('X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR' + '-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*', 'latin1');
}

function crc32(data: Buffer): number {
  let c = 0xffffffff;
  for (const b of data) {
    c ^= b;
    for (let k = 0; k < 8; k++) c = c & 1 ? (c >>> 1) ^ 0xedb88320 : c >>> 1;
  }
  return (c ^ 0xffffffff) >>> 0;
}

/** eicar behind the start of a PNG, so the content check takes it for a picture and only the scanner refuses it. */
function eicarPng(): Buffer {
  return Buffer.concat([Buffer.from('89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489', 'hex'), eicar()]);
}

/** The server's own 503 for figures.csv while the scanner does not answer; internal/webmail's test asserts it is. */
const SCANNER_DOWN_BODY = readFileSync(new URL('./fixtures/mail-upload-scanner-down.json', import.meta.url), 'utf8');
const SCANNER_DOWN = (JSON.parse(SCANNER_DOWN_BODY) as { error: string }).error;

/** A .zip holding eicar.txt, stored rather than deflated. */
function eicarZip(): Buffer {
  const name = Buffer.from('eicar.txt');
  const data = eicar();
  const crc = crc32(data);
  const local = Buffer.alloc(30);
  local.writeUInt32LE(0x04034b50, 0);
  local.writeUInt16LE(10, 4);
  local.writeUInt32LE(crc, 14);
  local.writeUInt32LE(data.length, 18);
  local.writeUInt32LE(data.length, 22);
  local.writeUInt16LE(name.length, 26);
  const central = Buffer.alloc(46);
  central.writeUInt32LE(0x02014b50, 0);
  central.writeUInt16LE(20, 4);
  central.writeUInt16LE(10, 6);
  central.writeUInt32LE(crc, 16);
  central.writeUInt32LE(data.length, 20);
  central.writeUInt32LE(data.length, 24);
  central.writeUInt16LE(name.length, 28);
  const centralAt = local.length + name.length + data.length;
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(1, 8);
  end.writeUInt16LE(1, 10);
  end.writeUInt32LE(central.length + name.length, 12);
  end.writeUInt32LE(centralAt, 16);
  return Buffer.concat([local, name, data, central, name, end]);
}

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/virus-scan-${name}.png`, fullPage: false });
const field = (page: Page, name: 'To' | 'Subject') => page.getByRole(name === 'Subject' ? 'textbox' : 'combobox', { name, exact: true });
const messageBox = (page: Page) => page.getByRole('textbox', { name: 'Message', exact: true });

async function compose(page: Page, where: 'panel' | 'page') {
  await page.goto('/mail');
  // The folder column on a laptop; on a phone the folders wait under the title, and the list is the page.
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
  await page.getByRole('button', { name: 'New email', exact: true }).click();
  if (where === 'panel') await expect(page.getByRole('dialog', { name: 'New message' })).toBeVisible();
  else await expect(page.getByRole('heading', { level: 1, name: 'New message' })).toBeVisible();
}

async function addRecipient(page: Page, address: string) {
  const box = field(page, 'To');
  await box.fill(address);
  await box.press('Enter');
  await expect(page.locator(`[data-testid="recipient"][data-address="${address}"]`)).toBeVisible();
}

async function attachFile(page: Page, name: string, buffer: Buffer, mimeType: string) {
  const chooser = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Attach', exact: true }).click();
  await (await chooser).setFiles({ name, mimeType, buffer });
}

/** The messages Mailpit caught for a subject. */
async function relayed(subject: string) {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`subject:"${subject}"`)}`);
  if (!res.ok) throw new Error(`Mailpit answered ${res.status}`);
  return ((await res.json()) as { messages: Array<{ ID: string }> }).messages;
}

test.describe('Virus scanning in mail', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId]);
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Leave the server as other specs expect it: no mail, no mailboxes, no domain.
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  test.beforeEach(async () => {
    await clearMail([ashaId]);
  });

  test('AV-20: an attachment carrying a virus is refused in place of its chip, and the message still goes without it, light and dark, laptop and phone', async ({ as }) => {
    const subject = `Quarterly figures ${Date.now().toString(36)}`;
    const to = `kim-${Date.now().toString(36)}@outside.test`;
    const sentence = `eicar.zip carries a virus (${SIGNATURE}) and was not added.`;

    const laptop = await as(ASHA);
    await compose(laptop.page, 'panel');
    await addRecipient(laptop.page, to);
    await field(laptop.page, 'Subject').fill(subject);
    await messageBox(laptop.page).fill('The figures are in the sheet.');
    await attachFile(laptop.page, 'eicar.zip', eicarZip(), 'application/zip');

    // The chip says why, where the file would have been.
    const chip = laptop.page.getByTestId('attachment').filter({ hasText: 'eicar.zip' });
    await expect(chip.getByRole('alert')).toHaveText(sentence, { timeout: 30_000 });
    await expect(laptop.page.getByTestId('attachment-size')).toHaveCount(0);
    expect((await layoutProblems(laptop.page)).problems).toEqual([]);
    await shot(laptop.page, 'laptop-light-refused');

    // Removed, the message goes without it.
    await chip.getByRole('button', { name: 'Remove eicar.zip' }).click();
    await expect(laptop.page.getByTestId('attachment')).toHaveCount(0);
    await laptop.page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(laptop.page.getByText('Sent.', { exact: true })).toBeVisible({ timeout: 30_000 });
    let caught: Awaited<ReturnType<typeof relayed>> = [];
    await expect.poll(async () => (caught = await relayed(subject)).length, { message: 'Mailpit caught the message', timeout: 45_000 }).toBe(1);
    const raw = await (await fetch(`${MAILPIT}/api/v1/message/${caught[0].ID}/raw`)).text();
    expect(raw).not.toContain('eicar.zip');
    expect(raw).toContain('The figures are in the sheet.');

    // The same on a phone, in the dark.
    const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme: 'dark' });
    await compose(phone.page, 'page');
    await field(phone.page, 'Subject').fill(`Dark ${subject}`);
    await attachFile(phone.page, 'eicar.zip', eicarZip(), 'application/zip');
    const phoneChip = phone.page.getByTestId('attachment').filter({ hasText: 'eicar.zip' });
    await expect(phoneChip.getByRole('alert')).toHaveText(sentence, { timeout: 30_000 });
    const box = (await phoneChip.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(360);
    expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
    await shot(phone.page, 'phone-dark-refused');
  });
  test('a file refused while the scanner did not answer offers Retry, which attaches the same file', async ({ as }) => {
    const subject = `Retry figures ${Date.now().toString(36)}`;
    const to = `lee-${Date.now().toString(36)}@outside.test`;
    const laptop = await as(ASHA);
    // The scanner does not answer the first time the file is sent; the server
    // answers as it does then. The second time is the real server's.
    let refused = 0;
    await laptop.page.route('**/api/mail/boxes/*/uploads', async (route) => {
      if (route.request().method() === 'POST' && refused === 0) {
        refused++;
        await route.fulfill({ status: 503, contentType: 'application/json', body: SCANNER_DOWN_BODY });
        return;
      }
      await route.continue();
    });
    await compose(laptop.page, 'panel');
    await addRecipient(laptop.page, to);
    await field(laptop.page, 'Subject').fill(subject);
    await messageBox(laptop.page).fill('The figures, once the scanner is back.');
    await attachFile(laptop.page, 'figures.csv', Buffer.from('quarter,total\nQ4,1200\n'), 'text/csv');

    const chip = laptop.page.getByTestId('attachment').filter({ hasText: 'figures.csv' });
    // The server's sentence does not name the file, so the chip does.
    await expect(chip.getByRole('alert')).toHaveText(`figures.csv: ${SCANNER_DOWN}`, { timeout: 30_000 });
    const retry = chip.getByRole('button', { name: 'Retry figures.csv' });
    await expect(retry).toBeVisible();
    expect((await layoutProblems(laptop.page)).problems).toEqual([]);
    await shot(laptop.page, 'laptop-light-retry');

    // Retry sends the same file again, and this time it is taken.
    await retry.click();
    await expect(chip.getByRole('alert')).toHaveCount(0, { timeout: 30_000 });
    // An ordinary chip again: no Retry, its upload finished, and counted in the message's size.
    await expect(chip.getByRole('button', { name: 'Retry figures.csv' })).toHaveCount(0);
    await expect(chip.locator('.animate-spin')).toHaveCount(0, { timeout: 30_000 });
    await expect(laptop.page.getByTestId('attachment-size')).toBeVisible();
    expect(refused).toBe(1);
    await laptop.page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(laptop.page.getByText('Sent.', { exact: true })).toBeVisible({ timeout: 30_000 });
    let caught: Awaited<ReturnType<typeof relayed>> = [];
    await expect.poll(async () => (caught = await relayed(subject)).length, { message: 'Mailpit caught the message', timeout: 45_000 }).toBe(1);
    const raw = await (await fetch(`${MAILPIT}/api/v1/message/${caught[0].ID}/raw`)).text();
    expect(raw).toContain('figures.csv');
  });

  test('AV-21: Organization, Mail, "Virus scanning" shows Working, the versions and what was blocked, light and dark, laptop and phone', async ({ as }) => {
    test.setTimeout(180_000);
    // A file carrying the virus refused by the composer, in chat and in
    // Drive: each counted, never named. Made here, so this test does not
    // depend on the ones before it.
    const asha = await Api.signIn(ASHA.email, ASHA.password);
    try {
      const box = ((await asha.get('/mail/boxes')).boxes as Array<{ id: string; kind: string }>).find((b) => b.kind === 'personal')!.id;
      const attached = await asha.ctx.post(`/api/mail/boxes/${box}/uploads`, {
        multipart: { file: { name: 'eicar.zip', mimeType: 'application/zip', buffer: eicarZip() } },
      });
      expect(attached.status()).toBe(422);
      const png = eicarPng();
      const channel = await asha.post('/channels', { type: 'group', name: `virus-card-${Date.now().toString(36)}` });
      const up = await asha.post('/files/upload-url', { category: 'chat', refId: channel.id, filename: 'eicar.png', contentType: 'image/png', size: png.length });
      expect((await asha.ctx.put(up.uploadUrl, { data: png, headers: up.headers ?? {} })).ok()).toBe(true);
      const recorded = await asha.ctx.post('/api/files/record', {
        data: { category: 'chat', refId: channel.id, objectKey: up.objectKey, filename: 'eicar.png', contentType: 'image/png', size: png.length },
      });
      expect(recorded.status()).toBe(422);
      const root = (await asha.get('/drive/spaces')).myFiles as string;
      const drive = await asha.post('/drive/uploads', { parentId: root, filename: 'eicar.png', size: png.length, contentType: 'image/png' });
      expect((await asha.ctx.put(drive.uploadUrl, { data: png, headers: drive.headers ?? {} })).ok()).toBe(true);
      expect((await asha.ctx.post(`/api/drive/uploads/${drive.uploadId}/complete`)).status()).toBe(422);
    } finally {
      await asha.dispose();
    }

    const looks = [
      { name: 'laptop-light', options: {}, width: 1280 },
      { name: 'phone-dark', options: { phone: 'android' as const, width: 360, height: 800, theme: 'dark' as const }, width: 360 },
    ];
    for (const look of looks) {
      const { page } = await as(MAIL_ADMIN, look.options);
      await page.goto('/admin?tab=mail&mail=sending');
      const card = page.getByTestId('virus-scanning');
      // The monitor looks every 30 seconds; the card follows what it saw.
      await expect(async () => {
        await page.reload();
        await expect(card).toHaveAttribute('data-state', 'working', { timeout: 5_000 });
      }).toPass({ timeout: 90_000 });
      await card.scrollIntoViewIfNeeded();
      await expect(page.getByTestId('virus-scanning-state')).toHaveText('Working');
      await expect(card).toContainText('ClamAV 1.4.7');
      // The test signature alone has no version or date, which the card says in words of its own.
      await expect(page.getByTestId('virus-signatures')).toHaveText(/no signature version or date/);
      await expect(card).toContainText('Mail is not scanned on this server');
      const count = async (id: string) => Number(await card.getByTestId(`virus-blocked-${id}`).getAttribute('data-count'));
      for (const id of ['chat-tasks', 'drive', 'mail-sent']) {
        expect(await count(id), `the ${id} count`).toBeGreaterThanOrEqual(1);
      }
      for (const id of ['mail-in', 'imports', 'meetings', 'pictures']) {
        await expect(card.getByTestId(`virus-blocked-${id}`)).toBeVisible();
      }
      expect(await card.textContent()).not.toContain('eicar');
      const box = (await card.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(look.width);
      expect((await layoutProblems(page, look.options.phone ? { phone: true } : undefined)).problems).toEqual([]);
      await card.screenshot({ path: `test-results/virus-scan-card-${look.name}.png` });
    }
  });
});
