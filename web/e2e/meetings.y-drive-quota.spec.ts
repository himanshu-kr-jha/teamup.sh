import type { Locator, Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { apiAs, ensureMember, idOf, iso, passPrejoin } from './support/meetings';
import { genuine } from './support/content';
import { PASSWORD } from './support/people';

// TeamUp Drive, stage 1: quotas and usage, and removing a file you sent
// (.scratch/drive/spec.md section 1, criteria Q-26 to Q-33 and Q-45 to Q-47).
// Written before the build; the test ids, labels and words the spec leaves
// open are in .scratch/drive/stage-1-test-contract.md.
//
// Quotas are set a few kilobytes above what a person uses, through the
// administrator's API, so warning and full are reached with small files
// rather than gigabytes. Two people of this spec's own keep everybody else's
// usage out of it.

const GB = 1073741824;
const QUINN = { key: 'quinn', name: 'Quinn Quota', email: 'quinn@e2e.test', password: PASSWORD };
const RITA = { key: 'rita', name: 'Rita Reader', email: 'rita@e2e.test', password: PASSWORD };
const MORE_SPACE = ' Delete files in Drive or empty its trash, or ask an administrator for more space.';
const REMOVED = 'File removed by the sender';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };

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

interface StorageMe {
  usedBytes: number;
  quotaBytes: number | null;
  state: 'ok' | 'warning' | 'full';
  orgState: 'ok' | 'warning' | 'full';
}

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/drive-quota-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

async function people() {
  const quinnId = await ensureMember(QUINN);
  const ritaId = await ensureMember(RITA);
  return { quinnId, ritaId };
}

async function setQuota(admin: Api, userId: string, quota: number | 'default' | 'unlimited') {
  const body = typeof quota === 'number' ? { mode: 'custom', quotaBytes: quota } : { mode: quota };
  await admin.put(`/storage/people/${userId}`, body);
}

/** Uploads a file the way the browser does: ask for a URL, PUT the bytes, record it. Returns the attachment's id. */
async function upload(api: Api, category: 'chat' | 'tasks', refId: string, filename: string, bytes: Buffer, contentType = 'application/pdf'): Promise<string> {
  bytes = genuine(filename, bytes);
  const up = await api.post('/files/upload-url', { category, refId, filename, contentType, size: bytes.length });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${filename}: ${put.status()} ${await put.text()}`);
  const recorded = await api.post('/files/record', { category, refId, objectKey: up.objectKey, filename, contentType, size: bytes.length });
  return recorded.id as string;
}

async function sendChatFile(api: Api, channelId: string, filename: string, size: number, content = ''): Promise<string> {
  const id = await upload(api, 'chat', channelId, filename, Buffer.alloc(size, 'x'));
  await api.post(`/channels/${channelId}/messages`, { content, tempId: `file-${Date.now()}-${filename}`, attachmentIds: [id] });
  return id;
}

/** A quota a little over what is used, inside the 90% warning. */
function warningQuotaFor(used: number): number {
  return used + Math.max(1, Math.floor(used / 20));
}

const banner = (page: Page) => page.getByTestId('storage-banner');
const storageCard = (page: Page) => page.getByTestId('storage-card');

/** The menu of a file's chip, opened, and its Remove item if it has one. */
async function openFileMenu(scope: Locator, filename: string) {
  await scope.getByRole('button', { name: `More actions for ${filename}` }).click();
  return scope.page().getByRole('menuitem', { name: 'Remove file' });
}

async function confirmRemove(page: Page, filename: string) {
  const dialog = page.getByRole('alertdialog', { name: `Remove ${filename} from this conversation?` });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText(
    'Nobody will be able to open it, and it will no longer count towards your storage. This cannot be undone.'
  );
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(dialog).toHaveCount(0);
}

test.describe('Drive stage 1: storage', () => {
  test.describe.configure({ mode: 'serial' });

  let admin: Api;
  let quinn: Api;
  let rita: Api;
  let quinnId: string;
  let ritaId: string;
  let dmId: string;

  test.beforeAll(async () => {
    ({ quinnId, ritaId } = await people());
    admin = await apiAs('owner');
    quinn = await apiAs(QUINN);
    rita = await apiAs(RITA);
    dmId = (await quinn.post('/channels/direct', { userId: ritaId })).id;
  });

  test.afterEach(async () => {
    // Whatever a test did, Quinn is back on the default for the next one.
    await setQuota(admin, quinnId, 'default');
  });

  test.afterAll(async () => {
    await Promise.all([admin.dispose(), quinn.dispose(), rita.dispose()]);
  });

  test('Q-26: Settings shows a Storage card with the amount used, the quota, a bar and the breakdown', async ({ as }) => {
    await sendChatFile(quinn, dmId, 'q26-notes.pdf', 2048, 'for the storage card');
    const usage: StorageMe = await quinn.get('/storage/me');
    expect(usage.quotaBytes).toBe(5 * GB);

    const { page } = await as(QUINN);
    await page.goto('/settings?tab=storage');
    await expect(page.getByRole('tablist', { name: 'Settings sections' }).getByRole('tab', { name: 'Storage' })).toHaveAttribute('aria-selected', 'true');
    const card = storageCard(page);
    await expect(card.getByText('Storage', { exact: true }).first()).toBeVisible();
    await expect(card.getByTestId('storage-usage')).toHaveText(`${formatBytes(usage.usedBytes)} of 5 GB used`);
    const bar = card.getByRole('progressbar', { name: 'Storage used' });
    await expect(bar).toHaveAttribute('aria-valuemin', '0');
    await expect(bar).toHaveAttribute('aria-valuemax', '100');
    await expect(bar).toHaveAttribute('aria-valuenow', '0');
    const breakdown = card.getByTestId('storage-breakdown');
    for (const label of ['My files', 'Trash', 'Chat', 'Task comments', 'Meetings']) {
      await expect(breakdown.getByText(label, { exact: true })).toBeVisible();
    }
    await expect(breakdown).toContainText(formatBytes(usage.usedBytes));
    await expect(card.getByTestId('storage-note')).toHaveCount(0);
    await expect(banner(page)).toHaveCount(0);
    await shot(page, 'settings-desktop-light');

    // On a phone, in the dark: the same facts, inside the screen.
    const phone = await as(QUINN, { phone: 'android', theme: 'dark', ...PHONE });
    await phone.page.goto('/settings?tab=storage');
    await expect(storageCard(phone.page).getByTestId('storage-usage')).toHaveText(`${formatBytes(usage.usedBytes)} of 5 GB used`);
    await expect(storageCard(phone.page).getByRole('progressbar', { name: 'Storage used' })).toBeVisible();
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'settings-phone-dark');
  });

  test('Q-27: at 90% an amber banner shows on every page, and once closed stays closed after a reload', async ({ as }) => {
    await sendChatFile(quinn, dmId, 'q27-plan.pdf', 4096);
    const { usedBytes } = (await quinn.get('/storage/me')) as StorageMe;
    const quota = warningQuotaFor(usedBytes);
    await setQuota(admin, quinnId, quota);
    expect(((await quinn.get('/storage/me')) as StorageMe).state).toBe('warning');

    const { page } = await as(QUINN);
    const words = `You have used ${formatBytes(usedBytes)} of your ${formatBytes(quota)}. Delete files you no longer need, or ask an administrator for more space.`;
    for (const path of ['/chat', '/tasks', '/settings']) {
      await page.goto(path);
      await expect(banner(page)).toContainText(words);
      await expect(banner(page)).toHaveAttribute('data-tone', 'amber');
    }
    await expect(banner(page).getByRole('link', { name: 'See storage' })).toHaveAttribute('href', '/settings?tab=storage');
    await shot(page, 'banner-amber');

    // The Settings card says it too.
    await page.goto('/settings?tab=storage');
    await expect(storageCard(page).getByTestId('storage-note')).toHaveText('You have used 90% of your storage.');
    await expect(storageCard(page).getByTestId('storage-note')).toHaveAttribute('data-tone', 'amber');

    await banner(page).getByRole('button', { name: 'Close storage warning' }).click();
    await expect(banner(page)).toHaveCount(0);
    await page.reload();
    await expect(storageCard(page)).toBeVisible();
    await expect(banner(page)).toHaveCount(0);
    await page.goto('/chat');
    await expect(banner(page)).toHaveCount(0);
  });

  test('Q-28: at full the red banner shows with no close button, and the Settings card shows the refusal words', async ({ as }) => {
    const { usedBytes } = (await quinn.get('/storage/me')) as StorageMe;
    await setQuota(admin, quinnId, usedBytes);

    const { page } = await as(QUINN);
    await page.goto('/chat');
    await expect(banner(page)).toHaveAttribute('data-tone', 'red');
    await expect(banner(page)).toContainText('Your storage is full, so new files cannot be uploaded.');
    await expect(banner(page).getByRole('button', { name: 'Close storage warning' })).toHaveCount(0);
    await expect(banner(page).getByRole('link', { name: 'See storage' })).toBeVisible();
    await shot(page, 'banner-red');

    await page.goto('/settings?tab=storage');
    const note = storageCard(page).getByTestId('storage-note');
    await expect(note).toHaveAttribute('data-tone', 'red');
    await expect(note).toHaveText(`You have used all ${formatBytes(usedBytes)} of your storage, so new files cannot be uploaded.${MORE_SPACE}`);
    await expect(storageCard(page).getByRole('progressbar', { name: 'Storage used' })).toHaveAttribute('aria-valuenow', '100');
  });

  test('Q-29: attaching a file in a conversation while full shows the refusal beside the composer, and nothing is staged', async ({ as }) => {
    const { usedBytes } = (await quinn.get('/storage/me')) as StorageMe;
    await setQuota(admin, quinnId, usedBytes);

    const { page } = await as(QUINN);
    await page.goto(`/chat/${dmId}`);
    const box = page.getByRole('textbox', { name: /Message/ }).first();
    await expect(box).toBeVisible();
    await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles({
      name: 'blocked.pdf',
      mimeType: 'application/pdf',
      buffer: genuine('blocked.pdf', Buffer.alloc(3000, 'b')),
    });
    const refusal = page.getByTestId('upload-refusal');
    await expect(refusal).toContainText(`You have used all ${formatBytes(usedBytes)} of your storage, so new files cannot be uploaded.`);
    await expect(refusal.getByRole('link', { name: 'See storage' })).toHaveAttribute('href', '/settings?tab=storage');
    await expect(page.getByRole('button', { name: 'Preview blocked.pdf' })).toHaveCount(0);
    expect(((await quinn.get('/storage/me')) as StorageMe).usedBytes).toBe(usedBytes);
    await shot(page, 'composer-refusal');

    // Words still go.
    await box.fill('no file, just words');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(page.getByText('no file, just words')).toBeVisible();

    // The link takes them to their storage.
    await refusal.getByRole('link', { name: 'See storage' }).click();
    await expect(page).toHaveURL(/\/settings\?tab=storage/);
    await expect(storageCard(page)).toBeVisible();
  });

  test('Q-30: only storage.manage sees the Organization Storage tab', async ({ as }) => {
    const owner = await as('owner');
    await owner.page.goto('/organization');
    const tabs = owner.page.getByRole('tablist', { name: 'Organization sections' });
    await expect(tabs.getByRole('tab', { name: 'Storage' })).toBeVisible();

    for (const who of ['pat', 'mia'] as const) {
      const { page } = await as(who);
      await page.goto('/organization?tab=storage');
      await expect(page.locator('body')).toBeVisible();
      await expect(page.getByRole('tab', { name: 'Storage' })).toHaveCount(0);
      await expect(page.getByTestId('storage-people')).toHaveCount(0);
      await expect(page.getByTestId('storage-org-total')).toHaveCount(0);
      await expect(page.getByText('Guests in meetings')).toHaveCount(0);
      await expect(page.getByText('Former members')).toHaveCount(0);
    }
    const pat = await apiAs('pat');
    try {
      expect(await pat.status('get', '/storage/people')).toBe(403);
      expect(await pat.status('get', '/storage/me')).toBe(200);
    } finally {
      await pat.dispose();
    }
  });

  test("Q-31: an administrator sets a person's quota to 20 GB; their row and their Settings say so", async ({ as }) => {
    const owner = await as('owner');
    await owner.page.goto('/organization?tab=storage');
    await expect(owner.page.getByTestId('storage-org-total')).toContainText('No limit');
    await expect(owner.page.getByTestId('storage-default')).toContainText('5 GB');
    await expect(owner.page.getByTestId('storage-former-members')).toContainText('Former members');
    await expect(owner.page.getByTestId('storage-guests')).toContainText('Guests in meetings');
    await expect(owner.page.getByTestId('storage-former-members').getByRole('button', { name: /^Edit/ })).toHaveCount(0);

    await owner.page.getByLabel('Search people', { exact: true }).fill('Quinn');
    const row = owner.page.locator(`[data-testid="storage-person"][data-user-id="${quinnId}"]`);
    await expect(row).toContainText('Quinn Quota');
    await expect(row).toContainText('5 GB (default)');
    await expect(row.getByRole('progressbar')).toBeVisible();
    await expect(owner.page.getByTestId('storage-person').filter({ hasText: 'Rita Reader' })).toHaveCount(0);

    await row.getByRole('button', { name: 'Edit quota for Quinn Quota' }).click();
    const dialog = owner.page.getByRole('dialog', { name: 'Quota for Quinn Quota' });
    await dialog.getByRole('radio', { name: 'Custom' }).check();
    await dialog.getByLabel('Quota in GB').fill('20');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row).toContainText('20 GB');
    await expect(row).not.toContainText('(default)');

    // Recent changes: who changed whose quota, from what to what.
    const change = owner.page.getByTestId('storage-changes').getByTestId('storage-change').first();
    await expect(change).toContainText('Olivia Owner');
    await expect(change).toContainText('Quinn Quota');
    await expect(change).toContainText('5 GB');
    await expect(change).toContainText('20 GB');

    const person = await as(QUINN);
    await person.page.goto('/settings?tab=storage');
    await person.page.reload();
    await expect(storageCard(person.page).getByTestId('storage-usage')).toHaveText(/ of 20 GB used$/);
    expect(((await quinn.get('/storage/me')) as StorageMe).quotaBytes).toBe(20 * GB);
  });

  test('Q-32: a quota of 0.05 or 200000 GB is refused next to the field and nothing is saved', async ({ as }) => {
    const before = (await admin.get('/storage/people')).people.find((p: { userId: string }) => p.userId === quinnId);
    const owner = await as('owner');
    await owner.page.goto('/organization?tab=storage');
    await owner.page.getByLabel('Search people', { exact: true }).fill('Quinn');
    await owner.page.getByRole('button', { name: 'Edit quota for Quinn Quota' }).click();
    const dialog = owner.page.getByRole('dialog', { name: 'Quota for Quinn Quota' });
    await dialog.getByRole('radio', { name: 'Custom' }).check();
    const field = dialog.getByLabel('Quota in GB');

    let saves = 0;
    owner.page.on('request', (r) => {
      if (r.method() === 'PUT' && r.url().includes('/api/storage/people/')) saves++;
    });
    for (const bad of ['0.05', '200000']) {
      await field.fill(bad);
      await dialog.getByRole('button', { name: 'Save' }).click();
      await expect(dialog.getByTestId('quota-error')).toHaveText('Enter a number of GB from 0 to 102,400, with at most one decimal.');
      await expect(field).toHaveAttribute('aria-invalid', 'true');
      await expect(dialog).toBeVisible();
    }
    await shot(owner.page, 'quota-dialog-error');
    expect(saves).toBe(0);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    const after = (await admin.get('/storage/people')).people.find((p: { userId: string }) => p.userId === quinnId);
    expect(after).toEqual(before);
  });

  test('Q-33: on a phone the People and Teams lists are cards with no scrolling sideways', async ({ as }) => {
    const { page } = await as('owner', { phone: 'android', ...PHONE });
    await page.goto('/organization?tab=storage');
    const cards = page.getByTestId('storage-person');
    await expect(cards.first()).toBeVisible();
    expect(await cards.count()).toBeGreaterThan(2);
    await expect(page.getByTestId('storage-team').first()).toBeVisible();
    // A card, not a table row.
    await expect(page.getByTestId('storage-people').locator('table')).toHaveCount(0);
    await expect(page.getByTestId('storage-teams').locator('table')).toHaveCount(0);
    const width = page.viewportSize()!.width;
    for (const card of [cards.first(), page.getByTestId('storage-team').first()]) {
      const box = (await card.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(width);
    }
    expect(await scrollsSideways(page)).toBe(false);
    await shot(page, 'organization-phone');
    await page.getByTestId('storage-teams').scrollIntoViewIfNeeded();
    await shot(page, 'organization-phone-teams');
  });

  test("Q-45: in a conversation the sender removes their file; both see 'File removed by the sender' without a reload", async ({ as }) => {
    const stamp = Date.now();
    await sendChatFile(quinn, dmId, `report-${stamp}.pdf`, 3000, `the report ${stamp}`);
    await sendChatFile(rita, dmId, `notes-${stamp}.pdf`, 100, `my notes ${stamp}`);
    const before = ((await quinn.get('/storage/me')) as StorageMe).usedBytes;

    const sender = await as(QUINN);
    const reader = await as(RITA);
    for (const s of [sender, reader]) {
      await s.page.goto(`/chat/${dmId}`);
      await expect(s.page.getByText(`the report ${stamp}`)).toBeVisible();
    }
    const mine = sender.page.getByText(`the report ${stamp}`).locator('xpath=ancestor::*[@data-message-id][1]');
    const theirs = sender.page.getByText(`my notes ${stamp}`).locator('xpath=ancestor::*[@data-message-id][1]');

    // Somebody else's file has no Remove.
    const notMine = await openFileMenu(theirs, `notes-${stamp}.pdf`);
    await expect(notMine).toHaveCount(0);
    await sender.page.keyboard.press('Escape');

    const remove = await openFileMenu(mine, `report-${stamp}.pdf`);
    await remove.click();
    await confirmRemove(sender.page, `report-${stamp}.pdf`);

    await expect(mine.getByTestId('attachment-removed')).toHaveText(REMOVED);
    await expect(mine.getByRole('button', { name: `Open report-${stamp}.pdf` })).toHaveCount(0);
    await expect(mine).toContainText(`the report ${stamp}`);
    // Rita sees it change in place, with no reload.
    const readerMessage = reader.page.getByText(`the report ${stamp}`).locator('xpath=ancestor::*[@data-message-id][1]');
    await expect(readerMessage.getByTestId('attachment-removed')).toHaveText(REMOVED, { timeout: 15_000 });
    await expect(readerMessage.getByText(`report-${stamp}.pdf`)).toHaveCount(0);
    // Her own file is untouched.
    await expect(reader.page.getByText(`notes-${stamp}.pdf`).first()).toBeVisible();

    const after = ((await quinn.get('/storage/me')) as StorageMe).usedBytes;
    expect(after).toBe(before - 3000);
    await shot(sender.page, 'removed-desktop-light');

    const phone = await as(RITA, { phone: 'android', theme: 'dark', ...PHONE });
    await phone.page.goto(`/chat/${dmId}`);
    const onPhone = phone.page.getByText(`the report ${stamp}`).locator('xpath=ancestor::*[@data-message-id][1]');
    await expect(onPhone.getByTestId('attachment-removed')).toHaveText(REMOVED);
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'removed-phone-dark');
  });

  test('Q-46: the sender removes a file on a task comment, and the other person sees it without a reload', async ({ as }) => {
    const stamp = Date.now();
    const task = await admin.post('/tasks', { title: `Storage comment ${stamp}`, assigneeId: quinnId });
    try {
      const fileId = await upload(quinn, 'tasks', task.id, `estimate-${stamp}.pdf`, Buffer.alloc(2500, 'e'));
      await quinn.post(`/tasks/${task.id}/comments`, { content: `the estimate ${stamp}`, attachmentIds: [fileId] });

      const sender = await as(QUINN);
      const reader = await as('owner');
      for (const s of [sender, reader]) {
        await s.page.goto(`/tasks/${task.id}`);
        await expect(s.page.getByTestId('task-comments')).toContainText(`the estimate ${stamp}`);
      }
      const comment = (page: Page) => page.getByTestId('task-comments').locator('li', { hasText: `the estimate ${stamp}` });

      // The reader, who did not send it, has no Remove.
      const notTheirs = await openFileMenu(comment(reader.page), `estimate-${stamp}.pdf`);
      await expect(notTheirs).toHaveCount(0);
      await reader.page.keyboard.press('Escape');

      await (await openFileMenu(comment(sender.page), `estimate-${stamp}.pdf`)).click();
      await confirmRemove(sender.page, `estimate-${stamp}.pdf`);
      await expect(comment(sender.page).getByTestId('attachment-removed')).toHaveText(REMOVED);
      await expect(comment(reader.page).getByTestId('attachment-removed')).toHaveText(REMOVED, { timeout: 15_000 });
      await expect(comment(reader.page)).toContainText(`the estimate ${stamp}`);
      await shot(reader.page, 'removed-task-comment');
    } finally {
      await admin.del(`/tasks/${task.id}`).catch(() => {});
    }
  });

  test("Q-46: in a meeting's chat the sender removes a file, and the other person in the call sees it without a reload", async ({ as }) => {
    test.setTimeout(180_000);
    const stamp = Date.now();
    const created = await admin.post('/meetings', {
      title: `Storage meeting ${stamp}`,
      startsAt: iso(new Date(Date.now() + 10 * 60_000)),
      endsAt: iso(new Date(Date.now() + 40 * 60_000)),
      inviteeIds: [idOf('alice')],
    });
    const id = created.meeting.id as string;
    const chat = (page: Page) => page.getByTestId('meeting-chat');

    const olivia = await as('owner');
    await olivia.page.goto(`/calls/${id}`);
    await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
    const ally = await as('alice');
    await ally.page.goto(`/calls/${id}`);
    await passPrejoin(ally.page);
    await expect(ally.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });

    try {
      await olivia.page.getByTestId('meeting-chat-button').click();
      await chat(olivia.page).getByTestId('meeting-chat-file-input').setInputFiles({
        name: `deck-${stamp}.pdf`,
        mimeType: 'application/pdf',
        buffer: genuine(`deck-${stamp}.pdf`, Buffer.alloc(4000, 'd')),
      });
      await expect(chat(olivia.page).getByRole('list', { name: 'Files to send' }).getByRole('listitem')).toHaveCount(1, { timeout: 20_000 });
      await chat(olivia.page).getByLabel('Message to everyone in the call').fill(`the deck ${stamp}`);
      await chat(olivia.page).getByRole('button', { name: 'Send', exact: true }).click();

      await ally.page.getByTestId('meeting-chat-button').click();
      const allysCopy = chat(ally.page).getByTestId('meeting-chat-message').filter({ hasText: `the deck ${stamp}` });
      await expect(allysCopy.getByText(`deck-${stamp}.pdf`)).toBeVisible({ timeout: 15_000 });
      // Alice did not send it: no Remove for her.
      await expect(await openFileMenu(allysCopy, `deck-${stamp}.pdf`)).toHaveCount(0);
      await ally.page.keyboard.press('Escape');

      const sent = chat(olivia.page).getByTestId('meeting-chat-message').filter({ hasText: `the deck ${stamp}` });
      await (await openFileMenu(sent, `deck-${stamp}.pdf`)).click();
      await confirmRemove(olivia.page, `deck-${stamp}.pdf`);
      await expect(sent.getByTestId('attachment-removed')).toHaveText(REMOVED);
      await expect(allysCopy.getByTestId('attachment-removed')).toHaveText(REMOVED, { timeout: 15_000 });
      await expect(allysCopy).toContainText(`the deck ${stamp}`);
      await shot(ally.page, 'removed-meeting-chat');
    } finally {
      for (const page of [olivia.page, ally.page]) await page.getByRole('button', { name: 'Leave the call' }).click().catch(() => {});
      await expect
        .poll(async () => (await admin.get(`/calls/${id}`)).status, { message: 'the call to be over', timeout: 60_000 })
        .toBe('ended');
    }
  });

  test('Q-47: a person at full removes a large file they sent, and the red banner goes at its next refresh', async ({ as }) => {
    const stamp = Date.now();
    await sendChatFile(quinn, dmId, `big-${stamp}.pdf`, 200 * 1024, `a big one ${stamp}`);
    const { usedBytes } = (await quinn.get('/storage/me')) as StorageMe;
    await setQuota(admin, quinnId, usedBytes);

    const { page } = await as(QUINN);
    await page.goto(`/chat/${dmId}`);
    await expect(banner(page)).toHaveAttribute('data-tone', 'red');
    const message = page.getByText(`a big one ${stamp}`).locator('xpath=ancestor::*[@data-message-id][1]');
    await (await openFileMenu(message, `big-${stamp}.pdf`)).click();
    await confirmRemove(page, `big-${stamp}.pdf`);
    await expect(message.getByTestId('attachment-removed')).toHaveText(REMOVED);
    // The banner reads /storage/me again after a delete.
    await expect(banner(page)).toHaveCount(0, { timeout: 15_000 });
    expect(((await quinn.get('/storage/me')) as StorageMe).state).toBe('ok');
  });
});
