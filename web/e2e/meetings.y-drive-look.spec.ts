import type { Page } from '@playwright/test';
import { Api } from './support/api';
import { filled } from './support/content';
import { expect, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { ensureMember } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// Drive in the round-one look (.scratch/ui-revamp, ticket 11): the table with
// its sortable columns and the details panel on a laptop, cards with a sheet
// of actions on a phone, New in Drive's column or as the round button, at
// 360, 768 and 1280 pixels, light and dark, with long names, one folder and a
// hundred things. Every test makes its own new person.

const SHOTS = 'test-results/drive-look';
const WIDTHS = [
  { width: 360, height: 780 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
] as const;
const LONG = 'A very long file name that keeps going well past the width of any column on any screen, final v12.pdf';

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);

let serial = 0;

async function newPerson(first: string): Promise<{ person: Person & { key: string }; api: Api }> {
  const stamp = `${Date.now()}${serial++}`;
  const person = { key: `look-${first.toLowerCase()}-${stamp}`, name: `${first} Look`, email: `look-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  await ensureMember(person);
  return { person, api: await Api.signIn(person.email, person.password) };
}

async function putFile(api: Api, parentId: string, name: string, bytes: Buffer, contentType = 'application/octet-stream') {
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

/** My files / Release 2.14, holding a folder and files of several kinds, one with a very long name. */
async function release(api: Api): Promise<{ folderId: string }> {
  const root = (await api.get('/drive/spaces')).myFiles as string;
  const folder = await api.post('/drive/folders', { parentId: root, name: 'Release 2.14' });
  await api.post('/drive/folders', { parentId: folder.id, name: 'Screenshots' });
  await putFile(api, folder.id, 'Release notes 2.14.pdf', filled('x.pdf', 412 * 1024), 'application/pdf');
  await putFile(api, folder.id, 'Call checks.csv', filled('x.csv', 88 * 1024), 'text/csv');
  await putFile(api, folder.id, 'Demo walkthrough.mp4', filled('x.mp4', 146 * 1024), 'video/mp4');
  await putFile(api, folder.id, 'deploy-2026-12-30.log', filled('x.log', 2048), 'text/plain');
  await putFile(api, folder.id, LONG, filled('x.pdf', 5000), 'application/pdf');
  return { folderId: folder.id };
}

test.describe('Drive in the round-one look', () => {
  test('LK-1: a wide laptop shows the table, the path as the title, sortable columns and the details panel beside it with what is known', async ({ as }) => {
    const { person, api } = await newPerson('Table');
    const { folderId } = await release(api);
    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as(person, { width: 1440, height: 900, theme });
      await page.goto(`/drive/folder/${folderId}`);
      await expect(row(page, 'Release notes 2.14.pdf')).toBeVisible();

      // The path is the title: My files / Release 2.14.
      const path = page.getByRole('navigation', { name: 'Folder path' });
      await expect(path.getByRole('link', { name: 'My files' })).toBeVisible();
      await expect(path.getByRole('heading', { level: 1, name: 'Release 2.14' })).toBeVisible();

      // New, in Drive's column, offers today's three ways to add.
      await page.getByRole('main').getByRole('button', { name: 'New', exact: true }).click();
      await expect(page.getByRole('menuitem')).toHaveText(['New folder', 'Upload files', 'Upload a folder']);
      await page.keyboard.press('Escape');

      // The columns name themselves and sort; folders stay first. With the details beside the table, which name
      // the owner, the owner's column gives the names its room.
      // Every cell of the header row is a column header, the box that chooses all and the actions' too, which have no words.
      await expect(page.getByRole('columnheader')).toHaveText(['', 'Name', 'Modified', 'Size', '']);
      expect((await row(page, 'Release notes 2.14.pdf').getByRole('button', { name: 'Release notes 2.14.pdf', exact: true }).boundingBox())!.width).toBeGreaterThan(120);
      await expect(page.getByRole('columnheader', { name: 'Name' })).toHaveAttribute('aria-sort', 'ascending');

      // The details panel is open beside the table, showing the folder; choosing a file shows the file.
      const details = page.getByTestId('drive-details');
      await expect(details.getByRole('heading', { name: 'Details' })).toBeVisible();
      await expect(details.getByRole('heading', { name: 'Release 2.14', level: 3 })).toBeVisible();
      await row(page, 'Release notes 2.14.pdf').getByRole('checkbox', { name: 'Select Release notes 2.14.pdf' }).check();
      await expect(details.getByRole('heading', { name: 'Release notes 2.14.pdf', level: 3 })).toBeVisible();
      await expect(details.locator('dt')).toHaveText(['Owner', 'Modified', 'Size', 'Location']);
      await expect(details.locator('dd').nth(0)).toHaveText(person.name);
      await expect(details.locator('dd').nth(2)).toHaveText('412 KB');
      await expect(details.locator('dd').nth(3)).toHaveText('My files / Release 2.14');
      await expect(details.getByTestId('details-access')).toHaveText(new RegExp(`Only ${person.name}`));
      await expect(details.getByRole('button', { name: 'Manage access' })).toBeVisible();
      await expect(page.getByTestId('selection-bar')).toContainText('1 selected');

      expect(await scrollsSideways(page)).toBe(false);
      expect((await layoutProblems(page)).problems).toEqual([]);
      await shot(page, `laptop-1440-${theme}`);

      // It closes, and stays closed in this browser.
      await details.getByRole('button', { name: 'Close details' }).click();
      await expect(page.getByTestId('drive-details')).toHaveCount(0);
      await expect(page.getByRole('columnheader')).toHaveText(['', 'Name', 'Owner', 'Modified', 'Size', '']);
      await page.reload();
      await expect(row(page, 'Release notes 2.14.pdf')).toBeVisible();
      await expect(page.getByTestId('drive-details')).toHaveCount(0);
      await page.getByRole('button', { name: 'Show details' }).click();
      await expect(page.getByTestId('drive-details')).toBeVisible();
    }
    await api.dispose();
  });

  test('LK-1b: at 1280 the table keeps its room and the details come over it from the right when asked for', async ({ as }) => {
    const { person, api } = await newPerson('Narrow');
    const { folderId } = await release(api);
    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as(person, { width: 1280, height: 800, theme });
      await page.goto(`/drive/folder/${folderId}`);
      await expect(row(page, 'Release notes 2.14.pdf')).toBeVisible();
      await expect(page.getByTestId('drive-details')).toHaveCount(0);
      // Every name can be read and clicked: the columns leave the name its room.
      await expect(row(page, 'Screenshots').getByRole('link', { name: 'Screenshots', exact: true })).toBeVisible();
      const name = (await row(page, 'Release notes 2.14.pdf').getByRole('button', { name: 'Release notes 2.14.pdf', exact: true }).boundingBox())!;
      expect(name.width).toBeGreaterThan(120);
      expect(await scrollsSideways(page)).toBe(false);
      expect((await layoutProblems(page)).problems).toEqual([]);
      // One Share for the open folder beside its name, not two.
      await expect(page.getByRole('main').getByRole('button', { name: /^Share\b/ })).toHaveCount(1);
      await shot(page, `laptop-1280-${theme}`);

      await row(page, 'Release notes 2.14.pdf').getByRole('checkbox', { name: 'Select Release notes 2.14.pdf' }).check();
      await page.getByRole('button', { name: 'Show details' }).click();
      const details = page.getByRole('dialog').getByTestId('drive-details');
      await expect(details.getByRole('heading', { name: 'Release notes 2.14.pdf', level: 3 })).toBeVisible();
      await expect(details.getByTestId('details-access')).toHaveText(new RegExp(`Only ${person.name}`));
      await page.getByRole('dialog').evaluate((el) => Promise.all(el.getAnimations({ subtree: true }).map((a) => a.finished)));
      await shot(page, `details-sheet-1280-${theme}`);
      await page.keyboard.press('Escape');
      await expect(page.getByRole('dialog')).toHaveCount(0);
    }
    await api.dispose();
  });

  test('LK-2: a tablet and a phone show cards with the sort and the count, and a phone opens a sheet of actions', async ({ as }) => {
    const { person, api } = await newPerson('Cards');
    const { folderId } = await release(api);
    for (const theme of ['light', 'dark'] as const) {
      for (const size of WIDTHS.slice(0, 2)) {
        const { page } = await as(person, { ...size, theme, phone: size.width < 768 ? 'android' : undefined });
        await page.goto(`/drive/folder/${folderId}`);
        await expect(row(page, 'Release notes 2.14.pdf')).toBeVisible();
        await expect(page.getByRole('combobox', { name: 'Sort by' })).toHaveValue('name-asc');
        await expect(page.getByText('6 items', { exact: true })).toBeVisible();
        await expect(row(page, 'Release notes 2.14.pdf')).toContainText('412 KB');
        await expect(row(page, 'Screenshots')).toContainText('Folder');
        // Back to the folder above, on a phone and a tablet.
        await expect(page.getByRole('link', { name: 'Back to My files' })).toBeVisible();
        await expect(page.getByTestId('drive-new-fab')).toBeVisible();
        expect(await scrollsSideways(page)).toBe(false);
        expect((await layoutProblems(page, { phone: size.width < 768 })).problems).toEqual([]);
        await shot(page, `cards-${size.width}-${theme}`);

        if (size.width < 640) {
          await row(page, 'Release notes 2.14.pdf').getByRole('button', { name: 'More actions for Release notes 2.14.pdf' }).click();
          const sheet = page.getByRole('dialog', { name: 'Release notes 2.14.pdf' });
          await sheet.evaluate((el) => Promise.all(el.getAnimations({ subtree: true }).map((a) => a.finished)));
          await expect(sheet.getByTestId('sheet-facts')).toHaveText(new RegExp(`^412 KB · ${person.name} · Today, \\d\\d:\\d\\d$`));
          await expect(sheet.getByTestId('sheet-action')).toHaveText(['Open', 'Send to...', 'Share', 'Add star', 'Download', 'Rename', 'Move', 'Move to trash']);
          await shot(page, `sheet-${size.width}-${theme}`);
          await page.keyboard.press('Escape');
          await expect(page.getByRole('dialog')).toHaveCount(0);
          // The tile chooses a card.
          await row(page, 'Call checks.csv').getByRole('checkbox', { name: 'Select Call checks.csv' }).click();
          await expect(page.getByTestId('selection-bar')).toContainText('1 selected');
        }
      }
    }
    await api.dispose();
  });

  test('LK-3: a hundred things and a long name fit at every width, with nothing to scroll sideways', async ({ as }) => {
    test.setTimeout(240_000);
    const { person, api } = await newPerson('Many');
    const root = (await api.get('/drive/spaces')).myFiles as string;
    const many = await api.post('/drive/folders', { parentId: root, name: 'Many' });
    await Promise.all(Array.from({ length: 100 }, (_, i) => putFile(api, many.id, `file ${String(i + 1).padStart(3, '0')}.txt`, filled('x.txt', 100 + i), 'text/plain')));
    await putFile(api, many.id, LONG, filled('x.pdf', 5000), 'application/pdf');
    for (const size of WIDTHS) {
      const { page } = await as(person, { ...size, phone: size.width < 768 ? 'android' : undefined });
      await page.goto(`/drive/folder/${many.id}`);
      await expect(page.getByTestId('drive-row')).toHaveCount(101);
      const box = (await row(page, LONG).boundingBox())!;
      expect(box.x + box.width).toBeLessThanOrEqual(size.width);
      expect(await scrollsSideways(page)).toBe(false);
      await shot(page, `many-${size.width}`);
    }
    await api.dispose();
  });

  test('LK-4: an empty My files says what belongs there and offers Upload and New folder, at every width', async ({ as }) => {
    const { person } = await newPerson('Empty');
    for (const theme of ['light', 'dark'] as const) {
      for (const size of WIDTHS) {
        const { page } = await as(person, { ...size, theme, phone: size.width < 768 ? 'android' : undefined });
        await page.goto('/drive');
        const empty = page.getByTestId('drive-empty');
        await expect(empty.getByRole('heading', { name: 'Nothing here yet.' })).toBeVisible();
        await expect(empty).toContainText('Upload files or drop them here.');
        await expect(empty.getByRole('button', { name: 'Upload', exact: true })).toBeVisible();
        expect(await scrollsSideways(page)).toBe(false);
        await shot(page, `empty-${size.width}-${theme}`);
      }
    }
  });
});
