import { readFileSync } from 'node:fs';
import { type Locator, type Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { apiAs, ensureMember, idOf } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// The image carousel, the owner's decision of 19 December 2026: a picture
// opened anywhere steps through every picture of the place it was opened from
// (the conversation, the task's comments, the meeting chat, the Drive folder),
// in the order they are on the screen, without closing it and clicking the
// next. Previous and next at the sides, gone at the ends rather than wrapping,
// the arrow keys, a swipe on a phone, and "2 of 3" beside the filename.
//
// Every test makes its own people, each with a name used nowhere else, so no
// test depends on another and nobody else's conversations or Drive are touched.

const SHOTS = 'test-results/image-carousel';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

let serial = 0;

type Someone = { person: Person & { key: string }; id: string; api: Api; name: string; tag: string };

/** A new member with a name nobody else has, signed in through the API. */
async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const tag = Number(stamp).toString(36).slice(-5).toLowerCase();
  const name = `${first} Carousel${tag.toUpperCase()}`;
  const person = { key: `carousel-${first.toLowerCase()}-${stamp}`, name, email: `carousel-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name, tag };
}

/** Uploads a picture as the composer does: ask for a URL, PUT the bytes, record it. Returns the attachment's id. */
async function upload(api: Api, category: 'chat' | 'tasks', refId: string, filename: string): Promise<string> {
  const up = await api.post('/files/upload-url', { category, refId, filename, contentType: 'image/png', size: PICTURE.length });
  const put = await api.ctx.put(up.uploadUrl, { data: PICTURE, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${filename}: ${put.status()} ${await put.text()}`);
  const recorded = await api.post('/files/record', { category, refId, objectKey: up.objectKey, filename, contentType: 'image/png', size: PICTURE.length });
  return recorded.id as string;
}

/** A message in a conversation carrying pictures, as a person sends one. */
async function sendPictures(api: Api, channelId: string, content: string, filenames: string[]) {
  const ids: string[] = [];
  for (const f of filenames) ids.push(await upload(api, 'chat', channelId, f));
  await api.post(`/channels/${channelId}/messages`, { content, tempId: `pics-${Date.now()}-${serial++}`, attachmentIds: ids });
}

/** A private group channel of the two of them, named after the tag. */
async function channelOf(owner: Someone, other: Someone): Promise<string> {
  const ch = await owner.api.post('/channels', { type: 'group', name: `carousel-${owner.tag}` });
  await owner.api.post(`/channels/${ch.id}/members`, { userId: other.id });
  return ch.id as string;
}

/** Puts a picture into a Drive folder the way the page does: ask, PUT the bytes, complete. */
async function putDriveFile(api: Api, parentId: string, name: string, bytes: Buffer, contentType: string) {
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

/** The pictures' open buttons inside `within`, by filename, in the order they are on the screen. */
async function picturesOnScreen(within: Locator, pattern: RegExp): Promise<string[]> {
  const labels = await within
    .getByRole('button', { name: pattern })
    .evaluateAll((els) => els.map((el) => el.getAttribute('aria-label') ?? ''));
  return labels.map((l) => l.replace(/^Open /, ''));
}

const viewer = (page: Page) => page.getByTestId('image-lightbox');
const position = (page: Page) => page.getByTestId('lightbox-position');

/** The viewer is on `name`, at `at`, and the picture itself has arrived. */
async function showing(page: Page, name: string, at: string) {
  const dialog = page.getByRole('dialog', { name });
  await expect(dialog).toBeVisible();
  await expect(position(page)).toHaveText(at);
  await expect
    .poll(() => dialog.getByRole('img', { name }).evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth), { timeout: 15_000 })
    .toBeGreaterThan(0);
}

/** A finger across the picture, as a phone's browser reports it. */
async function swipe(page: Page, from: number, to: number) {
  const stage = page.getByTestId('lightbox-stage');
  const box = (await stage.boundingBox())!;
  const y = box.y + box.height / 2;
  const touch = { pointerType: 'touch', pointerId: 7, isPrimary: true, clientY: y };
  await stage.dispatchEvent('pointerdown', { ...touch, clientX: from });
  await stage.dispatchEvent('pointermove', { ...touch, clientX: (from + to) / 2 });
  await stage.dispatchEvent('pointerup', { ...touch, clientX: to });
}

test.describe('Image carousel: stepping through the pictures of a place', () => {
  test('IC-1: in a conversation, three pictures over two messages step in screen order, stop at the ends, and close with Escape', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bob = await newPerson('Bob');
    const channelId = await channelOf(ann, bob);
    const t = ann.tag;
    try {
      await sendPictures(ann.api, channelId, `the first picture ${t}`, [`older-${t}.png`]);
      await sendPictures(bob.api, channelId, `two more ${t}`, [`newer-a-${t}.png`, `newer-b-${t}.png`]);

      const { page } = await as(ann.person);
      await page.goto(`/chat/${channelId}`);
      const pattern = new RegExp(`^Open (older|newer-a|newer-b)-${t}\\.png$`);
      await expect(page.getByRole('button', { name: pattern })).toHaveCount(3, { timeout: 30_000 });
      const order = await picturesOnScreen(page.locator('body'), pattern);
      // The oldest message is at the top, so its picture comes first.
      expect(order).toHaveLength(3);
      expect(order[0]).toBe(`older-${t}.png`);

      // The middle one opens at its place, with who sent it and when.
      await page.getByRole('button', { name: `Open ${order[1]}`, exact: true }).click();
      await showing(page, order[1], '2 of 3');
      await expect(page.getByTestId('lightbox-sent')).toContainText(bob.name);
      await expect(viewer(page).getByRole('button', { name: 'Previous image' })).toBeVisible();
      await expect(viewer(page).getByRole('button', { name: 'Next image' })).toBeVisible();
      await expect(viewer(page).getByRole('button', { name: 'Download' })).toBeVisible();
      await shot(page, 'chat-middle');

      // The arrows step, and the newer picture below is next.
      await viewer(page).getByRole('button', { name: 'Next image' }).click();
      await showing(page, order[2], '3 of 3');
      // The last has no next, and the right arrow key does not wrap round.
      await expect(viewer(page).getByRole('button', { name: 'Next image' })).toHaveCount(0);
      await page.keyboard.press('ArrowRight');
      await expect(page.getByRole('dialog', { name: order[2] })).toBeVisible();
      await expect(position(page)).toHaveText('3 of 3');

      // The keys step back to the first, which has no previous.
      await page.keyboard.press('ArrowLeft');
      await showing(page, order[1], '2 of 3');
      await page.keyboard.press('ArrowLeft');
      await showing(page, order[0], '1 of 3');
      await expect(page.getByTestId('lightbox-sent')).toContainText(ann.name);
      await expect(viewer(page).getByRole('button', { name: 'Previous image' })).toHaveCount(0);
      await page.keyboard.press('ArrowLeft');
      await expect(position(page)).toHaveText('1 of 3');
      // Said politely to a screen reader as it changes.
      await expect(viewer(page).locator('[aria-live="polite"]')).toHaveText(`Image 1 of 3: ${order[0]}`);

      // Tab stays inside the viewer.
      for (let i = 0; i < 5; i++) {
        await page.keyboard.press('Tab');
        expect(await viewer(page).evaluate((el) => el.contains(document.activeElement))).toBe(true);
      }

      // On a laptop the arrows have room of their own beside the picture.
      await viewer(page).getByRole('button', { name: 'Next image' }).click();
      await showing(page, order[1], '2 of 3');
      const picture = (await viewer(page).getByRole('img', { name: order[1] }).boundingBox())!;
      const previous = (await viewer(page).getByRole('button', { name: 'Previous image' }).boundingBox())!;
      const next = (await viewer(page).getByRole('button', { name: 'Next image' }).boundingBox())!;
      expect(previous.x + previous.width).toBeLessThanOrEqual(picture.x + 1);
      expect(next.x).toBeGreaterThanOrEqual(picture.x + picture.width - 1);

      // A picture sent while it is open joins the count; the one on screen stays.
      await sendPictures(bob.api, channelId, `one more ${t}`, [`newest-${t}.png`]);
      await expect(position(page)).toHaveText('2 of 4', { timeout: 30_000 });
      await expect(page.getByRole('dialog', { name: order[1] })).toBeVisible();

      await page.keyboard.press('Escape');
      await expect(page.getByRole('dialog')).toHaveCount(0);
    } finally {
      await ann.api.dispose();
      await bob.api.dispose();
    }
  });

  test("IC-2: a task's comments step through their pictures, and one viewer is open at a time", async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const task = await owner.post('/tasks', { title: `Carousel ${stamp}`, assigneeId: idOf('alice') });
    try {
      for (const [i, name] of [`site-1-${stamp}.png`, `site-2-${stamp}.png`].entries()) {
        const id = await upload(owner, 'tasks', task.id, name);
        await owner.post(`/tasks/${task.id}/comments`, { content: `photo ${i + 1} ${stamp}`, attachmentIds: [id] });
      }
      const { page } = await as('owner');
      await page.goto(`/tasks/${task.id}`);
      const comments = page.getByTestId('task-comments');
      const pattern = new RegExp(`^Open site-\\d-${stamp}\\.png$`);
      await expect(comments.getByRole('button', { name: pattern })).toHaveCount(2, { timeout: 30_000 });
      const order = await picturesOnScreen(comments, pattern);
      expect(order).toEqual([`site-1-${stamp}.png`, `site-2-${stamp}.png`]);

      await comments.getByRole('button', { name: `Open ${order[0]}`, exact: true }).click();
      await showing(page, order[0], '1 of 2');
      await expect(page.getByRole('dialog')).toHaveCount(1);
      await expect(viewer(page).getByRole('button', { name: 'Previous image' })).toHaveCount(0);
      await page.keyboard.press('ArrowRight');
      await showing(page, order[1], '2 of 2');
      await expect(page.getByRole('dialog')).toHaveCount(1);
      await shot(page, 'task-comments');

      // Clicking the space around the picture closes it, as before.
      await page.getByTestId('lightbox-stage').click({ position: { x: 5, y: 5 } });
      await expect(page.getByRole('dialog')).toHaveCount(0);
    } finally {
      await owner.del(`/tasks/${task.id}`).catch(() => {});
      await owner.dispose();
    }
  });

  test('IC-3: a Drive folder steps through its pictures in the list’s order, leaving other files out', async ({ as }) => {
    const ann = await newPerson('Dri');
    try {
      const root = (await ann.api.get('/drive/spaces')).myFiles as string;
      for (const name of ['beta.png', 'alpha.png', 'gamma.png']) await putDriveFile(ann.api, root, name, PICTURE, 'image/png');
      await putDriveFile(ann.api, root, 'between.txt', Buffer.from('words'), 'text/plain');

      const { page } = await as(ann.person);
      await page.goto('/drive');
      const rows = page.getByTestId('drive-row');
      await expect(rows).toHaveCount(4, { timeout: 30_000 });
      const listed = await rows.evaluateAll((els) => els.map((el) => el.getAttribute('data-name') ?? ''));
      const order = listed.filter((n) => n.endsWith('.png'));
      expect(order).toHaveLength(3);

      const row = (name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
      await row(order[1]).getByRole('button', { name: order[1], exact: true }).click();
      await showing(page, order[1], '2 of 3');
      await viewer(page).getByRole('button', { name: 'Next image' }).click();
      await showing(page, order[2], '3 of 3');
      await expect(viewer(page).getByRole('button', { name: 'Next image' })).toHaveCount(0);
      await viewer(page).getByRole('button', { name: 'Previous image' }).click();
      await viewer(page).getByRole('button', { name: 'Previous image' }).click();
      await showing(page, order[0], '1 of 3');
      await shot(page, 'drive-folder');
      await page.keyboard.press('Escape');
      await expect(page.getByRole('dialog')).toHaveCount(0);
    } finally {
      await ann.api.dispose();
    }
  });

  for (const theme of ['light', 'dark'] as const) {
    test(`IC-4: on a phone in the ${theme}, a swipe steps, the arrows are small, and nothing scrolls sideways`, async ({ as }) => {
      const ann = await newPerson('Pho');
      const bob = await newPerson('Ne');
      const channelId = await channelOf(ann, bob);
      const t = ann.tag;
      try {
        await sendPictures(ann.api, channelId, `phone one ${t}`, [`p1-${t}.png`]);
        await sendPictures(ann.api, channelId, `phone two ${t}`, [`p2-${t}.png`, `p3-${t}.png`]);

        const { page } = await as(ann.person, { phone: 'android', theme, ...PHONE });
        await page.goto(`/chat/${channelId}`);
        const pattern = new RegExp(`^Open p\\d-${t}\\.png$`);
        await expect(page.getByRole('button', { name: pattern })).toHaveCount(3, { timeout: 30_000 });
        const order = await picturesOnScreen(page.locator('body'), pattern);
        expect(order[0]).toBe(`p1-${t}.png`);

        await page.getByRole('button', { name: `Open ${order[1]}`, exact: true }).click();
        await showing(page, order[1], '2 of 3');
        expect(await scrollsSideways(page)).toBe(false);
        expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);

        // The arrows are small and inside the screen.
        for (const label of ['Previous image', 'Next image']) {
          const box = (await viewer(page).getByRole('button', { name: label }).boundingBox())!;
          expect(box.width).toBeLessThanOrEqual(40);
          expect(box.x).toBeGreaterThanOrEqual(0);
          expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
        }
        // The top bar keeps the filename, the count, Download and Close on one line.
        const bar = (await position(page).boundingBox())!;
        expect(bar.x + bar.width).toBeLessThanOrEqual(PHONE.width);
        await shot(page, `phone-${theme}`);

        // Swiped to the left: the next picture. To the right: back again.
        await swipe(page, 300, 80);
        await showing(page, order[2], '3 of 3');
        await swipe(page, 80, 300);
        await showing(page, order[1], '2 of 3');
        await swipe(page, 80, 300);
        await showing(page, order[0], '1 of 3');
        // At the first, a swipe to the right does nothing, and the viewer stays open.
        await swipe(page, 80, 300);
        await expect(page.getByRole('dialog', { name: order[0] })).toBeVisible();
        await expect(position(page)).toHaveText('1 of 3');
        // A short or up-and-down drag is not a swipe.
        await swipe(page, 200, 180);
        await expect(position(page)).toHaveText('1 of 3');
        expect(await scrollsSideways(page)).toBe(false);

        await viewer(page).getByRole('button', { name: 'Close' }).click();
        await expect(page.getByRole('dialog')).toHaveCount(0);
      } finally {
        await ann.api.dispose();
        await bob.api.dispose();
      }
    });
  }
});
