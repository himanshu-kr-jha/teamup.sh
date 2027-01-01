import type { Page } from '@playwright/test';
import { expect, test, followWorkAddresses } from './support/fixtures';
import { clearMail, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';
import { sectionLink } from './support/settings';

// TeamUp Mail, stage 10, slice 10f: the administrator's export (.scratch/mail/spec.md section 10,
// "Export", and criterion IE-30). A holder of mail.access exports Quentin's mailbox with a reason,
// confirms the sentence, and the log on Organization, Mail shows who exported whose mail with the
// reason; a member with only mail.manage does not see the card. Audit rows about mail access can
// never be deleted (a database trigger), so this file leaves them.

const STAMP = Date.now().toString(36);
const QUENTIN = { key: `quentin-exportee-${STAMP}`, name: `Quentin Exportee${STAMP}`, email: `quentin.exportee.${STAMP}@e2e.test`, password: PASSWORD };
const LENA = { key: `lena-legal-x-${STAMP}`, name: `Lena Legal${STAMP}`, email: `lena.legal.x.${STAMP}@e2e.test`, password: PASSWORD };
const MANU = { key: `manu-manage-${STAMP}`, name: `Manu Manage${STAMP}`, email: `manu.manage.${STAMP}@e2e.test`, password: PASSWORD };
const DOMAIN = `e2e-${STAMP}-export.test`;
const REASON = 'Legal hold for the supplier dispute';

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const words = (sentence: string) => new RegExp(escape(sentence).replace(/'/g, "['’]"));
const exportCard = (page: Page) => page.getByRole('region', { name: 'Export mailboxes', exact: true });
const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-export-${name}.png`, fullPage: false });

test.describe('TeamUp Mail stage 10f: export mailboxes', () => {
  // Once mailboxes are on, people sign in with their work address.
  followWorkAddresses();
  test.describe.configure({ mode: 'serial' });

  let mia: Awaited<ReturnType<typeof mailAdmin>>;
  let owner: Awaited<ReturnType<typeof apiAs>>;
  let quentinId = '';
  let lenaId = '';
  let manuId = '';
  let accessRole = '';
  let manageRole = '';
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    quentinId = await ensureMember(QUENTIN);
    lenaId = await ensureMember(LENA);
    manuId = await ensureMember(MANU);
    mia = await mailAdmin();
    owner = await apiAs('owner');
    accessRole = (await owner.post('/roles', { name: `Mail exporters ${STAMP}`, permissions: ['mail.access'] })).id;
    manageRole = (await owner.post('/roles', { name: `Mail managers ${STAMP}`, permissions: ['mail.manage'] })).id;
    await owner.call('post', `/users/${lenaId}/roles`, { roleId: accessRole }, [200, 201, 204, 409]);
    await owner.call('post', `/users/${manuId}/roles`, { roleId: manageRole }, [200, 201, 204, 409]);
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([quentinId, lenaId, manuId]);
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    await clearMail([quentinId, lenaId, manuId]).catch(() => undefined);
    if (mailboxesOn) await turnMailboxesOff(mia);
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    for (const id of [accessRole, manageRole]) if (id) await owner.del(`/roles/${id}`).catch(() => undefined);
    await mia.dispose();
    await owner.dispose();
  });

  test('IE-30: a holder of mail.access exports Quentin\'s mailbox with a reason and finds it in the log; mail.manage alone does not see the card', async ({ as }) => {
    test.setTimeout(180_000);
    const lena = await as(LENA);
    await lena.page.goto('/organization?tab=mail');
    const card = exportCard(lena.page);
    await expect(card).toBeVisible();

    // Nothing is sent without a mailbox and a reason of 10 characters.
    const prepare = card.getByRole('button', { name: 'Prepare export', exact: true });
    await expect(prepare).toBeDisabled();
    await card.getByRole('checkbox', { name: new RegExp(`^${escape(QUENTIN.name)}`) }).check();
    await card.getByRole('textbox', { name: 'Reason', exact: true }).fill('too short');
    await expect(prepare).toBeDisabled();
    await card.getByRole('textbox', { name: 'Reason', exact: true }).fill(REASON);
    await expect(prepare).toBeEnabled();
    await shot(lena.page, 'form');
    await prepare.click();

    // The confirm sentence names the person and says they are not told.
    const confirm = lena.page.getByRole('dialog').filter({ hasText: words(`Exporting ${QUENTIN.name}'s mail is recorded permanently with your reason. ${QUENTIN.name} is not told.`) });
    await expect(confirm).toBeVisible();
    await confirm.getByRole('button', { name: 'Export', exact: true }).click();

    // The export shows up and is built; the log names who exported whose mail, and why.
    const list = card.getByTestId('mail-export-list');
    await expect(list.getByTestId('mail-export-entry').first()).toBeVisible({ timeout: 30_000 });
    await expect(list.getByTestId('mail-export-entry').first().getByRole('button', { name: 'Download', exact: true })).toBeVisible({ timeout: 120_000 });
    const trail = card.getByTestId('mail-export-log');
    const entry = trail.getByTestId('mail-export-log-entry').first();
    await expect(entry).toContainText(words(`${LENA.name} exported ${QUENTIN.name}'s mail`));
    await expect(entry).toContainText(REASON);
    await shot(lena.page, 'log');

    // A member with only mail.manage does not see the card, and the server refuses the request too.
    const manu = await as(MANU);
    await manu.page.goto('/organization?tab=mail');
    await expect(sectionLink(manu.page, 'Mail for everyone')).toHaveAttribute('aria-current', 'page');
    await expect(exportCard(manu.page)).toHaveCount(0);
    const manuApi = await apiAs(MANU);
    try {
      const refused = await manuApi.call('post', '/mail/exports', { kind: 'admin', mailboxIds: [], reason: REASON }, [403]);
      expect(refused).toBeDefined();
    } finally {
      await manuApi.dispose();
    }
  });
});
