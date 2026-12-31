import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// Virus scanning, stage 11 (.scratch/mail/spec.md section 11, criteria AV-19 to
// AV-22; the test ids, labels and words are in .scratch/mail/stage-11-test-contract.md).
//
// The server under test is given the test services' ClamAV (web/e2e/run.sh):
// clamd at TEAMUP_CLAMD_ADDR, which knows one signature, TeamUp.Test.EICAR,
// and reports it as TeamUp.Test.EICAR.UNOFFICIAL; and clamav-milter, which
// Apply puts in front of the test mail engine. The files carrying the EICAR
// test string are made here at run time, from two halves, so no file of the
// repository holds it.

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
  await expect(page.getByRole('navigation', { name: 'Mail folders' })).toBeVisible();
  await page.getByRole('button', { name: 'Compose', exact: true }).click();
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
});
