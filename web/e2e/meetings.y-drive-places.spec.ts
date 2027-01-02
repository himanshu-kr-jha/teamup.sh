import { expect, test } from './support/fixtures';
import { Api } from './support/api';
import { ensureMember } from './support/meetings';
import { PASSWORD } from './support/people';
import type { Page } from '@playwright/test';

// The boards' Drive places and details: a folder's file count in the table,
// Starred and Recent in Drive's column (chips on a phone), and a file's
// activity in the details panel.

let serial = 0;

async function newPerson(first: string) {
  const stamp = `${Date.now()}${serial++}`;
  const person = { key: `places-${first.toLowerCase()}-${stamp}`, name: `${first} Places`, email: `places-${first.toLowerCase()}-${stamp}@e2e.test`, password: PASSWORD };
  await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, api };
}

async function putFile(api: Api, parentId: string, name: string, text: string) {
  const bytes = Buffer.from(text);
  const up = await api.post('/drive/uploads', { parentId, filename: name, size: bytes.length, contentType: 'text/plain' });
  const put = await api.ctx.put(up.uploadUrl, { data: bytes, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${name}: ${put.status()}`);
  return (await api.post(`/drive/uploads/${up.uploadId}/complete`)) as { id: string; name: string };
}

const row = (page: Page, name: string) => page.locator(`[data-testid="drive-row"][data-name="${name}"]`);

test('a folder counts its files, a star puts a file in Starred, and opening one puts it in Recent', async ({ as }) => {
  const { person, api } = await newPerson('Nia');
  const root = (await api.get('/drive/spaces')).myFiles as string;
  const screens = (await api.post('/drive/folders', { parentId: root, name: 'Screens' })) as { id: string };
  await putFile(api, screens.id, 'one.txt', 'one');
  await putFile(api, screens.id, 'two.txt', 'two');
  const plan = await putFile(api, root, 'plan.txt', 'the plan');

  const { page } = await as(person, { width: 1280, height: 800 });
  await page.goto('/drive');
  await expect(row(page, 'Screens')).toContainText('2 files');

  // Starred: from the row's menu, then in Drive's column.
  await row(page, 'plan.txt').getByRole('button', { name: 'More actions for plan.txt', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Add star' }).click();
  await page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'Starred' }).click();
  await expect(page).toHaveURL(/\/drive\/starred$/);
  await expect(row(page, 'plan.txt')).toBeVisible();
  await expect(row(page, 'Screens')).toHaveCount(0);

  // Recent: what the person opened.
  await api.get(`/drive/items/${plan.id}/link`);
  await page.getByRole('navigation', { name: 'Drive sections' }).getByRole('link', { name: 'Recent' }).click();
  await expect(page).toHaveURL(/\/drive\/recent$/);
  await expect(row(page, 'plan.txt')).toBeVisible();
  await api.dispose();
});

test('a file\'s details show what happened to it', async ({ as }) => {
  const { person, api } = await newPerson('Oz');
  const root = (await api.get('/drive/spaces')).myFiles as string;
  const file = await putFile(api, root, 'draft.txt', 'draft');
  await api.patch(`/drive/items/${file.id}`, { name: 'final.txt' });

  const { page } = await as(person, { width: 1280, height: 800 });
  await page.goto('/drive');
  await row(page, 'final.txt').getByRole('button', { name: 'More actions for final.txt', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Details' }).click();
  const activity = page.getByTestId('details-activity');
  await expect(activity).toContainText('You renamed it from draft.txt');
  await expect(activity).toContainText('You uploaded it');
  await api.dispose();
});

test('on a phone, Recent and Starred are chips beside My files', async ({ as }) => {
  const { person, api } = await newPerson('Pia');
  const { page } = await as(person, { phone: 'android', width: 375, height: 812 });
  await page.goto('/drive');
  const nav = page.getByRole('navigation', { name: 'Drive sections' });
  await expect(nav.getByRole('link', { name: 'Recent' })).toBeVisible();
  await nav.getByRole('link', { name: 'Starred' }).click();
  await expect(page.getByText('Star a file or folder from its menu to find it here.')).toBeVisible();
  await api.dispose();
});
