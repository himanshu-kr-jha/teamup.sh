import type { Locator, Page, Route } from '@playwright/test';
import { expect, test, openTasks, type Session } from './support/fixtures';
import { sectionLink } from './support/settings';

// product-gaps-dec section 2: the server decides what is wrong with a field
// once, and the form shows it under that field.
//
// Written before the build, from the spec alone. What the forms have to offer
// for these to find it: each control keeps its label, and its error is the
// text of the element its aria-describedby names, with aria-invalid="true";
// a form-level message is the banner with role="alert".

const SHOTS = 'test-results/forms';
const stamp = () => `${Date.now() % 1_000_000}`;

/** Removes console errors a test causes on purpose with a routed refusal. */
function forgive(session: Session, ...patterns: RegExp[]) {
  const kept = session.problems.filter((p) => !patterns.some((re) => re.test(p)));
  session.problems.splice(0, session.problems.length, ...kept);
}

/** The words the page ties to a control through aria-describedby. */
const described = (control: Locator) =>
  control.evaluate((el) =>
    (el.getAttribute('aria-describedby') ?? '')
      .split(/\s+/)
      .filter(Boolean)
      .map((id) => document.getElementById(id)?.textContent ?? '')
      .join(' ')
  );

/** Asserts a message is shown under a control, marks it invalid, and is not repeated in a banner. */
async function saidUnder(scope: Page | Locator, control: Locator, message: string | RegExp) {
  await expect.poll(() => described(control), { message: 'the error is tied to the field' }).toMatch(message);
  await expect(control).toHaveAttribute('aria-invalid', 'true');
  const error = scope.getByText(message).first();
  await expect(error).toBeVisible();
  const [c, e] = [await control.boundingBox(), await error.boundingBox()];
  expect(e!.y, 'the message is under the field').toBeGreaterThanOrEqual(c!.y + c!.height - 1);
  await expect(scope.getByRole('alert').filter({ hasText: message })).toHaveCount(0);
}

/** Answers one request with a 4xx that names a field, as the server will. */
const refuseField = (status: number, field: string, message: string) => (route: Route) =>
  route.fulfill({ status, contentType: 'application/json', body: JSON.stringify({ error: message, fields: { [field]: message } }) });

async function openNewChannel(page: Page) {
  await page.goto('/chat');
  await page.getByRole('button', { name: 'New conversation' }).click();
  await page.getByRole('menuitem', { name: 'New channel' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByLabel('Name')).toBeVisible();
  return dialog;
}

test.describe('field errors from the server', () => {
  test('a taken channel name is said under the name', async ({ as }) => {
    const olivia = await as('owner');
    const page = olivia.page;
    const dialog = await openNewChannel(page);
    const name = dialog.getByLabel('Name');
    // The seeded channel is e2e-room; the box lowercases what is typed.
    await name.fill('E2E-Room');
    await expect(name).toHaveValue('e2e-room');
    await dialog.getByRole('button', { name: 'Create channel' }).click();

    await expect(dialog).toBeVisible();
    const taken = /There is already a channel called “.+”\./;
    await saidUnder(dialog, name, taken);
    await expect(name).toBeFocused();

    // Editing the field clears it.
    await name.press('End');
    await name.type('x');
    await expect(dialog.getByText(taken)).toHaveCount(0);
    await expect(name).not.toHaveAttribute('aria-invalid', 'true');
    forgive(olivia, /status of 409/);
  });

  test('a channel name too long is said before and after sending', async ({ as }) => {
    const olivia = await as('owner');
    const page = olivia.page;
    const dialog = await openNewChannel(page);
    const name = dialog.getByLabel('Name');
    const create = dialog.getByRole('button', { name: 'Create channel' });

    await name.fill('n'.repeat(80));
    await expect(dialog.getByText('At most 80 characters.')).toHaveCount(0);
    await name.type('n');
    await expect(dialog.getByText('At most 80 characters.')).toBeVisible();
    await expect(create).toBeDisabled();
    await expect(create).toHaveAttribute('title', /At most 80 characters/);

    // The same limit from the server, when the client's check is bypassed.
    await name.fill(`short-${stamp()}`);
    await expect(create).toBeEnabled();
    await page.route('**/api/channels', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      const body = JSON.parse(route.request().postData() ?? '{}');
      await route.continue({ postData: JSON.stringify({ ...body, name: 'x'.repeat(81) }) });
    });
    await create.click();
    await saidUnder(dialog, name, 'At most 80 characters.');
    forgive(olivia, /status of 400/);
  });

  test("every main form shows the server's word under the field", async ({ as }) => {
    test.setTimeout(120_000);
    const olivia = await as('owner');
    const page = olivia.page;
    const word = (form: string) => `The server says no to this ${form}.`;

    // New task.
    await openTasks(page);
    await page.getByRole('button', { name: /^new task$/i }).first().click();
    let dialog = page.getByRole('dialog');
    await dialog.getByLabel('Title').fill(`Task ${stamp()}`);
    await page.route('**/api/tasks', (route) =>
      route.request().method() === 'POST' ? refuseField(400, 'title', word('task'))(route) : route.continue()
    );
    await dialog.getByRole('button', { name: 'Create task' }).click();
    await saidUnder(dialog, dialog.getByLabel('Title'), word('task'));
    await page.keyboard.press('Escape');

    // New team.
    await page.goto('/organization');
    await sectionLink(page, 'Teams').click();
    await page.getByRole('button', { name: 'New team' }).click();
    dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name', { exact: true }).fill(`Team ${stamp()}`);
    await page.route('**/api/teams', (route) =>
      route.request().method() === 'POST' ? refuseField(409, 'name', word('team'))(route) : route.continue()
    );
    await dialog.getByRole('button', { name: 'Create team' }).click();
    await saidUnder(dialog, dialog.getByLabel('Name', { exact: true }), word('team'));
    await page.keyboard.press('Escape');

    // Team rename.
    await page.route('**/api/teams/*', (route) =>
      route.request().method() === 'PATCH' ? refuseField(409, 'name', word('team name'))(route) : route.continue()
    );
    const backend = page.getByText('Backend', { exact: true }).first().locator('xpath=../..');
    await backend.getByRole('button', { name: 'Rename' }).click();
    dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name', { exact: true }).fill(`Backend ${stamp()}`);
    await dialog.getByRole('button', { name: /^(Rename|Save)/ }).click();
    await saidUnder(dialog, dialog.getByLabel('Name', { exact: true }), word('team name'));
    await page.keyboard.press('Escape');

    // New role.
    await sectionLink(page, 'Roles').click();
    await page.getByRole('button', { name: 'New role' }).click();
    dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name', { exact: true }).fill(`Role ${stamp()}`);
    await page.route('**/api/roles', (route) =>
      route.request().method() === 'POST' ? refuseField(400, 'name', word('role'))(route) : route.continue()
    );
    await dialog.getByRole('button', { name: 'Create role' }).click();
    await saidUnder(dialog, dialog.getByLabel('Name', { exact: true }), word('role'));
    await page.keyboard.press('Escape');

    // Organization name.
    await sectionLink(page, 'Appearance and logo').click();
    const card = page.getByRole('region', { name: 'Appearance and logo', exact: true }).filter({ has: page.getByRole('heading', { name: 'Organization', exact: true }) });
    await page.route('**/api/org', (route) =>
      route.request().method() === 'PATCH' ? refuseField(400, 'name', word('organization name'))(route) : route.continue()
    );
    const orgName = card.getByLabel('Name', { exact: true });
    await orgName.fill(`Org ${stamp()}`);
    await page.getByRole('region', { name: 'Unsaved changes' }).getByRole('button', { name: 'Save changes' }).click();
    await saidUnder(card, orgName, word('organization name'));

    // Settings > Profile.
    await page.goto('/settings?tab=profile');
    await page.route('**/api/users/*', (route) =>
      route.request().method() === 'PATCH' ? refuseField(400, 'name', word('display name'))(route) : route.continue()
    );
    const display = page.getByLabel('Display name');
    await display.fill(`Olivia ${stamp()}`);
    await page.getByRole('button', { name: 'Save changes' }).click();
    await saidUnder(page, display, word('display name'));

    forgive(olivia, /status of (400|409)/);
  });

  test('a server failure stays a form-level message', async ({ as }) => {
    const olivia = await as('owner');
    const page = olivia.page;
    const dialog = await openNewChannel(page);
    await dialog.getByLabel('Name').fill(`fails-${stamp()}`);
    await page.route('**/api/channels', (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"pq: something internal","fields":{"name":"internal"}}' })
        : route.continue()
    );
    await dialog.getByRole('button', { name: 'Create channel' }).click();
    await expect(dialog.getByRole('alert')).toContainText('Could not create channel.');
    await expect(dialog.getByLabel('Name')).not.toHaveAttribute('aria-invalid', 'true');
    await expect(dialog.getByText('internal')).toHaveCount(0);
    forgive(olivia, /status of 500/);
  });

  test('field errors on a phone, dark', async ({ as }) => {
    const olivia = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
    const page = olivia.page;
    const dialog = await openNewChannel(page);
    const name = dialog.getByLabel('Name');
    const long = `a-rather-long-channel-name-for-a-phone-${stamp()}`;
    await name.fill(long);
    const message = `There is already a channel called “${long}”.`;
    await page.route('**/api/channels', (route) =>
      route.request().method() === 'POST' ? refuseField(409, 'name', message)(route) : route.continue()
    );
    await dialog.getByRole('button', { name: 'Create channel' }).click();
    await saidUnder(dialog, name, message);

    const error = dialog.getByText(message);
    // Drawn in the destructive colour of the dark theme.
    const colours = await error.evaluate((el) => {
      const probe = document.createElement('span');
      probe.className = 'text-destructive';
      document.body.appendChild(probe);
      const want = getComputedStyle(probe).color;
      probe.remove();
      return { got: getComputedStyle(el).color, want, bg: getComputedStyle(document.body).backgroundColor };
    });
    expect(colours.got).toBe(colours.want);
    expect(colours.got).not.toBe(colours.bg);
    // Wraps inside the dialog rather than running off it.
    const [d, e] = [await dialog.boundingBox(), await error.boundingBox()];
    expect(e!.x).toBeGreaterThanOrEqual(d!.x - 1);
    expect(e!.x + e!.width).toBeLessThanOrEqual(d!.x + d!.width + 1);
    await expect(dialog.getByRole('button', { name: 'Create channel' })).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
    await page.screenshot({ path: `${SHOTS}/channel-name-taken-phone-dark.png` });
    forgive(olivia, /status of 409/);
  });
});
