import { type Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { activity } from './support/frame';
import { layoutProblems } from './support/layout';
import { ensureMember } from './support/meetings';
import { OWNER, PASSWORD, type Person } from './support/people';
import { memberAction, memberMenuButton } from './support/settings';

// TeamUp Drive, stage 7: Leaver hand-over in the deactivate flow
// (.scratch/drive/spec.md section 7, criteria HO-16 to HO-18, and HO-19
// added by the tests). Written before the build; the routes, test ids, labels
// and words the spec leaves open are in .scratch/drive/stage-7-test-contract.md.
//
// Every test makes its own people and its own team, each with a name used
// nowhere else, and deactivates only the people it made, handing their files
// to one of its own people, so nobody else's Drive changes.

const SHOTS = 'test-results/drive-handover';
// The spec's phone: the Android fixture at 375 by 812 pixels.
const PHONE = { width: 375, height: 812 };

const shot = (page: Page, name: string) => page.screenshot({ path: `${SHOTS}-${name}.png`, fullPage: false });

/** Whether the page can be scrolled sideways, which on a phone it never should. */
const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
/** A sentence with an apostrophe in it, which may be written ' or ’. */
const words = (sentence: string) => new RegExp(`^${escape(sentence).replace(/'/g, "['’]")}$`);

let serial = 0;
const tagOf = () => Number(`${Date.now()}${serial++}`).toString(36).slice(-5).toUpperCase();

type Someone = { person: Person & { key: string }; id: string; api: Api; name: string };

/** A new member with a name nobody else has, signed in through the API, with an empty Drive. */
async function newPerson(first: string): Promise<Someone> {
  const stamp = `${Date.now()}${serial++}`;
  const name = `${first} Leave${Number(stamp).toString(36).slice(-5).toUpperCase()}`;
  const person = { key: `leave-${first.toLowerCase()}-${stamp}`, name, email: `leave-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api, name };
}

type Team = { id: string; name: string };

/** A team made by the organization's owner, with these members and a manager. */
async function newTeam(owner: Api, members: Someone[], manager: Someone): Promise<Team> {
  const team = await owner.post('/teams', { name: `Handover ${tagOf()}`, description: '', managerId: manager.id });
  for (const m of members) await owner.post(`/teams/${team.id}/members`, { userId: m.id });
  return { id: team.id, name: team.name };
}

const myFiles = async (api: Api): Promise<string> => (await api.get('/drive/spaces')).myFiles as string;

/** Puts a file into a folder the way the page does: ask, PUT the bytes, complete. */
async function putFile(api: Api, parentId: string, name: string, size: number): Promise<{ id: string; name: string }> {
  const bytes = Buffer.alloc(size, 'h');
  const up = await api.post('/drive/uploads', { parentId, filename: name, size, contentType: 'text/plain' });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()} ${await put.text()}`);
  return api.post(`/drive/uploads/${up.uploadId}/complete`);
}

/**
 * Asha's Drive: brief.txt (1 KB) at the top of her My files, and notes.txt
 * (2 KB) in her folder Reports, so two files of 3 KB in all.
 */
async function fillDrive(asha: Someone) {
  const root = await myFiles(asha.api);
  await putFile(asha.api, root, 'brief.txt', 1024);
  const reports = await asha.api.post('/drive/folders', { parentId: root, name: 'Reports' });
  await putFile(asha.api, reports.id, 'notes.txt', 2048);
}

/** Deactivates somebody the test made, if it has not already, giving their files to one of its people. */
async function letGo(owner: Api, who: Someone, to: Someone) {
  await owner.status('delete', `/users/${who.id}?filesTo=${to.id}`);
}

/** A row of a Drive list, by the item's exact name. */
const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);
const giveTo = 'Give their Drive files to';

/** Opens Organization, Members, finds one member and opens their deactivate dialog. */
async function openDeactivate(page: Page, who: Someone) {
  await page.goto('/organization?tab=members');
  await page.getByRole('searchbox', { name: 'Search members' }).fill(who.name);
  await memberAction(page, who.name, 'Deactivate…');
  const dialog = page.getByRole('dialog', { name: `Deactivate ${who.name}?` });
  await expect(dialog).toBeVisible();
  return dialog;
}

test.describe('Drive stage 7: Leaver hand-over', () => {
  test('HO-16: the deactivate dialog offers the leaver’s Drive files to their manager with the count and size; choosing another member gives the folder to them', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const asha = await newPerson('Asha');
    const mo = await newPerson('Mo');
    const ravi = await newPerson('Ravi');
    const team = await newTeam(owner, [asha], mo);
    await fillDrive(asha);
    const summary = await owner.get(`/users/${asha.id}/handover`);
    expect(summary).toEqual(expect.objectContaining({ defaultReceiverId: mo.id, fileCount: 2, bytes: 3072 }));
    expect(summary.receivers).toContainEqual(expect.objectContaining({ id: ravi.id, name: ravi.name }));
    expect(summary.receivers.map((r: { id: string }) => r.id)).not.toContain(asha.id);
    let gone = false;
    try {
      // On a phone, dark and light, the dialog fits, with the picker and the summary.
      for (const theme of ['dark', 'light'] as const) {
        const phone = await as('owner', { phone: 'android', theme, ...PHONE });
        const dialog = await openDeactivate(phone.page, asha);
        await expect(dialog.getByRole('combobox', { name: giveTo })).toHaveValue(mo.id);
        await expect(dialog.getByTestId('handover-summary')).toHaveText('2 files, 3 KB');
        await expect(dialog.getByTestId('handover-over-quota')).toHaveCount(0);
        for (const control of [dialog.getByRole('combobox', { name: giveTo }), dialog.getByRole('button', { name: 'Deactivate', exact: true })]) {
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

      // On a laptop in the dark: Mo is chosen; the administrator chooses Ravi and confirms.
      const o = await as('owner', { theme: 'dark' });
      const dialog = await openDeactivate(o.page, asha);
      const picker = dialog.getByRole('combobox', { name: giveTo });
      await expect(picker).toHaveValue(mo.id);
      await expect(picker.locator(`option[value="${mo.id}"]`)).toHaveText(mo.name);
      await expect(picker.locator(`option[value="${ravi.id}"]`)).toHaveText(ravi.name);
      await expect(picker.locator(`option[value="${asha.id}"]`)).toHaveCount(0);
      await expect(dialog.getByTestId('handover-summary')).toHaveText('2 files, 3 KB');
      await picker.selectOption(ravi.id);
      await expect(picker).toHaveValue(ravi.id);
      await expect(dialog.getByTestId('handover-over-quota')).toHaveCount(0);
      await shot(o.page, 'dialog-desktop-dark');
      const sent = o.page.waitForRequest((r) => r.method() === 'DELETE' && r.url().includes(`/api/users/${asha.id}`));
      await dialog.getByRole('button', { name: 'Deactivate', exact: true }).click();
      expect(new URL((await sent).url()).searchParams.get('filesTo')).toBe(ravi.id);
      await expect(dialog).toHaveCount(0);
      gone = true;
      await expect(memberMenuButton(o.page, asha.name)).toHaveCount(0);

      // The folder is in Ravi's Drive, named after Asha, saying where it came from, with her tree.
      const r = await as(ravi.person, { theme: 'dark' });
      await r.page.goto('/drive');
      await expect(row(r.page, asha.name)).toBeVisible();
      await row(r.page, asha.name).getByRole('link', { name: asha.name, exact: true }).click();
      await expect(r.page.getByRole('heading', { level: 1, name: asha.name })).toBeVisible();
      await expect(r.page.getByTestId('drive-origin')).toHaveText(`From ${asha.name}`);
      await expect(row(r.page, 'brief.txt')).toBeVisible();
      await expect(row(r.page, 'Reports')).toBeVisible();
      await expect(row(r.page, 'brief.txt')).toContainText('You'); // Ravi owns it now, and the owner column says You for what is yours.
      await shot(r.page, 'handed-over-desktop-dark');

      // Mo, her manager, has nothing of hers; Ravi now counts her 3 KB.
      const moRoot = await mo.api.get(`/drive/folders/${await myFiles(mo.api)}`);
      expect(moRoot.items.map((i: { name: string }) => i.name)).not.toContain(asha.name);
      expect((await ravi.api.get('/storage/me')).usedBytes).toBe(3072);
    } finally {
      if (!gone) await letGo(owner, asha, mo);
      await owner.status('delete', `/teams/${team.id}?folderTo=${mo.id}`);
      await Promise.all([owner.dispose(), asha.api.dispose(), mo.api.dispose(), ravi.api.dispose()]);
    }
  });

  test('HO-17: when the chosen receiver would go over their quota, the dialog warns with the numbers before confirming', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const asha = await newPerson('Asha');
    const mo = await newPerson('Mo');
    const ravi = await newPerson('Ravi');
    const team = await newTeam(owner, [asha], mo);
    await fillDrive(asha);
    await owner.put(`/storage/people/${ravi.id}`, { mode: 'custom', quotaBytes: 2048 });
    const warning = words(`${ravi.name} will then use 3 KB of their 2 KB, so they will not be able to upload until they free space or you give them more.`);
    try {
      const o = await as('owner');
      const dialog = await openDeactivate(o.page, asha);
      const picker = dialog.getByRole('combobox', { name: giveTo });
      // Mo, with the default 5 GB, has room: no warning.
      await expect(picker).toHaveValue(mo.id);
      await expect(dialog.getByTestId('handover-over-quota')).toHaveCount(0);
      // Ravi, with 2 KB, would not.
      await picker.selectOption(ravi.id);
      await expect(dialog.getByTestId('handover-over-quota')).toHaveText(warning);
      await expect(dialog.getByRole('button', { name: 'Deactivate', exact: true })).toBeEnabled();
      await shot(o.page, 'over-quota-desktop-light');
      // Back to Mo, and the warning goes.
      await picker.selectOption(mo.id);
      await expect(dialog.getByTestId('handover-over-quota')).toHaveCount(0);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);

      // On a phone in the dark, the warning fits.
      const phone = await as('owner', { phone: 'android', theme: 'dark', ...PHONE });
      const small = await openDeactivate(phone.page, asha);
      await small.getByRole('combobox', { name: giveTo }).selectOption(ravi.id);
      const note = small.getByTestId('handover-over-quota');
      await expect(note).toHaveText(warning);
      await note.scrollIntoViewIfNeeded();
      const box = (await note.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
      expect(await scrollsSideways(phone.page)).toBe(false);
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, 'over-quota-phone-dark');
      await small.getByRole('button', { name: 'Cancel', exact: true }).click();

      // Nothing was confirmed: Asha is still a member, with her files.
      expect(await owner.status('get', `/users/${asha.id}/handover`)).toBe(200);
      expect((await asha.api.get('/storage/me')).usedBytes).toBe(3072);
    } finally {
      await owner.put(`/storage/people/${ravi.id}`, { mode: 'default' });
      await letGo(owner, asha, mo);
      await owner.status('delete', `/teams/${team.id}?folderTo=${mo.id}`);
      await Promise.all([owner.dispose(), asha.api.dispose(), mo.api.dispose(), ravi.api.dispose()]);
    }
  });

  test('HO-18: for a member with no Drive files, the deactivate dialog has no picker', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const nia = await newPerson('Nia');
    const mo = await newPerson('Mo');
    const team = await newTeam(owner, [nia], mo);
    expect(await owner.get(`/users/${nia.id}/handover`)).toEqual(expect.objectContaining({ fileCount: 0, bytes: 0 }));
    let gone = false;
    try {
      const o = await as('owner');
      const dialog = await openDeactivate(o.page, nia);
      await expect(dialog.getByRole('button', { name: 'Deactivate', exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: giveTo })).toHaveCount(0);
      await expect(dialog.getByTestId('handover-summary')).toHaveCount(0);
      await expect(dialog.getByTestId('handover-over-quota')).toHaveCount(0);
      await shot(o.page, 'no-files-desktop-light');
      const sent = o.page.waitForRequest((r) => r.method() === 'DELETE' && r.url().includes(`/api/users/${nia.id}`));
      await dialog.getByRole('button', { name: 'Deactivate', exact: true }).click();
      expect(new URL((await sent).url()).searchParams.has('filesTo')).toBe(false);
      await expect(dialog).toHaveCount(0);
      gone = true;
      await expect(memberMenuButton(o.page, nia.name)).toHaveCount(0);

      // Mo was given nothing.
      const moRoot = await mo.api.get(`/drive/folders/${await myFiles(mo.api)}`);
      expect(moRoot.items).toEqual([]);
    } finally {
      if (!gone) await letGo(owner, nia, mo);
      await owner.status('delete', `/teams/${team.id}?folderTo=${mo.id}`);
      await Promise.all([owner.dispose(), nia.api.dispose(), mo.api.dispose()]);
    }
  });

  test('HO-19: the receiver is told, and the notification opens the folder named after the leaver, which says where it came from; phone and dark', async ({ as }) => {
    const owner = await Api.signIn(OWNER.email, OWNER.password);
    const asha = await newPerson('Asha');
    const mo = await newPerson('Mo');
    const team = await newTeam(owner, [asha], mo);
    await fillDrive(asha);
    try {
      expect(await owner.status('delete', `/users/${asha.id}`)).toBe(200);
      const handed = (await mo.api.get(`/drive/folders/${await myFiles(mo.api)}`)).items.find((i: { name: string }) => i.name === asha.name);
      expect(handed).toEqual(expect.objectContaining({ kind: 'folder', role: 'owner', handedOverFrom: { id: asha.id, name: asha.name } }));

      // Mo is told, and the notification opens the folder.
      const m = await as(mo.person);
      await m.page.goto('/chat');
      await activity(m.page).click();
      const note = m.page.getByText(words(`${asha.name}'s files are now in your Drive, in the folder ${asha.name}.`));
      await expect(note).toBeVisible();
      await shot(m.page, 'notification-desktop-light');
      await note.click();
      await expect(m.page).toHaveURL(new RegExp(`/drive/folder/${handed.id}$`));
      await expect(m.page.getByRole('heading', { level: 1, name: asha.name })).toBeVisible();
      await expect(m.page.getByTestId('drive-origin')).toHaveText(`From ${asha.name}`);

      // Inside Reports too: everything came from Asha, and is Mo's now.
      await row(m.page, 'Reports').getByRole('link', { name: 'Reports', exact: true }).click();
      await expect(m.page.getByRole('heading', { level: 1, name: 'Reports' })).toBeVisible();
      await expect(m.page.getByTestId('drive-origin')).toHaveText(`From ${asha.name}`);
      await expect(row(m.page, 'notes.txt')).toContainText('You'); // Mo owns it now: You, as the Drive board writes it.

      // On a phone in the dark, the folder page fits, with where it came from.
      const phone = await as(mo.person, { phone: 'android', theme: 'dark', ...PHONE });
      await phone.page.goto(`/drive/folder/${handed.id}`);
      await expect(phone.page.getByRole('heading', { level: 1, name: asha.name })).toBeVisible();
      const origin = phone.page.getByTestId('drive-origin');
      await expect(origin).toHaveText(`From ${asha.name}`);
      const box = (await origin.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(PHONE.width);
      await expect(row(phone.page, 'brief.txt')).toBeVisible();
      expect(await scrollsSideways(phone.page)).toBe(false);
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, 'handed-over-phone-dark');
    } finally {
      await letGo(owner, asha, mo);
      await owner.status('delete', `/teams/${team.id}?folderTo=${mo.id}`);
      await Promise.all([owner.dispose(), asha.api.dispose(), mo.api.dispose()]);
    }
  });
});
