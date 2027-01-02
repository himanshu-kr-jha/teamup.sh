import { mkdirSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { layoutProblems } from './support/layout';
import { PASSWORD } from './support/people';

// Screenshots of the new board for a person to look at. Not part of the suite:
// it runs only with BOARD_SHOTS=1.
test.skip(!process.env.BOARD_SHOTS, 'screenshots only on request');

const OUT = process.env.BOARD_SHOTS_DIR ?? path.resolve('board-shots');
mkdirSync(OUT, { recursive: true });

const day = (offset: number) => {
  const d = new Date();
  d.setDate(d.getDate() + offset);
  d.setHours(23, 59, 0, 0);
  return d.toISOString();
};

let seeded = false;
async function seed() {
  if (seeded) return;
  seeded = true;
  const owner = await apiAs('owner');
  const users = (await owner.get('/users')).users as { id: string; email: string }[];
  let ravi = users.find((u) => u.email === 'ravi@e2e.test')?.id;
  if (!ravi) {
    const made = await owner.post('/users', { name: 'Ravi Rao', email: 'ravi@e2e.test', role: 'member' });
    ravi = made.id ?? made.user?.id;
  }
  const projects = (await owner.get('/projects')).projects as { id: string; key: string }[];
  if (projects.some((p) => p.key === 'PHO')) return;
  const proj: Record<string, string> = {};
  for (const [key, name] of [
    ['PHO', 'Photon Web'],
    ['BIL', 'Billing'],
    ['MOB', 'Mobile App'],
    ['DAT', 'Data Platform'],
  ]) {
    proj[key] = (await owner.post('/projects', { name, key })).id;
  }
  const lab: Record<string, string> = {};
  for (const [name, color] of [
    ['bug', '#ef4444'],
    ['security', '#f97316'],
    ['backend', '#6366f1'],
    ['frontend', '#06b6d4'],
    ['design', '#ec4899'],
    ['infra', '#84cc16'],
  ]) {
    lab[name] = (await owner.post('/labels', { name, color })).id;
  }
  const as = { owner, mia: await apiAs('mia') };
  const who = ['alice', 'pat', 'mia', 'ann', 'sam', 'max', 'alice', 'pat'] as const;
  const titles = [
    'Safari users are signed out after the tab sleeps',
    'Timezone bug in the stand-up reminder',
    'Proxy vendor ships the Set-Cookie fix',
    'Update the privacy policy page',
    'Remove the legacy v1 endpoints',
    'Invoice PDFs show the wrong VAT number',
    'Retry failed card payments overnight',
    'Dark mode contrast on the settings page',
    'Push notifications on Android 15',
    'Offline drafts lost when the app is killed',
    'Nightly export to the warehouse takes 4 hours',
    'Partition the events table by month',
    'Dashboard tiles flicker on refresh',
    'Rate limit the public search API',
    'Rotate the database credentials',
    'Onboarding checklist for new admins',
    'Bulk edit labels on tasks',
    'Refund flow for annual plans',
    'Crash on launch with an empty profile picture',
    'Deep links open the wrong screen',
    'Backfill missing customer regions',
    'Alert when the queue is backed up',
    'Keyboard shortcuts for the editor',
    'Accessibility audit of the checkout',
    'Migrate the cron jobs to the scheduler',
    'Upgrade Postgres to 18 on staging',
    'Usage-based pricing experiment',
    'Tax rates for the new EU countries',
    'Biometric sign-in on iOS',
    'App store screenshots for 3.0',
    'dbt models for the revenue report',
    'Data retention policy for logs',
    'Image uploads fail over 20 MB',
    'Search results ignore accents',
    'Two-factor recovery codes',
    'Webhooks for subscription changes',
    'Slow cold start on older phones',
    'Translate the app into Hindi',
    'Kafka consumer lag after deploys',
    'Anonymise the analytics events',
    'Password reset email lands in spam',
    'Session timeout setting for admins',
    'Coupon codes for the spring sale',
    'Dunning emails for failed renewals',
    'Tablet layout for the task board',
    'Sync contacts in the background',
    'Schema registry for event types',
    'Cost report for the data cluster',
    'Broken avatar on the people page',
    'CSV import of past invoices',
    'Feature flags for the beta',
    'Crash reporting for the release build',
    'Query timeout on the big dashboards',
    'Single sign-on with Okta',
    'Archive old projects automatically',
    'Proration when changing plans',
    'Swipe to complete on the task list',
    'Daily snapshot of the metrics store',
  ];
  const statuses = ['todo', 'in_progress', 'in_review', 'blocked', 'done'];
  const priorities = ['high', 'medium', 'urgent', 'low', 'medium', 'high'];
  const keys = ['PHO', 'BIL', 'MOB', 'DAT', 'PHO', 'BIL', 'MOB', 'DAT', ''];
  const labelSets = [['bug', 'security'], ['backend'], ['frontend', 'design'], [], ['bug'], ['infra', 'backend', 'security'], ['design'], ['bug', 'frontend', 'design', 'infra']];
  const dues = [-3, 2, null, -1, 5, 12, null, -6, 1, null, 20];
  for (let i = 0; i < titles.length; i++) {
    const assignee = who[i % who.length];
    // Mia may only give work to her own teams; the owner to anybody.
    const creator = i % 3 === 1 && ['alice', 'pat', 'mia', 'ann'].includes(assignee) ? as.mia : as.owner;
    const status = statuses[i % 7 === 6 ? 3 : i % 5];
    const due = dues[i % dues.length];
    const key = keys[i % keys.length];
    const assigneeId = assignee === 'ann' && i % 2 ? undefined : idOf(assignee as never);
    const t = await creator.post('/tasks', {
      title: titles[i],
      description: i % 4 === 0 ? 'Steps to reproduce, what we expect, and what happens instead.' : undefined,
      assigneeId: assigneeId ?? (i === 7 ? ravi : undefined),
      priority: priorities[i % priorities.length],
      taskType: i % 6 === 0 ? 'bug' : i % 9 === 0 ? 'story' : 'task',
      projectId: key ? proj[key] : undefined,
      dueDate: due === null ? undefined : day(due),
      labels: labelSets[i % labelSets.length].map((l) => lab[l]),
      status: status === 'blocked' ? 'todo' : status,
    });
    if (status === 'blocked') {
      await as.owner.patch(`/tasks/${t.id}`, { status: 'blocked', blockedOn: { note: 'Waiting for the vendor to answer', userId: null, taskId: null } });
    }
    if (i % 7 === 2) await as.owner.post(`/tasks/${t.id}/watchers`, { userId: idOf('mia') });
  }
  void PASSWORD;
  await Promise.all(Object.values(as).map((a) => a.dispose()));
}

async function shot(page: Page, name: string, phone: boolean) {
  await page.waitForTimeout(400);
  const report = await layoutProblems(page, { phone });
  if (report.problems.length) console.log(`LAYOUT ${name}:`, report.problems.join(' | '));
  await page.screenshot({ path: path.join(OUT, `${name}.png`) });
}

// The widths every screen of the new look is shown at (ROUND1.md, Done for every screen).
const VIEWPORTS = [
  { name: '1280', width: 1280, height: 800 },
  { name: '768', width: 768, height: 1024 },
  { name: '360', width: 360, height: 780 },
] as const;

for (const vp of VIEWPORTS) {
  for (const theme of ['light', 'dark'] as const) {
    test(`board ${vp.name} ${theme}`, async ({ as }) => {
      test.setTimeout(300_000);
      await seed();
      const phone = vp.width < 768;
      const suffix = `${vp.name}-${theme}`;
      const { page } = await as('mia', { width: vp.width, height: vp.height, theme });
      await page.goto('/tasks');
      await expect(page.getByTestId('task-card').first()).toBeVisible();
      await shot(page, `board-myteam-${suffix}`, phone);
      for (const v of ['mine', 'overdue', 'blocked', 'all']) {
        await page.goto(`/tasks?view=${v}`);
        await expect(page.getByTestId('board')).toBeVisible();
        await page.waitForTimeout(600);
        await shot(page, `board-${v}-${suffix}`, phone);
      }
      await page.goto('/tasks?view=all&projects=PHO,MOB&priority=high');
      await page.waitForTimeout(600);
      await page.getByTestId('board-filter').click();
      await shot(page, `filter-menu-${suffix}`, phone);
      await page.getByRole('menuitem', { name: /Project/ }).click();
      await shot(page, `filter-project-${suffix}`, phone);
      await page.keyboard.press('Escape');
      await page.keyboard.press('Escape');
      await shot(page, `chips-${suffix}`, phone);
      await page.goto('/tasks?view=all');
      await page.waitForTimeout(400);
      // A phone opens Display from the Filter menu (PhoneTasks board), so only a laptop has the button.
      if (!phone) {
        await page.getByTestId('board-display').click();
        await shot(page, `display-menu-${suffix}`, phone);
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog', { name: 'Display options' })).toHaveCount(0);
      }
      if (!phone) {
        const layout = page.getByRole('radiogroup', { name: 'Layout' });
        await layout.getByRole('radio', { name: 'list' }).click();
        await page.waitForTimeout(400);
        await shot(page, `list-${suffix}`, phone);
        await layout.getByRole('radio', { name: 'board' }).click();
      }
      // The quick look over the board: J to the first card, Space.
      await page.goto('/tasks?view=all');
      await expect(page.getByTestId('task-card').first()).toBeVisible();
      await page.locator('body').click({ position: { x: 5, y: 400 } });
      await page.keyboard.press('j');
      await page.keyboard.press('Space');
      await expect(page.getByTestId('quick-look').getByRole('heading', { level: 1 })).toBeVisible();
      await page.waitForTimeout(600);
      await shot(page, `quicklook-${suffix}`, phone);
      await page.keyboard.press('Escape');
      await expect(page.getByTestId('quick-look')).toHaveCount(0);
      // A task's own page, and a search that finds nothing.
      await page.goto('/tasks?view=all');
      await page.getByTestId('task-card').first().getByRole('link').first().click();
      await expect(page.getByTestId('task-page').getByRole('heading', { level: 1 })).toBeVisible();
      await page.waitForTimeout(600);
      await shot(page, `task-page-${suffix}`, phone);
      await page.goto('/tasks?view=all');
      // A phone's search box opens from its button in the header (PhoneTasks board).
      if (phone) await page.getByRole('button', { name: 'Search tasks' }).click();
      await page.getByRole('textbox', { name: 'Search tasks' }).fill('nothing has this word');
      await expect(page.getByText('No task matches the search')).toBeVisible();
      await shot(page, `search-empty-${suffix}`, phone);
      await page.goto('/tasks/reports');
      await page.waitForTimeout(800);
      await shot(page, `reports-overview-${suffix}`, phone);
      await page.goto('/tasks/reports?tab=scrum');
      await page.waitForTimeout(800);
      await shot(page, `reports-scrum-${suffix}`, phone);
      await page.goto('/tasks/reports?tab=contribution');
      await page.waitForTimeout(800);
      await shot(page, `reports-contribution-${suffix}`, phone);

      const member = await as('alice', { width: vp.width, height: vp.height, theme });
      await member.page.goto('/tasks');
      await expect(member.page.getByTestId('board')).toBeVisible();
      await member.page.waitForTimeout(600);
      await shot(member.page, `board-member-${suffix}`, phone);
    });
  }
}
