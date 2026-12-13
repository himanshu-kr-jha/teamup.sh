import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { expect, test } from './support/fixtures';

const OUT = path.resolve('/tmp/claude-1000/hardening-shots');
mkdirSync(OUT, { recursive: true });

const outcomes = [
  { row: 2, name: 'Ada', email: 'ada@example.test', status: 'created', temporaryPassword: 'created-pass-1', emailed: true },
  { row: 3, name: 'Bo', email: 'bo@example.test', status: 'reissued', message: 'this account already existed and nobody has signed in to it, so it has a new temporary password', temporaryPassword: 'reissued-pass-2' },
  { row: 4, name: 'Cy', email: 'cy-has-a-rather-long-address@example.test', status: 'not_attempted', message: 'time ran out; import the file again to add the rest' },
  { row: 5, name: 'Di', email: 'di@example.test', status: 'duplicate', message: 'that address already has an account' },
];

for (const [width, height] of [[1280, 800], [375, 812]] as const) {
  for (const theme of ['light', 'dark'] as const) {
    test(`import results ${width} ${theme}`, async ({ as }) => {
      const owner = await as('owner', { width, height, theme });
      await owner.page.route('**/api/users/import', (route) =>
        route.fulfill({ json: { outcomes, created: 1, reissued: 1, failed: 2, mailProblem: 'not_configured' } }),
      );
      await owner.page.goto('/organization');
      await owner.page.getByRole('button', { name: 'Import CSV' }).click();
      await owner.page.getByLabel('Rows').fill('name,email\nAda,ada@example.test');
      await owner.page.getByRole('button', { name: 'Import', exact: true }).click();
      await expect(owner.page.getByText('reissued-pass-2')).toBeVisible();
      await owner.page.waitForTimeout(600);
      await owner.page.screenshot({ path: path.join(OUT, `import-${width}-${theme}.png`) });
    });
  }
}

for (const [width, height] of [[1280, 800], [375, 812]] as const) {
  test(`wizard ${width}`, async ({ browser }) => {
    const ctx = await browser.newContext({ viewport: { width, height } });
    const page = await ctx.newPage();
    await page.route('**/api/wizard/status', (route) => route.fulfill({ json: { complete: false } }));
    for (const step of [1, 2, 4, 5]) {
      await page.goto(`/wizard/step/${step}`);
      await page.waitForTimeout(500);
      await page.screenshot({ path: path.join(OUT, `wizard-${step}-${width}.png`) });
    }
    await ctx.close();
  });
}
