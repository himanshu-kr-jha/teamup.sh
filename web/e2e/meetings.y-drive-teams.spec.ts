import { type Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test, type Session } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { ensureMember } from './support/meetings';
import { OWNER, PASSWORD, type Person } from './support/people';
import { sectionLink } from './support/settings';

// TeamUp Drive, stage 5: Team folders and the organization folder
// (.scratch/drive/spec.md section 5, criteria TF-10, TF-11, TF-12, TF-16 and
// TF-17). Written before the build; the routes, test ids, labels and words the
// spec leaves open are in .scratch/drive/stage-5-test-contract.md.
//
// Every test makes its own people and its own teams, each with a name used
// nowhere else, and deletes its teams at the end, handing any folder with
// files to one of its own people, so nobody else's Drive changes. Nothing here
// puts anything in the organization folder: TF-12 needs it empty.

const SHOTS = 'test-results/drive-teams';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };
const NOT_FOUND = 'This file does not exist, or you do not have access to it. Ask the person who sent you the link.';
const ORG_EMPTY = 'Nothing here yet. Files your organization shares with everybody appear here.';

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

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
/** A sentence with an apostrophe in it, which may be written ' or ’. */
const words = (sentence: string) => new RegExp(`^${escape(sentence).replace(/'/g, "['’]")}$`);

let serial = 0;
const tagOf = () => Number(`${Date.now()}${serial++}`).toString(36).slice(-5).toUpperCase();

type Someone = { person: Person & { key: string }; id: string; api: Api; name: string };

/** A new member with a name nobody else has, signed in through the API, with an empty Drive. */
async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const name = `${first} Teams${Number(stamp).toString(36).slice(-5).toUpperCase()}`;
  const person = { key: `teams-${first.toLowerCase()}-${stamp}`, name, email: `teams-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name };
}

type Team = { id: string; name: string };

/** A team made by the organization's owner, with these members and, if given, a manager. */
async function newTeam(owner: Api, word: string, members: Someone[], manager?: Someone): Promise<Team> {
  const team = await owner.post('/teams', { name: `${word} ${tagOf()}`, description: '', ...(manager ? { managerId: manager.id } : {}) });
  for (const m of members) await owner.post(`/teams/${team.id}/members`, { userId: m.id });
  return { id: team.id, name: team.name };
}

/** Deletes a team, giving its folder (if it has files) to one of the test's own people. */
async function dropTeam(owner: Api, team: Team, to: Someone) {
  await owner.status('delete', `/teams/${team.id}?folderTo=${to.id}`);
}

interface Spaces {
  myFiles: string;
  teams: { teamId: string; name: string; rootId: string }[];
  organization: string;
}

const spacesOf = (api: Api): Promise<Spaces> => api.get('/drive/spaces');

async function teamRoot(api: Api, team: Team): Promise<string> {
  const found = (await spacesOf(api)).teams.find((t) => t.teamId === team.id);
  if (!found) throw new Error(`${team.name} is not among the spaces`);
  return found.rootId;
}

/** Puts a file into a folder the way the page does: ask, PUT the bytes, complete. */
async function putFile(api: Api, parentId: string, name: string, size: number): Promise<{ id: string; name: string }> {
  const bytes = Buffer.alloc(size, 't');
  const up = await api.post('/drive/uploads', { parentId, filename: name, size, contentType: 'text/plain' });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

/** A row of the list, by the item's exact name. */
const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
const sections = (page: Page) => page.getByRole('navigation', { name: 'Drive sections' });
const uploadInput = (page: Page) => page.locator('input[type="file"][aria-label="Upload files"]');
const giveTo = /^Give the team['’]s folder to$/;

test.describe('Drive stage 5: Team folders and the organization folder', () => {
  test('TF-10: a member on two teams sees both under Team folders and the Organization entry; a member on no team sees no Team folders heading', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const alpha = await newTeam(owner, 'Alpha', [ann]);
    const beta = await newTeam(owner, 'Beta', [ann]);
    const spaces = await spacesOf(ann.api);
    const orgName = (await owner.get('/org')).name as string;
    try {
      const { page } = await as(ann.person);
      await page.goto('/drive');
      const nav = sections(page);
      await expect(nav.getByRole('heading', { name: 'Team folders' })).toBeVisible();
      for (const team of [alpha, beta]) {
        const root = spaces.teams.find((t) => t.teamId === team.id)!.rootId;
        await expect(nav.getByRole('link', { name: team.name, exact: true })).toHaveAttribute('href', `/drive/folder/${root}`);
      }
      await expect(nav.getByRole('link', { name: 'Organization', exact: true })).toHaveAttribute('href', `/drive/folder/${spaces.organization}`);
      await shot(page, 'sections-desktop-light');

      // A team's folder opens from it, named after the team, with its empty state.
      await nav.getByRole('link', { name: alpha.name, exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/drive/folder/${spaces.teams.find((t) => t.teamId === alpha.id)!.rootId}$`));
      await expect(page.getByRole('heading', { level: 1, name: alpha.name })).toBeVisible();
      await expect(nav.getByRole('link', { name: alpha.name, exact: true })).toHaveAttribute('aria-current', 'page');
      // An editor's empty state also holds Upload and New folder, as My files' does (MF-27), so the sentence starts it.
      const teamEmpty = words(`Nothing in ${alpha.name}'s folder yet. Everybody on the team can add files here.`).source.replace(/\$$/, '');
      await expect(page.getByTestId('drive-empty')).toHaveText(new RegExp(teamEmpty));
      await expect(page.getByRole('button', { name: 'Upload', exact: true }).first()).toBeVisible();
      await expect(page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toBeVisible();
      await shot(page, 'team-empty-desktop-light');

      // The organization folder opens from its entry.
      await nav.getByRole('link', { name: 'Organization', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/drive/folder/${spaces.organization}$`));
      await expect(page.getByRole('heading', { level: 1, name: orgName })).toBeVisible();
      await expect(nav.getByRole('link', { name: 'Organization', exact: true })).toHaveAttribute('aria-current', 'page');

      // On a phone, the same entries, and nothing scrolls sideways.
      const phone = await as(ann.person, { phone: 'android', ...PHONE });
      await phone.page.goto('/drive');
      const phoneNav = sections(phone.page);
      await expect(phoneNav.getByRole('heading', { name: 'Team folders' })).toHaveCount(1);
      for (const name of [alpha.name, beta.name, 'Organization']) {
        const link = phoneNav.getByRole('link', { name, exact: true });
        await link.scrollIntoViewIfNeeded();
        // Shown whole inside the row that scrolls: its edges may differ from the row's only by subpixel rounding,
        // which is why this is measured rather than asked of toBeInViewport({ ratio: 1 }).
        const box = (await link.boundingBox())!;
        const row = (await phoneNav.locator('[data-scroll-x]').boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(row.x - 0.5);
        expect(box.x + box.width).toBeLessThanOrEqual(row.x + row.width + 0.5);
        expect(box.y).toBeGreaterThanOrEqual(row.y - 0.5);
        expect(box.y + box.height).toBeLessThanOrEqual(row.y + row.height + 0.5);
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
      }
      await phoneNav.getByRole('link', { name: 'My files', exact: true }).scrollIntoViewIfNeeded();
      expect(await scrollsSideways(phone.page)).toBe(false);
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, 'sections-phone-light');
      await phoneNav.getByRole('link', { name: beta.name, exact: true }).click();
      await expect(phone.page.getByRole('heading', { level: 1, name: beta.name })).toBeVisible();
      expect(await scrollsSideways(phone.page)).toBe(false);
      await shot(phone.page, 'team-empty-phone-light');

      // Bee, on no team, sees no Team folders heading, and still the Organization entry.
      const b = await as(bee.person);
      await b.page.goto('/drive');
      await expect(sections(b.page).getByRole('link', { name: 'My files', exact: true })).toBeVisible();
      await expect(sections(b.page).getByRole('heading', { name: 'Team folders' })).toHaveCount(0);
      await expect(sections(b.page).getByRole('link', { name: alpha.name, exact: true })).toHaveCount(0);
      await expect(sections(b.page).getByRole('link', { name: 'Organization', exact: true })).toBeVisible();
      await shot(b.page, 'no-teams-desktop-light');
    } finally {
      await dropTeam(owner, alpha, ann);
      await dropTeam(owner, beta, ann);
      await Promise.all([owner.dispose(), ann.api.dispose(), bee.api.dispose()]);
    }
  });

  test('TF-11: a team member uploads into the team folder and a teammate sees the file after opening the folder', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const ann = await newPerson('Ann');
    const bee = await newPerson('Bee');
    const gamma = await newTeam(owner, 'Gamma', [ann, bee]);
    try {
      const a = await as(ann.person);
      await a.page.goto('/drive');
      await sections(a.page).getByRole('link', { name: gamma.name, exact: true }).click();
      await expect(a.page.getByRole('heading', { level: 1, name: gamma.name })).toBeVisible();
      await uploadInput(a.page).setInputFiles({ name: 'team plan.txt', mimeType: 'text/plain', buffer: Buffer.alloc(1500, 'g') });
      await expect(row(a.page, 'team plan.txt')).toBeVisible();
      await expect(a.page.getByTestId('upload-row').filter({ hasText: 'team plan.txt' })).toHaveAttribute('data-status', 'done');

      // Bee opens the team's folder and finds it, uploaded by Ann.
      const b = await as(bee.person);
      await b.page.goto('/drive');
      await sections(b.page).getByRole('link', { name: gamma.name, exact: true }).click();
      await expect(b.page.getByRole('heading', { level: 1, name: gamma.name })).toBeVisible();
      await expect(row(b.page, 'team plan.txt')).toBeVisible();
      await expect(row(b.page, 'team plan.txt')).toContainText(ann.name);
      await shot(b.page, 'teammate-sees-desktop-light');

      // As an editor, Bee may change it.
      await row(b.page, 'team plan.txt').getByRole('button', { name: 'More actions for team plan.txt', exact: true }).click();
      await expect(b.page.getByRole('menu').getByRole('menuitem', { name: 'Rename', exact: true })).toBeVisible();
      await b.page.keyboard.press('Escape');

      // The file counts against Ann, who uploaded it.
      const annMe = await ann.api.get('/storage/me');
      const beeMe = await bee.api.get('/storage/me');
      expect(annMe.usedBytes).toBe(1500);
      expect(beeMe.usedBytes).toBe(0);
    } finally {
      await dropTeam(owner, gamma, ann);
      await Promise.all([owner.dispose(), ann.api.dispose(), bee.api.dispose()]);
    }
  });

  test('TF-12: the organization folder shows no Upload to a member who is only a viewer, and the viewer empty state', async ({ as }) => {
    const cid = await newPerson('Cid');
    const orgRoot = (await spacesOf(cid.api)).organization;
    const orgName = (await cid.api.get('/org')).name as string;
    try {
      const { page } = await as(cid.person);
      await page.goto('/drive');
      await sections(page).getByRole('link', { name: 'Organization', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/drive/folder/${orgRoot}$`));
      await expect(page.getByRole('heading', { level: 1, name: orgName })).toBeVisible();
      await expect(page.getByTestId('drive-empty')).toHaveText(ORG_EMPTY);
      await expect(page.getByRole('button', { name: 'Upload', exact: true })).toHaveCount(0);
      await expect(page.getByRole('button', { name: 'New folder', exact: true })).toHaveCount(0);
      await expect(page.getByRole('main').getByRole('button', { name: 'New', exact: true })).toHaveCount(0);
      await expect(uploadInput(page)).toHaveCount(0);
      await shot(page, 'org-viewer-desktop-light');

      const phone = await as(cid.person, { phone: 'android', theme: 'dark', ...PHONE });
      await phone.page.goto(`/drive/folder/${orgRoot}`);
      await expect(phone.page.getByTestId('drive-empty')).toHaveText(ORG_EMPTY);
      await expect(phone.page.getByTestId('drive-new-fab')).toHaveCount(0);
      expect(await scrollsSideways(phone.page)).toBe(false);
      await shot(phone.page, 'org-viewer-phone-dark');

      // The server agrees: a viewer's upload is refused.
      expect(await cid.api.status('post', '/drive/uploads', { parentId: orgRoot, filename: 'x.txt', size: 3, contentType: 'text/plain' })).toBe(403);
    } finally {
      await cid.api.dispose();
    }
  });

  test('TF-16: the delete-team dialog offers the team’s folder to its manager with the count and size, and the folder lands in that member’s Drive', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const ann = await newPerson('Ann');
    const mo = await newPerson('Mo');
    const delta = await newTeam(owner, 'Delta', [ann], mo);
    const quiet = await newTeam(owner, 'Quiet', [ann]);
    const root = await teamRoot(ann.api, delta);
    await putFile(ann.api, root, 'brief.txt', 1024);
    await putFile(ann.api, root, 'notes.txt', 2048);
    await teamRoot(ann.api, quiet);
    const summary = await owner.get(`/teams/${delta.id}/folder-handover`);
    expect(summary).toEqual(expect.objectContaining({ defaultReceiverId: mo.id, fileCount: 2, bytes: 3072 }));
    let deleted = false;
    try {
      // On a phone, in the dark, the dialog fits, with the picker and the summary.
      for (const theme of ['dark', 'light'] as const) {
        const phone = await as('owner', { phone: 'android', theme, ...PHONE });
        await phone.page.goto('/organization');
        await sectionLink(phone.page, 'Teams').click();
        const del = phone.page.getByRole('button', { name: `Delete the team ${delta.name}`, exact: true });
        await del.scrollIntoViewIfNeeded();
        await del.click();
        const dialog = phone.page.getByRole('dialog', { name: `Delete ${delta.name}?` });
        await expect(dialog).toBeVisible();
        await expect(dialog.getByRole('combobox', { name: giveTo })).toHaveValue(mo.id);
        await expect(dialog.getByTestId('team-folder-summary')).toHaveText('2 files, 3 KB');
        for (const control of [dialog.getByRole('combobox', { name: giveTo }), dialog.getByRole('button', { name: 'Delete team', exact: true })]) {
          await control.scrollIntoViewIfNeeded();
          await expect(control).toBeInViewport({ ratio: 1 });
          const box = (await control.boundingBox())!;
          expect(box.x).toBeGreaterThanOrEqual(0);
          expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
        }
        expect(await scrollsSideways(phone.page)).toBe(false);
        expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
        await shot(phone.page, `dialog-phone-${theme}`);
        await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
        await expect(dialog).toHaveCount(0);
      }

      // A team whose folder holds no file asks nothing about it.
      const o = await as('owner', { theme: 'dark' });
      await o.page.goto('/organization');
      await sectionLink(o.page, 'Teams').click();
      await o.page.getByRole('button', { name: `Delete the team ${quiet.name}`, exact: true }).click();
      const quietDialog = o.page.getByRole('dialog', { name: `Delete ${quiet.name}?` });
      await expect(quietDialog).toBeVisible();
      await expect(quietDialog.getByRole('button', { name: 'Delete team', exact: true })).toBeVisible();
      await expect(quietDialog.getByRole('combobox', { name: giveTo })).toHaveCount(0);
      await expect(quietDialog.getByTestId('team-folder-summary')).toHaveCount(0);
      await quietDialog.getByRole('button', { name: 'Cancel', exact: true }).click();

      // On a laptop in the dark: Mo is chosen, with the count and size; confirming gives Mo the folder.
      await o.page.getByRole('button', { name: `Delete the team ${delta.name}`, exact: true }).click();
      const dialog = o.page.getByRole('dialog', { name: `Delete ${delta.name}?` });
      const picker = dialog.getByRole('combobox', { name: giveTo });
      await expect(picker).toHaveValue(mo.id);
      await expect(picker.locator(`option[value="${mo.id}"]`)).toHaveText(mo.name);
      await expect(dialog.getByTestId('team-folder-summary')).toHaveText('2 files, 3 KB');
      await shot(o.page, 'dialog-desktop-dark');
      await dialog.getByRole('button', { name: 'Delete team', exact: true }).click();
      await expect(dialog).toHaveCount(0);
      deleted = true;
      await expect(o.page.getByRole('button', { name: `Delete the team ${delta.name}`, exact: true })).toHaveCount(0);

      // The folder is in Mo's Drive, saying where it came from, with both files.
      const m = await as(mo.person, { theme: 'dark' });
      await m.page.goto('/drive');
      const handed = `${delta.name} (team folder)`;
      await expect(row(m.page, handed)).toBeVisible();
      await row(m.page, handed).getByRole('link', { name: handed, exact: true }).click();
      await expect(m.page.getByRole('heading', { level: 1, name: handed })).toBeVisible();
      await expect(m.page.getByTestId('drive-origin')).toHaveText(`From the ${delta.name} team folder`);
      await expect(row(m.page, 'brief.txt')).toBeVisible();
      await expect(row(m.page, 'notes.txt')).toBeVisible();
      await expect(row(m.page, 'brief.txt')).toContainText(ann.name);
      await shot(m.page, 'handed-over-desktop-dark');

      // Ann, no longer on a team called Delta, has no entry for it.
      const a = await as(ann.person);
      await a.page.goto('/drive');
      await expect(sections(a.page).getByRole('link', { name: delta.name, exact: true })).toHaveCount(0);
      // Mo's usage did not change: the files are still Ann's.
      expect((await mo.api.get('/storage/me')).usedBytes).toBe(0);
      expect((await ann.api.get('/storage/me')).usedBytes).toBe(3072);
    } finally {
      if (!deleted) await dropTeam(owner, delta, mo);
      await dropTeam(owner, quiet, ann);
      await Promise.all([owner.dispose(), ann.api.dispose(), mo.api.dispose()]);
    }
  });

  test('TF-17: an administrator not on a team sees no entry for its folder in Drive, and sees its size in Organization, Storage with no way to open it', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const ann = await newPerson('Ann');
    const echo = await newTeam(owner, 'Echo', [ann]);
    const root = await teamRoot(ann.api, echo);
    await putFile(ann.api, root, 'secret plan.txt', 2048);
    // Ann's own file makes her usage (3 KB) differ from the folder's size (2 KB).
    await putFile(ann.api, (await spacesOf(ann.api)).myFiles, 'mine.txt', 1024);
    try {
      expect((await spacesOf(owner)).teams.map((t) => t.teamId)).not.toContain(echo.id);

      const o = await as('owner');
      await o.page.goto('/drive');
      await expect(sections(o.page).getByRole('link', { name: 'My files', exact: true })).toBeVisible();
      await expect(sections(o.page).getByRole('link', { name: echo.name, exact: true })).toHaveCount(0);

      // Its address leads nowhere for the administrator, and names nothing.
      await o.page.goto(`/drive/folder/${root}`);
      await expect(o.page.getByTestId('drive-not-found')).toHaveText(NOT_FOUND);
      expect(await o.page.locator('body').innerText()).not.toContain('secret plan.txt');
      forgive(o, /status of 404/);

      // Organization, Storage: the team folder's size, and nothing to open it with.
      await o.page.goto('/organization?tab=storage');
      const teamRow = o.page.getByTestId('storage-team').filter({ hasText: echo.name });
      await expect(teamRow).toHaveCount(1);
      await expect(teamRow).toContainText('2 KB');
      await expect(teamRow.getByRole('link')).toHaveCount(0);
      await expect(teamRow.getByRole('button')).toHaveCount(0);
      await teamRow.scrollIntoViewIfNeeded();
      await shot(o.page, 'storage-team-size-desktop-light');
      const teams = await owner.get('/storage/teams');
      expect(teams.teams).toContainEqual(expect.objectContaining({ teamId: echo.id, teamFolderBytes: 2048 }));
    } finally {
      await dropTeam(owner, echo, ann);
      await Promise.all([owner.dispose(), ann.api.dispose()]);
    }
  });
});
