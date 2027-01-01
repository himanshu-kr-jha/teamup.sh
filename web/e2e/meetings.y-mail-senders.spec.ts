import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { BASE_URL } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { MAIL_ADMIN, clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, submitAs, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail: sender pictures and BIMI (.scratch/mail/spec.md, "Sender pictures
// and BIMI", criteria SP-7, SP-8 and BI-10 to BI-12).
//
// A message from a colleague shows their TeamUp picture in the list and in the
// conversation; a message from outside keeps its initials. The administrator
// uploads a BIMI logo for the primary domain, is refused a file the profile does
// not allow in words, and is shown the record to publish and its check; the logo
// is then served to anybody at its public address.
//
// As the other mail specs, the server under test talks to the test mail engine and
// asks cmd/fakedns for DNS. A colleague's message is sent through the engine as
// their account (submitAs), which is the only way the test engine can vouch for a
// sender; mail from outside is delivered over SMTP.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-senders.test`;
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));

const LOGO = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 100 100">
  <title>Example E2E</title>
  <rect width="100" height="100" fill="#4f46e5"/>
  <circle cx="50" cy="50" r="28" fill="#ffffff"/>
</svg>
`;
// The same logo as an editor exports it by default: x and y on the root.
const ILLUSTRATOR = LOGO.replace('viewBox="0 0 100 100"', 'viewBox="0 0 100 100" x="0px" y="0px"');

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-senders-${name}.png`, fullPage: false });

let serial = 0;
const unique = (label: string) => `${label} ${Date.now().toString(36)}${(serial++).toString(36)}`;

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');
const avatarIn = (scope: ReturnType<Page['locator']>) => scope.getByTestId('mail-sender-avatar').first();
const bimiCard = (page: Page) => page.getByTestId('mail-bimi');

async function openInbox(page: Page) {
  await page.goto('/mail');
  // The folder column on a laptop; on a phone the folders wait under the title, and the list is the page.
  await expect(page.getByTestId('mail-page').getByRole('list', { name: 'Conversations' }).or(page.getByTestId('mail-empty'))).toBeVisible();
}

test.describe('TeamUp Mail: sender pictures and BIMI', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let ashaAddress = '';
  let raviAddress = '';
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId, raviId]);
    for (const [who, set] of [
      [ASHA, (a: string) => (ashaAddress = a)],
      [RAVI, (a: string) => (raviAddress = a)],
    ] as const) {
      const api = await apiAs(who);
      try {
        await expect.poll(async () => (await api.get<{ on: boolean }>('/mail/me')).on).toBe(true);
        const me = await api.get<{ addresses: Array<{ address: string }> }>('/mail/me');
        set(me.addresses[0].address);
      } finally {
        await api.dispose();
      }
    }
    // Asha has a picture of her own, as Settings stores it.
    const asha = await apiAs(ASHA);
    try {
      await asha.put(`/users/${ashaId}/avatar`, { image: `data:image/png;base64,${PICTURE.toString('base64')}` });
    } finally {
      await asha.dispose();
    }
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Straight in the database: followWorkAddresses' own afterAll has already
    // stopped the sign-in helpers following the work address by now.
    sql(`UPDATE users SET avatar_url = NULL WHERE id = '${ashaId}'; DELETE FROM user_avatars WHERE user_id = '${ashaId}'`);
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then(async (d) => {
        await mia.del(`/mail/admin/domains/${d.id}/bimi`).catch(() => undefined);
        await mia.del(`/mail/admin/domains/${d.id}`);
      })
      .catch(() => undefined);
    await mia.dispose();
  });

  test.beforeEach(async () => {
    await clearMail([ashaId, raviId]);
  });

  test('SP-7 and SP-8: a colleague shows with their picture in the list and the conversation, mail from outside with initials, on laptop, phone and dark', async ({ as }) => {
    const fromAsha = unique('Budget from Asha');
    const fromOutside = unique('Offer from outside');
    await submitAs(ashaId, { from: { name: 'Asha Patel', address: ashaAddress }, to: raviAddress, subject: fromAsha, text: 'The budget is attached.' });
    await deliver({ to: raviAddress, subject: fromOutside, text: 'A special offer.' });

    const laptop = await as(RAVI);
    await openInbox(laptop.page);
    const asha = thread(laptop.page, fromAsha);
    await expect(asha).toBeVisible({ timeout: 30_000 });
    await expect(thread(laptop.page, fromOutside)).toBeVisible({ timeout: 30_000 });

    const ashaAvatar = avatarIn(asha);
    await expect(ashaAvatar).toHaveAttribute('data-look', 'picture');
    await expect(ashaAvatar.locator('img')).toHaveAttribute('src', new RegExp(`/api/users/${ashaId}/avatar`));
    await expect.poll(() => ashaAvatar.locator('img').evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0)).toBe(true);
    const outsideAvatar = avatarIn(thread(laptop.page, fromOutside));
    await expect(outsideAvatar).toHaveAttribute('data-look', 'initials');
    await expect(outsideAvatar.locator('img')).toHaveCount(0);
    await expect(outsideAvatar).toHaveText('PO');
    await shot(laptop.page, 'list-laptop-light');

    // The avatar sits in line with the row's first line and never squeezes the words.
    const box = await ashaAvatar.boundingBox();
    expect(box?.width).toBe(box?.height);
    expect(box?.width).toBeGreaterThanOrEqual(32);

    await asha.click();
    await expect(conversation(laptop.page)).toContainText(fromAsha);
    const inConversation = avatarIn(conversation(laptop.page));
    await expect(inConversation).toHaveAttribute('data-look', 'picture');
    await expect(inConversation.locator('img')).toHaveAttribute('src', new RegExp(`/api/users/${ashaId}/avatar`));
    await shot(laptop.page, 'conversation-laptop-light');

    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(RAVI, { phone: 'android', width: 360, height: 800, theme });
      await openInbox(phone.page);
      await expect(avatarIn(thread(phone.page, fromAsha))).toHaveAttribute('data-look', 'picture');
      await expect(avatarIn(thread(phone.page, fromOutside))).toHaveAttribute('data-look', 'initials');
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `list-phone-${theme}`);
      await thread(phone.page, fromAsha).click();
      await expect(avatarIn(conversation(phone.page))).toHaveAttribute('data-look', 'picture');
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `conversation-phone-${theme}`);
    }
    const dark = await as(RAVI, { theme: 'dark' });
    await openInbox(dark.page);
    await expect(avatarIn(thread(dark.page, fromAsha))).toHaveAttribute('data-look', 'picture');
    await shot(dark.page, 'list-laptop-dark');
  });

  test('BI-10 to BI-12: the administrator uploads a BIMI logo, is refused a bad one in words, and is shown the record; the logo is public', async ({ as }) => {
    const d = await ours(mia, DOMAIN);
    const page = (await as(MAIL_ADMIN)).page;
    await page.goto('/organization?tab=mail&mail=sending');
    const whole = bimiCard(page);
    await expect(whole).toBeVisible();
    await expect(whole.getByRole('heading', { name: 'Brand logo in inboxes (BIMI)' })).toBeVisible();
    await expect(whole).toContainText('Yahoo, AOL and Fastmail');
    await expect(whole).toContainText('VMC');
    await expect(whole).toContainText('48 hours');
    // Every proved domain has its own part of the card; this spec's is the one it works in.
    const card = whole.locator(`[data-testid="mail-bimi-domain"][data-domain="${DOMAIN}"]`);
    await shot(page, 'bimi-empty-laptop-light');

    // BI-11: a file the profile does not allow is refused with what is wrong.
    await card.getByLabel('Choose an SVG logo').setInputFiles({ name: 'logo.svg', mimeType: 'image/svg+xml', buffer: Buffer.from(ILLUSTRATOR) });
    await expect(card.getByRole('alert')).toContainText('x');
    await expect(card.getByRole('alert')).toContainText('<svg>');
    await shot(page, 'bimi-refused-laptop-light');

    // BI-10: a good one is taken and previewed, and the record to publish is shown.
    await card.getByLabel('Choose an SVG logo').setInputFiles({ name: 'logo.svg', mimeType: 'image/svg+xml', buffer: Buffer.from(LOGO) });
    await expect(card.getByRole('img', { name: `BIMI logo for ${DOMAIN}` })).toBeVisible();
    await expect(card.getByRole('alert')).toHaveCount(0);
    const record = card.getByTestId('dns-value').filter({ hasText: 'v=BIMI1;' });
    await expect(record).toContainText(`l=${BASE_URL}/bimi/${DOMAIN}.svg; a=`);
    await expect(card.getByTestId('dns-name').filter({ hasText: `default._bimi.${DOMAIN}` })).toBeVisible();
    await expect(card.locator('[data-testid="mail-check"][data-record="bimi"]')).toBeVisible();

    // A certificate bought elsewhere goes into the record's a= tag.
    await card.getByLabel('Certificate address (VMC or CMC, optional)').fill('https://certs.example.net/e2e.pem');
    await card.getByRole('button', { name: 'Save certificate address' }).click();
    await expect(record).toContainText('a=https://certs.example.net/e2e.pem');
    await shot(page, 'bimi-laptop-light');

    // BI-12: the logo is public, with no session, as SVG.
    const res = await fetch(`${BASE_URL}/bimi/${DOMAIN}.svg`);
    expect(res.status).toBe(200);
    expect(res.headers.get('content-type')).toBe('image/svg+xml');
    expect(await res.text()).toBe(LOGO);
    expect((await mia.get<{ domains: Array<{ id: string; bimi: { recordValue: string } | null }> }>('/mail/admin/domains')).domains.find((x) => x.id === d.id)?.bimi?.recordValue).toContain('v=BIMI1;');

    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(MAIL_ADMIN, { phone: 'android', width: 360, height: 800, theme });
      await phone.page.goto('/organization?tab=mail&mail=sending');
      const phoneCard = bimiCard(phone.page);
      await phoneCard.scrollIntoViewIfNeeded();
      await expect(phoneCard.getByRole('img', { name: `BIMI logo for ${DOMAIN}` })).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await phoneCard.screenshot({ path: `test-results/mail-senders-bimi-phone-${theme}.png` });
    }
    const dark = await as(MAIL_ADMIN, { theme: 'dark' });
    await dark.page.goto('/organization?tab=mail&mail=sending');
    await bimiCard(dark.page).scrollIntoViewIfNeeded();
    await bimiCard(dark.page).screenshot({ path: 'test-results/mail-senders-bimi-laptop-dark.png' });

    // Removed: the address answers 404 again.
    await card.getByRole('button', { name: 'Remove logo' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click();
    // Gone from the card once the server has removed it.
    await expect(card.getByRole('img', { name: `BIMI logo for ${DOMAIN}` })).toHaveCount(0);
    await expect(card.getByRole('button', { name: 'Upload logo' })).toBeVisible();
    expect((await fetch(`${BASE_URL}/bimi/${DOMAIN}.svg`)).status).toBe(404);
  });
});
