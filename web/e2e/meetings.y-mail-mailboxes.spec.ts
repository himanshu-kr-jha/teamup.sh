import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { MAIL_HOST, ours, provenDomain, turnMailboxesOff } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 2: mailboxes, addresses and mail apps (.scratch/mail/spec.md
// section 2, criteria MB-17 to MB-21). The test ids, labels and words are in
// .scratch/mail/stage-2-test-contract.md.
//
// As stage 1, the server under test talks to the test mail engine and asks
// cmd/fakedns for DNS, whose records this spec sets through its API. Turning
// mailboxes on gives everybody in the test organization one, so afterAll turns
// them off again (allowed while no mailbox holds mail) and removes the domain.

const MIA = { key: 'mia-mailadmin', name: 'Mia Mailadmin', email: 'mia.mailadmin@e2e.test', password: PASSWORD };
const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}.test`;

const ASHA_LOCAL = 'asha';
const RAVI_LOCAL = 'ravi.k';
const MX_SENTENCE = `Point MX for ${DOMAIN} to ${MAIL_HOST}. Until you do, mail keeps going where it goes today.`;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-mailboxes-${name}.png`, fullPage: true });

const domainCard = (page: Page) => page.locator(`[data-testid="mail-domain"][data-domain="${DOMAIN}"]`);
const check = (page: Page, record: string) => domainCard(page).locator(`[data-testid="mail-check"][data-record="${record}"]`);
const mailboxRow = (page: Page, userId: string) => page.locator(`[data-testid="mailbox-row"][data-user-id="${userId}"]`);

/** Organization, Mail, on one of its sub-pages (Mailboxes unless named). */
async function openMail(page: Page, sub: 'mailboxes' | 'domains' = 'mailboxes') {
  await page.goto(`/organization?tab=mail&mail=${sub}`);
  await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toHaveAttribute('aria-selected', 'true');
}

/** Moves to another of Organization, Mail's sub-pages without leaving the page. */
async function toSubPage(page: Page, name: 'Domains' | 'Mailboxes') {
  const tab = page.getByRole('tablist', { name: 'Mail sections' }).getByRole('tab', { name, exact: true });
  await tab.click();
  await expect(tab).toHaveAttribute('aria-selected', 'true');
}

async function openSettingsMail(page: Page) {
  await page.goto('/settings?tab=mail');
  await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByTestId('mail-card')).toBeVisible();
}

test.describe('TeamUp Mail stage 2: mailboxes, addresses and mail apps', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let owner: Api;
  let mia: Api;
  let ashaId: string;
  let raviId: string;

  test.beforeAll(async () => {
    const miaId = await ensureMember(MIA);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    owner = await apiAs('owner');
    // Mia manages mail through a role of her own, and nothing else.
    const { roles } = await owner.get<{ roles: Array<{ id: string; name: string }> }>('/roles');
    let role = roles.find((r) => r.name === 'Mailroom');
    if (!role) role = await owner.post('/roles', { name: 'Mailroom', permissions: ['mail.manage'] });
    await owner.call('post', `/users/${miaId}/roles`, { roleId: role!.id }, [200, 201, 204, 409]);
    mia = await apiAs(MIA);
    await provenDomain(mia, DOMAIN);
  });

  test.afterAll(async () => {
    // Leave the server as other specs expect it: no mailboxes, no domain.
    await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await Promise.all([owner.dispose(), mia.dispose()]);
  });

  test('MB-17: the administrator previews, edits one address, turns on, and sees the people and the live MX row', async ({ as }) => {
    const { page } = await as(MIA);
    await openMail(page, 'domains');
    await expect(check(page, 'mx')).toHaveAttribute('data-state', 'not-yet');
    await toSubPage(page, 'Mailboxes');
    await expect(page.getByRole('tabpanel', { name: 'Mailboxes' })).toBeVisible();
    await expect(page.getByTestId('mailboxes-needs')).toHaveCount(0);

    await page.getByRole('button', { name: 'Turn on mailboxes' }).click();
    const rows = page.getByTestId('mailbox-preview-row');
    await expect(rows.first()).toBeVisible();
    const asha = page.locator(`[data-testid="mailbox-preview-row"][data-user-id="${ashaId}"]`);
    const ravi = page.locator(`[data-testid="mailbox-preview-row"][data-user-id="${raviId}"]`);
    await expect(asha).toContainText(ASHA.name);
    await expect(asha).toContainText(`@${DOMAIN}`);
    const ashaField = asha.getByRole('textbox', { name: `Address for ${ASHA.name}` });
    await expect(ashaField).toHaveValue(/asha/);
    await expect(ravi.getByRole('textbox', { name: `Address for ${RAVI.name}` })).toHaveValue(/ravi/);
    await ashaField.fill(ASHA_LOCAL);
    await shot(page, 'preview');

    const n = await rows.count();
    await page.getByRole('button', { name: `Turn on for ${n} ${n === 1 ? 'person' : 'people'}` }).click();

    await expect(mailboxRow(page, ashaId)).toBeVisible();
    await expect(mailboxRow(page, ashaId)).toContainText(`${ASHA_LOCAL}@${DOMAIN}`);
    await expect(mailboxRow(page, ashaId).getByRole('button', { name: `Edit address for ${ASHA.name}` })).toBeVisible();
    await expect(page.getByTestId('mailbox-row')).toHaveCount(n);
    await expect(page.getByTestId('mailbox-preview-row')).toHaveCount(0);
    await expect(page.getByTestId('mx-sentence')).toHaveText(MX_SENTENCE);
    // The MX row is live: it says what DNS has rather than "Not yet".
    await openMail(page, 'domains');
    await expect
      .poll(
        async () => {
          await page.reload();
          return (await check(page, 'mx').getAttribute('data-state')) ?? '';
        },
        { timeout: 30_000 }
      )
      .not.toBe('not-yet');
    await toSubPage(page, 'Mailboxes');

    // The search finds people by name.
    await page.getByRole('searchbox', { name: 'Search mailboxes' }).fill('Asha Pat');
    await expect(page.getByTestId('mailbox-row')).toHaveCount(1);
    await expect(mailboxRow(page, ashaId)).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search mailboxes' }).fill('');
    await shot(page, 'laptop-light');

    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(MIA, { phone: 'android', width: 375, height: 812, theme });
      await openMail(phone.page);
      await expect(mailboxRow(phone.page, ashaId)).toBeVisible();
      await mailboxRow(phone.page, ashaId).scrollIntoViewIfNeeded();
      await shot(phone.page, `phone-${theme}`);
    }
    const dark = await as(MIA, { theme: 'dark' });
    await openMail(dark.page);
    await expect(mailboxRow(dark.page, ashaId)).toBeVisible();
    await shot(dark.page, 'laptop-dark');
  });

  test('MB-18: a clash while editing shows "... is taken by ..." beside the field', async ({ as }) => {
    const { page } = await as(MIA);
    await openMail(page);
    await mailboxRow(page, raviId).getByRole('button', { name: `Edit address for ${RAVI.name}` }).click();
    const dialog = page.getByRole('dialog', { name: 'Edit address' });
    const field = dialog.getByRole('textbox', { name: `Address for ${RAVI.name}` });
    await field.fill(ASHA_LOCAL);
    await dialog.getByRole('button', { name: 'Save' }).click();
    const taken = `${ASHA_LOCAL}@${DOMAIN} is taken by ${ASHA.name}.`;
    await expect(dialog.getByText(taken)).toBeVisible();
    await expect(field).toHaveAttribute('aria-invalid', 'true');
    // Beside the field: the sentence is what the field is described by.
    await expect(field).toHaveAccessibleDescription(taken);
    await shot(page, 'clash');

    await field.fill(RAVI_LOCAL);
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(mailboxRow(page, raviId)).toContainText(`${RAVI_LOCAL}@${DOMAIN}`);
    await expect(mailboxRow(page, ashaId)).toContainText(`${ASHA_LOCAL}@${DOMAIN}`);
  });

  test('MB-19: a member makes an app password, sees it once with Copy, then only its label; revoking removes it', async ({ as }) => {
    const { page, context } = await as(ASHA);
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await openSettingsMail(page);
    await expect(page.getByTestId('mail-address').first()).toContainText(`${ASHA_LOCAL}@${DOMAIN}`);
    await expect(page.getByTestId('mail-usage')).toContainText('Mail uses ');
    await expect(page.getByTestId('mail-card')).toContainText('993');
    await expect(page.getByTestId('mail-card')).toContainText('465');
    await expect(page.getByTestId('mail-card')).toContainText('587');
    await expect(page.getByTestId('app-password')).toHaveCount(0);

    await page.getByRole('button', { name: 'Make an app password' }).click();
    const dialog = page.getByRole('dialog', { name: 'Make an app password' });
    await dialog.getByRole('textbox', { name: 'Label' }).fill('Phone');
    await dialog.getByRole('button', { name: 'Make', exact: true }).click();
    const shown = dialog.getByTestId('app-password-secret');
    await expect(shown).toBeVisible();
    await expect(dialog).toContainText('You will not see this again.');
    const grouped = (await shown.textContent())!.trim();
    // Grouped in fours for reading, after the prefix.
    expect(grouped).toMatch(/^(app_ )?(\S{4} )*\S{1,4}$/);
    const secret = grouped.replace(/ /g, '');
    await dialog.getByRole('button', { name: 'Copy', exact: true }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(secret);
    await shot(page, 'app-password-once');

    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(dialog).toHaveCount(0);
    const row = page.getByTestId('app-password');
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('Phone');
    await expect(page.getByText(grouped)).toHaveCount(0);
    expect(await page.content()).not.toContain(secret);
    // Never given out again, by any route.
    const asha = await apiAs(ASHA);
    expect(JSON.stringify(await asha.get('/mail/me'))).not.toContain(secret);
    await asha.dispose();

    await page.getByRole('button', { name: 'Revoke Phone' }).click();
    const confirm = page.getByRole('dialog', { name: 'Revoke Phone?' });
    await confirm.getByRole('button', { name: 'Revoke', exact: true }).click();
    await expect(confirm).toHaveCount(0);
    await expect(page.getByTestId('app-password')).toHaveCount(0);
  });

  test('MB-20: Settings, Storage shows Mail in the breakdown', async ({ as }) => {
    const { page } = await as(ASHA);
    await page.goto('/settings?tab=storage');
    const breakdown = page.getByTestId('storage-breakdown');
    await expect(breakdown).toBeVisible();
    const mail = breakdown.locator('div', { has: page.getByRole('term').filter({ hasText: /^Mail$/ }) });
    await expect(mail).toHaveCount(1);
    await expect(mail.getByRole('definition')).toHaveText(/\d/);
    await expect(page.getByRole('tab', { name: 'Mail', exact: true })).toBeVisible();
  });

  test('MB-21: at 375 pixels the people list and Settings, Mail have no horizontal scrolling', async ({ as }) => {
    for (const theme of ['light', 'dark'] as const) {
      const admin = await as(MIA, { phone: 'android', width: 375, height: 812, theme });
      await openMail(admin.page);
      await expect(mailboxRow(admin.page, ashaId)).toBeVisible();
      expect((await layoutProblems(admin.page, { phone: true })).problems).toEqual([]);

      const member = await as(ASHA, { phone: 'android', width: 375, height: 812, theme });
      await openSettingsMail(member.page);
      expect((await layoutProblems(member.page, { phone: true })).problems).toEqual([]);
      await shot(member.page, `settings-phone-${theme}`);

      await member.page.getByRole('button', { name: 'Make an app password' }).click();
      const dialog = member.page.getByRole('dialog', { name: 'Make an app password' });
      await dialog.getByRole('textbox', { name: 'Label' }).fill(`Phone ${theme}`);
      await dialog.getByRole('button', { name: 'Make', exact: true }).click();
      await expect(dialog.getByTestId('app-password-secret')).toBeVisible();
      expect((await layoutProblems(member.page, { phone: true })).problems).toEqual([]);
      await shot(member.page, `app-password-phone-${theme}`);
      await dialog.getByRole('button', { name: 'Done' }).click();
      await member.page.getByRole('button', { name: `Revoke Phone ${theme}` }).click();
      await member.page.getByRole('dialog', { name: `Revoke Phone ${theme}?` }).getByRole('button', { name: 'Revoke', exact: true }).click();
      await expect(member.page.getByTestId('app-password')).toHaveCount(0);
    }
  });
});
