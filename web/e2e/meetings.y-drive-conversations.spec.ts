import { type Locator, type Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { genuine } from './support/content';
import { layoutProblems } from './support/layout';
import { apiAs, ensureMember, iso, passPrejoin } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// TeamUp Drive, stage 6: Drive and conversations (.scratch/drive/spec.md
// section 6, criteria SC-14 to SC-17 and SC-19). Written before the build; the
// routes, test ids, labels and words the spec leaves open are in
// .scratch/drive/stage-6-test-contract.md.
//
// Every test makes its own people, each with a name used nowhere else, so no
// test depends on another and nobody else's Drive or storage is touched.

const SHOTS = 'test-results/drive-conversations';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };
const GB = 1073741824;
const REMOVED = 'File removed by the sender';
const EMPTY = 'Files you send in chats, task comments and meetings show here. They count towards your storage.';

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

/** Sizes as the server writes them (files.HumanBytes), to compare with the screen. */
function formatBytes(n: number): string {
  for (const [size, name] of [[GB, 'GB'], [1 << 20, 'MB'], [1 << 10, 'KB']] as const) {
    if (n >= size) {
      const v = n / size;
      if (v >= 10) return `${Math.round(v)} ${name}`;
      return `${v.toFixed(1).replace(/\.0$/, '')} ${name}`;
    }
  }
  return `${n} bytes`;
}

/** A one-page PDF that says text, so the viewer has something to draw. */
function onePagePdf(text: string): Buffer {
  const body = `BT /F1 20 Tf 30 90 Td (${text}) Tj ET`;
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>',
    `<< /Length ${body.length} >>\nstream\n${body}\nendstream`,
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  let out = '%PDF-1.4\n';
  const offsets: number[] = [];
  objects.forEach((o, i) => {
    offsets.push(out.length);
    out += `${i + 1} 0 obj\n${o}\nendobj\n`;
  });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const o of offsets) out += `${String(o).padStart(10, '0')} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return Buffer.from(out, 'latin1');
}

let serial = 0;

type Someone = { person: Person & { key: string }; id: string; api: Api; name: string; tag: string };

/** A new member with a name nobody else has, signed in through the API, with nothing stored. */
async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const tag = Number(stamp).toString(36).slice(-5).toLowerCase();
  const name = `${first} Conv${tag.toUpperCase()}`;
  const person = { key: `conv-${first.toLowerCase()}-${stamp}`, name, email: `conv-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name, tag };
}

interface Item {
  id: string;
  kind: 'file' | 'folder';
  name: string;
  sizeBytes: number;
}

async function myFiles(api: Api): Promise<string> {
  return (await api.get('/drive/spaces')).myFiles as string;
}

/** Puts a file into a Drive folder the way the page does: ask, PUT the bytes, complete. */
async function putDriveFile(api: Api, parentId: string, name: string, bytes: Buffer, contentType: string): Promise<Item> {
  bytes = genuine(name, bytes);
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

/** Uploads a chat file as the composer does: ask for a URL, PUT the bytes, record it. Returns the attachment's id. */
async function uploadChatFile(api: Api, channelId: string, filename: string, bytes: Buffer, contentType: string): Promise<string> {
  bytes = genuine(filename, bytes);
  const up = await api.post('/files/upload-url', { category: 'chat', refId: channelId, filename, contentType, size: bytes.length });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${filename}: ${put.status()} ${await put.text()}`);
  const recorded = await api.post('/files/record', { category: 'chat', refId: channelId, objectKey: up.objectKey, filename, contentType, size: bytes.length });
  return recorded.id as string;
}

/** Sends a file in a conversation with words, as a person does. Returns the attachment's id. */
async function sendChatFile(api: Api, channelId: string, filename: string, bytes: Buffer, content: string, contentType = 'application/pdf') {
  const id = await uploadChatFile(api, channelId, filename, bytes, contentType);
  await api.post(`/channels/${channelId}/messages`, { content, tempId: `file-${Date.now()}-${filename}`, attachmentIds: [id] });
  return id;
}

/** A private group channel of the two of them, named after the tag. */
async function channelOf(owner: Someone, other: Someone, prefix: string): Promise<{ id: string; name: string }> {
  const name = `${prefix}-${owner.tag}`;
  const ch = await owner.api.post('/channels', { type: 'group', name });
  await owner.api.post(`/channels/${ch.id}/members`, { userId: other.id });
  return { id: ch.id as string, name };
}

const sections = (page: Page) => page.getByRole('navigation', { name: 'Drive sections' });
const convRow = (page: Page, name: string) => page.locator(`[data-testid="conversation-row"][data-name="${name}"]`);
const convRows = (page: Page) => page.getByTestId('conversation-row');
const driveRow = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
/** The chat message that says text, as the chat page draws it. */
const messageWith = (page: Page, text: string) => page.getByText(text).locator('xpath=ancestor::*[@data-message-id][1]');

async function openRowMenu(page: Page, name: string) {
  await convRow(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
  return page.getByRole('menu');
}

/** Opens a file chip's menu in a conversation; answers the menu. */
async function openChipMenu(scope: Locator, filename: string) {
  await scope.getByRole('button', { name: `More actions for ${filename}`, exact: true }).click();
  return scope.page().getByRole('menu');
}

test.describe('Drive stage 6: Drive and conversations', () => {
  test('SC-14: Shared in conversations lists a file sent in a channel with the channel’s name, sorts by size, and fits a phone', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const ch = await channelOf(ann, bee, 'conv');
    // The big one first, so by date (newest first) the small one is on top.
    await sendChatFile(ann.api, ch.id, `big-${ann.tag}.pdf`, Buffer.alloc(6000, 'b'), `the big one ${ann.tag}`);
    await sendChatFile(ann.api, ch.id, `small-${ann.tag}.pdf`, Buffer.alloc(1500, 's'), `the small one ${ann.tag}`);
    // What Bee sends in the same channel is not Ann's.
    await sendChatFile(bee.api, ch.id, `bees-${ann.tag}.pdf`, Buffer.alloc(9000, 'x'), `from Bee ${ann.tag}`);

    const listed = await ann.api.get('/drive/conversations');
    expect(listed.items.map((r: { name: string }) => r.name)).toEqual([`small-${ann.tag}.pdf`, `big-${ann.tag}.pdf`]);

    const { page } = await as(ann.person);
    await page.goto('/drive');
    await sections(page).getByRole('link', { name: 'Shared in conversations', exact: true }).click();
    await expect(page).toHaveURL(/\/drive\/conversations$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Shared in conversations' })).toBeVisible();
    await expect(sections(page).getByRole('link', { name: 'Shared in conversations', exact: true })).toHaveAttribute('aria-current', 'page');

    await expect(convRows(page)).toHaveCount(2);
    await expect(convRow(page, `bees-${ann.tag}.pdf`)).toHaveCount(0);
    for (const [name, size] of [[`small-${ann.tag}.pdf`, 1500], [`big-${ann.tag}.pdf`, 6000]] as const) {
      const r = convRow(page, name);
      await expect(r).toHaveAttribute('data-kind', 'chat');
      await expect(r.getByTestId('conversation-where')).toHaveText(ch.name);
      await expect(r).toContainText(formatBytes(size));
    }
    // Newest first.
    await expect(convRows(page).first()).toHaveAttribute('data-name', `small-${ann.tag}.pdf`);

    // By size, the largest first; the choice is a native select.
    const sort = page.getByRole('combobox', { name: 'Sort by' });
    await expect(sort).toHaveValue('date');
    await sort.selectOption({ label: 'Size' });
    await expect(sort).toHaveValue('size');
    await expect(convRows(page).first()).toHaveAttribute('data-name', `big-${ann.tag}.pdf`);
    await expect(convRows(page).nth(1)).toHaveAttribute('data-name', `small-${ann.tag}.pdf`);
    await shot(page, 'list-desktop-light');

    // There is no rename, move or trash here; Open where it was sent goes to the message.
    const menu = await openRowMenu(page, `big-${ann.tag}.pdf`);
    for (const item of ['Preview', 'Download', 'Open where it was sent', 'Save to My files', 'Remove from conversation']) {
      await expect(menu.getByRole('menuitem', { name: item, exact: true })).toBeVisible();
    }
    for (const item of ['Rename', 'Move', 'Move to trash', 'Share']) {
      await expect(menu.getByRole('menuitem', { name: item, exact: true })).toHaveCount(0);
    }
    await menu.getByRole('menuitem', { name: 'Open where it was sent', exact: true }).click();
    // The chat page takes ?message=<id> off the address once it has scrolled there.
    await expect(page).toHaveURL(new RegExp(`/chat/${ch.id}`));
    await expect(page.getByText(`the big one ${ann.tag}`)).toBeVisible();

    // On a phone, light and dark: the list fits, with nothing to scroll sideways.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ann.person, { phone: 'android', theme, ...PHONE });
      await phone.page.goto('/drive/conversations');
      await expect(convRows(phone.page)).toHaveCount(2);
      await expect(convRow(phone.page, `big-${ann.tag}.pdf`).getByTestId('conversation-where')).toBeVisible();
      await expect(convRow(phone.page, `big-${ann.tag}.pdf`).getByRole('button', { name: `More actions for big-${ann.tag}.pdf`, exact: true })).toBeVisible();
      expect(await scrollsSideways(phone.page)).toBe(false);
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `list-phone-${theme}`);
      // A row's menu on a phone is a sheet from the foot of the screen, as in My files.
      await convRow(phone.page, `big-${ann.tag}.pdf`).getByRole('button', { name: `More actions for big-${ann.tag}.pdf`, exact: true }).click();
      const sheet = phone.page.getByRole('dialog');
      await expect(sheet.getByRole('button', { name: 'Save to My files', exact: true })).toBeVisible();
      await expect(sheet.getByRole('button', { name: 'Remove from conversation', exact: true })).toBeVisible();
      // Pictured once it has slid in, with every action inside the screen.
      await sheet.evaluate((el) => Promise.all(el.getAnimations({ subtree: true }).map((a) => a.finished)));
      const last = await sheet.getByRole('button', { name: 'Remove from conversation', exact: true }).boundingBox();
      expect(last && last.y + last.height).toBeLessThanOrEqual(PHONE.height);
      await shot(phone.page, `sheet-phone-${theme}`);
      await phone.page.keyboard.press('Escape');
      await expect(sheet).toHaveCount(0);
    }

    // Somebody who has sent nothing sees the empty state.
    const cid = await newPerson('Cid');
    const c = await as(cid.person);
    await c.page.goto('/drive/conversations');
    await expect(c.page.getByTestId('drive-empty')).toHaveText(EMPTY);
    await shot(c.page, 'empty-desktop-light');
    await Promise.all([ann.api.dispose(), bee.api.dispose(), cid.api.dispose()]);
  });

  test('SC-15: Save to Drive on a chat file, choosing Plans, says where it was saved, and the file is in Plans', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const ch = await channelOf(bee, ann, 'save');
    const filename = `notes-${ann.tag}.pdf`;
    const bytes = onePagePdf('Meeting notes');
    await sendChatFile(bee.api, ch.id, filename, bytes, `the notes ${ann.tag}`);
    const root = await myFiles(ann.api);
    const plans: Item = await ann.api.post('/drive/folders', { parentId: root, name: 'Plans' });

    const { page } = await as(ann.person);
    await page.goto(`/chat/${ch.id}`);
    const message = messageWith(page, `the notes ${ann.tag}`);
    await expect(message).toBeVisible();
    const menu = await openChipMenu(message, filename);
    // Somebody else's file: Save to Drive, and no Remove file.
    await expect(menu.getByRole('menuitem', { name: 'Remove file', exact: true })).toHaveCount(0);
    await menu.getByRole('menuitem', { name: 'Save to Drive', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: `Save ${filename} to Drive` });
    await expect(dialog).toBeVisible();
    // The picker starts at My files.
    await expect(dialog.getByTestId('folder-picker')).toContainText('My files');
    await dialog.getByTestId('folder-picker').getByRole('button', { name: 'Plans', exact: true }).click();
    await shot(page, 'save-picker');
    await dialog.getByRole('button', { name: 'Save here', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    const saved = page.getByTestId('saved-to-drive');
    await expect(saved).toContainText('Saved to Drive, in Plans.');
    await shot(page, 'saved-toast');

    // The file is in Plans, owned by Ann, with the same size.
    const folder = await ann.api.get(`/drive/folders/${plans.id}`);
    const copy = folder.items.find((i: Item & { ownerName: string }) => i.name === filename);
    expect(copy).toEqual(expect.objectContaining({ kind: 'file', sizeBytes: bytes.length, ownerName: ann.name }));

    // Open takes her there.
    await saved.getByRole('link', { name: 'Open', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/drive/folder/${plans.id}$`));
    await expect(driveRow(page, filename)).toBeVisible();

    // Bee's own message, untouched, still has its file.
    const b = await as(bee.person);
    await b.page.goto(`/chat/${ch.id}`);
    await expect(messageWith(b.page, `the notes ${ann.tag}`).getByRole('button', { name: `Open ${filename}` })).toBeVisible();
    await Promise.all([ann.api.dispose(), bee.api.dispose()]);
  });

  test('SC-16: From Drive in the composer picks a Drive file, shows the copy note with its size, and sends it; the other member opens it', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const ch = await channelOf(ann, bee, 'send');
    const filename = `plan-${ann.tag}.pdf`;
    const bytes = onePagePdf('The plan');
    const file = await putDriveFile(ann.api, await myFiles(ann.api), filename, bytes, 'application/pdf');
    // Bee has no access to the Drive file itself.
    expect(await bee.api.status('get', `/drive/items/${file.id}`)).toBe(404);
    const before = (await ann.api.get('/storage/me')).usedBytes as number;

    const { page } = await as(ann.person);
    await page.goto(`/chat/${ch.id}`);
    await page.getByRole('button', { name: 'Attach a file', exact: true }).click();
    const attachMenu = page.getByRole('menu');
    await expect(attachMenu.getByRole('menuitem', { name: 'From this device', exact: true })).toBeVisible();
    await attachMenu.getByRole('menuitem', { name: 'From Drive', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: 'Send from Drive' });
    await expect(dialog).toBeVisible();
    const picker = dialog.getByTestId('drive-file-picker');
    await picker.getByRole('checkbox', { name: `Select ${filename}`, exact: true }).check();
    await expect(dialog.getByTestId('drive-send-note')).toHaveText(`Sends a copy (${formatBytes(bytes.length)}). It counts towards your storage.`);
    await shot(page, 'from-drive-picker');
    await dialog.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    // The message is in the channel with the file, from Ann.
    await expect(page.getByRole('button', { name: `Open ${filename}` }).last()).toBeVisible({ timeout: 15_000 });
    const after = (await ann.api.get('/storage/me')).usedBytes as number;
    expect(after).toBe(before + bytes.length);

    // Bee opens it in the channel.
    const b = await as(bee.person);
    await b.page.goto(`/chat/${ch.id}`);
    await b.page.getByRole('button', { name: `Open ${filename}` }).last().click();
    const viewer = b.page.getByRole('dialog', { name: filename });
    await expect(viewer.getByTestId('pdf-page').first()).toHaveAttribute('data-drawn', 'true', { timeout: 30_000 });
    await shot(b.page, 'sent-copy-opened');
    await viewer.getByRole('button', { name: 'Close' }).click();
    await Promise.all([ann.api.dispose(), bee.api.dispose()]);
  });

  test("SC-17: a meeting chat file shows Save to Drive to a member and not to a guest", async ({ as }) => {
    test.setTimeout(240_000);
    const ann = await newPerson('Ann');
    const owner = await apiAs('owner');
    const stamp = ann.tag;
    const created = await owner.post('/meetings', {
      title: `Drive meeting ${stamp}`,
      startsAt: iso(new Date(Date.now() + 10 * 60_000)),
      endsAt: iso(new Date(Date.now() + 40 * 60_000)),
      inviteeIds: [ann.id],
    });
    const id = created.meeting.id as string;
    const link = await owner.put(`/calls/${id}/guest-link`, { enabled: true });
    const chat = (page: Page) => page.getByTestId('meeting-chat');
    const filename = `deck-${stamp}.pdf`;

    const olivia = await as('owner');
    await olivia.page.goto(`/calls/${id}`);
    await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
    const a = await as(ann.person);
    await a.page.goto(`/calls/${id}`);
    await passPrejoin(a.page);
    await expect(a.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });

    try {
      // Ann shares a file in the meeting's chat.
      await a.page.getByTestId('meeting-chat-button').click();
      await chat(a.page).getByTestId('meeting-chat-file-input').setInputFiles({ name: filename, mimeType: 'application/pdf', buffer: onePagePdf('Deck') });
      await expect(chat(a.page).getByRole('list', { name: 'Files to send' }).getByRole('listitem')).toHaveCount(1, { timeout: 20_000 });
      await chat(a.page).getByLabel('Message to everyone in the call').fill(`the deck ${stamp}`);
      await chat(a.page).getByRole('button', { name: 'Send', exact: true }).click();
      const sent = chat(a.page).getByTestId('meeting-chat-message').filter({ hasText: `the deck ${stamp}` });
      await expect(sent.getByText(filename)).toBeVisible({ timeout: 15_000 });

      // A guest comes in and sees the file, with no Save to Drive.
      const guest = await as('sam', { signedOut: true });
      await guest.page.goto(link.directPath as string);
      await guest.page.getByLabel('Your name').fill('Pat Partner');
      await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
      await expect(guest.page.getByRole('button', { name: 'Leave' })).toBeVisible({ timeout: 30_000 });
      await guest.page.getByTestId('meeting-chat-button').click();
      const theirs = chat(guest.page).getByTestId('meeting-chat-message').filter({ hasText: `the deck ${stamp}` });
      await expect(theirs.getByText(filename)).toBeVisible({ timeout: 15_000 });
      const guestMore = theirs.getByRole('button', { name: `More actions for ${filename}`, exact: true });
      if ((await guestMore.count()) > 0) {
        await guestMore.click();
        await expect(guest.page.getByRole('menu')).toBeVisible();
      }
      await expect(guest.page.getByRole('menuitem', { name: 'Save to Drive', exact: true })).toHaveCount(0);
      await shot(guest.page, 'meeting-guest-menu');
      await guest.page.keyboard.press('Escape');

      // Olivia, a member who did not send it, has Save to Drive.
      await olivia.page.getByTestId('meeting-chat-button').click();
      const oliviasCopy = chat(olivia.page).getByTestId('meeting-chat-message').filter({ hasText: `the deck ${stamp}` });
      await expect(oliviasCopy.getByText(filename)).toBeVisible({ timeout: 15_000 });
      const oMenu = await openChipMenu(oliviasCopy, filename);
      await expect(oMenu.getByRole('menuitem', { name: 'Save to Drive', exact: true })).toBeVisible();
      await olivia.page.keyboard.press('Escape');

      // Ann, the member who sent it, saves it into My files.
      const menu = await openChipMenu(sent, filename);
      await shot(a.page, 'meeting-member-menu');
      await menu.getByRole('menuitem', { name: 'Save to Drive', exact: true }).click();
      const dialog = a.page.getByRole('dialog', { name: `Save ${filename} to Drive` });
      await expect(dialog).toBeVisible();
      await dialog.getByRole('button', { name: 'Save here', exact: true }).click();
      await expect(a.page.getByTestId('saved-to-drive')).toContainText('Saved to Drive, in My files.');
      const root = await ann.api.get(`/drive/folders/${await myFiles(ann.api)}`);
      expect(root.items.map((i: Item) => i.name)).toContain(filename);

      await guest.page.getByRole('button', { name: 'Leave' }).click().catch(() => {});
    } finally {
      for (const page of [olivia.page, a.page]) await page.getByRole('button', { name: 'Leave the call' }).click().catch(() => {});
      await expect
        .poll(async () => (await owner.get(`/calls/${id}`)).status, { message: 'the call to be over', timeout: 60_000 })
        .toBe('ended');
      await Promise.all([owner.dispose(), ann.api.dispose()]);
    }
  });

  test('SC-19: Remove from conversation on a row takes it out of the list, lowers the Settings usage, and the conversation shows it removed', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const dm = (await ann.api.post('/channels/direct', { userId: bee.id })).id as string;
    const filename = `report-${ann.tag}.pdf`;
    await sendChatFile(ann.api, dm, filename, Buffer.alloc(3000, 'r'), `the report ${ann.tag}`);
    const before = (await ann.api.get('/storage/me')).usedBytes as number;
    expect(before).toBe(3000);

    const { page } = await as(ann.person);
    await page.goto('/drive/conversations');
    await expect(convRow(page, filename).getByTestId('conversation-where')).toHaveText(`Direct message with ${bee.name}`);
    const menu = await openRowMenu(page, filename);
    await menu.getByRole('menuitem', { name: 'Remove from conversation', exact: true }).click();

    // The same confirmation as in the conversation itself.
    const dialog = page.getByRole('alertdialog', { name: `Remove ${filename} from this conversation?` });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText('Nobody will be able to open it, and it will no longer count towards your storage. This cannot be undone.');
    await shot(page, 'remove-confirm');
    await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(convRow(page, filename)).toHaveCount(0);
    await expect(page.getByTestId('drive-empty')).toHaveText(EMPTY);

    const after = (await ann.api.get('/storage/me')).usedBytes as number;
    expect(after).toBe(before - 3000);
    await page.goto('/settings?tab=storage');
    await expect(page.getByTestId('storage-card').getByTestId('storage-usage')).toHaveText(`${formatBytes(after)} of 5 GB used`);

    // The conversation keeps the message, with the file shown as removed, for both of them.
    for (const s of [{ page }, await as(bee.person)]) {
      await s.page.goto(`/chat/${dm}`);
      const message = messageWith(s.page, `the report ${ann.tag}`);
      await expect(message.getByTestId('attachment-removed')).toHaveText(REMOVED);
      await expect(message.getByRole('button', { name: `Open ${filename}` })).toHaveCount(0);
    }
    await shot(page, 'removed-in-conversation');
    await Promise.all([ann.api.dispose(), bee.api.dispose()]);
  });
});
