import { crc32 } from 'node:zlib';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 10: "Bring my old mail" from a file (.scratch/mail/spec.md
// section 10, "Screens"; criterion IE-26, and the report of IE-25 through a
// file, with the words and test ids of .scratch/mail/stage-10-test-contract.md).
// IE-25's own source (another IMAP server) and IE-28 (a refused password) need
// the fake IMAP server, which the browser tests' server cannot reach; the Go
// tests cover them.
//
// The file is a Google Takeout archive made here, in Takeout's shape: one
// mbox, "All mail Including Spam and Trash.mbox", whose messages carry their
// labels in X-Gmail-Labels. It goes up through the resumable upload into the
// test bucket, and the server's worker reads it from there.

const STAMP = Date.now().toString(36);
const IRA = { key: `ira-import-${STAMP}`, name: `Ira Import${STAMP}`, email: `ira.import.${STAMP}@e2e.test`, password: PASSWORD };
const DOMAIN = `e2e-${STAMP}-import.test`;
const FILE = 'takeout-20261229T090000Z-001.zip';
/** Messages besides the labelled ones, so the copy runs long enough to be seen. */
const FILLER = 400;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-import-${name}.png`, fullPage: true });
const card = (page: Page) => page.getByTestId('mail-import-card');
const row = (page: Page) => page.getByTestId('mail-import');

function takeoutMessage(n: number, labels: string, subject: string, extra = ''): string {
  const at = new Date(Date.UTC(2021, 5, 1, 8, n % 60, 0));
  const from = at.toUTCString().replace(/^(\w+), (\d+) (\w+) (\d+) ([\d:]+) GMT$/, '$1 $3 $2 $5 +0000 $4');
  return (
    `From 17${String(n).padStart(17, '0')}@xxx ${from}\n` +
    `X-GM-THRID: ${1000 + n}\nX-Gmail-Labels: ${labels}\n` +
    `From: Old Friend <friend@elsewhere.test>\nTo: ira@old.test\nSubject: ${subject}\n${extra}` +
    `Date: ${at.toUTCString().replace('GMT', '+0000')}\nMessage-ID: <takeout-${STAMP}-${n}@elsewhere.test>\n` +
    `Content-Type: text/plain\n\nTakeout mail ${n}.\n\n`
  );
}

/** The archive: labelled mail, Spam that must stay behind, and one message the engine refuses. */
function takeoutMbox(): string {
  const parts = [
    takeoutMessage(1, 'Inbox,Opened', `Takeout inbox ${STAMP}`),
    takeoutMessage(2, 'Work,Work/2024,Opened', `Takeout labelled ${STAMP}`),
    takeoutMessage(3, 'Spam,Unread', `Takeout spam ${STAMP}`),
    takeoutMessage(4, 'Archived,Starred,Opened', `Takeout starred ${STAMP}`),
    // More header fields than the engine takes: written nowhere, listed for the person.
    takeoutMessage(5, 'Inbox,Opened', `Broken ${STAMP}`, 'X-A: b\n'.repeat(6000)),
  ];
  for (let i = 0; i < FILLER; i++) parts.push(takeoutMessage(10 + i, 'Category Updates,Inbox,Opened', `Takeout filler ${STAMP} ${i}`));
  return parts.join('');
}

/** A .zip of stored (uncompressed) entries, as a browser's file would hold it. */
function zipOf(entries: Array<[string, string]>): Buffer {
  const locals: Buffer[] = [];
  const centrals: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of entries) {
    const data = Buffer.from(text, 'utf8');
    const fileName = Buffer.from(name, 'utf8');
    const crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0x0800, 6); // UTF-8 names
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(fileName.length, 26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x0800, 8);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(fileName.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, fileName, data);
    centrals.push(central, fileName);
    offset += local.length + fileName.length + data.length;
  }
  const directory = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(directory.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, directory, end]);
}

async function openBringMail(page: Page) {
  await page.goto('/settings?tab=mail');
  await expect(card(page)).toBeVisible();
  await card(page).scrollIntoViewIfNeeded();
}

test.describe('TeamUp Mail stage 10: bring my old mail from a file', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let iraId = '';
  let mailboxesOn = false;
  const archive = zipOf([[`Takeout/Mail/All mail Including Spam and Trash.mbox`, takeoutMbox()]]);

  test.beforeAll(async () => {
    test.setTimeout(180_000);
    iraId = await ensureMember(IRA);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([iraId]);
    const ira = await apiAs(IRA);
    try {
      await expect.poll(async () => (await ira.get<{ on: boolean }>('/mail/me')).on).toBe(true);
    } finally {
      await ira.dispose();
    }
    await clearMail([iraId]);
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Leave the server as other specs expect it: no imports, no mailboxes, no domain.
    sql(`DELETE FROM mail_imports WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE user_id = '${iraId}')`);
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  test("IE-26: a Takeout .zip shows the upload's progress, then the import's, then Done, and its labels are in Other folders", async ({ as }) => {
    test.setTimeout(180_000);
    const { page } = await as(IRA);
    await openBringMail(page);
    await card(page).getByRole('button', { name: 'Upload a file' }).click();
    await expect(card(page)).toContainText('From Gmail? Google Takeout gives a .zip; upload it as it is.');
    await expect(card(page).getByRole('button', { name: 'Start' })).toHaveCount(0);
    await shot(page, 'laptop-light-choose');

    // Each part waits a moment at the bucket, so the upload's own bar is seen.
    await page.route(/X-Amz-Signature=/, async (route) => {
      if (route.request().method() === 'PUT') await new Promise((r) => setTimeout(r, 2500));
      await route.continue();
    });
    await card(page).getByLabel('Mail file').setInputFiles({ name: FILE, mimeType: 'application/zip', buffer: archive });
    const upload = card(page).getByRole('progressbar', { name: 'Upload' });
    await expect(upload).toBeVisible();
    await expect(card(page)).toContainText(/Uploading, \d+%/);
    await shot(page, 'laptop-light-uploading');

    // Uploaded: the file's name and size, the room left, and Start.
    const estimate = card(page).getByTestId('mail-import-estimate');
    await expect(estimate).toContainText(`${FILE}, `, { timeout: 30_000 });
    await expect(estimate).toContainText(/\d+(\.\d)? KB\./);
    await expect(upload).toHaveCount(0);
    await shot(page, 'laptop-light-uploaded');
    await card(page).getByRole('button', { name: 'Start' }).click();

    // The import's own progress, then Done with the one message not copied.
    await expect(row(page)).toHaveCount(1);
    await expect(row(page)).toContainText(FILE);
    await expect(row(page)).toHaveAttribute('data-state', /queued|running/);
    await expect(row(page)).toHaveAttribute('data-state', 'done', { timeout: 120_000 });
    await expect(row(page)).toContainText('Done, 1 message not copied');
    await expect(row(page)).toContainText(`${FILLER + 3} copied`);
    await row(page).getByRole('button', { name: 'Show 1 message not copied' }).click();
    const problems = row(page).getByRole('list', { name: 'Messages not copied' });
    await expect(problems).toContainText(`Broken ${STAMP}`);
    await expect(problems).toContainText('could not be read');
    await shot(page, 'laptop-light-done');
    expect(Number(sql(`SELECT count(*) FROM mail_imports WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE user_id = '${iraId}') AND upload_key IS NULL AND state = 'done'`))).toBe(1);

    // The labels are folders under "Imported from Gmail", in the folder column's Other folders.
    await page.goto('/mail');
    const others = page.getByTestId('other-folders');
    await expect(others).toBeVisible({ timeout: 30_000 });
    // Closed at first: the six folders come first.
    await others.getByRole('button', { name: /^Other folders/ }).click();
    for (const name of ['Imported from Gmail', 'Imported from Gmail/Work', 'Imported from Gmail/Work/2024']) {
      await expect(others.getByRole('link', { name: new RegExp(`^${name.replace(/\//g, '\\/')}(\\s|$)`) })).toBeVisible();
    }
    await others.getByRole('link', { name: /^Imported from Gmail\/Work\/2024/ }).click();
    await expect(page.getByText(`Takeout labelled ${STAMP}`).first()).toBeVisible();
    await expect(page.getByText(`Takeout spam ${STAMP}`)).toHaveCount(0);
    await shot(page, 'laptop-light-other-folders');
  });

  test('IE-26: the file tile and the report on a phone and in the dark', async ({ as }) => {
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(IRA, { phone: 'android', width: 360, height: 800, theme });
      await openBringMail(phone.page);
      await card(phone.page).getByRole('button', { name: 'Upload a file' }).click();
      await expect(card(phone.page).getByLabel('Mail file')).toBeAttached();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-choose`);
      await expect(row(phone.page)).toHaveAttribute('data-state', 'done');
      await row(phone.page).getByRole('button', { name: 'Show 1 message not copied' }).click();
      await expect(row(phone.page).getByRole('list', { name: 'Messages not copied' })).toBeVisible();
      await row(phone.page).scrollIntoViewIfNeeded();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-done`);
    }
    const dark = await as(IRA, { theme: 'dark' });
    await openBringMail(dark.page);
    await card(dark.page).getByRole('button', { name: 'Upload a file' }).click();
    await shot(dark.page, 'laptop-dark-choose');
  });
});
