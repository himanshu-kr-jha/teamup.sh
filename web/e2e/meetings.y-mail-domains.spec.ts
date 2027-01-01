import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { openAccount } from './support/frame';
import { layoutProblems } from './support/layout';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';
import { sectionLink, expectSection } from './support/settings';

// TeamUp Mail, stage 1: mail domains, their DNS checks, sending and noreply@
// (.scratch/mail/spec.md section 1, criteria MD-20 to MD-25). Written before
// the build; the test ids, labels and words the spec leaves open are in
// .scratch/mail/stage-1-test-contract.md.
//
// The server under test talks to the test mail engine (scripts/test-services.sh
// starts it) and asks cmd/fakedns for DNS, whose records this spec sets through
// its API. Every message the engine sends out lands in Mailpit.

const MIA = { key: 'mia-mailadmin', name: 'Mia Mailadmin', email: 'mia.mailadmin@e2e.test', password: PASSWORD };
const SAM = { key: 'sam-staff', name: 'Sam Staff', email: 'sam.staff@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}.test`;
const FAKEDNS = process.env.E2E_FAKEDNS_API ?? 'http://127.0.0.1:55477';
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
const MAILPIT_FOR_ENGINE = `${process.env.E2E_SERVICES_PREFIX ?? 'teamup-cal-test'}-mailpit`;
// The server under test's mail host name and public address (web/e2e/run.sh).
const MAIL_HOST = 'mail.e2e.test';
const PUBLIC_IP = '192.0.2.10';

const NOT_INSTALLED = 'TeamUp Mail is not installed on this server.';
const MX_NOT_YET = 'Not yet. Change MX only when mailboxes are ready.';
const PORT25_OPEN = 'This server can send mail directly.';

async function dns(record: { type: string; name: string; values?: string[]; parts?: string[] }) {
  const res = await fetch(`${FAKEDNS}/records`, { method: 'POST', body: JSON.stringify(record) });
  if (!res.ok) throw new Error(`fakedns: ${res.status} ${await res.text()}`);
}

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-domains-${name}.png`, fullPage: true });

const domainCard = (page: Page) => page.locator(`[data-testid="mail-domain"][data-domain="${DOMAIN}"]`);
const check = (page: Page, record: string) => domainCard(page).locator(`[data-testid="mail-check"][data-record="${record}"]`);

/** Organization, Mail, on one of its sub-pages (Domains unless named). */
async function openMail(page: Page, sub: 'domains' | 'sending' = 'domains') {
  await page.goto(`/organization?tab=mail&mail=${sub}`);
  await expectSection(page, 'Mail for everyone');
}

/** Moves to another of Organization, Mail's sub-pages without leaving the page. */
async function toSubPage(page: Page, name: 'Domains' | 'Sending and limits') {
  await page.getByRole('tablist', { name: 'Mail sections' }).getByRole('tab', { name }).click();
  await expect(page.getByRole('tablist', { name: 'Mail sections' }).getByRole('tab', { name })).toHaveAttribute('aria-selected', 'true');
}

interface Domain {
  id: string;
  name: string;
  verifyName: string;
  verifyValue: string;
  checks: Array<{ record: string; state: string; expected: string }>;
}

async function ours(api: Api): Promise<Domain> {
  const { domains } = await api.get<{ domains: Domain[] }>('/mail/admin/domains');
  const d = domains.find((x) => x.name === DOMAIN);
  if (!d) throw new Error(`${DOMAIN} is not listed`);
  return d;
}

/** Publishes every record the checks expect: the mail host, SPF, the DKIM keys the engine made, DMARC. */
async function publishAll(api: Api) {
  const d = await ours(api);
  await dns({ type: 'A', name: MAIL_HOST, values: [PUBLIC_IP] });
  await dns({ type: 'PTR', name: PUBLIC_IP, values: [MAIL_HOST] });
  await dns({ type: 'TXT', name: DOMAIN, values: [`v=spf1 ip4:${PUBLIC_IP} ~all`] });
  await dns({ type: 'TXT', name: `_dmarc.${DOMAIN}`, values: ['v=DMARC1; p=quarantine'] });
  const dkim = d.checks.find((c) => c.record === 'dkim');
  if (!dkim) throw new Error('no DKIM check yet');
  for (const line of dkim.expected.split('\n')) {
    const m = /^TXT (\S+) = (.+)$/.exec(line.trim());
    if (!m) throw new Error(`a DKIM line the spec cannot read: ${line}`);
    // A long key goes in as several strings, as a DNS provider splits it.
    const value = m[2];
    await dns({ type: 'TXT', name: m[1], parts: value.length > 255 ? [value.slice(0, 255), value.slice(255)] : [value] });
  }
}

test.describe('TeamUp Mail stage 1: domains and DNS checks', () => {
  test.describe.configure({ mode: 'serial' });

  let owner: Api;
  let mia: Api;

  test.beforeAll(async () => {
    const miaId = await ensureMember(MIA);
    await ensureMember(SAM);
    owner = await apiAs('owner');
    // Mia manages mail through a role of her own, and nothing else.
    const { roles } = await owner.get<{ roles: Array<{ id: string; name: string }> }>('/roles');
    let role = roles.find((r) => r.name === 'Mailroom');
    if (!role) role = await owner.post('/roles', { name: 'Mailroom', permissions: ['mail.manage'] });
    await owner.call('post', `/users/${miaId}/roles`, { roleId: role!.id }, [200, 201, 204, 409]);
    mia = await apiAs(MIA);
  });

  // MD-22 points the mail host somewhere wrong; whatever happens in it, the host is put back as the specs after it
  // expect, the right address alone.
  let hostChanged = false;
  test.afterEach(async () => {
    if (!hostChanged) return;
    hostChanged = false;
    await fetch(`${FAKEDNS}/records?name=${encodeURIComponent(MAIL_HOST)}`, { method: 'DELETE' });
    await dns({ type: 'A', name: MAIL_HOST, values: [PUBLIC_IP] });
  });

  test.afterAll(async () => {
    // Leave the server as other specs expect it: no relay, no noreply@, no domain.
    await mia.put('/mail/admin/noreply', { on: false }).catch(() => undefined);
    await mia.put('/mail/admin/relay', { kind: 'none' }).catch(() => undefined);
    await ours(mia)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await Promise.all([owner.dispose(), mia.dispose()]);
  });

  test('MD-20: the Mail tab is only for mail.manage, and says so when the engine is not installed', async ({ as }) => {
    // Somebody holding no permission is not offered the Organization page at
    // all: asking for its Mail tab lands them back in chat, with no Mail tab.
    const sam = await as(SAM);
    await sam.page.goto('/organization?tab=mail');
    await expect(sam.page.getByRole('navigation', { name: 'Main' })).toBeVisible();
    await openAccount(sam.page);
    await expect(sam.page.getByRole('menuitem', { name: 'Settings' })).toBeVisible();
    await expect(sam.page.getByRole('menuitem', { name: 'Organization' })).toHaveCount(0);
    await sam.page.keyboard.press('Escape');
    await expect(sectionLink(sam.page, 'Mail for everyone')).toHaveCount(0);
    const samApi = await apiAs(SAM);
    expect(await samApi.status('get', '/mail/admin/settings')).toBe(403);
    await samApi.dispose();

    // A server without the engine answers 404 with its sentence; the tab shows that alone.
    const { page } = await as(MIA);
    await page.route('**/api/mail/admin/settings', (route) =>
      route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: NOT_INSTALLED, installed: false }) })
    );
    await openMail(page);
    await expect(page.getByTestId('mail-not-installed')).toContainText(NOT_INSTALLED);
    await expect(page.getByRole('heading', { name: 'Domains' })).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Sending' })).toHaveCount(0);
  });

  test('MD-21: adding a domain shows its TXT record; once DNS has it, Check now proves it and the checks appear', async ({ as }) => {
    const { page } = await as(MIA);
    await openMail(page, 'sending');
    for (const heading of ['Sending and limits', 'Sending', 'Limits']) {
      await expect(page.getByRole('heading', { name: heading, exact: true })).toBeVisible();
    }
    await toSubPage(page, 'Domains');
    await expect(page.getByRole('heading', { name: 'Domains', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Add a mail domain' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a mail domain' });
    await dialog.getByRole('textbox', { name: 'Domain' }).fill(DOMAIN.toUpperCase() + '.');
    await dialog.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    const card = domainCard(page);
    const d = await ours(mia);
    await expect(card.getByTestId('dns-name')).toHaveText(`_teamup-verify.${DOMAIN}`);
    await expect(card.getByTestId('dns-value')).toHaveText(d.verifyValue);
    await expect(card.getByRole('button', { name: 'Copy Ownership value' })).toBeVisible();
    await expect(check(page, 'spf')).toHaveCount(0);

    // Not there yet: Check now says so and nothing else appears.
    await card.getByRole('button', { name: 'Check now' }).click();
    await expect(card.getByRole('alert')).toContainText('Not found yet');
    await expect(card.getByRole('button', { name: 'Check now' })).toBeVisible();

    await dns({ type: 'TXT', name: d.verifyName, values: [d.verifyValue] });
    await card.getByRole('button', { name: 'Check now' }).click();
    await expect(check(page, 'verify')).toHaveAttribute('data-state', 'ok');
    await expect(card.getByText('Primary', { exact: true })).toBeVisible();
    for (const record of ['host', 'ptr', 'spf', 'dkim', 'dmarc', 'mx']) {
      await expect(check(page, record)).toBeVisible();
    }
    await expect(card.getByText('Waiting for the mail server')).toHaveCount(0);
    await shot(page, 'laptop-light');

    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(MIA, { phone: 'android', width: 375, height: 812, theme });
      await openMail(phone.page);
      await expect(check(phone.page, 'dkim')).toBeVisible();
      await shot(phone.page, `phone-${theme}`);
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
    }
    const dark = await as(MIA, { theme: 'dark' });
    await openMail(dark.page);
    await expect(check(dark.page, 'verify')).toBeVisible();
    await shot(dark.page, 'laptop-dark');
  });

  test('MD-22: a red check shows what was expected, what was found and how to fix it; a DKIM key wraps at 375 pixels', async ({ as }) => {
    // Records are only ever added, so the right A record another mail spec published earlier in the run would
    // still be there beside the wrong one, and the host check would stay green: the host's records go first.
    const forget = await fetch(`${FAKEDNS}/records?name=${encodeURIComponent(MAIL_HOST)}`, { method: 'DELETE' });
    if (!forget.ok) throw new Error(`fakedns: ${forget.status} ${await forget.text()}`);
    hostChanged = true;
    await dns({ type: 'A', name: MAIL_HOST, values: ['198.51.100.7'] });
    const { page } = await as(MIA, { phone: 'android', width: 375, height: 812 });
    await openMail(page);
    await page.waitForTimeout(10_500); // Check again waits 10 seconds after the last check
    await domainCard(page).getByRole('button', { name: 'Check again' }).click();
    const host = check(page, 'host');
    await expect(host).toHaveAttribute('data-state', 'wrong');
    await expect(host).toContainText(`Expected A record ${MAIL_HOST}`);
    await expect(host).toContainText('Found');
    await expect(host).toContainText('198.51.100.7');
    await expect(host).toContainText('How to fix:');

    const dkim = check(page, 'dkim');
    const values = dkim.getByTestId('dns-value');
    await expect(values).toHaveCount(2);
    await expect(dkim.getByRole('button', { name: 'Copy DKIM value 2' })).toBeVisible();
    for (const box of await values.all()) {
      const fits = await box.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().right <= window.innerWidth);
      expect(fits, 'the DKIM value wraps inside its box').toBe(true);
    }
    const sideways = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);
    expect(sideways, 'the page never scrolls sideways at 375 pixels').toBe(false);
    await shot(page, 'phone-red-check');
  });

  test('MD-23: the MX row is grey with its "Not yet" sentence', async ({ as }) => {
    const { page } = await as(MIA);
    await openMail(page);
    const mx = check(page, 'mx');
    await expect(mx).toHaveAttribute('data-state', 'not-yet');
    await expect(mx).toContainText(MX_NOT_YET);
    await expect(mx).toContainText('Not yet');
  });

  test('MD-24: Test sending says open; the relay saves and its test message lands in Mailpit', async ({ as }) => {
    const { page } = await as(MIA);
    await openMail(page, 'sending');
    await page.getByRole('button', { name: 'Test sending' }).click();
    await expect(page.getByTestId('port25-result')).toHaveAttribute('data-state', 'open');
    await expect(page.getByTestId('port25-result')).toContainText(PORT25_OPEN);

    const relay = page.getByRole('radiogroup', { name: 'Relay' });
    for (const option of ['None', 'Amazon SES', 'Postmark', 'Other']) {
      await expect(relay.getByRole('radio', { name: option })).toBeVisible();
    }
    await relay.getByRole('radio', { name: 'Other' }).check();
    await page.getByRole('textbox', { name: 'Host', exact: true }).fill(MAILPIT_FOR_ENGINE);
    await page.getByRole('textbox', { name: 'Port', exact: true }).fill('1025');
    await page.getByRole('textbox', { name: 'User name', exact: true }).fill('relay-user');
    await page.getByLabel('Password', { exact: true }).fill('relay-secret');
    await page.getByRole('button', { name: 'Save relay' }).click();
    await expect(page.getByText('Relay saved.')).toBeVisible();
    await expect(page.getByLabel('Password', { exact: true })).toHaveValue('');
    await expect(page.getByLabel('Password', { exact: true })).toHaveAttribute('placeholder', 'Saved; type to replace');

    await page.getByRole('button', { name: 'Send a test message' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Sent to' })).toContainText(MIA.email);
    await expect
      .poll(
        async () => {
          const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:${MIA.email}`)}`);
          const body = (await res.json()) as { messages: Array<{ Subject: string; From: { Address: string } }> };
          return body.messages.find((m) => m.Subject === 'TeamUp can send mail through your relay')?.From.Address ?? '';
        },
        { timeout: 30_000 }
      )
      .toBe(`noreply@${DOMAIN}`);
  });

  test('MD-25: the noreply@ switch lists what is missing until the checks are green, then switches on', async ({ as }) => {
    // Back to no relay: sending works because port 25 tested open.
    await mia.put('/mail/admin/relay', { kind: 'none' });
    const { page } = await as(MIA);
    await openMail(page, 'sending');
    const label = `Send TeamUp's own messages from noreply@${DOMAIN}`;
    const sw = page.getByRole('switch', { name: label });
    await expect(sw).toBeDisabled();
    await expect(page.getByTestId('noreply-needs')).toContainText('Needs: ');
    await expect(page.getByTestId('noreply-needs')).toContainText('SPF');
    await expect(page.getByTestId('noreply-needs')).toContainText('DKIM');

    await publishAll(mia);
    await toSubPage(page, 'Domains');
    await page.waitForTimeout(10_500);
    await domainCard(page).getByRole('button', { name: 'Check again' }).click();
    for (const record of ['verify', 'host', 'spf', 'dkim', 'dmarc']) {
      await expect(check(page, record)).toHaveAttribute('data-state', 'ok');
    }
    await toSubPage(page, 'Sending and limits');
    await expect(page.getByTestId('noreply-needs')).toHaveCount(0);
    await expect(sw).toBeEnabled();
    await sw.click();
    await expect(sw).toHaveAttribute('aria-checked', 'true');
    const settings = await mia.get<{ noreplyOn: boolean }>('/mail/admin/settings');
    expect(settings.noreplyOn).toBe(true);
    await shot(page, 'noreply-on');
  });
});
