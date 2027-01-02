import { mkdirSync, readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, localDay, openTasks, settled, test } from './support/fixtures';
import type { Api } from './support/api';
import { layoutProblems } from './support/layout';
import { apiAs, idOf, sql } from './support/meetings';
import { PEOPLE } from './support/people';

// Asked for: "the task page is full of everything". The page is now two
// columns, the work on the left and its facts in one compact panel on the
// right; a blocker is said first; comments and history are tabs; what can wait
// is folded with its count; single keys work the page; and the same body opens
// as a quick look beside the board. See teamup-ux/choices (options E, F, H).

const SHOTS = process.env.E2E_TASKPAGE_SHOTS_DIR ?? 'test-results/taskpage';
const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url));

const RICH_TITLE = 'Safari users are signed out after the tab sleeps';
const BLOCKER_TITLE = 'Proxy vendor ships the Set-Cookie fix';

const DESCRIPTION = [
  '### Problem',
  'Customers on Safari 18 are signed out every time they come back to the app after the tab sleeps. The session cookie is set, but the refresh call fails with a 401 because the `SameSite` attribute is dropped by the proxy.',
  '',
  '### What we know',
  '- It only happens on Safari 18.1 and later, on macOS and iOS.',
  '- Chrome, Firefox and Edge keep the session.',
  '- The proxy rewrites `Set-Cookie` headers when it compresses responses.',
  '- Support has **37 tickets** about it since 2 December.',
  '',
  '### Plan',
  '1. Reproduce on a clean Safari profile with the proxy in front.',
  '2. Move the refresh token to a first-party path (`/api/auth/refresh`).',
  '3. Stop the proxy from touching `Set-Cookie` on compressed responses.',
  '4. Add a browser test that sleeps the tab and comes back.',
  '',
  '### Acceptance',
  '- [ ] A Safari user stays signed in after 30 minutes away.',
  '- [ ] No new 401s on `/api/auth/refresh` in the logs for a week.',
  '- [ ] The release notes mention the fix.',
  '',
  '> Note: the vendor said the proxy fix ships in their next release, which is why this is blocked for now.',
  '',
  '### Timeline',
  '- 2 Dec: first ticket from a customer on iPad.',
  '- 4 Dec: support sees the pattern across twelve accounts.',
  '- 6 Dec: reproduced on a staging Safari profile.',
  '- 9 Dec: the proxy vendor confirms the header rewrite.',
  '- 12 Dec: the first-party refresh path is merged behind a flag.',
  '- 15 Dec: the flag is on for the internal accounts.',
  '- 18 Dec: no sign-outs on the internal accounts for three days.',
  '',
  'See the incident write-up in the Platform channel for the timeline and the log excerpts.',
].join('\n');

interface Seeded {
  richId: string;
  richKey: string;
  blockerId: string;
  emptyId: string;
  emptyTitle: string;
  projectId: string;
  connectionId: string;
}

async function upload(api: Api, taskId: string, filename: string, contentType: string, data: Buffer): Promise<string> {
  const up = await api.post('/files/upload-url', { category: 'tasks', refId: taskId, filename, contentType, size: data.length });
  const put = await api.ctx.put(up.uploadUrl, { data, headers: up.headers });
  if (!put.ok()) throw new Error(`PUT ${filename}: ${put.status()} ${await put.text()}`);
  const recorded = await api.post('/files/record', { category: 'tasks', refId: taskId, objectKey: up.objectKey, filename, contentType, size: data.length });
  return recorded.id as string;
}

/** A label by name, made if the organization has none. */
async function label(owner: Api, name: string, color: string): Promise<string> {
  const all = ((await owner.get('/labels')).labels ?? []) as Array<{ id: string; name: string }>;
  const found = all.find((l) => l.name.toLowerCase() === name.toLowerCase());
  if (found) return found.id;
  return (await owner.post('/labels', { name, color })).id as string;
}

async function seed(): Promise<Seeded> {
  const owner = await apiAs('owner');
  const stamp = Date.now();
  const key = `W${stamp.toString(36).slice(-4).toUpperCase().replace(/[0-9]/g, 'Q')}`;
  const project = await owner.post('/projects', { name: 'Photon Web', key });
  const blocker = await owner.post('/tasks', { title: BLOCKER_TITLE, projectId: project.id, assigneeId: idOf('pat'), status: 'in_progress' });
  const rich = await owner.post('/tasks', {
    title: RICH_TITLE,
    description: DESCRIPTION,
    projectId: project.id,
    assigneeId: idOf('alice'),
    priority: 'high',
    taskType: 'bug',
    dueDate: new Date(`${localDay(-2)}T23:59:59`).toISOString(),
  });
  for (const [name, color] of [['bug', '#ef4444'], ['customer', '#f59e0b'], ['frontend', '#3b82f6'], ['security', '#8b5cf6']] as const) {
    await owner.post(`/tasks/${rich.id}/labels`, { labelId: await label(owner, name, color) });
  }
  for (const who of ['mia', 'pat', 'sam', 'max'] as const) await owner.post(`/tasks/${rich.id}/watchers`, { userId: idOf(who) });

  // A history worth folding: Alice starts it, Olivia sets it up in a run of changes.
  const alice = await apiAs('alice');
  await alice.patch(`/tasks/${rich.id}`, { status: 'in_progress' });
  await owner.patch(`/tasks/${rich.id}`, { priority: 'urgent' });
  await owner.patch(`/tasks/${rich.id}`, { priority: 'high' });
  await owner.patch(`/tasks/${rich.id}`, { priority: 'urgent' });
  await owner.patch(`/tasks/${rich.id}`, {
    status: 'blocked',
    blockedOn: { note: 'Waiting for the proxy vendor to ship the Set-Cookie fix', userId: idOf('pat'), taskId: blocker.id },
  });

  // The conversation.
  const say = async (who: 'pat' | 'mia' | 'alice' | 'sam' | 'max' | 'owner', content: string, attachmentIds?: string[]) => {
    const api = who === 'alice' ? alice : who === 'owner' ? owner : await apiAs(who);
    await api.post(`/tasks/${rich.id}/comments`, { content, attachmentIds });
    if (api !== alice && api !== owner) await api.dispose();
  };
  await say('owner', 'Filed from the support escalation this morning.');
  await say('pat', 'The proxy strips `SameSite=None` when gzip is on. I opened a ticket with the vendor, they say next release.');
  await say('mia', '@Alice Archer can we ship the first-party refresh path on its own while we wait? That fixes most of it.');
  const picture = await upload(alice, rich.id, 'safari-devtools.png', 'image/png', PICTURE);
  const dump = await upload(alice, rich.id, 'cookie-dump.txt', 'text/plain', Buffer.from('Set-Cookie: sid=abc; Path=/; Secure\n'));
  await say('alice', 'Yes, branch is up. PR should be ready tomorrow. Also attaching the HAR file and the cookie dump.', [picture, dump]);
  await say('max', 'Support is asking for an ETA, I told them end of next week.');
  await say('sam', 'Two enterprise customers mentioned this on calls today, so it matters for renewals.');
  await alice.dispose();

  // Its code, as GitHub would have told TeamUp about it: a branch and an open pull request.
  const org = sql(`SELECT org_id FROM tasks WHERE id = '${rich.id}'`);
  const connectionId = sql(
    `INSERT INTO code_connections (org_id, provider, account, hook_key, secrets, status) VALUES ('${org}', 'github', 'cognecto-shots', 'shots-${stamp}', '\\x00', 'pending') RETURNING id`
  ).split('\n')[0];
  const repoId = sql(
    `INSERT INTO code_repositories (org_id, connection_id, provider, external_id, full_name, html_url, project_id) VALUES ('${org}', '${connectionId}', 'github', 'shots-${stamp}', 'cognecto/photon-web', 'https://github.com/cognecto/photon-web', '${project.id}') RETURNING id`
  ).split('\n')[0];
  const branch = `${String(rich.key).toLowerCase()}-safari-users-are-signed-out`;
  sql(
    `INSERT INTO task_branches (org_id, task_id, repository_id, name, base, html_url, created_by) VALUES ('${org}', '${rich.id}', '${repoId}', '${branch}', 'main', 'https://github.com/cognecto/photon-web/tree/${branch}', '${idOf('alice')}')`
  );
  const prId = sql(
    `INSERT INTO code_pull_requests (org_id, repository_id, number, title, state, html_url, head_branch, base_branch, author_login, author_id, checks) VALUES ('${org}', '${repoId}', 42, 'First-party refresh path for Safari', 'open', 'https://github.com/cognecto/photon-web/pull/42', '${branch}', 'main', 'alice-gh', '${idOf('alice')}', 'passing') RETURNING id`
  ).split('\n')[0];
  sql(`INSERT INTO task_code_links (task_id, pull_request_id) VALUES ('${rich.id}', '${prId}')`);

  const emptyTitle = `Tidy the release checklist ${stamp}`;
  const empty = await owner.post('/tasks', { title: emptyTitle, assigneeId: idOf('mia') });
  await owner.dispose();
  return { richId: rich.id, richKey: rich.key, blockerId: blocker.id, emptyId: empty.id, emptyTitle, projectId: project.id, connectionId };
}

/** The whole page in one picture: the page scrolls inside its own region, so the window is made as tall as it. */
async function fullShot(page: Page, path: string) {
  const width = page.viewportSize()!.width;
  const before = page.viewportSize()!;
  const height = await page.getByTestId('task-scroll').evaluate((el) => el.getBoundingClientRect().top + el.scrollHeight + 1);
  await page.setViewportSize({ width, height: Math.ceil(height) });
  await settled(page);
  await page.waitForTimeout(250);
  await page.screenshot({ path });
  await page.setViewportSize(before);
}

const blur = (page: Page) => page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());

test.describe('the task page', () => {
  let s: Seeded;

  test.beforeAll(async () => {
    test.setTimeout(120_000);
    mkdirSync(SHOTS, { recursive: true });
    s = await seed();
  });

  test.afterAll(async () => {
    const owner = await apiAs('owner');
    for (const id of [s?.richId, s?.blockerId, s?.emptyId]) if (id) await owner.del(`/tasks/${id}`).catch(() => {});
    if (s?.connectionId) sql(`DELETE FROM code_connections WHERE id = '${s.connectionId}'`);
    if (s?.projectId) await owner.del(`/projects/${s.projectId}`).catch(() => {});
    await owner.dispose();
  });

  test('a blocked task says what it is blocked on first, above the title, and the facts are one panel beside it', async ({ as }) => {
    const { page } = await as('mia', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.richId}`);
    const title = page.getByRole('heading', { level: 1, name: RICH_TITLE });
    const strip = page.getByTestId('task-blocked-on');
    await expect(title).toBeVisible();
    await expect(strip).toContainText('Waiting for the proxy vendor to ship the Set-Cookie fix');
    await expect(strip).toContainText(`Waiting on ${PEOPLE.pat.name}`);
    await expect(strip.getByRole('link', { name: new RegExp(BLOCKER_TITLE) })).toBeVisible();
    // At the very top, never further down.
    const stripBox = (await strip.boundingBox())!;
    expect(stripBox.y).toBeLessThan((await title.boundingBox())!.y);
    expect(stripBox.y).toBeLessThan(200);

    // One compact panel on the right, with each fact once.
    const panel = page.getByTestId('task-properties');
    const panelBox = (await panel.boundingBox())!;
    expect(panelBox.x).toBeGreaterThan((await title.boundingBox())!.x + 400);
    await expect(panel.getByRole('combobox', { name: 'Status' })).toHaveText('Blocked');
    await expect(panel.getByRole('combobox', { name: 'Priority' })).toHaveText('Urgent');
    await expect(page.getByRole('combobox', { name: 'Status' })).toHaveCount(1);
    await expect(panel.getByTestId('due-date-overdue')).toBeVisible();
    await expect(panel.getByRole('list', { name: 'Followers' }).getByRole('listitem')).toHaveCount(4);
    await expect(panel.getByRole('list', { name: 'Pull requests' })).toContainText('First-party refresh path for Safari');
    await expect(panel.getByTestId('task-branch')).toBeVisible();
    // The six cards with big headings are gone, and the word is Followers.
    for (const heading of ['Assignee', 'Due Date', 'Labels', 'Members', 'Reporter', 'Project', 'Development']) {
      await expect(page.getByRole('heading', { name: heading, exact: true })).toHaveCount(0);
    }
    await expect(page.getByText('Members', { exact: true })).toHaveCount(0);
    await expect(page.getByText('Followers', { exact: true })).toBeVisible();

    // The note that Mia cannot delete it is said where she would try.
    await expect(page.getByText('You can see this task but cannot')).toHaveCount(0);
    await page.getByRole('button', { name: 'Task actions' }).click();
    await expect(page.getByTestId('delete-refused')).toContainText(`You cannot delete it - ${PEOPLE.owner.name} is an organisation admin.`);
    await page.keyboard.press('Escape');
    expect((await layoutProblems(page)).problems).toEqual([]);
  });

  test('comments, history and both together are tabs with their counts, comments first', async ({ as }) => {
    const { page } = await as('mia', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.richId}`);
    const tabs = page.getByRole('tablist', { name: 'Comments and history' });
    await expect(tabs.getByRole('tab')).toHaveText([/^Comments\s*6$/, /^History\s*\d+$/, /^All\s*\d+$/]);
    await expect(tabs.getByRole('tab', { name: /Comments/ })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByTestId('task-comment')).toHaveCount(5);
    await expect(page.getByRole('button', { name: 'Show 1 earlier comment' })).toBeVisible();

    await tabs.getByRole('tab', { name: /History/ }).click();
    const history = page.getByRole('list', { name: 'History' });
    // Said as a sentence, whatever it was blocked on.
    await expect(history).toContainText(
      `said it is blocked: Waiting for the proxy vendor to ship the Set-Cookie fix; waiting on ${PEOPLE.pat.name}; waiting for`
    );
    await expect(history).not.toContainText('blocked on to');
    // Olivia's run of priority changes is one line that opens to each.
    const run = history.getByTestId('history-entry').filter({ hasText: 'changed priority three times' });
    await expect(run).toHaveCount(1);
    await run.getByRole('button', { name: /changes$/ }).click();
    await expect(run.getByRole('list', { name: 'Changes' }).getByRole('listitem').first()).toContainText('changed priority from High to Urgent');

    await tabs.getByRole('tab', { name: /^All/ }).click();
    await expect(page.getByText('Filed from the support escalation this morning.')).toBeVisible();
    await expect(page.getByTestId('history-entry').first()).toBeVisible();
  });

  test('a long description folds after its first lines and says how much is folded', async ({ as }) => {
    const { page } = await as('mia', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.richId}`);
    const description = page.getByTestId('task-description');
    await expect(description).toContainText('Reproduce on a clean Safari profile');
    await expect(description).not.toContainText('See the incident write-up');
    const more = page.getByRole('button', { name: /^Show more \(\d+ lines\)$/ });
    await expect(more).toBeVisible();
    await more.click();
    await expect(description).toContainText('See the incident write-up');
    await page.getByRole('button', { name: 'Show less' }).first().click();
    await expect(description).not.toContainText('See the incident write-up');
  });

  test('an empty task shows small Add links in place of empty blocks', async ({ as }) => {
    const { page } = await as('mia', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.emptyId}`);
    const panel = page.getByTestId('task-properties');
    await expect(panel.getByRole('button', { name: 'Add due date' })).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Add labels' })).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Blocked on' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add a description' })).toBeVisible();
    await expect(page.getByTestId('task-blocked-on')).toHaveCount(0);

    // + Labels opens the picker, and a label made there lands on the task.
    await panel.getByRole('button', { name: 'Add labels' }).click();
    const name = `tidy-${Date.now().toString(36)}`;
    await page.getByLabel('Add a label').fill(name);
    await page.getByRole('button', { name: `Make the label “${name}”` }).click();
    await expect(panel.getByRole('list', { name: 'Labels on this task' }).getByText(name)).toBeVisible();
    await page.keyboard.press('Escape');

    // + Blocked on asks why, and the strip then shows at the top.
    await panel.getByRole('button', { name: 'Blocked on' }).click();
    const dialog = page.getByRole('dialog', { name: 'Mark blocked' });
    await dialog.getByLabel('Blocked on', { exact: true }).fill('Waiting for the release date');
    await dialog.getByRole('button', { name: 'Mark blocked' }).click();
    await expect(page.getByTestId('task-blocked-on')).toContainText('Waiting for the release date');
    const owner = await apiAs('owner');
    await owner.patch(`/tasks/${s.emptyId}`, { status: 'todo' });
    await owner.dispose();
  });

  test('single keys work on the task page, with their keys in the tooltips, and never while typing', async ({ as }) => {
    const { page } = await as('owner', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.emptyId}`);
    const panel = page.getByTestId('task-properties');
    await expect(panel.getByRole('combobox', { name: 'Status' })).toHaveAttribute('title', 'Change the status (S)');
    await expect(panel.getByRole('combobox', { name: 'Priority' })).toHaveAttribute('title', 'Change the priority (P)');
    await expect(panel.getByRole('button', { name: 'Add due date' })).toHaveAttribute('aria-keyshortcuts', 'D');
    await page.evaluate(() => {
      // The browser's own calendar cannot be seen by a test; that it was asked for can.
      (window as unknown as { pickerAsked: number }).pickerAsked = 0;
      HTMLInputElement.prototype.showPicker = function () {
        (window as unknown as { pickerAsked: number }).pickerAsked++;
      };
    });

    await blur(page);
    await page.keyboard.press('s');
    await expect(page.getByRole('listbox')).toBeVisible();
    await expect(page.getByRole('listbox').getByRole('option', { selected: true })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('listbox')).toBeHidden();

    await blur(page);
    await page.keyboard.press('p');
    await expect(page.getByRole('listbox')).toBeVisible();
    await expect(page.getByRole('listbox').getByRole('option', { selected: true })).toBeFocused();
    await page.keyboard.press('Escape');

    await blur(page);
    await page.keyboard.press('a');
    // Esc is heard once the search box has the focus, a moment after it shows.
    await expect(page.getByRole('combobox', { name: 'Search people', exact: true })).toBeFocused();
    await expect(page.getByRole('combobox', { name: 'Search people', exact: true })).toHaveValue('');
    await page.keyboard.press('Escape');
    // Closed, it gives the focus back to its own button, a combobox, where a
    // letter is not a shortcut; away from it they work again.
    await expect(page.getByRole('combobox', { name: 'Search people', exact: true })).toHaveCount(0);
    await expect(panel.getByRole('combobox', { name: /Reassign|Assign someone/ })).toBeFocused();

    await blur(page);
    await page.keyboard.press('d');
    await expect.poll(() => page.evaluate(() => (window as unknown as { pickerAsked: number }).pickerAsked)).toBe(1);

    await blur(page);
    await page.keyboard.press('l');
    await expect(page.getByLabel('Add a label')).toBeFocused();
    // Typing in the label box is typing: no status list opens.
    await page.keyboard.type('sp');
    await expect(page.getByLabel('Add a label')).toHaveValue('sp');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await page.keyboard.press('Escape');

    await blur(page);
    await page.keyboard.press('c');
    const comment = page.getByRole('textbox', { name: 'Comment' });
    await expect(comment).toBeFocused();
    await page.keyboard.type('spade');
    await expect(comment).toHaveValue('spade');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(page.getByRole('combobox', { name: 'Search people', exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Cancel' }).click();

    await blur(page);
    await page.keyboard.press('e');
    await expect(page.getByRole('textbox', { name: 'Description' })).toBeFocused();
    await page.keyboard.type('Les');
    await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('Les');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('task-description')).toHaveText('Les');

    // And the cheat sheet lists them.
    await blur(page);
    await page.keyboard.press('?');
    const sheet = page.getByRole('dialog', { name: /keyboard shortcuts/i });
    for (const label of ['Change the priority', 'Change the due date', 'Add a label', 'Quick look at the task a card is on', 'Edit the description']) {
      await expect(sheet.getByText(label)).toBeVisible();
    }
    // A key does nothing behind the sheet.
    await page.keyboard.press('s');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    const owner = await apiAs('owner');
    await owner.patch(`/tasks/${s.emptyId}`, { description: '' });
    await owner.dispose();
  });

  test('quick look opens beside the board from ?peek, Space and the card menu, acts on the task live, and closes with Esc', async ({ as }) => {
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const title = `Peek at me ${stamp}`;
    const task = await owner.post('/tasks', { title, assigneeId: idOf('owner'), description: 'Something to look at quickly.' });
    try {
      const { page } = await as('owner', { width: 1440, height: 900 });
      await openTasks(page, `?tab=board&peek=${task.key}`);
      const look = page.getByTestId('quick-look');
      await expect(look).toBeVisible();
      await expect(look.getByRole('heading', { level: 1, name: title })).toBeVisible();
      // The board is still there behind it.
      await expect(page.getByRole('link', { name: new RegExp(title) }).first()).toBeAttached();

      // Renamed in the quick look, renamed on the board.
      const renamed = `${title} renamed`;
      await look.getByRole('heading', { level: 1, name: title }).click();
      const box = look.getByRole('textbox', { name: 'Title' });
      await box.fill(renamed);
      await box.press('Enter');
      await expect(look.getByRole('heading', { level: 1, name: renamed })).toBeVisible();
      await expect(page.getByRole('link', { name: new RegExp(renamed) }).filter({ visible: true }).first()).toBeVisible();

      // A key works it too: P, then Urgent.
      await blur(page);
      await page.keyboard.press('p');
      await page.getByRole('option', { name: 'Urgent' }).click();
      await expect(look.getByRole('combobox', { name: 'Priority' })).toHaveText('Urgent');
      await expect.poll(async () => (await owner.get(`/tasks/${task.id}`)).priority).toBe('urgent');

      // Esc closes it.
      await blur(page);
      await page.keyboard.press('Escape');
      await expect(look).toBeHidden();
      await expect(page).not.toHaveURL(/peek=/);

      // Space on a card's link opens it, and says its key in the address.
      const link = page.getByRole('link', { name: new RegExp(renamed) }).filter({ visible: true }).first();
      await link.focus();
      await page.keyboard.press('Space');
      await expect(look).toBeVisible();
      await expect(page).toHaveURL(new RegExp(`peek=${task.key}`));
      await page.keyboard.press('Escape');
      await expect(look).toBeHidden();

      // And the card's menu says Quick look.
      const card = page.locator('div.rounded-lg', { has: page.getByRole('link', { name: new RegExp(renamed) }) }).last();
      await card.getByRole('button', { name: 'Task actions' }).click();
      await page.getByRole('menuitem', { name: /Quick look/ }).click();
      await expect(look).toBeVisible();
      await look.getByRole('button', { name: 'Close quick look' }).click();
      await expect(look).toBeHidden();
    } finally {
      await owner.del(`/tasks/${task.id}`).catch(() => {});
      await owner.dispose();
    }
  });

  test('a mention made with the @ picker shows the name once, and so does one typed out in full', async ({ as }) => {
    const { page } = await as('mia', { width: 1440, height: 900 });
    await page.goto(`/tasks/${s.emptyId}`);
    await page.getByRole('button', { name: 'Add comment' }).click();
    const box = page.getByRole('textbox', { name: 'Comment' });
    await box.pressSequentially('@ali');
    await page.getByRole('listbox', { name: 'People to mention' }).getByRole('option', { name: /Alice Archer/ }).click();
    await box.pressSequentially('can you check the release notes?');
    await page.getByRole('button', { name: 'Post comment' }).click();
    const posted = page.getByTestId('task-comment').filter({ hasText: 'can you check the release notes?' });
    await expect(posted.getByTestId('mention')).toHaveText('@Alice Archer');
    await expect(posted).not.toContainText('Archer Archer');

    // Written by hand with her full name, on the rich task.
    await page.goto(`/tasks/${s.richId}`);
    const typed = page.getByTestId('task-comment').filter({ hasText: 'first-party refresh path on its own' });
    await expect(typed.getByTestId('mention')).toHaveText('@Alice Archer');
    await expect(typed).not.toContainText('Archer Archer');
  });

  test('on a phone the status is a pill under the title, the facts follow as rows, and the comment bar stays at the bottom', async ({ as }) => {
    const { page } = await as('mia', { width: 390, height: 844 });
    await page.goto(`/tasks/${s.richId}`);
    const title = page.getByRole('heading', { level: 1, name: RICH_TITLE });
    const pill = page.getByTestId('status-pill');
    await expect(pill.getByRole('combobox', { name: 'Status' })).toBeVisible();
    const panel = page.getByTestId('task-properties');
    // The pill says the status, so the rows do not say it again.
    await expect(panel.getByTestId('prop-status')).toHaveCount(0);
    for (const id of ['prop-assignee', 'prop-priority', 'prop-due', 'prop-labels']) await expect(panel.getByTestId(id)).toBeVisible();
    await expect(panel.getByTestId('prop-type')).toHaveCount(0);
    // Title, then the pill, then the facts, then the description, as the board draws it.
    const y = async (l: import('@playwright/test').Locator) => (await l.boundingBox())!.y;
    expect(await y(pill)).toBeGreaterThan(await y(title));
    expect(await y(panel)).toBeGreaterThan(await y(pill));
    expect(await y(page.getByTestId('task-description'))).toBeGreaterThan(await y(panel));
    const tabs = page.getByRole('tablist', { name: 'Comments and history' });
    const top = await page.getByTestId('task-scroll').evaluate((el) => el.getBoundingClientRect().top);
    const at = await tabs.evaluate((el) => el.getBoundingClientRect().top);
    expect(at - top).toBeLessThan(844 * 2);
    // The comment bar is at the bottom of the screen and stays there as the page scrolls.
    const bar = page.getByTestId('comment-bar');
    await expect(bar.getByRole('textbox', { name: 'Comment' })).toBeVisible();
    const before = (await bar.boundingBox())!;
    expect(before.y + before.height).toBeLessThanOrEqual(844);
    await page.getByTestId('task-scroll').evaluate((el) => el.scrollTo(0, el.scrollHeight));
    expect((await bar.boundingBox())!.y).toBe(before.y);
    await panel.getByRole('button', { name: /^All details/ }).click();
    await expect(panel.getByTestId('prop-type')).toBeVisible();
    expect((await layoutProblems(page, { phone: true })).problems).toEqual([]);
    // It posts.
    const words = `From the bar ${Date.now()}`;
    await bar.getByRole('textbox', { name: 'Comment' }).fill(words);
    await bar.getByRole('button', { name: 'Post comment' }).click();
    await expect(page.getByTestId('task-comment').filter({ hasText: words })).toBeVisible();
    await expect(bar.getByRole('textbox', { name: 'Comment' })).toHaveValue('');
    // Files still go on a comment from a phone: the clip opens the full box, which attaches them.
    await bar.getByRole('button', { name: 'Attach files' }).click();
    await expect(page.getByTestId('task-comments').getByRole('button', { name: 'Attach', exact: true })).toBeVisible();
  });

  test('screenshots of the task page and the quick look', async ({ as }) => {
    test.setTimeout(240_000);
    for (const theme of ['light', 'dark'] as const) {
      const { page } = await as('mia', { width: 1440, height: 900, theme });
      await page.goto(`/tasks/${s.richId}`);
      await expect(page.getByRole('heading', { level: 1, name: RICH_TITLE })).toBeVisible();
      await expect(page.getByTestId('task-comment').first()).toBeVisible();
      await expect(page.getByRole('list', { name: 'Pull requests' })).toBeVisible();
      await settled(page);
      await page.screenshot({ path: `${SHOTS}/task-1440-fold-${theme}.png` });
      await fullShot(page, `${SHOTS}/task-1440-full-${theme}.png`);
      await page.getByRole('tab', { name: /History/ }).click();
      await page.getByTestId('history-entry').filter({ hasText: 'three times' }).getByRole('button').click();
      await fullShot(page, `${SHOTS}/task-1440-history-${theme}.png`);
      await page.goto(`/tasks/${s.emptyId}`);
      await expect(page.getByRole('heading', { level: 1, name: s.emptyTitle })).toBeVisible();
      await settled(page);
      await page.screenshot({ path: `${SHOTS}/task-empty-1440-${theme}.png` });

      const phone = await as('mia', { width: 390, height: 844, theme });
      await phone.page.goto(`/tasks/${s.richId}`);
      await expect(phone.page.getByTestId('task-comment').first()).toBeVisible();
      await settled(phone.page);
      await phone.page.screenshot({ path: `${SHOTS}/task-390-fold-${theme}.png` });
      await fullShot(phone.page, `${SHOTS}/task-390-full-${theme}.png`);
      await phone.page.goto(`/tasks/${s.emptyId}`);
      await expect(phone.page.getByRole('heading', { level: 1, name: s.emptyTitle })).toBeVisible();
      await fullShot(phone.page, `${SHOTS}/task-empty-390-${theme}.png`);

      // The quick look over the board.
      await openTasks(page, `?tab=board&peek=${s.richKey}`);
      await expect(page.getByTestId('quick-look').getByRole('heading', { level: 1, name: RICH_TITLE })).toBeVisible();
      await expect(page.getByTestId('quick-look').getByTestId('task-comment').first()).toBeVisible();
      await settled(page);
      await page.screenshot({ path: `${SHOTS}/quicklook-1440-${theme}.png` });
      await openTasks(phone.page, `?tab=board&peek=${s.richKey}`);
      await expect(phone.page.getByTestId('quick-look').getByRole('heading', { level: 1, name: RICH_TITLE })).toBeVisible();
      await settled(phone.page);
      await phone.page.screenshot({ path: `${SHOTS}/quicklook-390-${theme}.png` });
    }
  });
});
