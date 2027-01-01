import type { Locator, Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 6: mail and the rest of TeamUp (.scratch/mail/spec.md section 6,
// criteria MI-8 to MI-11). The test ids, labels and words are in
// .scratch/mail/stage-6-test-contract.md; where that file is silent the choices made
// here are listed in the stage's report so that the screens match them.
//
// Set up as the stage 4 spec: the server under test talks to the test mail engine,
// cmd/fakedns answers for DNS, and mail from "outside" is delivered over SMTP.
//
// Stalwart refuses more than 25 messages an hour from one sender domain to one
// recipient; this file delivers three messages from outside.test to Asha.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-together.test`;
const SENDER = 'Priya Outside';
const SENDER_ADDRESS = 'priya@outside.test';

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-together-${name}.png`, fullPage: false });

let serial = 0;
/** A subject and a body word found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { subject: `${label} ${tag}`, word: `quokka${tag}`, tag };
}

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');

async function openMail(page: Page) {
  await page.goto('/mail');
  // The folder column on a laptop; on a phone the folders wait under the title, and the list is the page.
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
}

/** Opens the conversation and waits until it shows. */
async function openConversation(page: Page, subject: string) {
  await thread(page, subject).click();
  await expect(conversation(page)).toContainText(subject);
}

/** Opens the More menu of the open message (the one in the conversation's own bar) and answers the menu. */
async function openMore(page: Page) {
  await conversation(page).getByRole('button', { name: 'More', exact: true }).first().click();
  return page.getByRole('menu');
}

/** Opens an attachment chip's menu in the open conversation and answers the menu. */
async function openChipMenu(page: Page, filename: string) {
  await conversation(page).getByRole('button', { name: `More actions for ${filename}`, exact: true }).click();
  return page.getByRole('menu');
}

/** Picks a conversation in the forward-style picker by its name. */
async function pickConversation(dialog: Locator, name: string) {
  await dialog.getByLabel('Find a conversation').fill(name);
  await dialog.getByRole('option', { name }).click();
}

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
/** "Wednesday 3 December", the way the leave-made reply writes its last day. */
const written = (d: Date) => `${WEEKDAYS[d.getDay()]} ${d.getDate()} ${MONTHS[d.getMonth()]}`;

test.describe('TeamUp Mail stage 6: mail and the rest of TeamUp', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let ashaAddress = '';
  let mailboxesOn = false;

  const cleanLeave = () =>
    sql(`DELETE FROM mail_out_of_office; DELETE FROM leave_changes; DELETE FROM leave_periods; DELETE FROM leave_allowance_changes;
         DELETE FROM leave_types; DELETE FROM leave_settings; DELETE FROM notifications WHERE type LIKE 'leave.%'`);

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId, raviId]);
    const asha = await apiAs(ASHA);
    try {
      await expect.poll(async () => (await asha.get<{ on: boolean }>('/mail/me')).on).toBe(true);
      ashaAddress = (await asha.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
    } finally {
      await asha.dispose();
    }
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    cleanLeave();
    // Leave the server as other specs expect it: no mail, no mailboxes, no domain.
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  // Every test starts from empty mailboxes (drafts included) and no leave.
  test.beforeEach(async () => {
    cleanLeave();
    await clearMail([ashaId, raviId]);
  });

  test('MI-8: Make a task on a message makes the task, and the task page says where it came from, phone and dark', async ({ as }) => {
    test.setTimeout(150_000);
    const { subject, word } = unique('Invoice query');
    await deliver({ to: ashaAddress, subject, text: `Please check the invoice, ${word}.` });

    const { page } = await as(ASHA);
    await openMail(page);
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(page, subject);
    await (await openMore(page)).getByRole('menuitem', { name: 'Make a task', exact: true }).click();

    // The task form opens with the subject as the title; making it makes the task.
    const dialog = page.getByRole('dialog', { name: 'New task' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Title')).toHaveValue(subject);
    await shot(page, 'laptop-light-make-task');
    const made = page.waitForResponse(
      (r) => r.request().method() === 'POST' && /\/api\/(tasks|mail\/boxes\/[^/]+\/messages\/[^/]+\/task)$/.test(new URL(r.url()).pathname) && r.ok()
    );
    await dialog.getByRole('button', { name: 'Create task' }).click();
    const body = (await (await made).json()) as { id?: string; task?: { id: string } };
    const taskId = body.task?.id ?? body.id!;
    expect(taskId).toBeTruthy();
    await expect(dialog).toHaveCount(0);

    // The task page says where it came from, and the description starts with the sender.
    await page.goto(`/tasks/${taskId}`);
    const source = page.getByTestId('task-mail-source');
    await expect(source).toBeVisible();
    await expect(source).toContainText('From mail');
    await expect(source).toContainText(subject);
    await expect(page.getByText(`From mail: ${subject}, sent by ${SENDER} ${SENDER_ADDRESS} on`, { exact: false }).first()).toBeVisible();
    await shot(page, 'laptop-light-task');

    // Phone, light: nothing runs off the screen.
    const phone = await as(ASHA, { phone: 'android', width: 360, height: 800 });
    await phone.page.goto(`/tasks/${taskId}`);
    await expect(phone.page.getByTestId('task-mail-source')).toContainText('From mail');
    expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
    await shot(phone.page, 'phone-light-task');

    // Phone, dark, on its own session.
    const dark = await as(ASHA, { phone: 'android', width: 360, height: 800, theme: 'dark' });
    await dark.page.goto(`/tasks/${taskId}`);
    await expect(dark.page.getByTestId('task-mail-source')).toContainText('From mail');
    expect((await layoutProblems(dark.page, { phone: true })).problems).toEqual([]);
    await shot(dark.page, 'phone-dark-task');

    // Ravi has no access to Asha's mailbox: the page says so rather than linking in. Every task is open to
    // the whole organization, so he opens it as it is (a member may not assign work to a colleague).
    const ravi = await as(RAVI);
    await ravi.page.goto(`/tasks/${taskId}`);
    await expect(ravi.page.getByTestId('task-mail-source')).toContainText('From a mail you cannot open');
  });

  test('MI-9: Share to chat posts the card in the chosen channel, and the other members read it', async ({ as }) => {
    test.setTimeout(120_000);
    const { subject, word } = unique('Contract draft');
    const channelName = `share-${word}`;
    const asha = await apiAs(ASHA);
    let channelId: string;
    try {
      // A channel is made with its maker alone in it; Ravi is added after.
      const ch = await asha.post('/channels', { type: 'group', name: channelName });
      channelId = ch.id;
      await asha.post(`/channels/${channelId}/members`, { userId: raviId });
    } finally {
      await asha.dispose();
    }
    await deliver({ to: ashaAddress, subject, text: `The draft is attached for review, ${word}.\r\nPlease read it.` });

    const { page } = await as(ASHA);
    await openMail(page);
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(page, subject);
    await (await openMore(page)).getByRole('menuitem', { name: 'Share to chat', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: 'Share to chat' });
    await expect(dialog).toBeVisible();
    await pickConversation(dialog, channelName);
    await expect(dialog.getByText('1 chosen')).toBeVisible();
    await shot(page, 'laptop-light-share');
    const posted = page.waitForResponse((r) => r.request().method() === 'POST' && /\/messages\/[^/]+\/share$/.test(new URL(r.url()).pathname) && r.ok());
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await posted;
    await expect(dialog).toHaveCount(0);

    // In the channel, a card with sender, subject and the start of the text, for Asha and for Ravi.
    for (const who of [ASHA, RAVI]) {
      const session = await as(who);
      await session.page.goto(`/chat/${channelId}`);
      const card = session.page.locator('[data-message-id]', { hasText: subject }).last();
      await expect(card).toBeVisible({ timeout: 30_000 });
      await expect(card).toContainText(SENDER);
      await expect(card).toContainText(`The draft is attached for review, ${word}.`);
      // The card never links into the mailbox: the readers may not be able to open it.
      await expect(card.locator('a[href*="/mail"]')).toHaveCount(0);
      if (who === RAVI) await shot(session.page, 'laptop-light-card');
    }

    // The message itself is a mail_card, and what it carries is cut to the card's limit.
    const reader = await apiAs(RAVI);
    try {
      const list = await reader.get<{ messages: Array<{ kind: string; content: string }> }>(`/channels/${channelId}/messages`);
      const message = list.messages.find((m) => m.kind === 'mail_card')!;
      expect(message).toBeTruthy();
      const card = JSON.parse(message.content) as { from: string; subject: string; excerpt: string };
      expect(card.subject).toBe(subject);
      expect(card.from).toContain(SENDER);
      expect(card.excerpt.length).toBeLessThanOrEqual(303);
    } finally {
      await reader.dispose();
    }
  });

  test('MI-10: Save to Drive on an attachment puts the file in the chosen folder', async ({ as }) => {
    test.setTimeout(120_000);
    const { subject, word } = unique('Price list');
    const filename = `prices-${word}.txt`;
    const content = Buffer.from(`The price list, ${word}.\n`.repeat(20));
    await deliver({
      to: ashaAddress,
      subject,
      text: `The prices are attached, ${word}.`,
      attachments: [{ name: filename, type: 'text/plain', content }],
    });

    const asha = await apiAs(ASHA);
    let plansId: string;
    try {
      const root = (await asha.get<{ myFiles: string }>('/drive/spaces')).myFiles;
      plansId = (await asha.post<{ id: string }>('/drive/folders', { parentId: root, name: `Plans ${word}` })).id;
    } finally {
      await asha.dispose();
    }

    const { page } = await as(ASHA);
    await openMail(page);
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(page, subject);
    const menu = await openChipMenu(page, filename);
    await menu.getByRole('menuitem', { name: 'Save to Drive', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: `Save ${filename} to Drive` });
    await expect(dialog).toBeVisible();
    // The picker starts at My files; the folder is chosen by its name.
    await expect(dialog.getByTestId('folder-picker')).toContainText('My files');
    await dialog.getByTestId('folder-picker').getByRole('button', { name: `Plans ${word}`, exact: true }).click();
    await shot(page, 'laptop-light-save-picker');
    const saved = page.waitForResponse((r) => r.request().method() === 'POST' && /\/attachments\/save$/.test(new URL(r.url()).pathname) && r.ok());
    await dialog.getByRole('button', { name: 'Save here', exact: true }).click();
    await saved;
    await expect(dialog).toHaveCount(0);
    await expect(page.getByTestId('saved-to-drive')).toContainText(`Saved to Drive, in Plans ${word}.`);

    // It is in the folder in Drive, with the same size, and in the mail still.
    await page.goto(`/drive/folder/${plansId}`);
    await expect(page.locator(`[data-testid="drive-row"][data-name="${filename}"]`)).toBeVisible();
    await shot(page, 'laptop-light-saved');
    const check = await apiAs(ASHA);
    try {
      const folder = await check.get<{ items: Array<{ name: string; kind: string; sizeBytes: number; ownerName: string }> }>(`/drive/folders/${plansId}`);
      expect(folder.items.find((i) => i.name === filename)).toEqual(
        expect.objectContaining({ kind: 'file', sizeBytes: content.length, ownerName: ASHA.name })
      );
    } finally {
      await check.dispose();
    }
    await openMail(page);
    await openConversation(page, subject);
    await expect(conversation(page).getByRole('button', { name: `More actions for ${filename}`, exact: true })).toBeVisible();
  });

  test('MI-11: approved leave makes the automatic reply in Settings, Mail, and turning it off works', async ({ as }) => {
    test.setTimeout(120_000);
    // Next Monday to Wednesday.
    const first = new Date();
    first.setHours(12, 0, 0, 0);
    first.setDate(first.getDate() + ((8 - first.getDay()) % 7 || 7));
    const last = new Date(first);
    last.setDate(last.getDate() + 2);
    // Leave asked for in the future is counted against this year's allowance, and in the last days of December
    // next week is next year's, so this skips on those days, as the leave specs do (meetings.y-leaveapprove.spec.ts).
    // A past week is no stand-in: past leave is recorded, not asked for, and makes no automatic reply.
    test.skip(first.getFullYear() !== new Date().getFullYear() || last.getFullYear() !== new Date().getFullYear(),
      'no future week is left in this year to ask for leave in');

    // Asha asks; her organization's owner approves. Mail is not needed to do either.
    const asha = await apiAs(ASHA);
    const owner = await apiAs('owner');
    try {
      const asked = await asha.post<{ id: string }>('/leave', { startsOn: ymd(first), endsOn: ymd(last) });
      await owner.post(`/leave/${asked.id}/approve`, { note: 'Enjoy' });
      await expect
        .poll(async () => (await asha.get<{ on: boolean }>('/mail/me/out-of-office')).on, { message: 'the leave made an automatic reply' })
        .toBe(true);
    } finally {
      await asha.dispose();
      await owner.dispose();
    }

    const { page } = await as(ASHA);
    await page.goto('/settings?tab=mail');
    const card = page.getByTestId('mail-card');
    const reply = card.getByRole('switch', { name: 'Automatic reply', exact: true });
    await expect(reply).toBeChecked();
    await expect(card.getByTestId('ooo-from-leave')).toHaveText(/Made from your approved leave/);
    await expect(card.getByLabel('From', { exact: true })).toHaveValue(ymd(first));
    await expect(card.getByLabel('Until', { exact: true })).toHaveValue(ymd(last));
    await expect(card.getByRole('textbox', { name: 'Subject', exact: true })).toHaveValue(`Away until ${written(last)}`);
    await expect(card.getByRole('textbox', { name: 'Message', exact: true })).toHaveValue(
      `I am on leave until ${written(last)}. I will reply when I am back.`
    );
    await card.getByTestId('ooo-from-leave').scrollIntoViewIfNeeded();
    await shot(page, 'laptop-light-out-of-office');

    // The same screen on a phone, light and dark.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme });
      await phone.page.goto('/settings?tab=mail');
      const phoneCard = phone.page.getByTestId('mail-card');
      await expect(phoneCard.getByTestId('ooo-from-leave')).toBeVisible();
      await phoneCard.getByTestId('ooo-from-leave').scrollIntoViewIfNeeded();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-out-of-office`);
    }

    // Turning it off and saving keeps it off after a reload, and in what the server says.
    await reply.click();
    await expect(reply).not.toBeChecked();
    const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && new URL(r.url()).pathname === '/api/mail/me/out-of-office' && r.ok());
    await card.getByRole('button', { name: 'Save changes', exact: true }).click();
    await saved;
    await page.reload();
    await expect(page.getByTestId('mail-card').getByRole('switch', { name: 'Automatic reply', exact: true })).not.toBeChecked();
    const after = await apiAs(ASHA);
    try {
      expect((await after.get<{ on: boolean }>('/mail/me/out-of-office')).on).toBe(false);
    } finally {
      await after.dispose();
    }
  });
});
