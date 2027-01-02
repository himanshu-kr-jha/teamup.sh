import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { type JSHandle, type Locator, type Page } from '@playwright/test';
import { Api } from './support/api';
import { genuine } from './support/content';
import { expect, test } from './support/fixtures';
import { ensureMember } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// TeamUp Drive, stage 3: finding, sorting, folders in and out
// (.scratch/drive/spec.md section 3, criteria FS-10 to FS-16). Written before
// the build; the routes, test ids, labels and words the spec leaves open are in
// .scratch/drive/stage-3-test-contract.md.
//
// Every test makes its own new person, so each starts from an empty My files,
// no test depends on another, and nobody else's storage is touched. Names a
// search looks for carry a word of the test's own, so nothing another spec
// made can match.

const SHOTS = 'test-results/drive-find';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

let serial = 0;

/** A new member of the organization, signed in through the API, with an empty Drive. */
async function newPerson(first: string): Promise<{ person: Person & { key: string }; id: string; api: Api; tag: string }> {
  const stamp = `${Date.now()}${serial++}`;
  const person = { key: `drive-${first.toLowerCase()}-${stamp}`, name: `${first} Drive`, email: `drive-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  // A word nobody else's files hold: q + base 36 of the stamp.
  const tag = `q${Number(stamp).toString(36)}`;
  return { person, id, api, tag };
}

interface Item {
  id: string;
  kind: 'file' | 'folder';
  name: string;
  parentId: string | null;
  sizeBytes: number;
}

async function myFiles(api: Api): Promise<string> {
  return (await api.get('/drive/spaces')).myFiles as string;
}

async function newFolder(api: Api, parentId: string, name: string): Promise<Item> {
  return api.post('/drive/folders', { parentId, name });
}

/** Puts a file into a folder the way the page does: ask, PUT the bytes, complete. */
async function putFile(api: Api, parentId: string, name: string, bytes: Buffer, contentType = 'text/plain'): Promise<Item> {
  bytes = genuine(name, bytes);
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

async function itemsIn(api: Api, folderId: string): Promise<Item[]> {
  return (await api.get(`/drive/folders/${folderId}`)).items as Item[];
}

async function namesIn(api: Api, folderId: string): Promise<string[]> {
  return (await itemsIn(api, folderId)).map((i) => i.name);
}

/** Everything under a folder, by path: a folder as "folder", a file as its size. */
async function treeOf(api: Api, folderId: string, prefix = ''): Promise<Record<string, number | 'folder'>> {
  const out: Record<string, number | 'folder'> = {};
  for (const it of await itemsIn(api, folderId)) {
    const path = prefix + it.name;
    if (it.kind === 'folder') {
      out[path] = 'folder';
      Object.assign(out, await treeOf(api, it.id, `${path}/`));
    } else {
      out[path] = it.sizeBytes;
    }
  }
  return out;
}

/** A row of the list, by the item's exact name. */
const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
const rowNames = (page: Page) => page.getByTestId('drive-row').evaluateAll((rows) => rows.map((r) => r.getAttribute('data-name')));
const panel = (page: Page) => page.getByRole('region', { name: 'Uploads' });
const uploadRow = (page: Page, name: string) => panel(page).locator(`[data-testid="upload-row"][data-name="${name}"]`);
const searchBox = (page: Page) => page.getByRole('searchbox', { name: 'Search Drive' });
/** A column of the table on a laptop, whose name sorts the list. */
const column = (page: Page, name: 'Name' | 'Modified' | 'Size') => page.getByRole('columnheader', { name, exact: true });
const sortBy = (page: Page, name: 'Name' | 'Modified' | 'Size') => column(page, name).getByRole('button', { name, exact: true }).click();

async function openMore(page: Page, name: string) {
  await row(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
  return page.getByRole('menu');
}

/** A folder or a file, as the system's drag carries it. */
type Node = { name: string; children?: Node[]; body?: string };

/**
 * A drag of folders from the system, built in the page. A script cannot put a
 * folder into a DataTransfer, so its items answer webkitGetAsEntry with
 * entries that behave as Chrome's do: a folder's reader hands out its entries
 * in batches and then an empty one, and a file's entry gives its File.
 */
function folderTransfer(page: Page, nodes: Node[]): Promise<JSHandle<DataTransfer>> {
  return page.evaluateHandle((list) => {
    type N = { name: string; children?: N[]; body?: string };
    const entryOf = (node: N, parentPath: string): unknown => {
      const fullPath = `${parentPath}/${node.name}`;
      if (node.children) {
        const children = node.children;
        return {
          isFile: false,
          isDirectory: true,
          name: node.name,
          fullPath,
          createReader() {
            let next = 0;
            return {
              readEntries(ok: (e: unknown[]) => void) {
                setTimeout(() => {
                  const batch = children.slice(next, next + 2).map((c) => entryOf(c, fullPath));
                  next += 2;
                  ok(batch);
                }, 0);
              },
            };
          },
        };
      }
      return {
        isFile: true,
        isDirectory: false,
        name: node.name,
        fullPath,
        file(ok: (f: File) => void) {
          setTimeout(() => ok(new File([node.body ?? ''], node.name, { type: 'text/plain' })), 0);
        },
      };
    };
    const data = new DataTransfer();
    // A real file, so the drag says it carries files, as one from the system does.
    data.items.add(new File(['x'], 'carried.txt', { type: 'text/plain' }));
    const items = list.map((n) => ({
      kind: 'file',
      type: n.children ? '' : 'text/plain',
      webkitGetAsEntry: () => entryOf(n, ''),
      getAsFile: () => (n.children ? null : new File([n.body ?? ''], n.name, { type: 'text/plain' })),
    }));
    Object.defineProperty(data, 'items', { value: items });
    Object.defineProperty(data, 'files', { value: [] });
    return data;
  }, nodes);
}

async function dragOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragenter', { dataTransfer });
  await target.dispatchEvent('dragover', { dataTransfer });
}
async function dropOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragover', { dataTransfer });
  await target.dispatchEvent('drop', { dataTransfer });
}

test.describe('Drive stage 3: finding, sorting, folders in and out', () => {
  test('FS-10: typing in the search box shows matching files with their paths, and a search with no match says so; on a phone too', async ({ as }) => {
    const { person, api, tag } = await newPerson('Find');
    const root = await myFiles(api);
    const plans = await newFolder(api, root, 'Plans');
    const finance = await newFolder(api, plans.id, 'Finance');
    await putFile(api, finance.id, `Budget 2026 ${tag}.xlsx`, Buffer.alloc(1200, 'b'), 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet');
    await putFile(api, root, `old budget ${tag}.txt`, Buffer.from('old'));
    const folder = await newFolder(api, plans.id, `Budgets ${tag}`);
    await putFile(api, root, `holiday ${tag}.txt`, Buffer.from('not this one'));
    // Somebody else's file with the same words is never found.
    const other = await newPerson('Other');
    await putFile(other.api, await myFiles(other.api), `Budget 2026 ${tag}.xlsx`, Buffer.from('theirs'));

    const { page } = await as(person);
    await page.goto('/drive');
    await expect(searchBox(page)).toBeVisible();
    await searchBox(page).fill(`budg ${tag}`);
    await expect(page).toHaveURL(new RegExp(`/drive/search\\?q=budg(%20|\\+)${tag}$`));
    await expect(page.getByRole('heading', { level: 1, name: 'Search results' })).toBeVisible();
    await expect(page.getByTestId('drive-row')).toHaveCount(3);
    await expect(row(page, `holiday ${tag}.txt`)).toHaveCount(0);
    await expect(row(page, `Budget 2026 ${tag}.xlsx`).getByTestId('drive-row-path')).toHaveText('My files / Plans / Finance');
    await expect(row(page, `old budget ${tag}.txt`).getByTestId('drive-row-path')).toHaveText('My files');
    await expect(row(page, `Budgets ${tag}`).getByTestId('drive-row-path')).toHaveText('My files / Plans');
    await shot(page, 'results-desktop');

    // A result opens as it would in its folder: a file in its viewer, a folder as the folder.
    await row(page, `Budget 2026 ${tag}.xlsx`).getByRole('button', { name: `Budget 2026 ${tag}.xlsx`, exact: true }).click();
    await expect(page.getByRole('dialog', { name: `Budget 2026 ${tag}.xlsx` })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await row(page, `Budgets ${tag}`).getByRole('link', { name: `Budgets ${tag}`, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/drive/folder/${folder.id}$`));

    // No match: the spec's words, with what was typed.
    await page.goto('/drive');
    await searchBox(page).fill(`nothing ${tag}`);
    await expect(page.getByTestId('drive-empty')).toHaveText(`No files or folders called "nothing ${tag}".`);
    await expect(page.getByTestId('drive-row')).toHaveCount(0);
    // The address alone opens the results.
    await page.goto(`/drive/search?q=${encodeURIComponent(`2026 ${tag}`)}`);
    await expect(page.getByTestId('drive-row')).toHaveCount(1);
    await expect(searchBox(page)).toHaveValue(`2026 ${tag}`);

    // On a phone, the search opens from a button.
    const phone = await as(person, { phone: 'android', ...PHONE });
    await phone.page.goto('/drive');
    await phone.page.getByRole('button', { name: 'Search', exact: true }).click();
    await searchBox(phone.page).fill(`budg ${tag}`);
    await expect(phone.page.getByTestId('drive-row')).toHaveCount(3);
    await expect(row(phone.page, `Budget 2026 ${tag}.xlsx`)).toContainText('My files / Plans / Finance');
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'results-phone');
    await searchBox(phone.page).fill(`nothing ${tag}`);
    await expect(phone.page.getByTestId('drive-empty')).toHaveText(`No files or folders called "nothing ${tag}".`);
    await shot(phone.page, 'no-match-phone');
    await api.dispose();
    await other.api.dispose();
  });

  test('FS-11: sorting by Size puts the largest file first with folders still on top, and a reload keeps the sort', async ({ as }) => {
    const { person, api } = await newPerson('Sort');
    const root = await myFiles(api);
    const inner = await newFolder(api, root, 'Zeta folder');
    await newFolder(api, root, 'alpha folder');
    await putFile(api, root, 'small.txt', Buffer.alloc(10, 's'));
    await putFile(api, root, 'big.bin', Buffer.alloc(5000, 'b'), 'application/octet-stream');
    await putFile(api, root, 'mid.txt', Buffer.alloc(500, 'm'));
    await putFile(api, inner.id, 'tiny.txt', Buffer.alloc(1, 't'));
    await putFile(api, inner.id, 'huge.txt', Buffer.alloc(3000, 'h'));

    const { page } = await as(person);
    await page.goto('/drive');
    await expect(row(page, 'big.bin')).toBeVisible();
    await expect(column(page, 'Name')).toHaveAttribute('aria-sort', 'ascending');
    // Size sorts the largest first the first time it is pressed.
    await sortBy(page, 'Size');
    await expect(column(page, 'Size')).toHaveAttribute('aria-sort', 'descending');
    await expect(column(page, 'Name')).toHaveAttribute('aria-sort', 'none');
    await expect.poll(() => rowNames(page)).toEqual(['alpha folder', 'Zeta folder', 'big.bin', 'mid.txt', 'small.txt']);
    await shot(page, 'sorted-by-size');

    await page.reload();
    await expect(row(page, 'big.bin')).toBeVisible();
    await expect(column(page, 'Size')).toHaveAttribute('aria-sort', 'descending');
    await expect.poll(() => rowNames(page)).toEqual(['alpha folder', 'Zeta folder', 'big.bin', 'mid.txt', 'small.txt']);

    // The choice applies in every folder.
    await row(page, 'Zeta folder').getByRole('link', { name: 'Zeta folder', exact: true }).click();
    await expect(row(page, 'tiny.txt')).toBeVisible();
    await expect.poll(() => rowNames(page)).toEqual(['huge.txt', 'tiny.txt']);

    // And the other way, pressing it again.
    await sortBy(page, 'Size');
    await expect(column(page, 'Size')).toHaveAttribute('aria-sort', 'ascending');
    await expect.poll(() => rowNames(page)).toEqual(['tiny.txt', 'huge.txt']);
    await api.dispose();
  });

  test('FS-12: "10.pdf", "2.pdf" and "a.pdf" sort as 2, 10, a by Name', async ({ as }) => {
    const { person, api } = await newPerson('Natural');
    const root = await myFiles(api);
    for (const name of ['a.pdf', '10.pdf', '2.pdf']) await putFile(api, root, name, Buffer.from(name), 'application/pdf');

    const { page } = await as(person);
    await page.goto('/drive');
    await expect(row(page, 'a.pdf')).toBeVisible();
    await expect(column(page, 'Name')).toHaveAttribute('aria-sort', 'ascending');
    await expect.poll(() => rowNames(page)).toEqual(['2.pdf', '10.pdf', 'a.pdf']);
    await sortBy(page, 'Name');
    await expect(column(page, 'Name')).toHaveAttribute('aria-sort', 'descending');
    await expect.poll(() => rowNames(page)).toEqual(['a.pdf', '10.pdf', '2.pdf']);
    await api.dispose();
  });

  test('FS-13: dropping a folder with sub-folders recreates the tree and uploads every file into its place', async ({ as }) => {
    const { person, api } = await newPerson('Tree');
    const root = await myFiles(api);
    const { page } = await as(person);
    await page.goto('/drive');
    await expect(page.getByTestId('drive-empty')).toBeVisible();

    const tree: Node[] = [
      {
        name: 'Trip',
        children: [
          { name: 'notes.txt', body: 'trip notes' },
          { name: 'day1', children: [{ name: 'a.txt', body: 'aaa' }, { name: 'b.txt', body: 'bbbb' }, { name: 'c.txt', body: 'c' }] },
          { name: 'day2', children: [{ name: 'sub', children: [{ name: 'deep.txt', body: 'deep down' }] }] },
          { name: 'empty', children: [] },
        ],
      },
      { name: 'loose.txt', body: 'beside the folder' },
    ];
    const zone = page.getByTestId('drive-zone');
    const drag = await folderTransfer(page, tree);
    await dragOnto(zone, drag);
    await expect(page.getByTestId('drive-drop')).toHaveText('Drop to upload to My files');
    await dropOnto(zone, drag);

    for (const path of ['Trip/notes.txt', 'Trip/day1/a.txt', 'Trip/day1/b.txt', 'Trip/day1/c.txt', 'Trip/day2/sub/deep.txt', 'loose.txt']) {
      await expect(uploadRow(page, path)).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
    }
    await expect(row(page, 'Trip')).toHaveAttribute('data-kind', 'folder');
    await expect(row(page, 'loose.txt')).toBeVisible();
    await shot(page, 'folder-dropped');
    expect(await treeOf(api, root)).toEqual({
      Trip: 'folder',
      'Trip/notes.txt': 10,
      'Trip/day1': 'folder',
      'Trip/day1/a.txt': 3,
      'Trip/day1/b.txt': 4,
      'Trip/day1/c.txt': 1,
      'Trip/day2': 'folder',
      'Trip/day2/sub': 'folder',
      'Trip/day2/sub/deep.txt': 9,
      'Trip/empty': 'folder',
      'loose.txt': 17,
    });

    // Dropped again, the top folder is numbered and the new tree goes under it.
    const again = await folderTransfer(page, [tree[0]]);
    await dropOnto(zone, again);
    await expect(row(page, 'Trip (2)')).toBeVisible({ timeout: 30_000 });
    const trip2 = (await itemsIn(api, root)).find((i) => i.name === 'Trip (2)')!;
    await expect.poll(async () => Object.keys(await treeOf(api, trip2.id)).length, { timeout: 30_000 }).toBe(9);
    await api.dispose();
  });

  test('Upload folder on a laptop uploads a chosen folder’s whole tree', async ({ as }) => {
    const { person, api } = await newPerson('Chosen');
    const root = await myFiles(api);
    const dir = mkdtempSync(join(tmpdir(), 'drive-folder-'));
    try {
      const top = join(dir, 'Reports');
      mkdirSync(join(top, '2026', 'Q4'), { recursive: true });
      writeFileSync(join(top, 'index.txt'), 'index');
      writeFileSync(join(top, '2026', 'year.txt'), 'the year');
      writeFileSync(join(top, '2026', 'Q4', 'december.txt'), 'december!');

      const { page } = await as(person);
      await page.goto('/drive');
      await page.getByRole('main').getByRole('button', { name: 'New', exact: true }).click();
      await expect(page.getByRole('menuitem', { name: 'Upload a folder', exact: true })).toBeVisible();
      await page.keyboard.press('Escape');
      const input = page.locator('input[type="file"][aria-label="Upload a folder"]');
      await expect(input).toHaveAttribute('webkitdirectory', /.*/);
      await input.setInputFiles(top);
      for (const path of ['Reports/index.txt', 'Reports/2026/year.txt', 'Reports/2026/Q4/december.txt']) {
        await expect(uploadRow(page, path)).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
      }
      await expect(row(page, 'Reports')).toBeVisible();
      expect(await treeOf(api, root)).toEqual({
        Reports: 'folder',
        'Reports/index.txt': 5,
        'Reports/2026': 'folder',
        'Reports/2026/year.txt': 8,
        'Reports/2026/Q4': 'folder',
        'Reports/2026/Q4/december.txt': 9,
      });
    } finally {
      rmSync(dir, { recursive: true, force: true });
      await api.dispose();
    }
  });

  test('FS-14: dragging two selected rows onto a folder moves both, and a row dragged onto the path moves it back up', async ({ as }) => {
    const { person, api } = await newPerson('Drag');
    const root = await myFiles(api);
    const archive = await newFolder(api, root, 'Archive');
    await putFile(api, root, 'a.txt', Buffer.from('a'));
    await putFile(api, root, 'b.txt', Buffer.from('b'));
    await putFile(api, root, 'c.txt', Buffer.from('c'));

    const { page } = await as(person);
    await page.goto('/drive');
    await expect(row(page, 'c.txt')).toBeVisible();
    await row(page, 'a.txt').getByRole('checkbox', { name: 'Select a.txt' }).check();
    await row(page, 'b.txt').getByRole('checkbox', { name: 'Select b.txt' }).check();
    await expect(row(page, 'a.txt')).toHaveAttribute('draggable', 'true');
    await row(page, 'a.txt').dragTo(row(page, 'Archive'));
    await expect(row(page, 'a.txt')).toHaveCount(0);
    await expect(row(page, 'b.txt')).toHaveCount(0);
    await expect(row(page, 'c.txt')).toBeVisible();
    expect((await namesIn(api, archive.id)).sort()).toEqual(['a.txt', 'b.txt']);
    expect((await namesIn(api, root)).sort()).toEqual(['Archive', 'c.txt']);

    // Onto the folder path: b.txt goes back up to My files.
    await row(page, 'Archive').getByRole('link', { name: 'Archive', exact: true }).click();
    await expect(row(page, 'b.txt')).toBeVisible();
    await row(page, 'b.txt').dragTo(page.getByRole('navigation', { name: 'Folder path' }).getByRole('link', { name: 'My files' }));
    await expect(row(page, 'b.txt')).toHaveCount(0);
    await expect(row(page, 'a.txt')).toBeVisible();
    expect((await namesIn(api, root)).sort()).toEqual(['Archive', 'b.txt', 'c.txt']);
    await api.dispose();
  });

  test('FS-15: downloading a folder saves a .zip named after it, holding its files at their paths', async ({ as }) => {
    const { person, api } = await newPerson('Zip');
    const root = await myFiles(api);
    const plans = await newFolder(api, root, 'Plans');
    const sub = await newFolder(api, plans.id, 'sub');
    await putFile(api, plans.id, 'top.txt', Buffer.from('at the top of plans'));
    await putFile(api, sub.id, 'inner.txt', Buffer.from('inside the sub-folder'));

    const { page } = await as(person);
    await page.goto('/drive');
    const menu = await openMore(page, 'Plans');
    const download = page.waitForEvent('download');
    await menu.getByRole('menuitem', { name: 'Download', exact: true }).click();
    const saved = await download;
    expect(saved.suggestedFilename()).toBe('Plans.zip');
    const bytes = readFileSync((await saved.path())!);
    // A zip, stored without compression, so the names and the bytes are there as they are.
    expect(bytes.subarray(0, 4)).toEqual(Buffer.from([0x50, 0x4b, 0x03, 0x04]));
    const text = bytes.toString('latin1');
    for (const s of ['top.txt', 'sub/inner.txt', 'at the top of plans', 'inside the sub-folder']) expect(text).toContain(s);
    expect(text).not.toContain('Plans/top.txt');

    // The same from the selection bar.
    await row(page, 'Plans').getByRole('checkbox', { name: 'Select Plans' }).check();
    const fromBar = page.waitForEvent('download');
    await page.getByTestId('selection-bar').getByRole('button', { name: 'Download', exact: true }).click();
    expect((await fromBar).suggestedFilename()).toMatch(/\.zip$/);
    await api.dispose();
  });

  test('FS-16: the phone shows no Upload folder choice', async ({ as }) => {
    const { person, api } = await newPerson('NoFolder');
    await putFile(api, await myFiles(api), 'a.txt', Buffer.from('a'));
    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as(person, { phone: 'android', theme, ...PHONE });
      await page.goto('/drive');
      await expect(row(page, 'a.txt')).toBeVisible();
      // New on a phone offers a folder and files, never a whole folder.
      await page.getByTestId('drive-new-fab').click();
      await expect(page.getByRole('menuitem', { name: 'Upload files', exact: true })).toBeVisible();
      await expect(page.getByRole('menuitem', { name: 'Upload a folder' })).toHaveCount(0);
      await expect(page.getByText('Upload a folder')).toHaveCount(0);
      await page.keyboard.press('Escape');
      await expect(page.locator('input[webkitdirectory]')).toHaveCount(0);
      expect(await scrollsSideways(page)).toBe(false);
      await shot(page, `phone-no-folder-upload-${theme}`);
    }
    // A laptop has it.
    const { page } = await as(person);
    await page.goto('/drive');
    await page.getByRole('main').getByRole('button', { name: 'New', exact: true }).click();
    await expect(page.getByRole('menuitem', { name: 'Upload a folder', exact: true })).toBeVisible();
    await expect(page.locator('input[webkitdirectory]')).toHaveCount(1);
    await api.dispose();
  });
});
