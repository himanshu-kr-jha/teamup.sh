import { readFileSync } from 'node:fs';
import { request, type JSHandle, type Locator, type Page } from '@playwright/test';
import { Api, BASE_URL } from './support/api';
import { genuine } from './support/content';
import { expect, test, type Session } from './support/fixtures';
import { accountEntry } from './support/frame';
import { layoutProblems } from './support/layout';
import { apiAs, ensureMember, iso } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// TeamUp Drive, stage 2: My files (.scratch/drive/spec.md section 2, criteria
// MF-26 to MF-35, and the browser halves of MF-13 and MF-14). Written before
// the build; the routes, test ids, labels and words the spec leaves open are in
// .scratch/drive/stage-2-test-contract.md.
//
// Every test makes its own new person, so each starts from an empty My files,
// no test depends on another, and nobody else's storage is touched.

const SHOTS = 'test-results/drive-myfiles';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };
const GB = 1073741824;
const MORE_SPACE = ' Delete files in Drive or empty its trash, or ask an administrator for more space.';
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

/** Sizes as the server writes them (files.HumanBytes), to compare with the screen. */
function formatBytes(n: number): string {
  for (const [size, name] of [[GB, 'GB'], [1 << 20, 'MB'], [1 << 10, 'KB']] as const) {
    if (n >= size) {
      const v = n / size;
      if (v >= 10) return `${Math.round(v)} ${name}`;
      return `${v.toFixed(1).replace(/\.0$/, '')} ${name}`;
    }
  }
  return `${n} bytes`;
}

/** Leaves out console errors a step caused on purpose, once it is done. */
function forgive(session: Session, ...patterns: RegExp[]) {
  for (let i = session.problems.length - 1; i >= 0; i--) {
    if (patterns.some((p) => p.test(session.problems[i]))) session.problems.splice(i, 1);
  }
}

let serial = 0;

/** A new member of the organization, signed in through the API, with an empty Drive. */
async function newPerson(first: string): Promise<{ person: Person & { key: string }; id: string; api: Api }> {
  const stamp = `${Date.now()}${serial++}`;
  const person = { key: `drive-${first.toLowerCase()}-${stamp}`, name: `${first} Drive`, email: `drive-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api };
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
async function putFile(api: Api, parentId: string, name: string, bytes: Buffer, contentType: string): Promise<Item> {
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

async function namesIn(api: Api, folderId: string): Promise<string[]> {
  const view = await api.get(`/drive/folders/${folderId}`);
  return (view.items as Item[]).map((i) => i.name);
}

/** A row of the list, by the item's exact name. */
const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
const uploadInput = (page: Page) => page.locator('input[type="file"][aria-label="Upload files"]');
const panel = (page: Page) => page.getByRole('region', { name: 'Uploads' });
const uploadRow = (page: Page, name: string) => panel(page).locator(`[data-testid="upload-row"][data-name="${name}"]`);

async function openMore(page: Page, name: string) {
  await row(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
  return page.getByRole('menu');
}

/** A real one-page PDF, with the cross-reference offsets a reader checks. */
function onePagePdf(text: string): Buffer {
  const body = `BT /F1 20 Tf 30 90 Td (${text}) Tj ET`;
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 180] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>',
    `<< /Length ${body.length} >>\nstream\n${body}\nendstream`,
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  let out = '%PDF-1.4\n';
  const offsets: number[] = [];
  objects.forEach((o, i) => {
    offsets.push(out.length);
    out += `${i + 1} 0 obj\n${o}\nendobj\n`;
  });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const o of offsets) out += `${String(o).padStart(10, '0')} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return Buffer.from(out, 'latin1');
}

/** Two seconds of changing colours, recorded by the browser as a real WebM. */
async function shortVideo(page: Page): Promise<Buffer> {
  const b64 = await page.evaluate(async () => {
    const canvas = document.createElement('canvas');
    canvas.width = 160;
    canvas.height = 120;
    const g = canvas.getContext('2d')!;
    const recorder = new MediaRecorder(canvas.captureStream(25), { mimeType: 'video/webm' });
    const chunks: Blob[] = [];
    recorder.ondataavailable = (e) => chunks.push(e.data);
    const stopped = new Promise((resolve) => (recorder.onstop = resolve));
    let frame = 0;
    const paint = setInterval(() => {
      g.fillStyle = `hsl(${(frame++ * 25) % 360} 70% 50%)`;
      g.fillRect(0, 0, 160, 120);
    }, 40);
    recorder.start(200);
    await new Promise((r) => setTimeout(r, 2000));
    recorder.stop();
    await stopped;
    clearInterval(paint);
    const bytes = new Uint8Array(await new Blob(chunks, { type: 'video/webm' }).arrayBuffer());
    let s = '';
    for (const b of bytes) s += String.fromCharCode(b);
    return btoa(s);
  });
  return Buffer.from(b64, 'base64');
}

type Dropped = { name: string; type: string; base64: string };

/** Files as a drag from a folder carries them, built in the page. */
function transfer(page: Page, files: Dropped[]): Promise<JSHandle<DataTransfer>> {
  return page.evaluateHandle((list) => {
    const data = new DataTransfer();
    for (const f of list) {
      const bytes = Uint8Array.from(atob(f.base64), (c) => c.charCodeAt(0));
      data.items.add(new File([bytes], f.name, { type: f.type }));
    }
    return data;
  }, files);
}
const text = (name: string, body: string): Dropped => ({ name, type: 'text/plain', base64: Buffer.from(body).toString('base64') });

async function dragOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragenter', { dataTransfer });
  await target.dispatchEvent('dragover', { dataTransfer });
}
async function dropOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragover', { dataTransfer });
  await target.dispatchEvent('drop', { dataTransfer });
}

/** "Deleted forever on 16 January 2027", for the day the server says. */
function deletesOnLabel(deletesOn: string): string {
  return `Deleted forever on ${new Date(deletesOn).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' })}`;
}

test.describe('Drive stage 2: My files', () => {
  test('MF-26: Drive is in the sidebar after Tasks, and under More on a phone, whose five tabs keep their words whole at 360 pixels', async ({ as }) => {
    const { person } = await newPerson('Nav');
    const { page } = await as(person);
    await page.goto('/chat');
    const main = page.getByRole('navigation', { name: 'Main' });
    const hrefs = await main.getByRole('link').evaluateAll((links) => links.map((a) => a.getAttribute('href')));
    expect(hrefs).toContain('/drive');
    expect(hrefs.indexOf('/drive')).toBe(hrefs.indexOf('/tasks') + 1);
    const link = main.getByRole('link', { name: 'Drive' });
    await expect(link).toBeVisible();
    await expect(link).toHaveAttribute('title', 'Drive (G then D)');
    await link.click();
    await expect(page).toHaveURL(/\/drive$/);
    await expect(page.getByRole('heading', { level: 1, name: 'My files' })).toBeVisible();
    await shot(page, 'sidebar-desktop-light');

    const phone = await as(person, { phone: 'android', width: 360, height: 800 });
    await phone.page.goto('/chat');
    const bar = phone.page.getByRole('navigation', { name: 'Sections', exact: true });
    const tabs = await bar.locator('a, button').evaluateAll((links) =>
      links.map((a) => {
        const box = a.getBoundingClientRect();
        // The tab's own words: the child that holds neither the icon (with its
        // unread badge) nor the words only a screen reader hears.
        const label = [...a.children].find(
          (s): s is HTMLElement => s instanceof HTMLElement && !s.querySelector('svg') && !!s.textContent?.trim() && !s.classList.contains('sr-only')
        );
        const words = label ? label.getBoundingClientRect() : box;
        return {
          href: a.getAttribute('href'),
          left: box.left,
          right: box.right,
          labelLeft: words.left,
          labelRight: words.right,
          clipped: label ? label.scrollWidth > label.clientWidth + 1 : true,
          text: label?.textContent?.trim() ?? '',
        };
      })
    );
    const inOrder = [...tabs].sort((a, b) => a.left - b.left);
    // Round one's new look: somebody without a mailbox has Activity as a tab, and More holds Drive.
    expect(inOrder.map((t) => t.href)).toEqual(['/activity', '/chat', '/meetings', '/tasks', null]);
    expect(inOrder.map((t) => t.text)).toEqual(['Activity', 'Chat', 'Meetings', 'Tasks', 'More']);
    for (const [i, t] of inOrder.entries()) {
      expect(t.clipped, `${t.text} is cut off`).toBe(false);
      // The words sit inside their own tab, and the tabs inside the screen.
      expect(t.labelLeft, `${t.text} starts inside its tab`).toBeGreaterThanOrEqual(t.left - 0.5);
      expect(t.labelRight, `${t.text} ends inside its tab`).toBeLessThanOrEqual(t.right + 0.5);
      if (i > 0) expect(t.left, `${t.text} does not overlap the tab before it`).toBeGreaterThanOrEqual(inOrder[i - 1].right - 0.5);
    }
    expect(inOrder[0].left).toBeGreaterThanOrEqual(0);
    expect(inOrder[inOrder.length - 1].right).toBeLessThanOrEqual(360);
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'tabs-phone-360');
    await (await accountEntry(phone.page, 'Drive')).click();
    await expect(phone.page).toHaveURL(/\/drive$/);
  });

  test('MF-27: a new person sees the My files empty state with Upload and New folder, on a laptop and on a phone in the dark', async ({ as }) => {
    const { person } = await newPerson('Empty');
    const { page } = await as(person);
    await page.goto('/drive');
    const empty = page.getByTestId('drive-empty');
    await expect(empty).toContainText('Nothing here yet. Upload files or drop them here.');
    await expect(empty.getByRole('button', { name: 'Upload', exact: true })).toBeVisible();
    await expect(empty.getByRole('button', { name: 'New folder', exact: true })).toBeVisible();
    await expect(page.getByTestId('drive-row')).toHaveCount(0);
    const sections = page.getByRole('navigation', { name: 'Drive sections' });
    await expect(sections.getByRole('link', { name: 'My files' })).toHaveAttribute('aria-current', 'page');
    await expect(sections.getByRole('link', { name: 'Trash' })).toBeVisible();
    await expect(page.getByTestId('drive-storage')).toContainText('of 5 GB used');
    await shot(page, 'empty-desktop-light');

    const phone = await as(person, { phone: 'android', theme: 'dark', ...PHONE });
    await phone.page.goto('/drive');
    await expect(phone.page.getByTestId('drive-empty')).toContainText('Nothing here yet. Upload files or drop them here.');
    await expect(phone.page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'Trash' })).toBeVisible();
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'empty-phone-dark');

    // The trash's own empty state.
    await phone.page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'Trash' }).click();
    await expect(phone.page).toHaveURL(/\/drive\/trash$/);
    await expect(phone.page.getByTestId('drive-empty')).toHaveText('The trash is empty. Things in the trash are deleted forever after 30 days.');
    await shot(phone.page, 'trash-empty-phone-dark');
  });

  test('MF-28: choosing three files uploads all three, the panel shows each finishing, and the list shows them without a reload', async ({ as }) => {
    const { person, api } = await newPerson('Many');
    const { page } = await as(person);
    await page.goto('/drive');
    await expect(page.getByTestId('drive-empty')).toBeVisible();
    const names = ['first.txt', 'second.txt', 'third.txt'];
    await uploadInput(page).setInputFiles(names.map((name, i) => ({ name, mimeType: 'text/plain', buffer: Buffer.alloc(1000 * (i + 1), 'm') })));

    await expect(panel(page)).toBeVisible();
    for (const name of names) {
      await expect(uploadRow(page, name)).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
      await expect(row(page, name)).toBeVisible();
    }
    await shot(page, 'uploaded-three');
    await expect(row(page, 'second.txt')).toContainText(formatBytes(2000));
    expect((await namesIn(api, await myFiles(api))).sort()).toEqual(names);
    // It closes by itself five seconds after the last one finished.
    await expect(panel(page)).toHaveCount(0, { timeout: 15_000 });
    await api.dispose();
  });

  test('MF-29: dropping two files on the list uploads them into the open folder, and one dropped on a folder row goes into that folder', async ({ as }) => {
    const { person, api } = await newPerson('Drop');
    const root = await myFiles(api);
    const plans = await newFolder(api, root, 'Plans');
    const inner = await newFolder(api, plans.id, 'Inner');
    await putFile(api, plans.id, 'already.txt', Buffer.from('here'), 'text/plain');

    const { page } = await as(person);
    await page.goto(`/drive/folder/${plans.id}`);
    await expect(row(page, 'already.txt')).toBeVisible();
    const zone = page.getByTestId('drive-zone');
    const two = await transfer(page, [text('dropped-a.txt', 'aaa'), text('dropped-b.txt', 'bbbb')]);

    await dragOnto(row(page, 'already.txt'), two);
    await expect(page.getByTestId('drive-drop')).toHaveText('Drop to upload to Plans');
    await shot(page, 'dragging');
    await dropOnto(zone, two);
    await expect(page.getByTestId('drive-drop')).toHaveCount(0);
    await expect(row(page, 'dropped-a.txt')).toBeVisible({ timeout: 30_000 });
    await expect(row(page, 'dropped-b.txt')).toBeVisible({ timeout: 30_000 });
    expect((await namesIn(api, plans.id)).sort()).toEqual(['Inner', 'already.txt', 'dropped-a.txt', 'dropped-b.txt']);

    const one = await transfer(page, [text('into-inner.txt', 'inner')]);
    await dragOnto(row(page, 'Inner'), one);
    await expect(row(page, 'Inner')).toHaveAttribute('data-drop-target', 'true');
    await expect(page.getByTestId('drive-drop')).toHaveText('Drop to upload to Inner');
    await dropOnto(row(page, 'Inner'), one);
    await expect(uploadRow(page, 'into-inner.txt')).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
    await expect(row(page, 'into-inner.txt')).toHaveCount(0);
    expect(await namesIn(api, inner.id)).toEqual(['into-inner.txt']);
    await api.dispose();
  });

  test('MF-30: a picture opens in the lightbox, a PDF in the PDF viewer, a video plays, and a zip shows its panel with Download', async ({ as }) => {
    const { person, api } = await newPerson('View');
    const root = await myFiles(api);
    const { page } = await as(person);
    await page.goto('/drive');
    const video = await shortVideo(page);
    await putFile(api, root, 'a-picture.png', PICTURE, 'image/png');
    await putFile(api, root, 'b-picture.png', PICTURE, 'image/png');
    await putFile(api, root, 'plan.pdf', onePagePdf('Quarterly plan'), 'application/pdf');
    await putFile(api, root, 'clip.webm', video, 'video/webm');
    const zip = await putFile(api, root, 'bundle.zip', Buffer.alloc(2048, 'z'), 'application/zip');
    await page.reload();

    // A picture: the lightbox, and the right arrow goes to the next picture in the folder.
    await row(page, 'a-picture.png').getByRole('button', { name: 'a-picture.png', exact: true }).click();
    const lightbox = page.getByRole('dialog', { name: 'a-picture.png' });
    await expect(lightbox).toBeVisible();
    await expect.poll(() => lightbox.getByRole('img', { name: 'a-picture.png' }).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expect(page).toHaveURL(/\/drive\/f\/[0-9a-f-]{36}$/);
    await shot(page, 'lightbox');
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('dialog', { name: 'b-picture.png' })).toBeVisible();
    await page.keyboard.press('ArrowLeft');
    await expect(page.getByRole('dialog', { name: 'a-picture.png' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page).toHaveURL(/\/drive$/);

    // A PDF: the PDF viewer draws its page.
    await row(page, 'plan.pdf').getByRole('button', { name: 'plan.pdf', exact: true }).click();
    const viewer = page.getByRole('dialog', { name: 'plan.pdf' });
    await expect(viewer.getByTestId('pdf-page').first()).toHaveAttribute('data-drawn', 'true', { timeout: 30_000 });
    await shot(page, 'pdf');
    await viewer.getByRole('button', { name: 'Close' }).click();

    // A video: it loads from its link and plays.
    await row(page, 'clip.webm').getByRole('button', { name: 'clip.webm', exact: true }).click();
    const player = page.getByRole('dialog', { name: 'clip.webm' }).locator('video');
    await expect.poll(() => player.evaluate((v: HTMLVideoElement) => v.readyState), { timeout: 20_000 }).toBeGreaterThanOrEqual(2);
    await player.evaluate((v: HTMLVideoElement) => {
      v.muted = true;
      return v.play();
    });
    await expect.poll(() => player.evaluate((v: HTMLVideoElement) => v.currentTime), { timeout: 10_000 }).toBeGreaterThan(0);
    await page.keyboard.press('Escape');

    // Anything else: a panel with the name, size and owner, and Download.
    await row(page, 'bundle.zip').getByRole('button', { name: 'bundle.zip', exact: true }).click();
    const info = page.getByRole('dialog', { name: 'bundle.zip' });
    await expect(info.getByTestId('drive-file-panel')).toContainText('bundle.zip');
    await expect(info.getByTestId('drive-file-panel')).toContainText(formatBytes(2048));
    await expect(info.getByTestId('drive-file-panel')).toContainText(person.name);
    await expect(page).toHaveURL(new RegExp(`/drive/f/${zip.id}$`));
    await shot(page, 'file-panel');
    const download = page.waitForEvent('download');
    await info.getByRole('button', { name: 'Download', exact: true }).click();
    expect((await download).suggestedFilename()).toBe('bundle.zip');

    // The address of an open file opens it again, over its folder.
    await page.goto(`/drive/f/${zip.id}`);
    await expect(page.getByRole('dialog', { name: 'bundle.zip' })).toBeVisible();
    await expect(row(page, 'plan.pdf')).toBeVisible();
    await api.dispose();
  });

  test('MF-31: renaming with F2, making a folder, and moving a file through the folder picker each show at once', async ({ as }) => {
    const { person, api } = await newPerson('Tidy');
    const root = await myFiles(api);
    await putFile(api, root, 'notes.txt', Buffer.from('minutes of the meeting'), 'text/plain');
    const { page } = await as(person);
    await page.goto('/drive');
    await expect(row(page, 'notes.txt')).toBeVisible();

    // F2 on the focused row renames it.
    await row(page, 'notes.txt').focus();
    await page.keyboard.press('F2');
    const rename = page.getByRole('dialog', { name: 'Rename notes.txt' });
    await expect(rename.getByRole('textbox', { name: 'Name' })).toHaveValue('notes.txt');
    await rename.getByRole('textbox', { name: 'Name' }).fill('minutes.txt');
    await rename.getByRole('button', { name: 'Rename', exact: true }).click();
    await expect(rename).toHaveCount(0);
    await expect(row(page, 'minutes.txt')).toBeVisible();
    await expect(row(page, 'notes.txt')).toHaveCount(0);

    // New folder.
    await page.getByRole('main').getByRole('button', { name: 'New', exact: true }).click();
    await page.getByRole('menuitem', { name: 'New folder', exact: true }).click();
    const create = page.getByRole('dialog', { name: 'New folder' });
    await create.getByRole('textbox', { name: 'Name' }).fill('Plans');
    await create.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(create).toHaveCount(0);
    await expect(row(page, 'Plans')).toBeVisible();
    await expect(row(page, 'Plans')).toHaveAttribute('data-kind', 'folder');

    // A bad name is said beside the field, and nothing is sent.
    await page.getByRole('main').getByRole('button', { name: 'New', exact: true }).click();
    await page.getByRole('menuitem', { name: 'New folder', exact: true }).click();
    await create.getByRole('textbox', { name: 'Name' }).fill('a/b');
    await create.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(create.getByTestId('name-error')).toHaveText('A name cannot contain /.');
    await expect(create.getByRole('textbox', { name: 'Name' })).toHaveAttribute('aria-invalid', 'true');
    await create.getByRole('button', { name: 'Cancel', exact: true }).click();

    // Move, through the folder picker.
    const menu = await openMore(page, 'minutes.txt');
    await menu.getByRole('menuitem', { name: 'Move', exact: true }).click();
    const move = page.getByRole('dialog', { name: 'Move minutes.txt' });
    await move.getByTestId('folder-picker').getByRole('button', { name: 'Plans', exact: true }).click();
    await shot(page, 'move-picker');
    await move.getByRole('button', { name: 'Move here', exact: true }).click();
    await expect(move).toHaveCount(0);
    await expect(row(page, 'minutes.txt')).toHaveCount(0);
    await row(page, 'Plans').getByRole('link', { name: 'Plans', exact: true }).click();
    await expect(page).toHaveURL(/\/drive\/folder\/[0-9a-f-]{36}$/);
    await expect(row(page, 'minutes.txt')).toBeVisible();
    const path = page.getByRole('navigation', { name: 'Folder path' });
    await expect(path.getByRole('link', { name: 'My files' })).toBeVisible();
    await expect(path.getByText('Plans', { exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByTestId('drive-empty')).toHaveCount(0);
    await shot(page, 'in-plans');

    // Enter on a focused folder row opens it.
    await path.getByRole('link', { name: 'My files' }).click();
    await row(page, 'Plans').focus();
    await page.keyboard.press('Enter');
    await expect(row(page, 'minutes.txt')).toBeVisible();
    await api.dispose();
  });

  test('MF-32: Move to trash offers Undo, which brings the file back; otherwise it is in Trash with the day it is deleted forever', async ({ as }) => {
    const { person, api } = await newPerson('Trash');
    const root = await myFiles(api);
    await putFile(api, root, 'old.txt', Buffer.from('old'), 'text/plain');
    await putFile(api, root, 'keep.txt', Buffer.from('keep'), 'text/plain');
    const { page } = await as(person);
    await page.goto('/drive');

    // Delete on the focused row, then Undo.
    await row(page, 'old.txt').focus();
    await page.keyboard.press('Delete');
    await expect(row(page, 'old.txt')).toHaveCount(0);
    await expect(page.getByText('Moved to trash.', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    await expect(row(page, 'old.txt')).toBeVisible();
    expect(await namesIn(api, root)).toContain('old.txt');

    // From its menu, and left there.
    await (await openMore(page, 'old.txt')).getByRole('menuitem', { name: 'Move to trash', exact: true }).click();
    await expect(row(page, 'old.txt')).toHaveCount(0);
    await expect(page.getByText('Moved to trash.', { exact: true })).toBeVisible();
    const trash = (await api.get('/drive/trash')).items as { id: string; name: string; deletesOn: string }[];
    expect(trash.map((t) => t.name)).toEqual(['old.txt']);

    await page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'Trash' }).click();
    await expect(page).toHaveURL(/\/drive\/trash$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Trash' })).toBeVisible();
    await expect(row(page, 'old.txt')).toContainText(deletesOnLabel(trash[0].deletesOn));
    await expect(row(page, 'keep.txt')).toHaveCount(0);
    await shot(page, 'trash-desktop-light');

    // Restore puts it back where it was.
    await row(page, 'old.txt').getByRole('button', { name: 'Restore old.txt', exact: true }).click();
    await expect(row(page, 'old.txt')).toHaveCount(0);
    await expect(page.getByTestId('drive-empty')).toBeVisible();
    await page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'My files' }).click();
    await expect(row(page, 'old.txt')).toBeVisible();
    await api.dispose();
  });

  test('the trash deletes forever on request, one thing or all of it, after asking', async ({ as }) => {
    const { person, api } = await newPerson('Forever');
    const root = await myFiles(api);
    const a = await putFile(api, root, 'gone-a.txt', Buffer.alloc(300, 'a'), 'text/plain');
    const b = await putFile(api, root, 'gone-b.txt', Buffer.alloc(200, 'b'), 'text/plain');
    await api.post('/drive/items/trash', { ids: [a.id, b.id] });
    expect((await api.get('/storage/me')).breakdown.trash).toBe(500);

    const { page } = await as(person, { theme: 'dark' });
    await page.goto('/drive/trash');
    await (await openMore(page, 'gone-a.txt')).getByRole('menuitem', { name: 'Delete forever', exact: true }).click();
    const one = page.getByRole('alertdialog', { name: 'Delete gone-a.txt forever?' });
    await one.getByRole('button', { name: 'Delete forever', exact: true }).click();
    await expect(one).toHaveCount(0);
    await expect(row(page, 'gone-a.txt')).toHaveCount(0);
    await shot(page, 'trash-desktop-dark');

    await page.getByRole('button', { name: 'Empty trash', exact: true }).click();
    const all = page.getByRole('alertdialog', { name: 'Empty the trash?' });
    await all.getByRole('button', { name: 'Empty trash', exact: true }).click();
    await expect(page.getByTestId('drive-empty')).toHaveText('The trash is empty. Things in the trash are deleted forever after 30 days.');
    const me = await api.get('/storage/me');
    expect(me.breakdown.trash).toBe(0);
    expect(me.usedBytes).toBe(0);
    await api.dispose();
  });

  test('MF-33: an upload over the quota shows its refusal in the panel with See storage, and the file is not in the list', async ({ as }) => {
    const { person, id, api } = await newPerson('Full');
    const admin = await apiAs('owner');
    try {
      await admin.put(`/storage/people/${id}`, { mode: 'custom', quotaBytes: 1000 });
      const { page } = await as(person);
      await page.goto('/drive');
      await uploadInput(page).setInputFiles([
        { name: 'small.txt', mimeType: 'text/plain', buffer: Buffer.alloc(400, 's') },
        { name: 'report.pdf', mimeType: 'application/pdf', buffer: genuine('report.pdf', Buffer.alloc(3000, 'r')) },
      ]);
      const refused = uploadRow(page, 'report.pdf');
      await expect(refused).toHaveAttribute('data-status', 'failed', { timeout: 30_000 });
      await expect(refused.getByTestId('upload-error')).toContainText(`report.pdf is ${formatBytes(3000)}, and you have `);
      await expect(refused.getByTestId('upload-error')).toContainText(MORE_SPACE.trim());
      await expect(refused.getByRole('link', { name: 'See storage' })).toHaveAttribute('href', '/settings?tab=storage');
      await expect(uploadRow(page, 'small.txt')).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
      await expect(row(page, 'small.txt')).toBeVisible();
      await expect(row(page, 'report.pdf')).toHaveCount(0);
      expect(await namesIn(api, await myFiles(api))).toEqual(['small.txt']);
      // A refusal stays until it has been read.
      await page.waitForTimeout(6000);
      await expect(panel(page)).toBeVisible();
      await shot(page, 'quota-refusal');
      await refused.getByRole('link', { name: 'See storage' }).click();
      await expect(page).toHaveURL(/\/settings\?tab=storage/);
    } finally {
      await admin.put(`/storage/people/${id}`, { mode: 'default' });
      await admin.dispose();
      await api.dispose();
    }
  });

  test('MF-34: on a phone the list fits, every row has More with Rename, Move, Download and Move to trash, and Upload stays clear of the tabs', async ({ as }) => {
    const { person, api } = await newPerson('Phone');
    const root = await myFiles(api);
    await newFolder(api, root, 'Quarterly reports for the board');
    await putFile(api, root, 'A rather long file name for a narrow screen, final version.pdf', onePagePdf('long'), 'application/pdf');
    await putFile(api, root, 'photo.png', PICTURE, 'image/png');

    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as(person, { phone: 'android', theme, ...PHONE });
      await page.goto('/drive');
      await expect(row(page, 'photo.png')).toBeVisible();
      expect(await scrollsSideways(page)).toBe(false);
      expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);
      for (const name of ['A rather long file name for a narrow screen, final version.pdf', 'photo.png']) {
        const box = (await row(page, name).boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
        // Name on one line, size and date on the next.
        await expect(row(page, name)).toContainText(formatBytes(name === 'photo.png' ? PICTURE.length : onePagePdf('long').length));
        // On a phone More opens a sheet from the foot of the screen, with the actions as buttons.
        await row(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
        const sheet = page.getByRole('dialog', { name });
        for (const item of ['Open', 'Rename', 'Move', 'Download', 'Move to trash']) {
          await expect(sheet.getByRole('button', { name: item, exact: true })).toBeVisible();
        }
        if (theme === 'dark' && name === 'photo.png') await shot(page, 'phone-menu-dark');
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog')).toHaveCount(0);
      }
      const fab = page.getByTestId('drive-new-fab');
      await expect(fab).toBeVisible();
      await expect(fab).toHaveAccessibleName('New');
      const button = (await fab.boundingBox())!;
      const tabs = (await page.getByRole('navigation', { name: 'Sections', exact: true }).boundingBox())!;
      expect(button.y + button.height).toBeLessThanOrEqual(tabs.y);
      expect(button.x + button.width).toBeLessThanOrEqual(PHONE.width);
      await shot(page, `phone-${theme}`);
    }
    await api.dispose();
  });

  test('MF-35: What’s new shows the Drive entry under the Drive area', async ({ as }) => {
    const { page } = await as('pat');
    await page.goto('/whats-new');
    const drive = page.getByTestId('whats-new-change').filter({ has: page.locator('[title="Drive"]') });
    await expect(drive.first()).toBeVisible();
    // Later Drive updates link to their own pages (Shared with me), so look for the one that opens Drive itself.
    await expect(drive.getByRole('link', { name: /Try it/ }).and(page.locator('[href="/drive"]')).first()).toBeVisible();
    await drive.first().scrollIntoViewIfNeeded();
    await shot(page, 'whats-new');
  });

  test('a folder that cannot be loaded says so, and Try again loads it', async ({ as }) => {
    const { person } = await newPerson('Retry');
    const session = await as(person);
    const { page } = session;
    let failures = 1;
    await page.route(/\/api\/drive\/folders\/[^/?]+$/, async (route) => {
      if (failures-- > 0) return route.fulfill({ status: 500, body: '{"error":"down"}', contentType: 'application/json' });
      return route.fallback();
    });
    await page.goto('/drive');
    await expect(page.getByText('Could not load this folder.', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Try again', exact: true }).click();
    await expect(page.getByTestId('drive-empty')).toBeVisible();
    forgive(session, /status of 500/);
  });

  test('MF-13: without a session every Drive route is 401, and a guest’s meeting token opens none of them', async () => {
    const owner = await apiAs('owner');
    const signedOut = await request.newContext({ baseURL: BASE_URL });
    try {
      for (const path of ['/drive/spaces', '/drive/trash', `/drive/folders/${crypto.randomUUID()}`]) {
        expect((await signedOut.get(`/api${path}`)).status(), path).toBe(401);
      }
      expect((await signedOut.post('/api/drive/folders', { data: { parentId: crypto.randomUUID(), name: 'x' } })).status()).toBe(401);

      const created = await owner.post('/meetings', {
        title: `Drive guest ${Date.now()}`,
        startsAt: iso(new Date(Date.now() + 10 * 60_000)),
        endsAt: iso(new Date(Date.now() + 40 * 60_000)),
        inviteeIds: [],
      });
      const link = await owner.put(`/calls/${created.meeting.id}/guest-link`, { enabled: true });
      const token = JSON.stringify(link).match(/\/join\/([A-Za-z0-9_-]{20,})/)?.[1];
      expect(token, 'the guest link carries a token').toBeTruthy();
      const asGuest = { headers: { Authorization: `Bearer ${token}` } };
      expect((await signedOut.get('/api/drive/spaces', asGuest)).status()).toBe(401);
      expect((await signedOut.get(`/api/drive/spaces?token=${token}`)).status()).toBe(401);
      expect((await signedOut.get(`/api/guest/${token}/drive/spaces`)).status()).toBe(404);
      expect((await signedOut.get(`/api/guest/${token}/drive`)).status()).toBe(404);
    } finally {
      await signedOut.dispose();
      await owner.dispose();
    }
  });

  test('MF-14: a deactivated member’s next Drive request is 401', async () => {
    const { id, api } = await newPerson('Leaver');
    const admin = await apiAs('owner');
    try {
      expect(await api.status('get', '/drive/spaces')).toBe(200);
      await admin.del(`/users/${id}`);
      expect(await api.status('get', '/drive/spaces')).toBe(401);
    } finally {
      await admin.dispose();
      await api.dispose();
    }
  });
});
