import { createECDH, randomBytes } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Locator, Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { MAIL_ADMIN, clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 5: shared inboxes, aliases and team addresses
// (.scratch/mail/spec.md section 5, criteria MS-12 to MS-14). The test ids,
// labels and words are in .scratch/mail/stage-5-test-contract.md; where that file
// is silent the choices made here are listed in the stage's report so that the
// screens match them.
//
// Set up as the stage 4 spec: the server under test talks to the test mail
// engine, cmd/fakedns answers for DNS, mail from "outside" is delivered over SMTP,
// and mail leaving for an outside domain is relayed by the engine to Mailpit.
// Mail notifications are push only (never in the bell), so MS-13 reads them where
// a phone's push service would: a small server that writes down what arrives.
//
// Stalwart refuses more than 25 messages an hour from one sender domain to one
// recipient; this file delivers one message to orders@ for MS-12, two for MS-13,
// and one or two to each of the team address and the alias, all from outside.test.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-shared.test`;
const SENDER = 'Priya Outside';
const SENDER_ADDRESS = 'priya@outside.test';
const ORDERS = `orders@${DOMAIN}`;
const SALES = `sales@${DOMAIN}`;
const HELP = `help@${DOMAIN}`;
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
const TEAM = `Orders desk ${Date.now().toString(36)}`;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-shared-${name}.png`, fullPage: false });

let serial = 0;
/** A subject and a body word found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { subject: `${label} ${tag}`, word: `quokka${tag}` };
}

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');
const folders = (page: Page) => page.getByRole('navigation', { name: 'Mail folders' });
const folder = (page: Page, name: string) => folders(page).getByRole('link', { name: new RegExp(`^${name}\\b`) });
const messageFrame = (page: Page, from: string) => page.frameLocator(`iframe[title="Message from ${from}"]`);
const recipient = (page: Page, address: string) => page.locator(`[data-testid="recipient"][data-address="${address}"]`);
const messageBox = (page: Page) => page.getByRole('textbox', { name: 'Message', exact: true });
const sentToast = (page: Page) => page.getByText('Sent.', { exact: true });
const notifySwitch = (page: Page) => page.getByRole('switch', { name: 'Notify me about new mail here', exact: true });
const handledLine = (page: Page) => conversation(page).getByTestId('handled-line');
const handledText = (name: string) => new RegExp(`^Replied by ${name}, \\d{2}:\\d{2}$`);

// Organization, Mail: three cards, each a list with Add. A card is a region named
// by its heading; a row is a list item that holds the address.
type CardName = 'Shared inboxes' | 'Aliases' | 'Team addresses';
const card = (page: Page, name: CardName) => page.getByRole('region', { name, exact: true });
const rowOf = (page: Page, name: CardName, address: string) => card(page, name).getByRole('listitem').filter({ hasText: address });

async function openOrganizationMail(page: Page) {
  await page.goto('/organization?tab=mail&mail=shared');
  await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(card(page, 'Shared inboxes')).toBeVisible();
}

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

/** Picks a person or a team in Drive's people-and-teams picker: "Add people or teams", or "Add people" where only people fit. */
async function pick(page: Page, dialog: Locator, name: string, label = 'Add people or teams') {
  const picker = dialog.getByRole('combobox', { name: label, exact: true });
  await picker.fill(name);
  await page.getByRole('option', { name: new RegExp(`^${name}`) }).click();
}

/** Chooses an address in compose's From, by the address its option shows. */
async function chooseFrom(page: Page, address: string) {
  const from = page.getByRole('combobox', { name: 'From', exact: true });
  const option = from.locator('option', { hasText: address });
  await expect(option).toHaveCount(1);
  await from.selectOption((await option.getAttribute('value'))!);
  await expect(from.locator('option:checked')).toContainText(address);
}

/** The messages Mailpit caught for a subject. */
async function relayed(subject: string) {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`subject:"${subject}"`)}`);
  if (!res.ok) throw new Error(`Mailpit answered ${res.status}`);
  return ((await res.json()) as { messages: Array<{ ID: string; From: { Address: string }; To: Array<{ Address: string }> }> }).messages;
}

/** A phone's push service, as far as TeamUp can tell: it writes down what arrives (as meetings.y-push.spec.ts). */
async function pushService() {
  const arrived: number[] = [];
  const server: Server = createServer((req, res) => {
    req.resume();
    req.on('end', () => {
      arrived.push(Date.now());
      res.writeHead(201).end();
    });
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const { port } = server.address() as AddressInfo;
  return { endpoint: `http://127.0.0.1:${port}/phone`, arrived, close: () => new Promise((done) => server.close(done)) };
}

/** The keys a browser makes when it subscribes, so the server can encrypt for it. */
function browserKeys() {
  const ecdh = createECDH('prime256v1');
  ecdh.generateKeys();
  return { p256dh: ecdh.getPublicKey().toString('base64url'), auth: randomBytes(16).toString('base64url') };
}

/** Every object with an id in an admin answer, however the list is named. */
function rowsOf(answer: unknown): Array<{ id: string; address?: string }> {
  const out: Array<{ id: string; address?: string }> = [];
  const walk = (v: unknown) => {
    if (Array.isArray(v)) v.forEach(walk);
    else if (v && typeof v === 'object') {
      if (typeof (v as { id?: unknown }).id === 'string') out.push(v as { id: string; address?: string });
      else Object.values(v).forEach(walk);
    }
  };
  walk(answer);
  return out;
}

test.describe('TeamUp Mail stage 5: shared inboxes, aliases and team addresses', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let owner: Api;
  let ashaId: string;
  let raviId: string;
  let teamId = '';
  let mailboxesOn = false;
  let ashaAddress = '';

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    owner = await apiAs('owner');
    // The orders team: Asha and Ravi.
    const team = await owner.post('/teams', { name: TEAM, description: '' });
    teamId = team.id;
    for (const id of [ashaId, raviId]) await owner.post(`/teams/${teamId}/members`, { userId: id });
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
    // Leave the server as other specs expect it: nothing made here, no mail, no mailboxes, no domain, no team.
    for (const path of ['/mail/admin/team-addresses', '/mail/admin/aliases', '/mail/admin/shared']) {
      const rows = await mia.get(path).then(rowsOf, () => []);
      for (const r of rows) if (r.address?.endsWith(`@${DOMAIN}`)) await mia.del(`${path}/${r.id}`).catch(() => undefined);
    }
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    if (teamId) await owner.del(`/teams/${teamId}`).catch(() => undefined);
    await mia.dispose();
    await owner.dispose();
  });

  // Every test starts from empty mailboxes (drafts included).
  test.beforeEach(async () => {
    await clearMail([ashaId, raviId]);
  });

  test('MS-12: the administrator makes orders@ and grants a team "Read and reply"; a member sees Orders under Shared, replies as orders@, and the conversation shows "Replied by"', async ({ as }) => {
    const first = unique('Order 4411');
    const answer = unique('Order answer');

    // The administrator makes the shared inbox and gives the team access, from Organization, Mail.
    const admin = await as(MAIL_ADMIN);
    await openOrganizationMail(admin.page);
    await expect(card(admin.page, 'Aliases')).toBeVisible();
    await expect(card(admin.page, 'Team addresses')).toBeVisible();
    await card(admin.page, 'Shared inboxes').getByRole('button', { name: 'Add', exact: true }).click();
    const add = admin.page.getByRole('dialog', { name: 'Add a shared inbox' });
    await expect(add).toBeVisible();
    await add.getByRole('textbox', { name: 'Name', exact: true }).fill('Orders');
    await add.getByRole('textbox', { name: 'Address', exact: true }).fill('orders');
    await add.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(add).toHaveCount(0);
    await expect(rowOf(admin.page, 'Shared inboxes', ORDERS)).toBeVisible();

    await rowOf(admin.page, 'Shared inboxes', ORDERS).getByRole('button', { name: 'Who can use Orders', exact: true }).click();
    const grants = admin.page.getByRole('dialog', { name: 'Who can use Orders' });
    await expect(grants).toBeVisible();
    await pick(admin.page, grants, TEAM);
    const role = grants.getByRole('combobox', { name: `Role for ${TEAM}` });
    await expect(role.locator('option')).toHaveText(['Read', 'Read and reply']);
    await role.selectOption({ label: 'Read and reply' });
    await shot(admin.page, 'laptop-light-grants');
    await grants.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(grants).toHaveCount(0);

    // Mail to orders@ lands in the shared inbox once the engine has made it.
    await deliver({ to: ORDERS, subject: first.subject, text: `Where is order 4411, ${first.word}?\r\nThanks.` });

    // A phone: Orders is in the box picker at the top, and the message is in it. Light and dark.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(RAVI, { phone: 'android', width: 360, height: 800, theme });
      await openMail(phone.page);
      await pickPhoneBox(phone.page, /^Orders\b/);
      await expect(thread(phone.page, first.subject)).toBeVisible({ timeout: 45_000 });
      await shot(phone.page, `phone-${theme}-shared-list`);
      await thread(phone.page, first.subject).click();
      await expect(conversation(phone.page)).toContainText(first.subject);
      await expect(phone.page.getByRole('button', { name: 'Mark handled', exact: true })).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-shared-conversation`);
    }

    // A member on a laptop sees Orders under "Shared with you" in the folder column.
    const { page } = await as(ASHA);
    await openMail(page);
    await expect(folders(page).getByRole('heading', { name: 'Shared with you', exact: true })).toBeVisible({ timeout: 45_000 });
    await expect(folder(page, 'Orders')).toBeVisible();
    await folder(page, 'Orders').click();
    await expect(thread(page, first.subject)).toBeVisible({ timeout: 45_000 });
    await thread(page, first.subject).click();
    await expect(conversation(page)).toContainText(first.subject);
    await expect(handledLine(page)).toHaveCount(0);
    await expect(messageFrame(page, SENDER).getByText(`Where is order 4411, ${first.word}?`)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Mark handled', exact: true })).toBeVisible();
    await shot(page, 'laptop-light-shared-conversation');

    // The reply is sent as orders@: compose's From lists it, and it is chosen.
    await page.getByRole('button', { name: 'Reply', exact: true }).click();
    const panel = page.getByRole('dialog', { name: 'Reply' });
    await expect(panel).toBeVisible();
    await expect(recipient(page, SENDER_ADDRESS)).toBeVisible();
    await chooseFrom(page, ORDERS);
    // A reply stays in the inbox of the message it answers (its Drafts and Sent), so the member's own
    // address is not offered here; a new message offers both.
    await expect(page.getByRole('combobox', { name: 'From', exact: true }).locator('option', { hasText: ashaAddress })).toHaveCount(0);
    const body = messageBox(page);
    await body.click();
    await body.press('Control+Home');
    await page.keyboard.type(`It ships today, ${answer.word}. `);
    await expect(page.getByTestId('draft-saved')).toHaveText(/Saved/, { timeout: 20_000 });
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(sentToast(page)).toBeVisible();

    // The conversation says who replied and when: "Replied by Asha Patel, 14:05".
    await expect(handledLine(page)).toHaveText(handledText(ASHA.name), { timeout: 30_000 });
    await shot(page, 'laptop-light-shared-replied');

    // Everybody with access sees it: Ravi, on a laptop, in the dark.
    const ravi = await as(RAVI, { theme: 'dark' });
    await openMail(ravi.page);
    await folder(ravi.page, 'Orders').click();
    await expect(thread(ravi.page, first.subject)).toBeVisible({ timeout: 45_000 });
    await thread(ravi.page, first.subject).click();
    await expect(handledLine(ravi.page)).toHaveText(handledText(ASHA.name), { timeout: 30_000 });
    await shot(ravi.page, 'laptop-dark-shared-replied');

    // The reply left for the outside address from orders@, not from Asha's own address.
    let caught: Awaited<ReturnType<typeof relayed>> = [];
    await expect
      .poll(async () => (caught = await relayed(`Re: ${first.subject}`)).length, { message: 'Mailpit caught the reply', timeout: 45_000 })
      .toBeGreaterThan(0);
    expect(caught[0].From.Address).toBe(ORDERS);
    expect(caught[0].To.map((t) => t.Address)).toEqual([SENDER_ADDRESS]);

    // A new message written while looking at Orders goes from orders@: it saves and sends there.
    const fresh = unique('From the orders desk');
    const customer = `customer-${Date.now().toString(36)}@outside.test`;
    await page.getByRole('button', { name: 'New email', exact: true }).click();
    const newPanel = page.getByRole('dialog', { name: 'New message' });
    await expect(newPanel).toBeVisible();
    await expect(page.getByRole('combobox', { name: 'From', exact: true }).locator('option:checked')).toContainText(ORDERS);
    const to = page.getByRole('combobox', { name: 'To', exact: true });
    await to.fill(customer);
    await to.press('Enter');
    await expect(recipient(page, customer)).toBeVisible();
    await page.getByRole('textbox', { name: 'Subject', exact: true }).fill(fresh.subject);
    await messageBox(page).click();
    await page.keyboard.type(`Your order is on its way, ${fresh.word}.`);
    await expect(page.getByTestId('draft-saved')).toHaveText(/Saved/, { timeout: 20_000 });
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(sentToast(page)).toBeVisible();
    let fromOrders: Awaited<ReturnType<typeof relayed>> = [];
    await expect
      .poll(async () => (fromOrders = await relayed(fresh.subject)).length, { message: 'Mailpit caught the new message', timeout: 45_000 })
      .toBeGreaterThan(0);
    expect(fromOrders[0].From.Address).toBe(ORDERS);

    // With only "Read", Orders says so, and a new message started there goes from the person's own address.
    await mia.put(`/mail/admin/shared/${(rowsOf(await mia.get('/mail/admin/shared')).find((r) => r.address === ORDERS))!.id}/grants`, [{ teamId, role: 'read' }]);
    const reader = await as(RAVI);
    await openMail(reader.page);
    await folder(reader.page, 'Orders').click();
    await expect(reader.page.getByText('Read only', { exact: true })).toBeVisible();
    await reader.page.getByRole('button', { name: 'New email', exact: true }).click();
    await expect(reader.page.getByRole('dialog', { name: 'New message' })).toBeVisible();
    await expect(reader.page.getByRole('combobox', { name: 'From', exact: true }).locator('option', { hasText: ORDERS })).toHaveCount(0);
    await shot(reader.page, 'laptop-light-read-only');
    await mia.put(`/mail/admin/shared/${(rowsOf(await mia.get('/mail/admin/shared')).find((r) => r.address === ORDERS))!.id}/grants`, [{ teamId, role: 'reply' }]);
  });

  test('MS-13: "Notify me about new mail here" switches on, and a new message notifies', async ({ as }) => {
    const before = unique('Quiet order');
    const after = unique('Loud order');
    const push = await pushService();
    const ravi = await apiAs(RAVI);
    try {
      // Mail from outside notifies at level "all"; the default, "inside", would not (the sender is outside).
      await ravi.call('put', '/mail/prefs', { level: 'all' });
      await ravi.post('/notifications/subscribe', { endpoint: push.endpoint, ...browserKeys(), deviceName: 'Android phone' });

      const { page } = await as(RAVI);
      await openMail(page);
      await folder(page, 'Orders').click();
      await expect(notifySwitch(page)).toBeVisible();
      await expect(notifySwitch(page)).toHaveAttribute('aria-checked', 'false');

      // Nobody is notified until somebody watches: the message arrives and nothing is pushed.
      await deliver({ to: ORDERS, subject: before.subject, text: `Nobody watches, ${before.word}.` });
      await expect(thread(page, before.subject)).toBeVisible({ timeout: 45_000 });
      await page.waitForTimeout(4_000);
      expect(push.arrived).toHaveLength(0);

      // Switching on keeps, and shows, the choice.
      await notifySwitch(page).click();
      await expect(notifySwitch(page)).toHaveAttribute('aria-checked', 'true');
      await page.reload();
      await expect(folders(page)).toBeVisible();
      await folder(page, 'Orders').click();
      await expect(notifySwitch(page)).toHaveAttribute('aria-checked', 'true');
      await shot(page, 'laptop-light-notify-on');

      // Now a new message notifies Ravi.
      await deliver({ to: ORDERS, subject: after.subject, text: `Somebody watches, ${after.word}.` });
      await expect(thread(page, after.subject)).toBeVisible({ timeout: 45_000 });
      await expect.poll(() => push.arrived.length, { message: 'the watcher was never notified', timeout: 20_000 }).toBeGreaterThan(0);

      // Mail is never in the bell.
      expect(JSON.stringify(await ravi.get('/notifications'))).not.toContain(after.subject);

      // Switching off puts it back.
      await notifySwitch(page).click();
      await expect(notifySwitch(page)).toHaveAttribute('aria-checked', 'false');
    } finally {
      await ravi.call('put', '/mail/prefs', { level: 'inside' }).catch(() => undefined);
      await ravi.dispose();
      await push.close();
    }
  });

  test('MS-14: a team address and an alias are made and edited from Organization, Mail', async ({ as }) => {
    const toTeam = unique('Team address');
    const toAlias = unique('Alias');
    const toAliasAgain = unique('Alias again');
    const admin = await as(MAIL_ADMIN);
    await openOrganizationMail(admin.page);

    // A team address for the orders team.
    await card(admin.page, 'Team addresses').getByRole('button', { name: 'Add', exact: true }).click();
    const teamDialog = admin.page.getByRole('dialog', { name: 'Add a team address' });
    await expect(teamDialog).toBeVisible();
    await teamDialog.getByRole('textbox', { name: 'Address', exact: true }).fill('sales');
    await teamDialog.getByRole('combobox', { name: 'Team', exact: true }).selectOption({ label: TEAM });
    await shot(admin.page, 'laptop-light-team-address-dialog');
    await teamDialog.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(teamDialog).toHaveCount(0);
    const teamRow = rowOf(admin.page, 'Team addresses', SALES);
    await expect(teamRow).toBeVisible();
    await expect(teamRow).toContainText(TEAM);

    // An alias to two people.
    await card(admin.page, 'Aliases').getByRole('button', { name: 'Add', exact: true }).click();
    const aliasDialog = admin.page.getByRole('dialog', { name: 'Add an alias' });
    await expect(aliasDialog).toBeVisible();
    await aliasDialog.getByRole('textbox', { name: 'Address', exact: true }).fill('help');
    await pick(admin.page, aliasDialog, ASHA.name, 'Add people');
    await pick(admin.page, aliasDialog, RAVI.name, 'Add people');
    await aliasDialog.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(aliasDialog).toHaveCount(0);
    const aliasRow = rowOf(admin.page, 'Aliases', HELP);
    await expect(aliasRow).toBeVisible();
    await expect(aliasRow).toContainText(ASHA.name);
    await expect(aliasRow).toContainText(RAVI.name);
    await shot(admin.page, 'laptop-light-cards');

    // Each delivers to the people in it: the team address to the team's members, the alias to both.
    await deliver({ to: SALES, subject: toTeam.subject, text: `For the team, ${toTeam.word}.` });
    await deliver({ to: HELP, subject: toAlias.subject, text: `For the alias, ${toAlias.word}.` });
    for (const who of [ASHA, RAVI]) {
      const member = await as(who);
      await openMail(member.page);
      await expect(thread(member.page, toTeam.subject)).toBeVisible({ timeout: 60_000 });
      await expect(thread(member.page, toAlias.subject)).toBeVisible({ timeout: 60_000 });
      await thread(member.page, toTeam.subject).click();
      await expect(conversation(member.page)).toContainText(SALES);
    }

    // Edit the alias: Ravi comes off it, and the card says so.
    await aliasRow.getByRole('button', { name: `Edit ${HELP}`, exact: true }).click();
    const edit = admin.page.getByRole('dialog', { name: `Edit ${HELP}` });
    await expect(edit).toBeVisible();
    await edit.getByRole('button', { name: `Remove ${RAVI.name}`, exact: true }).click();
    await shot(admin.page, 'laptop-light-alias-edit');
    await edit.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(edit).toHaveCount(0);
    await expect(aliasRow).toContainText(ASHA.name);
    await expect(aliasRow).not.toContainText(RAVI.name);
    await admin.page.reload();
    await expect(rowOf(admin.page, 'Aliases', HELP)).not.toContainText(RAVI.name);

    // The next message to the alias reaches Asha and not Ravi (Asha's copy arriving is the proof that it was delivered).
    await deliver({ to: HELP, subject: toAliasAgain.subject, text: `Only Asha, ${toAliasAgain.word}.` });
    const asha = await as(ASHA);
    await openMail(asha.page);
    await expect(thread(asha.page, toAliasAgain.subject)).toBeVisible({ timeout: 60_000 });
    const ravi = await as(RAVI);
    await openMail(ravi.page);
    await expect(thread(ravi.page, toAlias.subject)).toBeVisible();
    await expect(thread(ravi.page, toAliasAgain.subject)).toHaveCount(0);

    // Phone and dark: the three cards fit a 360px screen.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(MAIL_ADMIN, { phone: 'android', width: 360, height: 800, theme });
      await openOrganizationMail(phone.page);
      await expect(rowOf(phone.page, 'Aliases', HELP)).toBeVisible();
      await expect(rowOf(phone.page, 'Team addresses', SALES)).toBeVisible();
      await expect(rowOf(phone.page, 'Shared inboxes', ORDERS)).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-cards`);
    }
  });
});
