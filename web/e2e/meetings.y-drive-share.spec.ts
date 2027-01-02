import { type Page } from '@playwright/test';
import { Api, BASE_URL } from './support/api';
import { expect, test, type Session } from './support/fixtures';
import { activity } from './support/frame';
import { layoutProblems } from './support/layout';
import { ensureMember } from './support/meetings';
import { PASSWORD, type Person } from './support/people';

// TeamUp Drive, stage 4: Sharing (.scratch/drive/spec.md section 4, criteria
// SH-16 to SH-20). Written before the build; the routes, test ids, labels and
// words the spec leaves open are in .scratch/drive/stage-4-test-contract.md.
//
// Every test makes its own people (Ann shares, Bee is shared with, Cid has no
// access), each with a name used nowhere else, so the person picker finds
// exactly one, no test depends on another, and nobody else's Drive is touched.

const SHOTS = 'test-results/drive-share';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };
const NOT_FOUND = 'This file does not exist, or you do not have access to it. Ask the person who sent you the link.';
const LINK_SWITCH = /^Anyone in .+ with the link can view$/;

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

/** Leaves out console errors a step caused on purpose, once it is done. */
function forgive(session: Session, ...patterns: RegExp[]) {
  for (let i = session.problems.length - 1; i >= 0; i--) {
    if (patterns.some((p) => p.test(session.problems[i]))) session.problems.splice(i, 1);
  }
}

let serial = 0;

type Someone = { person: Person & { key: string }; id: string; api: Api; name: string };

/** A new member with a name nobody else has, signed in through the API, with an empty Drive. */
async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const tag = Number(stamp).toString(36).slice(-5).toUpperCase();
  const name = `${first} Share${tag}`;
  const person = { key: `share-${first.toLowerCase()}-${stamp}`, name, email: `share-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name };
}

interface Item {
  id: string;
  kind: 'file' | 'folder';
  name: string;
}

async function myFiles(api: Api): Promise<string> {
  return (await api.get('/drive/spaces')).myFiles as string;
}

async function newFolder(api: Api, parentId: string, name: string): Promise<Item> {
  return api.post('/drive/folders', { parentId, name });
}

/** Puts a file into a folder the way the page does: ask, PUT the bytes, complete. */
async function putFile(api: Api, parentId: string, name: string, body: string): Promise<Item> {
  const bytes = Buffer.from(body);
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType: 'text/plain' });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

type Grant = { userId?: string; teamId?: string; role: 'viewer' | 'editor' };

/** Replaces an item's own grants and sets its link access, as PUT /sharing does. */
function share(api: Api, itemId: string, grants: Grant[], linkAccess: 'none' | 'viewer' = 'none') {
  return api.put(`/drive/items/${itemId}/sharing`, { grants, linkAccess });
}

/** Ann's folder "Plans" with a file and an empty folder in it. */
async function plansOf(ann: Someone) {
  const root = await myFiles(ann.api);
  const plans = await newFolder(ann.api, root, 'Plans');
  const brief = await putFile(ann.api, plans.id, 'brief.txt', 'the brief');
  const empty = await newFolder(ann.api, plans.id, 'Drafts');
  return { root, plans, brief, empty };
}

/** A row of the list, by the item's exact name. */
const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
const sections = (page: Page) => page.getByRole('navigation', { name: 'Drive sections' });

async function openMore(page: Page, name: string) {
  await row(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
  return page.getByRole('menu');
}

/** Opens the sharing dialog of a row from its More menu, which on a phone is a sheet of actions. */
async function openShare(page: Page, name: string) {
  if ((page.viewportSize()?.width ?? 1280) < 640) {
    await row(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true }).click();
    await page.getByRole('dialog', { name }).getByRole('button', { name: 'Share', exact: true }).click();
  } else {
    const menu = await openMore(page, name);
    await menu.getByRole('menuitem', { name: 'Share', exact: true }).click();
  }
  const dialog = page.getByRole('dialog', { name: `Share ${name}` });
  await expect(dialog).toBeVisible();
  // Settled, not part way through its opening animation, so its box can be measured. An animation
  // cancelled on the way (the loading rows give way to the people) has nothing left to wait for.
  await dialog.evaluate((el) => Promise.all(el.getAnimations({ subtree: true }).map((a) => a.finished.catch(() => undefined))));
  return dialog;
}

const shareRow = (page: Page, name: string) => page.locator(`[data-testid="share-row"][data-name="${name}"]`);

test.describe('Drive stage 4: Sharing', () => {
  test('SH-16: Ann shares a folder with Bee as Editor; the notification opens it, and Bee finds it under Shared with me with Ann’s name', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const { plans } = await plansOf(ann);

    const { page } = await as(ann.person);
    await page.goto('/drive');
    await expect(row(page, 'Plans')).toBeVisible();
    await expect(row(page, 'Plans').getByTestId('shared-icon')).toHaveCount(0);
    const dialog = await openShare(page, 'Plans');
    await expect(dialog.getByTestId('share-owner')).toContainText(ann.name);
    await expect(dialog.getByTestId('share-owner')).toContainText('Owner');
    await expect(dialog.getByRole('switch', { name: LINK_SWITCH })).toHaveAttribute('aria-checked', 'false');

    const picker = dialog.getByRole('combobox', { name: 'Add people or teams' });
    await picker.fill(bee.name);
    await page.getByRole('option', { name: new RegExp(`^${bee.name}`) }).click();
    await expect(shareRow(page, bee.name)).toBeVisible();
    const role = dialog.getByRole('combobox', { name: `Role for ${bee.name}` });
    await expect(role).toHaveValue('viewer');
    await role.selectOption({ label: 'Editor' });
    await shot(page, 'dialog-desktop-light');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row(page, 'Plans').getByTestId('shared-icon')).toBeVisible();
    await expect(row(page, 'Plans').getByTestId('shared-icon')).toHaveAttribute('aria-label', 'Shared');

    const saved = await ann.api.get(`/drive/items/${plans.id}/sharing`);
    expect(saved.grants).toEqual([expect.objectContaining({ user: expect.objectContaining({ id: bee.id }), role: 'editor', inherited: false })]);

    // Bee is told, and the notification opens the folder.
    const b = await as(bee.person);
    await b.page.goto('/chat');
    await activity(b.page).click();
    const note = b.page.getByText(`${ann.name} shared Plans with you`);
    await expect(note).toBeVisible();
    await shot(b.page, 'notification');
    await note.click();
    await expect(b.page).toHaveURL(new RegExp(`/drive/folder/${plans.id}$`));
    await expect(b.page.getByRole('heading', { level: 1, name: 'Plans' })).toBeVisible();
    // An editor may upload here.
    await expect(b.page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toBeVisible();

    // And under Shared with me, with who shared it and Bee's role.
    await sections(b.page).getByRole('link', { name: 'Shared with me' }).click();
    await expect(b.page).toHaveURL(/\/drive\/shared$/);
    await expect(b.page.getByRole('heading', { level: 1, name: 'Shared with me' })).toBeVisible();
    await expect(sections(b.page).getByRole('link', { name: 'Shared with me' })).toHaveAttribute('aria-current', 'page');
    const listed = row(b.page, 'Plans');
    await expect(listed).toContainText(ann.name);
    await expect(listed).toContainText('Editor');
    await expect(b.page.getByTestId('drive-row')).toHaveCount(1);
    await shot(b.page, 'shared-with-me-desktop-light');
    await listed.getByRole('link', { name: 'Plans', exact: true }).click();
    await expect(b.page).toHaveURL(new RegExp(`/drive/folder/${plans.id}$`));

    // Somebody nothing was shared with sees the empty state.
    const cid = await newPerson('Cid');
    const c = await as(cid.person, { theme: 'dark' });
    await c.page.goto('/drive/shared');
    await expect(c.page.getByTestId('drive-empty')).toHaveText('Nothing has been shared with you yet.');
    await shot(c.page, 'shared-with-me-empty-dark');
    await Promise.all([ann.api.dispose(), bee.api.dispose(), cid.api.dispose()]);
  });

  test('SH-17: Bee, as a viewer, sees no Upload, New folder, Rename, Move or Move to trash on the shared folder', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const { plans, empty } = await plansOf(ann);
    await share(ann.api, plans.id, [{ userId: bee.id, role: 'viewer' }]);

    const { page } = await as(bee.person);
    await page.goto(`/drive/folder/${plans.id}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Plans' })).toBeVisible();
    await expect(row(page, 'brief.txt')).toBeVisible();
    await expect(page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Upload', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'New folder', exact: true })).toHaveCount(0);
    await expect(page.locator('input[type="file"][aria-label="Upload files"]')).toHaveCount(0);
    // Nor Upload a folder (stage 3), and no row can be picked up to drag it elsewhere.
    await expect(page.getByRole('menuitem', { name: 'Upload a folder', exact: true })).toHaveCount(0);
    await expect(page.locator('input[type="file"][aria-label="Upload a folder"]')).toHaveCount(0);
    await expect(row(page, 'brief.txt')).not.toHaveAttribute('draggable', 'true');

    // A file's menu offers Download and nothing that changes it.
    const menu = await openMore(page, 'brief.txt');
    await expect(menu.getByRole('menuitem', { name: 'Download', exact: true })).toBeVisible();
    for (const item of ['Rename', 'Move', 'Move to trash', 'Share']) {
      await expect(menu.getByRole('menuitem', { name: item, exact: true })).toHaveCount(0);
    }
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toHaveCount(0);

    // A folder's menu, if it has one, has none of them either.
    const folderMore = row(page, 'Drafts').getByRole('button', { name: 'More actions for Drafts', exact: true });
    if (await folderMore.count()) {
      await folderMore.click();
      for (const item of ['Rename', 'Move', 'Move to trash', 'Share']) {
        await expect(page.getByRole('menu').getByRole('menuitem', { name: item, exact: true })).toHaveCount(0);
      }
      await page.keyboard.press('Escape');
    }

    // Selecting offers Download only.
    await row(page, 'brief.txt').getByRole('checkbox', { name: 'Select brief.txt' }).check();
    const bar = page.getByTestId('selection-bar');
    await expect(bar.getByRole('button', { name: 'Download', exact: true })).toBeVisible();
    await expect(bar.getByRole('button', { name: 'Move', exact: true })).toHaveCount(0);
    await expect(bar.getByRole('button', { name: 'Move to trash', exact: true })).toHaveCount(0);
    await shot(page, 'viewer-desktop-light');
    await row(page, 'brief.txt').getByRole('checkbox', { name: 'Select brief.txt' }).uncheck();

    // The keys that change things do nothing for a viewer.
    await row(page, 'brief.txt').focus();
    await page.keyboard.press('F2');
    await expect(page.getByRole('dialog', { name: 'Rename brief.txt' })).toHaveCount(0);
    await page.keyboard.press('Delete');
    await expect(page.getByText('Moved to trash.')).toHaveCount(0);
    await expect(row(page, 'brief.txt')).toBeVisible();

    // An empty folder says only that it is empty.
    await page.goto(`/drive/folder/${empty.id}`);
    await expect(page.getByTestId('drive-empty')).toHaveText('This folder is empty.');
    await expect(page.getByRole('button', { name: 'Upload', exact: true })).toHaveCount(0);
    await expect(page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toHaveCount(0);

    // A phone shows no upload button either.
    const phone = await as(bee.person, { phone: 'android', theme: 'dark', ...PHONE });
    await phone.page.goto(`/drive/folder/${plans.id}`);
    await expect(row(phone.page, 'brief.txt')).toBeVisible();
    await expect(phone.page.getByTestId('drive-new-fab')).toHaveCount(0);
    expect(await scrollsSideways(phone.page)).toBe(false);
    await shot(phone.page, 'viewer-phone-dark');

    expect(await ann.api.get(`/drive/folders/${plans.id}`).then((v) => (v.items as Item[]).map((i) => i.name).sort())).toEqual(['Drafts', 'brief.txt']);
    await Promise.all([ann.api.dispose(), bee.api.dispose()]);
  });

  test('SH-18: Copy link copies the folder’s address and says so; Bee opening it lands on the folder, signed in or not', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const { plans, brief } = await plansOf(ann);
    await share(ann.api, plans.id, [{ userId: bee.id, role: 'viewer' }]);

    const a = await as(ann.person);
    await a.context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await a.page.goto('/drive');
    const dialog = await openShare(a.page, 'Plans');
    await dialog.getByRole('button', { name: 'Copy link', exact: true }).click();
    await expect(a.page.getByText('Link copied.')).toBeVisible();
    const origin = new URL(BASE_URL).origin;
    const copied = await a.page.evaluate(() => navigator.clipboard.readText());
    expect(copied).toBe(`${origin}/drive/folder/${plans.id}`);
    await shot(a.page, 'link-copied');
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    // A file's link is its own address.
    await a.page.goto(`/drive/folder/${plans.id}`);
    const fileDialog = await openShare(a.page, 'brief.txt');
    await fileDialog.getByRole('button', { name: 'Copy link', exact: true }).click();
    expect(await a.page.evaluate(() => navigator.clipboard.readText())).toBe(`${origin}/drive/f/${brief.id}`);
    await fileDialog.getByRole('button', { name: 'Cancel', exact: true }).click();

    const b = await as(bee.person);
    await b.page.goto(copied.slice(origin.length));
    await expect(b.page).toHaveURL(new RegExp(`/drive/folder/${plans.id}$`));
    await expect(b.page.getByRole('heading', { level: 1, name: 'Plans' })).toBeVisible();
    await expect(row(b.page, 'brief.txt')).toBeVisible();

    // Signed out, the link goes to the sign-in page and comes back after.
    const out = await as(bee.person, { signedOut: true });
    await out.page.goto(copied.slice(origin.length));
    await expect(out.page).toHaveURL(/\/login\?next=/);
    await out.page.getByLabel('Email').fill(bee.person.email);
    await out.page.getByLabel('Password').fill(bee.person.password);
    await out.page.getByRole('button', { name: /^sign in$/i }).click();
    await expect(out.page).toHaveURL(new RegExp(`/drive/folder/${plans.id}$`), { timeout: 30_000 });
    await expect(out.page.getByRole('heading', { level: 1, name: 'Plans' })).toBeVisible();
    await Promise.all([ann.api.dispose(), bee.api.dispose()]);
  });

  test('SH-19: Cid, without access, sees the not-found page without the folder’s name; once Ann turns on link access his reload opens it read-only', async ({ as }) => {
    const ann = await newPerson('Ann');
    const cid = await newPerson('Cid');
    const { plans, brief } = await plansOf(ann);

    const c = await as(cid.person);
    await c.page.goto(`/drive/folder/${plans.id}`);
    const missing = c.page.getByTestId('drive-not-found');
    await expect(missing).toHaveText(NOT_FOUND);
    const words = (await c.page.locator('body').innerText()).toString();
    expect(words).not.toContain('Plans');
    expect(words).not.toContain('brief.txt');
    expect(words).not.toContain(ann.name);
    await shot(c.page, 'not-found');
    await c.page.goto(`/drive/f/${brief.id}`);
    await expect(c.page.getByTestId('drive-not-found')).toHaveText(NOT_FOUND);
    expect(await c.page.locator('body').innerText()).not.toContain('brief.txt');
    forgive(c, /status of 404/);

    // Ann turns on link access in the dialog.
    const a = await as(ann.person);
    await a.page.goto('/drive');
    const dialog = await openShare(a.page, 'Plans');
    const link = dialog.getByRole('switch', { name: LINK_SWITCH });
    await link.click();
    await expect(link).toHaveAttribute('aria-checked', 'true');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect((await ann.api.get(`/drive/items/${plans.id}/sharing`)).linkAccess).toBe('viewer');
    await expect(row(a.page, 'Plans').getByTestId('shared-icon')).toBeVisible();

    await c.page.goto(`/drive/folder/${plans.id}`);
    await c.page.reload();
    await expect(c.page.getByRole('heading', { level: 1, name: 'Plans' })).toBeVisible();
    await expect(row(c.page, 'brief.txt')).toBeVisible();
    await expect(c.page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toHaveCount(0);
    await expect(c.page.getByRole('button', { name: 'New folder', exact: true })).toHaveCount(0);
    const menu = await openMore(c.page, 'brief.txt');
    await expect(menu.getByRole('menuitem', { name: 'Download', exact: true })).toBeVisible();
    for (const item of ['Rename', 'Move', 'Move to trash']) {
      await expect(menu.getByRole('menuitem', { name: item, exact: true })).toHaveCount(0);
    }
    await c.page.keyboard.press('Escape');
    await shot(c.page, 'link-read-only');

    // A link does not put it in Cid's Shared with me.
    await c.page.goto('/drive/shared');
    await expect(c.page.getByTestId('drive-empty')).toHaveText('Nothing has been shared with you yet.');
    await Promise.all([ann.api.dispose(), cid.api.dispose()]);
  });

  test('SH-20: on a phone the sharing dialog is a full-screen sheet with nothing cut off, in light and dark', async ({ as }) => {
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const cid = await newPerson('Cid');
    const { plans } = await plansOf(ann);
    await share(ann.api, plans.id, [{ userId: bee.id, role: 'editor' }]);
    await share(ann.api, (await ann.api.get(`/drive/folders/${plans.id}`)).items.find((i: Item) => i.name === 'brief.txt').id, [{ userId: cid.id, role: 'viewer' }]);

    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as(ann.person, { phone: 'android', theme, ...PHONE });
      await page.goto(`/drive/folder/${plans.id}`);
      await expect(row(page, 'brief.txt')).toBeVisible();
      const dialog = await openShare(page, 'brief.txt');

      // Who has access: Cid on the file itself, Bee greyed from Plans.
      await expect(shareRow(page, cid.name)).toBeVisible();
      await expect(shareRow(page, cid.name).getByRole('button', { name: `Remove ${cid.name}`, exact: true })).toBeVisible();
      const inherited = shareRow(page, bee.name);
      await expect(inherited).toHaveAttribute('data-inherited', 'true');
      await expect(inherited).toContainText('from Plans');
      await expect(inherited.getByRole('button', { name: `Remove ${bee.name}` })).toHaveCount(0);
      await expect(inherited.getByRole('combobox', { name: `Role for ${bee.name}` })).toBeDisabled();

      // A full-screen sheet: the whole screen, and everything in it inside the screen.
      const box = (await dialog.boundingBox())!;
      expect(box.x).toBeLessThanOrEqual(0.5);
      expect(box.y).toBeLessThanOrEqual(0.5);
      expect(box.width).toBeGreaterThanOrEqual(PHONE.width - 1);
      expect(box.height).toBeGreaterThanOrEqual(PHONE.height - 1);
      for (const control of [
        dialog.getByRole('combobox', { name: 'Add people or teams' }),
        dialog.getByRole('switch', { name: LINK_SWITCH }),
        dialog.getByRole('button', { name: 'Copy link', exact: true }),
        dialog.getByRole('button', { name: 'Save', exact: true }),
        dialog.getByRole('button', { name: 'Cancel', exact: true }),
      ]) {
        await control.scrollIntoViewIfNeeded();
        await expect(control).toBeInViewport({ ratio: 1 });
        const b = (await control.boundingBox())!;
        expect(b.x).toBeGreaterThanOrEqual(0);
        expect(b.x + b.width).toBeLessThanOrEqual(PHONE.width);
      }
      expect(await scrollsSideways(page)).toBe(false);
      expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);
      await dialog.getByRole('combobox', { name: 'Add people or teams' }).scrollIntoViewIfNeeded();
      await shot(page, `dialog-phone-${theme}`);

      // The picker's suggestions fit too.
      await dialog.getByRole('combobox', { name: 'Add people or teams' }).fill(cid.name.split(' ')[0]);
      await expect(page.getByRole('option').first()).toBeVisible();
      expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);
      await shot(page, `picker-phone-${theme}`);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);
    }
    await Promise.all([ann.api.dispose(), bee.api.dispose(), cid.api.dispose()]);
  });
});
