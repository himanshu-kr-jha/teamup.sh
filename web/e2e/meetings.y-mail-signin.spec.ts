import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { ours, provenDomain, turnMailboxesOff } from './support/mail';
import { apiAs, ensureMember, sql } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 9: signing in with the work address (.scratch/mail/spec.md
// section 9, criteria MI-13 to MI-15). The test ids, labels and words are in
// .scratch/mail/stage-9-test-contract.md.
//
// Turning mailboxes on moves everybody in the test organization to their work
// address, so afterAll turns them off again (allowed while no mailbox holds
// mail), which moves everybody back, and removes the domain.

const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
const SMTP_PORT = Number(process.env.E2E_MAILPIT_SMTP_PORT ?? 55480);
const STAMP = Date.now().toString(36);
const DOMAIN = `e2e-signin-${STAMP}.test`;
const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RHEA = { key: 'rhea-recovery', name: 'Rhea Recovery', email: `rhea.recovery-${STAMP}@e2e.test`, password: PASSWORD };
const NEW_NAME = 'Nina Signin';
const NEW_PERSONAL = `nina.signin-${STAMP}@personal.test`;
const NEW_WORK = `nina@${DOMAIN}`;

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-signin-${name}.png`, fullPage: true });

/** The newest message Mailpit holds for an address, as text. */
async function newestTo(address: string): Promise<{ subject: string; text: string } | null> {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${address}"`)}`);
  const list = (await res.json()).messages ?? [];
  if (!list.length) return null;
  const msg = await (await fetch(`${MAILPIT}/api/v1/message/${list[0].ID}`)).json();
  return { subject: msg.Subject ?? '', text: msg.Text ?? '' };
}

test.describe('TeamUp Mail stage 9: signing in with the work address', () => {
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let owner: Api;
  let ashaWork = '';
  let rheaWork = '';

  test.beforeAll(async () => {
    const ashaId = await ensureMember(ASHA);
    const rheaId = await ensureMember(RHEA);
    owner = await apiAs('owner');
    // TeamUp's own messages (welcomes, notices, recovery links) go out
    // through the setup wizard's mail server, Mailpit here, as
    // meetings.y-mail.spec.ts sets it up; afterAll takes it away again.
    await owner.put('/org/mail', { host: '127.0.0.1', port: SMTP_PORT, user: '', password: '', from: 'TeamUp <teamup@e2e.test>' });
    await provenDomain(owner, DOMAIN);
    await owner.post('/mail/admin/mailboxes/turn-on', { overrides: [] });
    const { mailboxes } = await owner.get<{ mailboxes: Array<{ userId: string; address: string }> }>('/mail/admin/mailboxes');
    ashaWork = mailboxes.find((p) => p.userId === ashaId)?.address ?? '';
    rheaWork = mailboxes.find((p) => p.userId === rheaId)?.address ?? '';
    expect(ashaWork).toContain(`@${DOMAIN}`);
    expect(rheaWork).toContain(`@${DOMAIN}`);
  });

  test.afterAll(async () => {
    await turnMailboxesOff(owner);
    // Later specs add members too, and must find no mail server set up, as before.
    sql(`DELETE FROM org_configs WHERE key = 'smtp'`);
    await ours(owner, DOMAIN)
      .then((d) => owner.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await owner.dispose();
  });

  test('MI-13: Add member asks for the personal email and proposes the work address', async ({ as }) => {
    const { page } = await as('owner');
    await page.goto('/organization?tab=members');
    await page.getByRole('button', { name: 'Add member' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'Add member' });
    await dialog.getByLabel('Name').fill(NEW_NAME);
    const work = dialog.getByRole('textbox', { name: 'Work address' });
    await expect(work).toHaveValue('nina.signin');
    await expect(dialog.getByTestId('work-address-domain')).toHaveText(`@${DOMAIN}`);
    await expect(dialog.getByText('They sign in with this. Their welcome goes to their personal email.')).toBeVisible();
    await work.fill('nina');
    await dialog.getByLabel('Personal email').fill(NEW_PERSONAL);
    await shot(page, 'add-member');
    await dialog.getByRole('button', { name: 'Add member' }).click();

    const added = page.getByRole('dialog', { name: 'Member added' });
    await expect(added).toContainText(`They sign in with ${NEW_WORK}.`);
    await added.getByRole('button', { name: 'Done' }).click();

    const row = page.getByRole('listitem').filter({ hasText: NEW_NAME });
    await expect(row.getByTestId('member-work-address')).toHaveText(NEW_WORK);

    // The welcome went to the personal email, with the work address and a link.
    await expect.poll(async () => (await newestTo(NEW_PERSONAL))?.subject ?? '', { timeout: 30_000 }).toMatch(/account on TeamUp$/);
    const welcome = await newestTo(NEW_PERSONAL);
    expect(welcome?.text).toContain(`Sign in to TeamUp with ${NEW_WORK}`);
    expect(welcome?.text).toContain('/reset-password#token=');
    expect(await newestTo(NEW_WORK)).toBeNull();
  });

  test('MI-14: the personal email is told the work address, which then signs in', async ({ as }) => {
    for (const look of [
      { name: 'laptop-light', options: {} },
      { name: 'phone-light', options: { phone: 'android' as const, width: 375, height: 812 } },
      { name: 'phone-dark', options: { phone: 'android' as const, width: 375, height: 812, theme: 'dark' as const } },
      { name: 'laptop-dark', options: { theme: 'dark' as const } },
    ]) {
      const session = await as(ASHA, { ...look.options, signedOut: true });
      const { page } = session;
      await page.goto('/login');
      await page.getByLabel('Email').fill(ASHA.email);
      await page.getByLabel('Password').fill(ASHA.password);
      await page.getByRole('button', { name: /^sign in$/i }).click();
      await expect(page.getByRole('alert')).toHaveText(`Sign in with ${ashaWork}.`);
      // The browser logs the refusal's 401, on purpose here.
      session.expectedRefusals++;
      const use = page.getByRole('button', { name: `Use ${ashaWork}` });
      await expect(use).toBeVisible();
      expect((await layoutProblems(page, { phone: 'phone' in look.options })).problems).toEqual([]);
      await shot(page, look.name);
      await use.click();
      await expect(page.getByLabel('Email')).toHaveValue(ashaWork);
      await page.getByRole('button', { name: /^sign in$/i }).click();
      await expect(page).toHaveURL(/\/chat/, { timeout: 30_000 });
    }

    // A wrong password says no more than it ever did.
    const wrong = await as(ASHA, { signedOut: true });
    const { page } = wrong;
    await page.goto('/login');
    await page.getByLabel('Email').fill(ASHA.email);
    await page.getByLabel('Password').fill('not-the-password-1');
    await page.getByRole('button', { name: /^sign in$/i }).click();
    await expect(page.getByRole('alert')).toHaveText('Wrong email or password.');
    wrong.expectedRefusals++;
    await expect(page.getByRole('button', { name: /^Use / })).toHaveCount(0);
  });

  test('MI-15: Settings shows the sign-in address and changes the recovery email by link', async ({ as }) => {
    const { page } = await as(RHEA);
    await page.goto('/settings?tab=profile');
    await expect(page.getByTestId('sign-in-address')).toHaveText(rheaWork);
    await expect(page.getByTestId('recovery-email')).toHaveText(RHEA.email);
    await shot(page, 'settings');

    const fresh = `rhea.home-${STAMP}@personal.test`;
    await page.getByRole('button', { name: 'Change recovery email' }).click();
    const dialog = page.getByRole('dialog', { name: 'Change recovery email' });
    await dialog.getByRole('textbox', { name: 'New recovery email' }).fill(fresh);
    await dialog.getByLabel('Current password').fill(RHEA.password);
    await dialog.getByRole('button', { name: 'Send link' }).click();
    await expect(page.getByText(`Open the link we sent to ${fresh} to finish.`)).toBeVisible();

    await expect.poll(async () => (await newestTo(fresh))?.subject ?? '', { timeout: 30_000 }).toMatch(/^Confirm your recovery email for /);
    const link = /\/confirm-email#token=\S+/.exec((await newestTo(fresh))?.text ?? '')?.[0] ?? '';
    expect(link).not.toBe('');
    await page.goto(link);
    // Nothing happens until it is confirmed: mail scanners open links too.
    await expect(page.getByRole('heading', { name: 'Confirm your new email' })).toBeVisible();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(page.getByRole('heading', { name: 'Recovery email changed' })).toBeVisible();
    await expect(page.getByText(`Password reset links now go to ${fresh}.`)).toBeVisible();
    await shot(page, 'confirmed');

    // The old email is told.
    await expect.poll(async () => (await newestTo(RHEA.email))?.subject ?? '', { timeout: 30_000 }).toMatch(/^Your recovery email for .* was changed$/);
    await page.goto('/settings?tab=profile');
    await expect(page.getByTestId('recovery-email')).toHaveText(fresh);
  });
});
