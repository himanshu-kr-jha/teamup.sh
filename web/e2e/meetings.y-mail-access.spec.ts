import type { Locator, Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';
import { memberAction, expectSection } from './support/settings';

// TeamUp Mail, stage 8: audited access and leavers (.scratch/mail/spec.md section 8,
// criteria ML-11 and ML-12). The test ids, labels and words are in
// .scratch/mail/stage-8-test-contract.md; where that file is silent the choices made
// here are listed in the stage's report so that the screens match them.
//
// Set up as the stage 5 spec: the server under test talks to the test mail engine,
// cmd/fakedns answers for DNS, and mail from "outside" is delivered over SMTP.
//
// Audit rows about mail access can never be deleted (a database trigger), so this
// file leaves them; the access sessions it makes are deleted before mailboxes are
// turned off, because they point at the mailboxes.
//
// Stalwart refuses more than 25 messages an hour from one sender domain to one
// recipient; this file delivers two messages to Asha and one to the leaver.

const STAMP = Date.now().toString(36);
const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
// The people made for this file, each with a name used nowhere else: the one who may read other people's mail,
// the one who leaves (a spec must never deactivate somebody another spec needs), and her manager.
const LENA = { key: `lena-legal-${STAMP}`, name: `Lena Legal${STAMP}`, email: `lena.legal.${STAMP}@e2e.test`, password: PASSWORD };
const LEO = { key: `leo-leaver-${STAMP}`, name: `Leo Leaver${STAMP}`, email: `leo.leaver.${STAMP}@e2e.test`, password: PASSWORD };
const MONA = { key: `mona-manager-${STAMP}`, name: `Mona Manager${STAMP}`, email: `mona.manager.${STAMP}@e2e.test`, password: PASSWORD };
const DOMAIN = `e2e-${STAMP}-access.test`;
const REASON = 'Legal hold for the contract dispute';

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-access-${name}.png`, fullPage: false });

let serial = 0;
/** A subject and a body word found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { subject: `${label} ${tag}`, word: `quokka${tag}` };
}

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
/** A sentence with an apostrophe in it, which may be written ' or ’. */
const words = (sentence: string) => new RegExp(escape(sentence).replace(/'/g, "['’]"));

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');
const folders = (page: Page) => page.getByRole('navigation', { name: 'Mail folders' });
const folder = (page: Page, name: string) => folders(page).getByRole('link', { name: new RegExp(`^${escape(name)}(?!\\w)`) });
const messageFrame = (page: Page, from: string) => page.frameLocator(`iframe[title="Message from ${from}"]`);
const band = (page: Page) => page.getByTestId('access-band');
const bandText = (name: string) => words(`You are reading ${name}'s mail. This is recorded.`);
const log = (page: Page) => page.getByTestId('mail-access-log');
const entries = (page: Page) => log(page).getByTestId('mail-access-entry');
/** The conversations an entry says were read (listed pages name their subjects too, so they are left out). */
const reads = (entry: Locator) => entry.locator('[data-testid="mail-access-action"][data-kind="read"]');
const readCard = (page: Page) => page.getByRole('region', { name: 'Read a mailbox', exact: true });

async function openMail(page: Page) {
  await page.goto('/mail');
  // The folder column on a laptop; on a phone the folders wait under the title, and the list is the page.
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
}

/** On a phone: opens the folder picker under the title and taps a mailbox's chip. */
async function pickPhoneBox(page: Page, name: RegExp) {
  await page.getByTestId('phone-folders').click();
  const chip = page.getByRole('group', { name: 'Mailboxes', exact: true }).getByRole('link', { name });
  await expect(chip).toBeVisible({ timeout: 30_000 });
  await chip.click();
  // Picking closes the picker; wait until it has faded, so a screenshot shows the mailbox.
  await expect(page.locator('[data-radix-popper-content-wrapper]')).toHaveCount(0);
}

async function openOrganizationMail(page: Page) {
  await page.goto('/organization?tab=mail&mail=access');
  await expectSection(page, 'Mail for everyone');
  await expect(readCard(page)).toBeVisible();
}

/** Picks a person in a combobox that is either a plain select or a search box with options. */
async function choosePerson(page: Page, box: Locator, name: string) {
  if ((await box.evaluate((el) => el.tagName)) === 'SELECT') {
    await box.selectOption({ label: name });
    return;
  }
  await box.fill(name);
  await page.getByRole('option', { name: new RegExp(`^${escape(name)}`) }).click();
}

/** Fills "Read a mailbox" (person, reason, how long) and presses Open; answers the confirm dialog, still open. */
async function startReading(page: Page, who: string, reason: string, howLong: '1 hour' | '1 day' | '7 days') {
  const card = readCard(page);
  await choosePerson(page, card.getByRole('combobox', { name: 'Person', exact: true }), who);
  await card.getByRole('textbox', { name: 'Reason', exact: true }).fill(reason);
  await card.getByRole('combobox', { name: 'For how long', exact: true }).selectOption({ label: howLong });
  await card.getByRole('button', { name: 'Open', exact: true }).click();
  const first = who.split(' ')[0];
  const confirm = page.getByRole('dialog').filter({ hasText: words(`Opening ${who}'s mail is recorded permanently with your reason. ${first} is not told.`) });
  await expect(confirm).toBeVisible();
  return confirm;
}

test.describe('TeamUp Mail stage 8: audited access and leavers', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let owner: Api;
  let ashaId: string;
  let lenaId: string;
  let leoId: string;
  let monaId: string;
  let teamId = '';
  let roleId = '';
  let mailboxesOn = false;
  let ashaAddress = '';
  let leoAddress = '';

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    lenaId = await ensureMember(LENA);
    leoId = await ensureMember(LEO);
    monaId = await ensureMember(MONA);
    mia = await mailAdmin();
    owner = await apiAs('owner');
    // Lena may read other people's mail, through a role of her own and nothing else.
    const role = await owner.post('/roles', { name: `Mail auditors ${STAMP}`, permissions: ['mail.access'] });
    roleId = role.id;
    await owner.call('post', `/users/${lenaId}/roles`, { roleId }, [200, 201, 204, 409]);
    // Mona manages the team Leo is in, so she is the manager the deactivate dialog finds.
    const team = await owner.post('/teams', { name: `Leavers ${STAMP}`, description: '', managerId: monaId });
    teamId = team.id;
    for (const id of [leoId, monaId]) await owner.post(`/teams/${teamId}/members`, { userId: id });
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId, lenaId, leoId, monaId]);
    const addressOf = async (who: typeof ASHA) => {
      const api = await apiAs(who);
      try {
        await expect.poll(async () => (await api.get<{ on: boolean }>('/mail/me')).on).toBe(true);
        return (await api.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
      } finally {
        await api.dispose();
      }
    };
    ashaAddress = await addressOf(ASHA);
    leoAddress = await addressOf(LEO);
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Leave the server as other specs expect it: no access sessions, no mail, no mailboxes, no domain, no team, no role.
    // The audit rows stay: the database refuses to delete them.
    sql('DELETE FROM mail_access_sessions');
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    if (teamId) await owner.del(`/teams/${teamId}`).catch(() => undefined);
    if (roleId) await owner.del(`/roles/${roleId}`).catch(() => undefined);
    await mia.dispose();
    await owner.dispose();
  });

  // Every test starts from empty mailboxes (drafts included).
  test.beforeEach(async () => {
    await clearMail([ashaId, leoId, monaId]);
  });

  test("ML-11: a holder of mail.access opens Asha's mailbox with a reason, sees the red band, and the audit list shows the opening and each conversation read", async ({ as }) => {
    test.setTimeout(180_000);
    const first = unique('Contract draft');
    const second = unique('Contract notes');
    await deliver({ to: ashaAddress, subject: first.subject, text: `The disputed clause is 9.2, ${first.word}.` });
    await deliver({ to: ashaAddress, subject: second.subject, text: `Notes from the call, ${second.word}.` });

    // Asha sees both messages as unread, before anybody reads them.
    const asha = await as(ASHA);
    await openMail(asha.page);
    await expect(thread(asha.page, first.subject)).toBeVisible({ timeout: 45_000 });
    await expect(thread(asha.page, second.subject)).toBeVisible({ timeout: 45_000 });
    await expect(thread(asha.page, first.subject)).toHaveAttribute('data-unread', 'true');
    await expect(thread(asha.page, second.subject)).toHaveAttribute('data-unread', 'true');

    // Somebody without mail.access does not get the card.
    await asha.page.goto('/organization?tab=mail&mail=access');
    await expect(readCard(asha.page)).toHaveCount(0);

    // Lena, who has mail.access, opens Asha's mailbox: person, reason, how long, Open, and the confirm.
    const lena = await as(LENA);
    await openOrganizationMail(lena.page);
    const confirm = await startReading(lena.page, ASHA.name, REASON, '1 day');
    await shot(lena.page, 'laptop-light-confirm');
    await confirm.getByRole('button', { name: 'Open', exact: true }).click();
    await expect(confirm).toHaveCount(0);

    // Asha's mailbox shows in Lena's Mail as "Asha Patel (read-only)" with the red band.
    await openMail(lena.page);
    await expect(folder(lena.page, `${ASHA.name} (read-only)`)).toBeVisible({ timeout: 30_000 });
    await folder(lena.page, `${ASHA.name} (read-only)`).click();
    await expect(band(lena.page)).toHaveText(bandText(ASHA.name));
    await expect(thread(lena.page, first.subject)).toBeVisible({ timeout: 45_000 });
    await expect(thread(lena.page, second.subject)).toBeVisible();
    await shot(lena.page, 'laptop-light-band');

    // Opening one conversation shows the message, and offers nothing to change it.
    await thread(lena.page, first.subject).click();
    await expect(conversation(lena.page)).toContainText(first.subject);
    await expect(messageFrame(lena.page, 'Priya Outside').getByText(`The disputed clause is 9.2, ${first.word}.`)).toBeVisible();
    await expect(band(lena.page)).toBeVisible();
    for (const name of ['New email', 'Reply', 'Reply all', 'Forward', 'Send', 'Archive', 'Delete', 'Mark handled']) {
      await expect(lena.page.getByRole('button', { name, exact: true }), `"${name}" is not offered while reading somebody's mail`).toHaveCount(0);
    }
    await expect(lena.page.getByRole('button', { name: /^Reply to / }), 'no reply box while reading somebody\'s mail').toHaveCount(0);
    await shot(lena.page, 'laptop-light-conversation');

    // The audit list on the same screen shows the opening and the conversation read, newest first.
    await openOrganizationMail(lena.page);
    await expect(log(lena.page)).toBeVisible();
    await expect(reads(entries(lena.page).first()).first()).toContainText(first.subject, { timeout: 30_000 });
    const opening = entries(lena.page).filter({ hasText: REASON });
    await expect(opening).toHaveCount(1);
    await expect(opening).toContainText(ASHA.name);
    await expect(opening).toContainText(LENA.name);
    await expect(reads(opening).filter({ hasText: first.subject })).toHaveCount(1);
    await expect(reads(opening).filter({ hasText: second.subject })).toHaveCount(0);
    // Listing her Inbox is in the trail too.
    await expect(opening.locator('[data-testid="mail-access-action"][data-kind="listed"]').first()).toBeVisible();
    await shot(lena.page, 'laptop-light-log');

    // A second conversation read is listed under the same opening (one entry per opening), above the first.
    await openMail(lena.page);
    await folder(lena.page, `${ASHA.name} (read-only)`).click();
    await thread(lena.page, second.subject).click();
    await expect(conversation(lena.page)).toContainText(second.subject);
    await openOrganizationMail(lena.page);
    await expect(reads(entries(lena.page).first()).first()).toContainText(second.subject, { timeout: 30_000 });
    await expect(reads(entries(lena.page).first()).nth(1)).toContainText(first.subject);

    // Nothing was marked read: Asha's messages are still unread, and nothing told her.
    await asha.page.goto('/mail');
    await expect(folders(asha.page)).toBeVisible();
    await expect(thread(asha.page, first.subject)).toHaveAttribute('data-unread', 'true');
    await expect(thread(asha.page, second.subject)).toHaveAttribute('data-unread', 'true');

    // A phone, light and dark: the band, the list, the conversation and the audit list all fit.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(LENA, { phone: 'android', width: 360, height: 800, theme });
      await openMail(phone.page);
      await pickPhoneBox(phone.page, new RegExp(`^${ASHA.name}`));
      await expect(band(phone.page)).toHaveText(bandText(ASHA.name));
      await expect(thread(phone.page, first.subject)).toBeVisible({ timeout: 45_000 });
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-band`);
      await thread(phone.page, first.subject).click();
      await expect(conversation(phone.page)).toContainText(first.subject);
      await expect(band(phone.page)).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-conversation`);

      await openOrganizationMail(phone.page);
      await expect(entries(phone.page).first()).toBeVisible({ timeout: 30_000 });
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-log`);
    }

    // The laptop in the dark.
    const dark = await as(LENA, { theme: 'dark' });
    await openMail(dark.page);
    await folder(dark.page, `${ASHA.name} (read-only)`).click();
    await expect(band(dark.page)).toHaveText(bandText(ASHA.name));
    await shot(dark.page, 'laptop-dark-band');
    await openOrganizationMail(dark.page);
    await expect(log(dark.page)).toBeVisible();
    await shot(dark.page, 'laptop-dark-log');
  });

  test('ML-12: the deactivate dialog shows "Their mail" with the manager chosen; confirming the default makes the mailbox appear for the manager as "(left)"', async ({ as }) => {
    test.setTimeout(180_000);
    const old = unique('Open order');
    await deliver({ to: leoAddress, subject: old.subject, text: `Is my order on its way, ${old.word}?` });

    /** Opens Organization, Members, finds Leo and opens his deactivate dialog. */
    const openDeactivate = async (page: Page) => {
      await page.goto('/organization?tab=members');
      await page.getByRole('searchbox', { name: 'Search members' }).fill(LEO.name);
      await memberAction(page, LEO.name, 'Deactivate…');
      const dialog = page.getByRole('dialog', { name: `Deactivate ${LEO.name}?` });
      await expect(dialog).toBeVisible();
      return dialog;
    };
    const group = (dialog: Locator) => dialog.getByRole('radiogroup', { name: 'Their mail', exact: true });
    const choice = (dialog: Locator, start: RegExp) => group(dialog).getByRole('radio', { name: start });
    const forwardName = new RegExp(`^Forward new mail to ${escape(MONA.name)} for 30 days, with an automatic reply, then keep it read-only for them$`);

    // A phone, light and dark: the dialog fits with the three choices and the manager chosen.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as('owner', { phone: 'android', width: 360, height: 800, theme });
      const dialog = await openDeactivate(phone.page);
      await expect(group(dialog)).toBeVisible();
      await expect(group(dialog).getByRole('radio')).toHaveCount(3);
      const forward = choice(dialog, /^Forward new mail to /);
      await expect(forward).toBeChecked();
      await expect(forward).toHaveAccessibleName(forwardName);
      await forward.scrollIntoViewIfNeeded();
      await expect(forward).toBeInViewport();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-deactivate`);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);
    }

    // A laptop: the three choices as the spec words them, the manager chosen; confirming the default.
    const admin = await as('owner');
    const dialog = await openDeactivate(admin.page);
    await expect(group(dialog)).toBeVisible();
    await expect(choice(dialog, /^Forward new mail to /)).toBeChecked();
    await expect(choice(dialog, /^Forward new mail to /)).toHaveAccessibleName(forwardName);
    await expect(choice(dialog, /^Keep receiving, read-only for /)).not.toBeChecked();
    await expect(choice(dialog, /^Keep receiving, read-only for /)).toHaveAccessibleName(new RegExp(`^Keep receiving, read-only for ${escape(MONA.name)}$`));
    await expect(choice(dialog, /^Stop receiving$/)).not.toBeChecked();
    await shot(admin.page, 'laptop-light-deactivate');
    await dialog.getByRole('button', { name: 'Deactivate', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(admin.page.getByText('Member deactivated.', { exact: true })).toBeVisible();

    // The mailbox appears for Mona as "<name> (left)", read-only, with his mail in it.
    const mona = await as(MONA);
    await openMail(mona.page);
    await expect(folder(mona.page, `${LEO.name} (left)`)).toBeVisible({ timeout: 30_000 });
    await folder(mona.page, `${LEO.name} (left)`).click();
    await expect(thread(mona.page, old.subject)).toBeVisible({ timeout: 45_000 });
    await thread(mona.page, old.subject).click();
    await expect(conversation(mona.page)).toContainText(old.subject);
    await shot(mona.page, 'laptop-light-left');

    // This is not audited access: no red band.
    await expect(band(mona.page)).toHaveCount(0);

    // The same on a phone, light and dark.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(MONA, { phone: 'android', width: 360, height: 800, theme });
      await openMail(phone.page);
      await pickPhoneBox(phone.page, new RegExp(`^${LEO.name}`));
      await expect(thread(phone.page, old.subject)).toBeVisible({ timeout: 45_000 });
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-left`);
    }
  });
});
