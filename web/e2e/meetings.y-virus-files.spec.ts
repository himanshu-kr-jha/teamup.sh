import { type Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test, type SessionOptions } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { ensureMember } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// TeamUp Mail stage 11c, virus scanning of files (.scratch/mail/spec.md,
// section 11; .scratch/mail/stage-11-test-contract.md, AV-19 and AV-22). The
// server under test is given the test services' clamd (TEAMUP_CLAMD_ADDR) and
// a scan limit of 50 MiB (TEAMUP_VIRUS_SCAN_MAX_BYTES), by web/e2e/run.sh:
// above every file the other specs send, so only this spec's own big file is
// over it.
// The mail and admin card items (AV-20, AV-21) are stages 11b and 11d, in a
// spec of their own, so the stages merge without a conflict.

const SHOTS = 'test-results/virus-files';
const PHONE = { width: 375, height: 812 };
const SIGNATURE = 'TeamUp.Test.EICAR.UNOFFICIAL';

/** The EICAR test string, put together at run time so no file holds it. */
const EICAR = Buffer.from('X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR' + '-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*');
/** The start of a PNG, so the content check takes it for a picture and only the scanner refuses it. */
const PNG_HEAD = Buffer.from('89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489', 'hex');
const EICAR_PNG = Buffer.concat([PNG_HEAD, EICAR]);
const infected = (name: string) => `${name} carries a virus (${SIGNATURE}) and was not added.`;

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

let serial = 0;
type Someone = { person: Person & { key: string }; id: string; api: Api; name: string; tag: string };

async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const tag = Number(stamp).toString(36).slice(-5).toLowerCase();
  const name = `${first} Virus${tag.toUpperCase()}`;
  const person = { key: `virus-${first.toLowerCase()}-${stamp}`, name, email: `virus-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name, tag };
}

async function channelOf(owner: Someone, other: Someone): Promise<string> {
  const ch = await owner.api.post('/channels', { type: 'group', name: `virus-${owner.tag}` });
  await owner.api.post(`/channels/${ch.id}/members`, { userId: other.id });
  return ch.id as string;
}

async function myFiles(api: Api): Promise<string> {
  return (await api.get('/drive/spaces')).myFiles as string;
}

const driveRow = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);

test.describe('Virus scanning of files', () => {
  test('AV-19: a file carrying a virus dropped into a chat is refused in place, and nothing is posted', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bob = await newPerson('Bob');
    const channel = await channelOf(ann, bob);

    const { page } = await as(ann.person);
    await page.goto(`/chat/${channel}`);
    await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({ name: 'eicar.png', mimeType: 'image/png', buffer: EICAR_PNG });
    const refusal = page.getByTestId('upload-refusal');
    await expect(refusal).toHaveText(infected('eicar.png'), { timeout: 60_000 });
    await expect(refusal).toHaveAttribute('role', 'alert');
    await expect(refusal).toHaveAttribute('data-kind', 'virus');
    await expect(page.getByRole('list', { name: 'Files to send' }).getByRole('button', { name: 'Preview eicar.png' })).toHaveCount(0);
    await shot(page, 'chat-desktop');

    // Nothing was staged, so nothing can be posted; Bob's side of the channel is empty too.
    const { page: bobs } = await as(bob.person);
    await bobs.goto(`/chat/${channel}`);
    await expect(bobs.getByText('eicar.png')).toHaveCount(0);

    // On a phone, in the dark: the same words, inside the screen.
    const phone = await as(ann.person, { phone: 'android', theme: 'dark', ...PHONE });
    await phone.page.goto(`/chat/${channel}`);
    await phone.page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({ name: 'eicar.png', mimeType: 'image/png', buffer: EICAR_PNG });
    await expect(phone.page.getByTestId('upload-refusal')).toHaveText(infected('eicar.png'), { timeout: 60_000 });
    expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
    await shot(phone.page, 'chat-phone-dark');
  });

  test('AV-19: a file carrying a virus uploaded to Drive is refused on its upload row, and the folder lists nothing new', async ({ as }) => {
    const ann = await newPerson('Ann');
    const { page } = await as(ann.person);
    await page.goto('/drive');
    await page.locator('input[type="file"][aria-label="Upload files"]').setInputFiles({ name: 'eicar.png', mimeType: 'image/png', buffer: EICAR_PNG });
    const row = page.getByRole('region', { name: 'Uploads' }).locator('[data-testid="upload-row"][data-name="eicar.png"]');
    await expect(row).toHaveAttribute('data-status', 'failed', { timeout: 60_000 });
    const error = row.getByTestId('upload-error');
    await expect(error).toHaveText(infected('eicar.png'));
    await expect(error).toHaveAttribute('role', 'alert');
    await expect(driveRow(page, 'eicar.png')).toHaveCount(0);
    await shot(page, 'drive-desktop');

    const root = await myFiles(ann.api);
    expect(((await ann.api.get(`/drive/folders/${root}`)).items as unknown[]).length).toBe(0);
    expect((await ann.api.get('/storage/me')).usedBytes).toBe(0);
  });

  test('AV-22: a Drive file too large to scan says so above its Download', async ({ as }) => {
    const ann = await newPerson('Ann');
    const root = await myFiles(ann.api);
    // Just over the 50 MiB the server under test scans, so it goes up in
    // parts, as the page sends a file that large.
    const big = Buffer.alloc((50 << 20) + 4096, 7);
    const up = await ann.api.post('/drive/uploads', { parentId: root, filename: 'archive.bin', size: big.length, contentType: 'application/octet-stream' });
    expect(up.multipart).toBeTruthy();
    const signed = await ann.api.post(`/files/multipart/${up.multipart.id}/parts`, { partNumbers: [] });
    let offset = 0;
    for (const part of signed.parts as Array<{ url: string; contentLength: number }>) {
      const put = await ann.api.ctx.put(part.url, { data: big.subarray(offset, offset + part.contentLength) });
      expect(put.ok()).toBe(true);
      offset += part.contentLength;
    }
    expect(offset).toBe(big.length);
    const done = await ann.api.ctx.post(`/api/drive/uploads/${up.uploadId}/complete`);
    expect(done.status()).toBe(201);
    expect((await done.json()).scan).toBe('too_large');

    const looks: Array<{ name: string; options: SessionOptions }> = [
      { name: 'desktop', options: {} },
      { name: 'phone-dark', options: { phone: 'android', theme: 'dark', ...PHONE } },
    ];
    for (const look of looks) {
      const { page } = await as(ann.person, look.options);
      await page.goto('/drive');
      await driveRow(page, 'archive.bin').getByRole('button', { name: 'archive.bin', exact: true }).click();
      const dialog = page.getByRole('dialog', { name: 'archive.bin' });
      const words = dialog.getByTestId('virus-unscanned');
      await expect(words).toHaveText('This file was too large to check for viruses.');
      // Above Download.
      const wordsBox = await words.boundingBox();
      const downloadBox = await dialog.getByRole('button', { name: 'Download', exact: true }).boundingBox();
      expect(wordsBox && downloadBox && wordsBox.y + wordsBox.height <= downloadBox.y).toBe(true);
      await shot(page, `drive-too-large-${look.name}`);
    }
  });
});
