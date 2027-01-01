import { mkdirSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { BASE_URL, type Api } from './support/api';
import { layoutProblems } from './support/layout';
import { apiAs } from './support/meetings';

// Personal API keys and the MCP server (.scratch/api-keys/design.md): a person
// makes a key in Settings, an agent uses it over MCP and a script over REST,
// what they did shows on the task as that person via the key, and once the key
// is revoked both are refused. The agent and the script are Node's fetch with
// no session, as Claude Code or curl would be on the person's machine.

const suffix = Date.now().toString(36).slice(-5);
const SHOTS = process.env.E2E_APIKEY_SHOTS_DIR ?? 'test-results/apikey-shots';

/** One JSON-RPC message to the MCP endpoint, the way a Streamable HTTP client sends it. */
async function mcp(key: string, id: number, method: string, params?: unknown) {
  const res = await fetch(`${BASE_URL}/api/mcp`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${key}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      ...(method === 'initialize' ? {} : { 'MCP-Protocol-Version': '2025-06-18' }),
    },
    body: JSON.stringify({ jsonrpc: '2.0', id, method, ...(params === undefined ? {} : { params }) }),
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null };
}

/** A tool's answer: its JSON, or its error text. */
async function tool(key: string, name: string, args: Record<string, unknown>) {
  const answer = await mcp(key, 2, 'tools/call', { name, arguments: args });
  expect(answer.status, JSON.stringify(answer.body)).toBe(200);
  const result = answer.body.result;
  const text: string = result.content[0].text;
  return { isError: !!result.isError, text, json: result.isError ? null : JSON.parse(text) };
}

async function rest(key: string, method: string, path: string, body?: unknown) {
  const res = await fetch(`${BASE_URL}/api${path}`, {
    method,
    headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null };
}

/** Makes a key in Settings, API keys, and answers the secret the dialog showed once. */
async function makeKeyInSettings(page: Page, name: string, access: 'Read and write' | 'Read only' = 'Read and write') {
  await page.goto('/settings?tab=api-keys');
  const card = page.getByTestId('api-keys');
  await expect(card).toBeVisible();
  await card.getByRole('button', { name: 'New key' }).click();
  const form = page.getByRole('dialog', { name: 'New API key' });
  await form.getByLabel('Name').fill(name);
  await form.getByLabel(access).check();
  await expect(form.getByLabel('90 days')).toBeChecked();
  await form.getByRole('button', { name: 'Make key' }).click();
  const reveal = page.getByRole('dialog', { name: `${name} is ready` });
  await expect(reveal).toBeVisible();
  const secret = (await reveal.getByTestId('api-key-secret').textContent())!.trim();
  expect(secret).toMatch(/^tuk_[A-Za-z0-9_-]{43}$/);
  await expect(reveal.getByTestId('api-key-snippet-claude')).toHaveText(
    `claude mcp add --transport http teamup ${new URL(page.url()).origin}/api/mcp --header "Authorization: Bearer ${secret}"`,
  );
  return { secret, reveal };
}

test.describe('API keys', () => {
  test('1. a key made in Settings works over MCP and REST as its owner, shows on the task, and stops when revoked', async ({ as }) => {
    test.setTimeout(120_000);
    const s = await as('alice');
    const page = s.page;
    const name = `Claude Code ${suffix}`;
    const { secret, reveal } = await makeKeyInSettings(page, name);
    await reveal.getByRole('button', { name: 'I have copied it' }).click();
    const row = page.getByTestId('api-key-row').filter({ hasText: name });
    await expect(row).toContainText(`tuk_…${secret.slice(-4)}`);
    await expect(row).toContainText('Never used');
    // The secret is never in the page again.
    await expect(page.getByText(secret)).toHaveCount(0);

    // An agent over MCP.
    const init = await mcp(secret, 1, 'initialize', {
      protocolVersion: '2025-06-18',
      capabilities: {},
      clientInfo: { name: 'e2e-agent', version: '1' },
    });
    expect(init.status).toBe(200);
    expect(init.body.result.serverInfo.name).toBe('teamup');
    const list = await mcp(secret, 3, 'tools/list');
    expect(list.body.result.tools.map((t: { name: string }) => t.name)).toEqual(
      expect.arrayContaining(['create_task', 'update_task', 'get_task', 'search_tasks', 'list_my_tasks', 'comment_on_task']),
    );
    const who = await tool(secret, 'whoami', {});
    expect(who.json.user.name).toBe('Alice Archer');
    const made = await tool(secret, 'create_task', { title: `Fix the sign-in loop ${suffix}`, priority: 'high' });
    expect(made.isError, made.text).toBe(false);
    const task = made.json.created;
    const changed = await tool(secret, 'update_task', { task: task.key, status: 'in_progress' });
    expect(changed.isError, changed.text).toBe(false);
    expect(changed.json.updated.status).toBe('in_progress');
    expect((await tool(secret, 'comment_on_task', { task: task.key, text: 'Found it: the cookie path.' })).isError).toBe(false);

    // A script over REST.
    const patched = await rest(secret, 'PATCH', `/tasks/${task.id}`, { priority: 'urgent' });
    expect(patched.status, JSON.stringify(patched.body)).toBe(200);
    // Reach stops at tasks and projects, and a key never reaches the keys.
    expect((await rest(secret, 'GET', '/channels')).status).toBe(403);
    expect((await rest(secret, 'GET', '/api-keys')).status).toBe(403);

    // On the task, every change is Alice's, via the key.
    await page.goto(`/tasks/${task.id}`);
    await expect(page.getByText(`Fix the sign-in loop ${suffix}`).first()).toBeVisible();
    const comments = page.getByTestId('task-comments');
    await expect(comments.getByText('Found it: the cookie path.')).toBeVisible();
    await expect(comments.getByTestId('via-api-key')).toContainText(`via API key \u2018${name}\u2019`);
    // Comments and changes together: the comment, the task made, and its changes.
    await page.getByRole('tab', { name: /^All/ }).click();
    const marks = page.getByTestId('via-api-key');
    await expect(marks.first()).toContainText(`via API key \u2018${name}\u2019`);
    expect(await marks.count()).toBeGreaterThanOrEqual(3);

    // Settings now says when and from where it was used.
    await page.goto('/settings?tab=api-keys');
    await expect(row).toContainText('Last used');

    // Revoked, both are refused at once.
    await row.getByRole('button', { name: 'Revoke' }).click();
    const confirm = page.getByRole('dialog', { name: `Revoke ${name}?` });
    await confirm.getByRole('button', { name: 'Revoke' }).click();
    await expect(row).toContainText('Revoked');
    await expect(row.getByRole('button', { name: 'Revoke' })).toHaveCount(0);
    const refused = await rest(secret, 'GET', '/tasks');
    expect(refused.status).toBe(401);
    expect(refused.body.error).toContain('revoked');
    expect((await mcp(secret, 4, 'tools/list')).status).toBe(401);
  });

  test('2. a read-only key reads and is refused every change', async ({ as }) => {
    const s = await as('pat');
    const { secret, reveal } = await makeKeyInSettings(s.page, `Reader ${suffix}`, 'Read only');
    await reveal.getByRole('button', { name: 'I have copied it' }).click();
    const mine = await tool(secret, 'list_my_tasks', {});
    expect(mine.isError, mine.text).toBe(false);
    const write = await tool(secret, 'create_task', { title: 'Should not exist' });
    expect(write.isError).toBe(true);
    expect(write.text).toContain('read-only');
    expect((await rest(secret, 'POST', '/tasks', { title: 'Should not exist' })).status).toBe(403);
  });

  test('3. an administrator turns keys off and every key stops until they are on again', async ({ as }) => {
    let owner: Api | undefined;
    try {
      owner = await apiAs('owner');
      const s = await as('sam');
      const { secret, reveal } = await makeKeyInSettings(s.page, `Sam's script ${suffix}`);
      await reveal.getByRole('button', { name: 'I have copied it' }).click();
      expect((await rest(secret, 'GET', '/tasks')).status).toBe(200);

      const admin = await as('owner');
      await admin.page.goto('/organization?tab=api-keys');
      const tab = admin.page.getByTestId('api-keys-admin');
      await expect(tab.getByTestId('api-key-row').filter({ hasText: `Sam's script ${suffix}` })).toContainText('Sam Sales');
      await tab.getByRole('switch', { name: 'Allow API keys' }).click();
      await expect(tab.getByRole('switch', { name: 'Allow API keys' })).not.toBeChecked();
      const off = await rest(secret, 'GET', '/tasks');
      expect(off.status).toBe(403);
      expect(off.body.error).toContain('turned off');
      await s.page.goto('/settings?tab=api-keys');
      await expect(s.page.getByTestId('api-keys-off')).toBeVisible();

      await tab.getByRole('switch', { name: 'Allow API keys' }).click();
      await expect(tab.getByRole('switch', { name: 'Allow API keys' })).toBeChecked();
      expect((await rest(secret, 'GET', '/tasks')).status).toBe(200);
    } finally {
      // Whatever happened above, the organization is left with keys on.
      await owner?.put('/api-keys/settings', { enabled: true, allowNever: true });
      await owner?.dispose();
    }
  });
});

const VIEWS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 390, height: 844, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 390, height: 844, phone: 'android' as const },
];

test.describe('API keys, for review', () => {
  test.beforeAll(() => mkdirSync(SHOTS, { recursive: true }));

  for (const v of VIEWS) {
    test(`screens ${v.tag}`, async ({ as }) => {
      test.setTimeout(120_000);
      const s = await as('owner', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
      const page = s.page;
      const shot = async (name: string) => {
        await page.evaluate(() => document.fonts.ready);
        const report = await layoutProblems(page, { phone: !!v.phone });
        expect(report.problems, `${name} ${v.tag}`).toEqual([]);
        await page.screenshot({ path: `${SHOTS}/${name}-${v.tag}.png` });
      };

      const keyName = `Claude Code on my laptop ${v.tag}`;
      await page.goto('/settings?tab=api-keys');
      await page.getByTestId('api-keys').getByRole('button', { name: 'New key' }).click();
      const form = page.getByRole('dialog', { name: 'New API key' });
      await form.getByLabel('Name').fill(keyName);
      await page.waitForTimeout(300);
      await shot('new-key');
      await form.getByRole('button', { name: 'Make key' }).click();
      const reveal = page.getByRole('dialog', { name: `${keyName} is ready` });
      await expect(reveal).toBeVisible();
      // The form has gone and the key's dialog has finished opening.
      await expect(page.getByRole('dialog')).toHaveCount(1);
      await page.waitForTimeout(300);
      await shot('reveal-claude');
      await reveal.getByRole('tab', { name: 'Cursor' }).click();
      await expect(reveal.getByRole('tab', { name: 'Cursor' })).toHaveAttribute('data-state', 'active');
      await page.waitForTimeout(300);
      await shot('reveal-cursor');
      await reveal.getByRole('button', { name: 'I have copied it' }).click();
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await expect(page.getByTestId('api-key-row').first()).toBeVisible();
      await shot('settings-keys');

      await page.goto('/organization?tab=api-keys');
      await expect(page.getByTestId('api-keys-admin').getByTestId('api-key-row').first()).toBeVisible();
      await shot('admin-keys');
    });
  }
});
