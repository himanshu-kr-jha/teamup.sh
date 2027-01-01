import { expect, test } from './support/fixtures';

// QA verification of the December 2026 hardening batch (spec sections 6 and 8):
// the setup wizard without an authentication step, and the import result
// dialog with reissued and not-attempted rows. Screenshots go to
// .scratch/backend-hardening-dec/screens for a person to look at.

const SHOTS = '../.scratch/backend-hardening-dec/screens';
const stamp = Date.now();

const sizes = [
  { name: 'desktop', width: 1280, height: 800 },
  { name: 'phone', width: 375, height: 760 },
];
const themes = ['light', 'dark'] as const;

async function noSideways(page: import('@playwright/test').Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
}

test.describe('hardening QA screens', () => {
  for (const size of sizes) {
    for (const theme of themes) {
      test(`the setup wizard has five steps and no authentication step - ${size.name} ${theme}`, async ({ as }) => {
        const s = await as('owner', { signedOut: true, width: size.width, height: size.height, theme });
        await s.page.route('**/api/wizard/status', (route) =>
          route.fulfill({ json: { complete: false, currentStep: 1, completedSteps: [] } }),
        );
        for (let step = 1; step <= 5; step++) {
          await s.page.goto(`/wizard/step/${step}`);
          await expect(s.page.getByRole('heading').first()).toBeVisible();
          await expect(s.page.getByText(/Authentication|OIDC|identity provider/i)).toHaveCount(0);
          await noSideways(s.page);
          await s.page.screenshot({ path: `${SHOTS}/wizard-${step}-${size.name}-${theme}.png` });
        }
      });

      test(`the import result shows reissued and not attempted rows - ${size.name} ${theme}`, async ({ as }) => {
        const owner = await as('owner', { width: size.width, height: size.height, theme });
        await owner.page.route('**/api/users/import', (route) =>
          route.fulfill({
            json: {
              created: 1,
              reissued: 1,
              failed: 3,
              mailProblem: '',
              outcomes: [
                { row: 1, name: 'New Person', email: `new-${stamp}@e2e.test`, status: 'created', temporaryPassword: 'Tmp-Pass-1234' },
                {
                  row: 2, name: 'Again Person', email: `again-with-a-rather-long-address-${stamp}@e2e.test`, status: 'reissued',
                  temporaryPassword: 'Tmp-Pass-5678',
                  message: 'this account already existed and nobody has signed in to it, so it has a new temporary password',
                },
                { row: 3, name: 'Late One', email: `late-${stamp}@e2e.test`, status: 'not_attempted', message: 'time ran out; import the file again to add the rest' },
                { row: 4, name: 'Late Two', email: `late2-${stamp}@e2e.test`, status: 'not_attempted', message: 'time ran out; import the file again to add the rest' },
                { row: 5, name: 'Dup', email: 'alice@e2e.test', status: 'duplicate', message: 'already has an account' },
              ],
            },
          }),
        );
        await owner.page.goto('/admin?tab=members');
        await owner.page.getByRole('button', { name: /Import CSV/ }).click();
        const dialog = owner.page.getByRole('dialog');
        await dialog.getByLabel('CSV file').setInputFiles({
          name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from('name,email,role\nNew Person,new@e2e.test,Member\n'),
        });
        await dialog.getByRole('button', { name: 'Import' }).click();
        const result = owner.page.getByRole('dialog');
        await expect(result).toContainText('1 added, 1 with a new password, 2 not attempted, 1 not added');
        await expect(result).toContainText('Import the same file again');
        await expect(result.getByText('not attempted').first()).toBeVisible();
        await owner.page.waitForTimeout(600); // the dialog's own entrance
        await owner.page.screenshot({ path: `${SHOTS}/import-result-${size.name}-${theme}.png` });
        await noSideways(owner.page);
      });
    }
  }

  test('importing the same file again reissues an account nobody used, for real', async ({ as }) => {
    const owner = await as('owner');
    const email = `qa-${stamp}@e2e.test`;
    const csv = `name,email\nQA Person,${email}\n`;
    const post = () => owner.page.evaluate(async (body) => {
      const r = await fetch('/api/users/import', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ csv: body }) });
      return r.json();
    }, csv);
    await owner.page.goto('/admin?tab=members');
    const first = await post();
    expect(first.outcomes[0].status).toBe('created');
    const second = await post();
    expect(second.outcomes[0].status).toBe('reissued');
    expect(second.outcomes[0].temporaryPassword).toBeTruthy();
    expect(second.outcomes[0].temporaryPassword).not.toBe(first.outcomes[0].temporaryPassword);
  });
});
