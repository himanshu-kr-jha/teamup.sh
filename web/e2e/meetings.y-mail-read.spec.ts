import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { accountEntry } from './support/frame';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 3: reading mail in TeamUp (.scratch/mail/spec.md section 3,
// criteria MR-13 to MR-19). The test ids, labels and words are in
// .scratch/mail/stage-3-test-contract.md.
//
// As stages 1 and 2, the server under test talks to the test mail engine and asks
// cmd/fakedns for DNS. Mail is delivered to the engine over SMTP, as a server
// outside would (support/mail.ts), and read through the screens.
//
// Turning mailboxes on gives everybody in the test organization one, so Sam
// Staff, who has none, is checked while they are still off. Each test starts
// from empty mailboxes (the engine is cleared straight through JMAP), uses
// subjects found nowhere else, and afterAll turns mailboxes off again, which is
// allowed only while no mailbox holds mail, and removes the domain.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const SAM = { key: 'sam-staff', name: 'Sam Staff', email: 'sam.staff@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-read.test`;
const SENDER = 'Priya Outside';
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));
// Where the picture of MR-15 "lives": nowhere. The browser's request for it is answered inside the test.
const PICTURE_HOST = 'https://pictures.outside.test';

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-read-${name}.png`, fullPage: false });

let serial = 0;
/** A subject and a body word found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { subject: `${label} ${tag}`, word: `quokka${tag}` };
}

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const threads = (page: Page) => page.getByTestId('mail-thread');
const conversation = (page: Page) => page.getByTestId('mail-conversation');
// Both the sidebar and the phone's bottom bar draw the badge; only one of them is on screen.
const badge = (page: Page) => page.locator('[data-testid="mail-unread-badge"]:visible');
const folder = (page: Page, name: string) =>
  page.getByRole('navigation', { name: 'Mail folders' }).getByRole('link', { name: new RegExp(`^${name}\\b`) });
const undo = (page: Page) => page.getByRole('button', { name: 'Undo', exact: true });
const messageFrame = (page: Page, from = SENDER) => page.frameLocator(`iframe[title="Message from ${from}"]`);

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

test.describe('TeamUp Mail stage 3: reading mail in TeamUp', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let ashaTo = '';
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(180_000);
    await ensureMember(SAM);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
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

  test.describe('before mailboxes are on', () => {
    test('MR-14: a person without a mailbox sees the bar unchanged, and no Mail', async ({ as }) => {
      const api = await apiAs(SAM);
      try {
        expect((await api.get<{ on: boolean }>('/mail/me')).on).toBe(false);
      } finally {
        await api.dispose();
      }

      const phone = await as(SAM, { phone: 'android', width: 360, height: 800 });
      await phone.page.goto('/chat');
      const bar = phone.page.getByRole('navigation', { name: 'Sections', exact: true });
      await expect(bar.getByRole('button', { name: 'More' })).toBeVisible();
      const hrefs = await bar.locator('a, button').evaluateAll((links) => links.map((a) => a.getAttribute('href')));
      // Without a mailbox Activity keeps its tab; More holds Drive and Settings.
      expect(hrefs).toEqual(['/activity', '/chat', '/meetings', '/tasks', null]);
      await expect(bar.getByRole('link', { name: /^Mail/ })).toHaveCount(0);

      const laptop = await as(SAM);
      await laptop.page.goto('/mail');
      // There is nothing for them in Mail: they are sent back to Chat.
      await expect(laptop.page).toHaveURL(/\/chat/);
      const main = laptop.page.getByRole('navigation', { name: 'Main' });
      await expect(main.getByRole('link', { name: 'Chat' })).toBeVisible();
      await expect(main.getByRole('link', { name: /^Mail/ })).toHaveCount(0);
    });
  });

  test.describe('with mailboxes on', () => {
    test.beforeAll(async () => {
      test.setTimeout(180_000);
      await turnMailboxesOn(mia);
      mailboxesOn = true;
      await mailboxesReady([ashaId, raviId]);
      const asha = await apiAs(ASHA);
      try {
        await expect.poll(async () => (await asha.get<{ on: boolean }>('/mail/me')).on).toBe(true);
        const me = await asha.get<{ addresses: Array<{ address: string }> }>('/mail/me');
        ashaTo = me.addresses[0].address;
      } finally {
        await asha.dispose();
      }
    });

    // Every test starts from an empty Inbox.
    test.beforeEach(async () => {
      await clearMail([ashaId, raviId]);
    });

    test('MR-13: a delivered message shows with an unread dot and the tab badge, opening it clears both, on laptop, phone and dark', async ({ as }) => {
      const { subject, word } = unique('Quarterly plan');
      await deliver({ to: ashaTo, subject, text: `The plan is ready, ${word}.\r\nSee you at nine.` });

      const laptop = await as(ASHA);
      await openInbox(laptop.page);
      const item = thread(laptop.page, subject);
      await expect(item).toBeVisible({ timeout: 30_000 });
      await expect(item).toHaveAttribute('data-unread', 'true');
      await expect(item.getByTestId('mail-unread-dot')).toBeVisible();
      await expect(item).toContainText(SENDER);
      await expect(item).toContainText(`The plan is ready, ${word}.`);
      await expect(badge(laptop.page)).toHaveText('1');
      await shot(laptop.page, 'laptop-light-unread');

      // The phone and the dark screens show the same unread mail, before it is opened.
      for (const theme of ['light', 'dark'] as const) {
        const phone = await as(ASHA, { phone: 'android', width: 375, height: 812, theme });
        await openInbox(phone.page);
        await expect(thread(phone.page, subject)).toHaveAttribute('data-unread', 'true');
        await expect(badge(phone.page)).toHaveText('1');
        expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
        await shot(phone.page, `phone-${theme}-unread`);
      }
      const dark = await as(ASHA, { theme: 'dark' });
      await openInbox(dark.page);
      await expect(thread(dark.page, subject)).toHaveAttribute('data-unread', 'true');
      await shot(dark.page, 'laptop-dark-unread');

      // Opening it clears the dot and the badge, and that is kept: it was read in the engine too.
      await openConversation(laptop.page, subject);
      await expect(messageFrame(laptop.page).getByText(`The plan is ready, ${word}.`)).toBeVisible();
      await expect(item).toHaveAttribute('data-unread', 'false');
      await expect(item.getByTestId('mail-unread-dot')).toHaveCount(0);
      await expect(badge(laptop.page)).toBeHidden();
      await shot(laptop.page, 'laptop-light-read');
      await openInbox(laptop.page);
      await expect(thread(laptop.page, subject)).toHaveAttribute('data-unread', 'false');
      await expect(badge(laptop.page)).toBeHidden();
    });

    test('MR-14: for a person with a mailbox the phone tabs are Chat, Mail, Meetings, Tasks and More, and Settings is under More', async ({ as }) => {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800 });
      await phone.page.goto('/chat');
      const bar = phone.page.getByRole('navigation', { name: 'Sections', exact: true });
      await expect(bar.getByRole('link', { name: /^Mail/ })).toBeVisible();
      const tabs = await bar.locator('a, button').evaluateAll((links) =>
        links.map((a) => {
          const box = a.getBoundingClientRect();
          // The tab's own words: the child that holds neither the icon (with its badge) nor the words only a screen reader hears.
          const label = [...a.children].find(
            (s): s is HTMLElement => s instanceof HTMLElement && !s.querySelector('svg') && !!s.textContent?.trim() && !s.classList.contains('sr-only')
          );
          return {
            href: a.getAttribute('href'),
            left: box.left,
            right: box.right,
            clipped: label ? label.scrollWidth > label.clientWidth + 1 : true,
            text: label?.textContent?.trim() ?? '',
          };
        })
      );
      const inOrder = [...tabs].sort((a, b) => a.left - b.left);
      // Round one's new look: Activity moves to the bell in the header, and More holds the rest.
      expect(inOrder.map((t) => t.href)).toEqual(['/chat', '/mail', '/meetings', '/tasks', null]);
      expect(inOrder.map((t) => t.text)).toEqual(['Chat', 'Mail', 'Meetings', 'Tasks', 'More']);
      for (const t of inOrder) {
        expect(t.clipped, `${t.text} is cut off`).toBe(false);
        expect(t.left).toBeGreaterThanOrEqual(0);
        expect(t.right).toBeLessThanOrEqual(360);
      }
      await expect(bar.getByRole('link', { name: 'Settings' })).toHaveCount(0);
      await shot(phone.page, 'phone-bar');

      // Settings is two taps away, under More with Drive, Projects and Leave.
      await (await accountEntry(phone.page, 'Settings')).click();
      await expect(phone.page).toHaveURL(/\/settings/);

      // And the Mail tab opens the Inbox.
      await phone.page.goto('/chat');
      await bar.getByRole('link', { name: /^Mail/ }).click();
      await expect(phone.page).toHaveURL(/\/mail(\/|$)/);
      await expect(phone.page.getByTestId('phone-folders')).toBeVisible();
    });

    test('MR-15: HTML with an outside picture shows "Show pictures", and pressing it shows the picture', async ({ as }) => {
      const { subject, word } = unique('Design review');
      const picture = `${PICTURE_HOST}/${word}.png`;
      await deliver({
        to: ashaTo,
        subject,
        text: `Design review, ${word}. The chart is in the picture.`,
        html: `<html><body><p>Design review, ${word}.</p><img src="${picture}" alt="Quarterly chart" width="120" height="80"></body></html>`,
      });

      const { page, context } = await as(ASHA);
      // The picture is served from inside the test, as the machine has no internet to fetch it from.
      let fetched = 0;
      await context.route(`${PICTURE_HOST}/**`, (route) => {
        fetched++;
        return route.fulfill({ status: 200, contentType: 'image/png', body: PICTURE });
      });

      await openInbox(page);
      await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
      await openConversation(page, subject);
      const frame = messageFrame(page);
      await expect(frame.getByText(`Design review, ${word}.`)).toBeVisible();
      // Held back: nothing was fetched, and the person is offered both choices.
      await expect(frame.locator('img')).toHaveCount(0);
      expect(fetched).toBe(0);
      const show = page.getByRole('button', { name: 'Show pictures', exact: true });
      await expect(show).toBeVisible();
      // The sender is not vouched for (the test engine's DNS has no DMARC for
      // outside.test), so "Always show pictures from this sender" is not offered:
      // a From line alone could be anybody's.
      await expect(page.getByRole('button', { name: 'Always show pictures from this sender', exact: true })).toHaveCount(0);
      await shot(page, 'pictures-held');

      await show.click();
      const img = frame.locator('img');
      await expect(img).toBeVisible();
      await expect(img).toHaveAttribute('alt', 'Quarterly chart');
      await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
      expect(fetched).toBeGreaterThan(0);
      await expect(show).toHaveCount(0);
      await shot(page, 'pictures-shown');
    });

    for (const move of [
      { id: 'archive', button: 'Archive', folder: 'Archive', toast: 'Archived.' },
      { id: 'trash', button: 'Move to trash', folder: 'Trash', toast: 'Moved to trash.' },
      { id: 'spam', button: 'Report spam', folder: 'Spam', toast: 'Reported as spam.' },
    ]) {
      test(`MR-16: ${move.button} moves the conversation to ${move.folder}, with Undo`, async ({ as }) => {
        const { subject } = unique(`Move ${move.id}`);
        await deliver({ to: ashaTo, subject, text: 'Please file this away.' });
        const { page } = await as(ASHA);
        await openInbox(page);
        await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
        await openConversation(page, subject);

        // The open conversation's own toolbar; the row in the list has its hover actions too.
        await page.getByTestId('mail-conversation').getByRole('button', { name: move.button, exact: true }).click();
        // Gone from the Inbox, and Undo is offered.
        await expect(thread(page, subject)).toHaveCount(0);
        await expect(undo(page)).toBeVisible();
        await expect(page.getByTestId('mail-undo')).toContainText(move.toast);
        await shot(page, `undo-${move.id}`);

        // Pressing it brings the conversation back to the Inbox, and the folder is empty of it.
        await undo(page).click();
        await expect(thread(page, subject)).toBeVisible();
        await folder(page, move.folder).click();
        await expect(thread(page, subject)).toHaveCount(0);

        // Moved again, and left alone: it stays in the folder after the ten seconds are over.
        await folder(page, 'Inbox').click();
        await openConversation(page, subject);
        await page.getByTestId('mail-conversation').getByRole('button', { name: move.button, exact: true }).click();
        await expect(thread(page, subject)).toHaveCount(0);
        await expect(undo(page)).toBeVisible();
        await folder(page, move.folder).click();
        await expect(thread(page, subject)).toBeVisible();
        await expect(undo(page)).toBeHidden({ timeout: 20_000 });
        await expect(thread(page, subject)).toBeVisible();
        await page.reload();
        await expect(thread(page, subject)).toBeVisible();
        await folder(page, 'Inbox').click();
        await expect(thread(page, subject)).toHaveCount(0);

        if (move.id === 'spam') {
          // In Spam the same conversation offers "Not spam" and not "Report spam", and Not spam brings it home.
          await folder(page, 'Spam').click();
          await openConversation(page, subject);
          await expect(page.getByRole('button', { name: 'Report spam', exact: true })).toHaveCount(0);
          await page.getByRole('button', { name: 'Not spam', exact: true }).click();
          await folder(page, 'Inbox').click();
          await expect(thread(page, subject)).toBeVisible();
        }
      });
    }

    test('MR-17: search finds a message by a word in its body', async ({ as }) => {
      const wanted = unique('Roadmap notes');
      const other = unique('Lunch menu');
      await deliver({ to: ashaTo, subject: wanted.subject, text: `The word to find is ${wanted.word} and nothing else.` });
      await deliver({ to: ashaTo, subject: other.subject, text: 'Nothing to see here, only soup.' });

      const { page } = await as(ASHA);
      await openInbox(page);
      await expect(thread(page, wanted.subject)).toBeVisible({ timeout: 30_000 });
      await expect(thread(page, other.subject)).toBeVisible();

      const box = page.getByRole('searchbox', { name: 'Search mail' });
      // The engine indexes a delivered message a moment after it keeps it, so the search is asked again until it knows.
      await expect(async () => {
        await box.fill('');
        await box.fill(wanted.word);
        await box.press('Enter');
        await expect(thread(page, wanted.subject)).toBeVisible({ timeout: 3_000 });
      }).toPass({ timeout: 45_000 });
      await expect(thread(page, other.subject)).toHaveCount(0);
      await expect(threads(page)).toHaveCount(1);
      await shot(page, 'search');

      // A word nobody wrote finds nothing, and says so.
      await box.fill(`nothing${wanted.word}`);
      await box.press('Enter');
      await expect(page.getByText('Nothing matches.', { exact: true })).toBeVisible();
      await expect(threads(page)).toHaveCount(0);
    });

    test('MR-18: a message arriving while the Inbox is open appears without a reload', async ({ as }) => {
      const { subject } = unique('Just arrived');
      const { page } = await as(ASHA);
      await openInbox(page);
      await expect(page.getByText('No mail yet.', { exact: true })).toBeVisible();
      await expect(badge(page)).toBeHidden();
      // A mark on the page itself: a reload would lose it.
      await page.evaluate(() => ((window as unknown as { __notReloaded?: boolean }).__notReloaded = true));

      await deliver({ to: ashaTo, subject, text: 'This came in while you were looking.' });

      await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
      await expect(thread(page, subject)).toHaveAttribute('data-unread', 'true');
      await expect(badge(page)).toHaveText('1');
      await expect(page.getByText('No mail yet.', { exact: true })).toHaveCount(0);
      expect(await page.evaluate(() => (window as unknown as { __notReloaded?: boolean }).__notReloaded)).toBe(true);
    });

    test('MR-19: J, K, Enter and E work on a laptop and are in the shortcuts sheet', async ({ as }) => {
      const first = unique('Keys one');
      const second = unique('Keys two');
      const third = unique('Keys three');
      for (const m of [first, second, third]) await deliver({ to: ashaTo, subject: m.subject, text: 'Keyboard test.' });

      const { page } = await as(ASHA);
      await openInbox(page);
      await expect(threads(page)).toHaveCount(3, { timeout: 30_000 });
      const subjects = async () => (await threads(page).allInnerTexts()).map((t) => [first, second, third].find((m) => t.includes(m.subject))!.subject);
      const order = await subjects();
      expect(order).toHaveLength(3);

      // The conversation under the cursor is the one marked as selected.
      const index = async () => {
        const marks = await threads(page).evaluateAll((rows) => rows.map((r) => r.getAttribute('data-cursor') === 'true'));
        return marks.indexOf(true);
      };

      // J moves down, K moves up.
      await page.keyboard.press('j');
      await expect.poll(index).toBe(0);
      await page.keyboard.press('j');
      await expect.poll(index).toBe(1);
      await page.keyboard.press('k');
      await expect.poll(index).toBe(0);
      await page.keyboard.press('j');
      await expect.poll(index).toBe(1);
      await page.keyboard.press('j');
      await expect.poll(index).toBe(2);
      await page.keyboard.press('k');
      await expect.poll(index).toBe(1);

      // Enter opens the one it is on.
      await page.keyboard.press('Enter');
      await expect(conversation(page)).toContainText(order[1]);
      await shot(page, 'keys-open');

      // With a conversation open, J and K open the next and the previous one.
      await page.keyboard.press('j');
      await expect(conversation(page)).toContainText(order[2]);
      await page.keyboard.press('k');
      await expect(conversation(page)).toContainText(order[1]);

      // E archives it: it leaves the Inbox, and Undo is offered.
      await page.keyboard.press('e');
      await expect(thread(page, order[1])).toHaveCount(0);
      await expect(threads(page)).toHaveCount(2);
      await expect(undo(page)).toBeVisible();
      await folder(page, 'Archive').click();
      await expect(thread(page, order[1])).toBeVisible();
      await expect(threads(page)).toHaveCount(1);

      // The sheet lists them under Mail.
      await page.keyboard.press('?');
      const sheet = page.getByTestId('shortcut-sheet');
      await expect(sheet).toBeVisible();
      const mail = sheet.getByRole('region', { name: 'Mail', exact: true });
      await expect(mail).toBeVisible();
      for (const key of ['J', 'K', 'Enter', 'E']) {
        await expect(mail.locator('kbd').filter({ hasText: new RegExp(`^${key}$`) })).toHaveCount(1);
      }
      await shot(page, 'keys-sheet');
      await page.keyboard.press('Escape');
      await expect(sheet).toBeHidden();
    });
  });
});
