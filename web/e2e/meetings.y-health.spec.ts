import { test, expect } from './support/fixtures';
import { apiAs, sql } from './support/meetings';
import { OWNER } from './support/people';
import { expectSection } from './support/settings';

// The weekly health check (Idea 16): a page for whoever may change the
// organization's settings, and the same lines emailed to them every week.

const SMTP_PORT = Number(process.env.E2E_MAILPIT_SMTP_PORT ?? 55480);
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';

test.afterAll(() => {
  sql(`DELETE FROM tasks WHERE title LIKE 'Health check %'`);
  sql(`DELETE FROM org_health_settings`);
  sql(`DELETE FROM org_configs WHERE key = 'smtp'`);
});

test('an administrator sees what needs attention, and each line opens where it is fixed', async ({ as }) => {
  const title = `Health check ${Date.now()}`;
  // An overdue task, due two days ago.
  sql(`INSERT INTO tasks (org_id, reporter_id, title, due_date)
       SELECT org_id, id, '${title}', NOW() - INTERVAL '2 days' FROM users WHERE email = '${OWNER.email}'`);

  const olivia = await as('owner');
  await olivia.page.goto('/organization?tab=health');
  const tab = olivia.page.getByTestId('health-tab');
  await expect(tab).toBeVisible();
  await expectSection(olivia.page, 'Health check');
  await expect(tab.getByTestId('health-week')).toContainText('emailed to administrators every Monday at 09:00');
  await expect(tab.getByTestId('health-stat-overdue')).not.toContainText(/^Overdue tasks0/);

  const line = tab.getByTestId('health-line-overdue');
  await expect(line).toContainText(/\d+ tasks? (is|are) overdue/);
  await line.getByRole('link', { name: 'Open' }).click();
  await expect(olivia.page).toHaveURL(/\/tasks\?view=(overdue|all)/);
});

test('the weekly email can be moved or switched off, and is remembered', async ({ as }) => {
  const olivia = await as('owner');
  await olivia.page.goto('/organization?tab=health');
  const card = olivia.page.getByTestId('health-weekly-email');
  await expect(card).toBeVisible();

  await card.getByLabel('Time').fill('16:30');
  await card.getByRole('combobox', { name: 'Day' }).click();
  await olivia.page.getByRole('option', { name: 'Friday' }).click();
  const bar = olivia.page.getByRole('region', { name: 'Unsaved changes' });
  await expect(bar).toContainText('Day');
  await bar.getByRole('button', { name: 'Save changes' }).click();
  await expect(bar).toHaveCount(0);
  await expect(olivia.page.getByTestId('health-week')).toContainText('every Friday at 16:30');

  await card.getByRole('switch', { name: 'Email the health check every week' }).click();
  await bar.getByRole('button', { name: 'Save changes' }).click();
  await expect(olivia.page.getByTestId('health-week')).toContainText('weekly email off');

  await olivia.page.reload();
  await expect(olivia.page.getByTestId('health-week')).toContainText('weekly email off');
  await expect(olivia.page.getByTestId('health-weekly-email').getByRole('switch')).toHaveAttribute('aria-checked', 'false');
});

test('Email me now sends the check to the administrator', async ({ as }) => {
  const reachable = await fetch(`${MAILPIT}/api/v1/messages`).then((r) => r.ok).catch(() => false);
  if (!reachable) throw new Error(`MAILPIT NOT RUNNING at ${MAILPIT}: start it as web/e2e/README-services.md says. This is a setup fault.`);
  await fetch(`${MAILPIT}/api/v1/messages`, { method: 'DELETE' });
  const owner = await apiAs('owner');
  await owner.put('/org/mail', { host: '127.0.0.1', port: SMTP_PORT, user: 'teamup', password: 'mailpit-accepts-any', from: 'TeamUp <teamup@e2e.test>' });
  await owner.dispose();

  const olivia = await as('owner');
  await olivia.page.goto('/organization?tab=health');
  await olivia.page.getByRole('button', { name: 'Email me now' }).click();
  await expect(olivia.page.getByText('The health check is on its way to your inbox.', { exact: true })).toBeVisible();

  let body = '';
  await expect
    .poll(
      async () => {
        const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${OWNER.email}"`)}`);
        const found = ((await res.json()).messages ?? []) as Array<{ ID: string; Subject: string }>;
        const hit = found.find((m) => /health check/.test(m.Subject));
        if (!hit) return false;
        body = (await (await fetch(`${MAILPIT}/api/v1/message/${hit.ID}`)).json()).Text as string;
        return true;
      },
      { message: 'the health check email', timeout: 20_000 },
    )
    .toBe(true);
  expect(body).toContain('/organization?tab=health');
});

test('nobody else sees the page, and the server refuses them', async ({ as }) => {
  const alice = await as('alice');
  await alice.page.goto('/organization?tab=health');
  await expect(alice.page.getByTestId('health-tab')).toHaveCount(0);

  const api = await apiAs('alice');
  expect(await api.status('get', '/org/health')).toBe(403);
  expect(await api.status('get', '/org/health/settings')).toBe(403);
  expect(await api.status('put', '/org/health/settings', { emailOn: false, weekday: 1, time: '09:00' })).toBe(403);
  expect(await api.status('post', '/org/health/send')).toBe(403);
  await api.dispose();
});
