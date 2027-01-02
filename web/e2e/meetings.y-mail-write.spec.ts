import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 4: writing mail in TeamUp (.scratch/mail/spec.md section 4,
// criteria MW-11 to MW-14). The test ids, labels and words are in
// .scratch/mail/stage-4-test-contract.md.
//
// Set up as the stage 3 spec: the server under test talks to the test mail engine,
// cmd/fakedns answers for DNS, mail from "outside" is delivered over SMTP, and
// mail leaving for an outside domain is relayed by the engine to Mailpit, where
// the reply of MW-14 is read. Messages between Asha and Ravi stay inside the
// engine, so they are read in Ravi's own Inbox, through the screens.
//
// Stalwart refuses more than 25 messages an hour from one sender domain to one
// recipient; this file delivers one message from outside.test to Asha, and
// everything else is sent by the people themselves.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-write.test`;
const SENDER = 'Priya Outside';
const SENDER_ADDRESS = 'priya@outside.test';
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
// 26 MB, over the 25 MB (26,214,400 bytes) of attachments one mail may carry.
const TOO_BIG = 26 * 1024 * 1024;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-write-${name}.png`, fullPage: false });

let serial = 0;
/** A subject and a body word found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { subject: `${label} ${tag}`, word: `quokka${tag}` };
}

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');
const folder = (page: Page, name: string) =>
  page.getByRole('navigation', { name: 'Mail folders' }).getByRole('link', { name: new RegExp(`^${name}\\b`) });
const messageFrame = (page: Page, from: string) => page.frameLocator(`iframe[title="Message from ${from}"]`);
const recipient = (page: Page, address: string) => page.locator(`[data-testid="recipient"][data-address="${address}"]`);
const field = (page: Page, name: 'To' | 'Cc' | 'Bcc' | 'Subject') => page.getByRole(name === 'Subject' ? 'textbox' : 'combobox', { name, exact: true });
const messageBox = (page: Page) => page.getByRole('textbox', { name: 'Message', exact: true });
const sentToast = (page: Page) => page.getByText('Sent.', { exact: true });

async function openInbox(page: Page) {
  await page.goto('/mail');
  // The folder column on a laptop; on a phone the folders wait under the title, and the list is the page.
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
}

/** Opens the conversation and waits until it shows. */
async function openConversation(page: Page, subject: string) {
  await thread(page, subject).click();
  await expect(conversation(page)).toContainText(subject);
}

/** Types an address into To, Cc or Bcc and waits until it is a chip. */
async function addRecipient(page: Page, name: 'To' | 'Cc' | 'Bcc', address: string) {
  const box = field(page, name);
  await box.fill(address);
  await box.press('Enter');
  await expect(recipient(page, address)).toBeVisible();
}

/** Opens a new message from the Mail page and says where it is: a panel on a laptop, a page on a phone. */
async function compose(page: Page, where: 'panel' | 'page') {
  await page.getByRole('button', { name: 'New email', exact: true }).click();
  if (where === 'panel') {
    await expect(page.getByRole('dialog', { name: 'New message' })).toBeVisible();
  } else {
    await expect(page.getByRole('heading', { level: 1, name: 'New message' })).toBeVisible();
    await expect(page.getByRole('dialog', { name: 'New message' })).toHaveCount(0);
  }
}

/** Waits until the draft is kept (autosave) and says so beside Send. */
async function draftSaved(page: Page) {
  await expect(page.getByTestId('draft-saved')).toHaveText(/Saved/, { timeout: 20_000 });
}

/** The messages Mailpit caught for a subject. */
async function relayed(subject: string) {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`subject:"${subject}"`)}`);
  if (!res.ok) throw new Error(`Mailpit answered ${res.status}`);
  return ((await res.json()) as { messages: Array<{ ID: string; From: { Address: string }; To: Array<{ Address: string }> }> }).messages;
}

test.describe('TeamUp Mail stage 4: writing mail in TeamUp', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let ashaAddress = '';
  let raviAddress = '';
  let mailboxesOn = false;

  /** A person's main address, as TeamUp shows it to them. */
  async function mainAddress(who: typeof ASHA) {
    const api = await apiAs(who);
    try {
      await expect.poll(async () => (await api.get<{ on: boolean }>('/mail/me')).on).toBe(true);
      const me = await api.get<{ addresses: Array<{ address: string }> }>('/mail/me');
      return me.addresses[0].address;
    } finally {
      await api.dispose();
    }
  }

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId, raviId]);
    ashaAddress = await mainAddress(ASHA);
    raviAddress = await mainAddress(RAVI);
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

  // Every test starts from empty mailboxes (drafts included).
  test.beforeEach(async () => {
    await clearMail([ashaId, raviId]);
  });

  test('MW-11: Compose is a full screen on a phone; writing, attaching and sending puts the mail in Sent and in the recipient\'s Inbox, light and dark', async ({ as }) => {
    const { subject, word } = unique('Sprint review');

    const phone = await as(ASHA, { phone: 'android', width: 360, height: 800 });
    await openInbox(phone.page);
    await compose(phone.page, 'page');
    await addRecipient(phone.page, 'To', raviAddress);
    // Cc and Bcc are behind their own buttons; either opens both rows.
    await expect(field(phone.page, 'Cc')).toHaveCount(0);
    await phone.page.getByRole('button', { name: 'Cc', exact: true }).click();
    await expect(field(phone.page, 'Cc')).toBeVisible();
    await expect(field(phone.page, 'Bcc')).toBeVisible();
    await field(phone.page, 'Subject').fill(subject);
    await messageBox(phone.page).fill(`The review is on Thursday, ${word}.`);

    const chooser = phone.page.waitForEvent('filechooser');
    await phone.page.getByRole('button', { name: 'Attach', exact: true }).click();
    await (await chooser).setFiles({ name: 'picture.png', mimeType: 'image/png', buffer: PICTURE });
    await expect(phone.page.getByText('picture.png', { exact: false }).first()).toBeVisible();
    await expect(phone.page.getByTestId('attachment-too-big')).toHaveCount(0);

    // Send stays in reach at the top, and nothing runs off the screen.
    const send = phone.page.getByRole('button', { name: 'Send', exact: true });
    await expect(send).toBeVisible();
    const box = (await send.boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(360);
    expect(box.y).toBeLessThan(120);
    expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
    await draftSaved(phone.page);
    await shot(phone.page, 'phone-light-compose');

    // The same screen in the dark theme, on its own session.
    const dark = await as(ASHA, { phone: 'android', width: 360, height: 800, theme: 'dark' });
    await openInbox(dark.page);
    await compose(dark.page, 'page');
    await addRecipient(dark.page, 'To', raviAddress);
    await field(dark.page, 'Subject').fill(`Dark ${subject}`);
    await messageBox(dark.page).fill(`Written in the dark, ${word}.`);
    expect((await layoutProblems(dark.page, { phone: true })).problems).toEqual([]);
    await shot(dark.page, 'phone-dark-compose');

    await send.click();
    await expect(sentToast(phone.page)).toBeVisible();
    await expect(phone.page.getByRole('button', { name: 'View', exact: true })).toBeVisible();
    await shot(phone.page, 'phone-light-sent');
    await phone.page.getByRole('button', { name: 'View', exact: true }).click();
    await expect(conversation(phone.page)).toContainText(subject);

    // It is in Sent, with the person's own name on it.
    const laptop = await as(ASHA);
    await openInbox(laptop.page);
    await folder(laptop.page, 'Sent').click();
    await expect(thread(laptop.page, subject)).toBeVisible({ timeout: 30_000 });
    await shot(laptop.page, 'laptop-light-sent');

    // And in Ravi's Inbox, from Asha, with the attachment.
    const ravi = await as(RAVI);
    await openInbox(ravi.page);
    await expect(thread(ravi.page, subject)).toBeVisible({ timeout: 30_000 });
    await expect(thread(ravi.page, subject)).toContainText(ASHA.name);
    await openConversation(ravi.page, subject);
    await expect(messageFrame(ravi.page, ASHA.name).getByText(`The review is on Thursday, ${word}.`)).toBeVisible();
    // A picture shows as a thumbnail, named by its label rather than by text.
    await expect(conversation(ravi.page).getByRole('img', { name: 'picture.png' })).toBeVisible();
    await shot(ravi.page, 'laptop-light-received');
  });

  test('MW-12: closing a half-written message keeps it in Drafts, and opening it continues it', async ({ as }) => {
    const { subject, word } = unique('Half written');
    const { page } = await as(ASHA);
    await openInbox(page);
    await compose(page, 'panel');
    const panel = page.getByRole('dialog', { name: 'New message' });
    await addRecipient(page, 'To', raviAddress);
    await field(page, 'Subject').fill(subject);
    await messageBox(page).fill(`First half, ${word}.`);
    await draftSaved(page);
    await shot(page, 'laptop-light-draft');

    // Closing keeps it: it is in Drafts, once.
    await panel.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(panel).toBeHidden();
    await folder(page, 'Drafts').click();
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('mail-thread')).toHaveCount(1);

    // Opening it continues it, with everything that was written.
    await thread(page, subject).click();
    await expect(panel).toBeVisible();
    await expect(recipient(page, raviAddress)).toBeVisible();
    await expect(field(page, 'Subject')).toHaveValue(subject);
    await expect(messageBox(page)).toContainText(`First half, ${word}.`);
    await messageBox(page).press('Control+End');
    await page.keyboard.type(` Second half, ${word}b.`);
    await draftSaved(page);
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(sentToast(page)).toBeVisible();

    // Sending took it out of Drafts, and it is in Sent as one message with both halves.
    await folder(page, 'Inbox').click();
    await folder(page, 'Drafts').click();
    await expect(thread(page, subject)).toHaveCount(0);
    await folder(page, 'Sent').click();
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('mail-thread')).toHaveCount(1);

    const ravi = await as(RAVI);
    await openInbox(ravi.page);
    await expect(thread(ravi.page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(ravi.page, subject);
    const frame = messageFrame(ravi.page, ASHA.name);
    await expect(frame.getByText(`First half, ${word}.`)).toBeVisible();
    await expect(frame.getByText(`Second half, ${word}b.`)).toBeVisible();
  });

  test('MW-13: a file over the limit offers "Send as a Drive link", which replaces it with a link', async ({ as }) => {
    const { subject, word } = unique('Big report');
    const name = `report-${word}.txt`;
    // Generated here and never kept: 26 MB of plain text, so that its bytes are what its name says.
    const buffer = Buffer.alloc(TOO_BIG, 'The quarterly figures, line after line.\n');

    const { page } = await as(ASHA);
    await openInbox(page);
    await compose(page, 'panel');
    await addRecipient(page, 'To', raviAddress);
    await field(page, 'Subject').fill(subject);
    await messageBox(page).fill(`The report is big, ${word}.`);

    const chooser = page.waitForEvent('filechooser');
    await page.getByRole('button', { name: 'Attach', exact: true }).click();
    await (await chooser).setFiles({ name, mimeType: 'text/plain', buffer });
    const tooBig = page.getByTestId('attachment-too-big');
    await expect(tooBig).toBeVisible({ timeout: 60_000 });
    await expect(tooBig).toContainText(name);
    await expect(tooBig).toContainText('25 MB');
    await shot(page, 'laptop-light-too-big');

    // The choice replaces the file with a link to it in Drive, and the warning goes.
    await tooBig.getByRole('button', { name: 'Send as a Drive link', exact: true }).click();
    await expect(tooBig).toHaveCount(0, { timeout: 90_000 });
    await expect(page.getByText(name).first()).toBeVisible();
    // Ravi is inside the organization, so there is nothing to warn about.
    await expect(page.getByText('People outside your organization cannot open Drive links.', { exact: true })).toHaveCount(0);
    await shot(page, 'laptop-light-drive-link');

    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(sentToast(page)).toBeVisible({ timeout: 30_000 });

    // Ravi receives the words and a link to the file, not the file.
    const ravi = await as(RAVI);
    await openInbox(ravi.page);
    await expect(thread(ravi.page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(ravi.page, subject);
    const frame = messageFrame(ravi.page, ASHA.name);
    await expect(frame.getByText(`The report is big, ${word}.`)).toBeVisible();
    const link = frame.getByRole('link', { name: new RegExp(name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')) });
    await expect(link).toBeVisible();
    expect(await link.getAttribute('href')).toContain('/drive');
  });

  test('MW-14: Reply quotes the message and sends; the conversation shows both', async ({ as }) => {
    const first = unique('Contract question');
    const reply = unique('Answer');
    await deliver({ to: ashaAddress, subject: first.subject, text: `Can you confirm the dates, ${first.word}?\r\nThanks.` });

    const { page } = await as(ASHA);
    await openInbox(page);
    await expect(thread(page, first.subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(page, first.subject);
    await page.getByRole('button', { name: /^Reply to / }).click();

    // The reply goes to the sender, under "Re:", with the message quoted below a line that says who wrote it and when.
    const panel = page.getByRole('dialog', { name: 'Reply' });
    await expect(panel).toBeVisible();
    await expect(recipient(page, SENDER_ADDRESS)).toBeVisible();
    await expect(field(page, 'Subject')).toHaveValue(`Re: ${first.subject}`);
    const body = messageBox(page);
    await expect(body).toContainText(new RegExp(`On \\d{1,2} [A-Z][a-z]{2} \\d{4}, at \\d{2}:\\d{2}, ${SENDER} wrote:`));
    await expect(body).toContainText(`Can you confirm the dates, ${first.word}?`);
    await shot(page, 'laptop-light-reply');

    // The answer is written above the quote.
    await body.click();
    await body.press('Control+Home');
    await page.keyboard.type(`Yes, confirmed, ${reply.word}. `);
    await draftSaved(page);
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(sentToast(page)).toBeVisible();
    await page.getByRole('button', { name: 'View', exact: true }).click();

    // The conversation has the question and the answer, and the answer's quote holds the question.
    await expect(conversation(page)).toContainText(first.subject);
    await expect(conversation(page)).toContainText(SENDER);
    await expect(conversation(page)).toContainText(ASHA.name);
    const answer = messageFrame(page, ASHA.name);
    await expect(answer.getByText(`Yes, confirmed, ${reply.word}.`)).toBeVisible();
    await shot(page, 'laptop-light-conversation');
    // Still one conversation in Sent and in the Inbox: the reply joined it.
    await folder(page, 'Inbox').click();
    await expect(page.getByTestId('mail-thread')).toHaveCount(1);

    // It left for the outside address, from Asha's main address, as an answer to the message.
    let caught: Awaited<ReturnType<typeof relayed>> = [];
    await expect
      .poll(async () => (caught = await relayed(`Re: ${first.subject}`)).length, { message: 'Mailpit caught the reply', timeout: 45_000 })
      .toBeGreaterThan(0);
    expect(caught[0].From.Address).toBe(ashaAddress);
    expect(caught[0].To.map((t) => t.Address)).toEqual([SENDER_ADDRESS]);
    const headers = (await (await fetch(`${MAILPIT}/api/v1/message/${caught[0].ID}/headers`)).json()) as Record<string, string[]>;
    expect(headers['In-Reply-To']?.[0]).toMatch(/^<.+@outside\.test>$/);
    expect(headers['References']?.[0]).toBe(headers['In-Reply-To'][0]);
  });
});
