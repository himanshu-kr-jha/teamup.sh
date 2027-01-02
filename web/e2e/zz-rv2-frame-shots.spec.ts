// Throwaway: screenshots of the frame and Activity beside the design boards.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import { test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';

const OUT = process.env.SHOTS_OUT ?? '/private/tmp/claude-501/s/658983616863/scratchpad/rv2/shots/frame/review';
const WIDTHS = [360, 768, 1280];
const HEIGHT: Record<number, number> = { 360: 780, 768: 1024, 1280: 860 };
const q = (text: string) => `'${text.replace(/'/g, "''")}'`;

const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

async function seed() {
  sql(`DELETE FROM leave_changes; DELETE FROM leave_periods; DELETE FROM notifications WHERE user_id = ${q(idOf('owner'))}`);
  const owner = await apiAs('owner');
  const types = await owner.get<{ types: { id: string; name: string }[] }>('/leave/types');
  let casual = types.types.find((t) => t.name === 'Casual');
  if (!casual) casual = await owner.post('/leave/types', { name: 'Casual', daysPerYear: 12, carryOverMax: 0 });
  const monday = new Date();
  monday.setHours(12, 0, 0, 0);
  monday.setDate(monday.getDate() + ((8 - monday.getDay()) % 7 || 7));
  const wednesday = new Date(monday);
  wednesday.setDate(monday.getDate() + 2);
  const sam = await apiAs('sam');
  const leave = await sam.post<{ id: string }>('/leave', {
    startsOn: ymd(monday),
    endsOn: ymd(wednesday),
    part: 'full',
    note: 'Family function.',
    typeId: casual!.id,
  });
  sql(`DELETE FROM notifications WHERE user_id = ${q(idOf('owner'))}`);
  const rows: [string, string, string, Record<string, string>, boolean, string][] = [
    ['chat.mention', 'Alice mentioned you', 'Ran them. One flaky reconnect on a weak network.', {}, false, '5 minutes'],
    ['task.assigned', 'PHO-212 assigned to you', 'Reconnect loops on 2G networks · Urgent', {}, false, '10 minutes'],
    ['call.missed', 'Missed call from Mia', 'Release 2.14 check · 2 min', {}, false, '30 minutes'],
    ['leave.asked', 'Sam Sales asked for leave', 'Casual: Mon to Wed, 3 days', { leaveId: leave.id, userId: idOf('sam') }, false, '1 hour'],
    ['feed.alert', 'Build failed on main', 'Tekton · web tests, part 3 of 8', {}, true, '2 hours'],
    ['chat.thread_reply', 'Pat replied in a thread', 'I can take the certificates today.', {}, true, '3 hours'],
  ];
  const values = rows.map(
    ([type, title, body, data, read, ago]) =>
      `(${q(type)}, ${q(title)}, ${q(body)}, ${q(JSON.stringify(data))}::jsonb, (${read ? `now() - interval ${q(ago)}` : 'NULL'})::timestamptz, now() - interval ${q(ago)})`
  );
  sql(`INSERT INTO notifications (org_id, user_id, type, title, body, data, read_at, created_at)
       SELECT u.org_id, u.id, v.type, v.title, v.body, v.data, v.read_at, v.created_at
       FROM users u, (VALUES ${values.join(', ')}) AS v(type, title, body, data, read_at, created_at)
       WHERE u.id = ${q(idOf('owner'))}`);
}

async function snap(page: Page, name: string, width: number, theme: string) {
  await page.waitForTimeout(500);
  await page.screenshot({ path: path.join(OUT, `${name}-${width}-${theme}.png`) });
}

test('rv2 frame screenshots', async ({ as }) => {
  test.setTimeout(20 * 60_000);
  mkdirSync(OUT, { recursive: true });
  await seed();
  for (const theme of ['light', 'dark'] as const) {
    for (const width of WIDTHS) {
      const { page } = await as('owner', { width, height: HEIGHT[width], theme });
      const wide = width >= 1024;
      await page.goto('/chat');
      await page.waitForLoadState('networkidle').catch(() => undefined);
      await snap(page, 'chat', width, theme);
      await page.goto('/activity');
      await page.waitForLoadState('networkidle').catch(() => undefined);
      await snap(page, 'activity', width, theme);
      if (wide) {
        await page.locator('[data-activity-item]').filter({ hasText: 'asked for leave' }).click();
        await page.waitForLoadState('networkidle').catch(() => undefined);
        await snap(page, 'activity-leave', width, theme);
        await page.getByRole('button', { name: 'Your account' }).click();
        await snap(page, 'account-menu', width, theme);
        await page.keyboard.press('Escape');
        await page.goto('/meetings');
        await page.waitForLoadState('networkidle').catch(() => undefined);
        await snap(page, 'meetings', width, theme);
        await page.goto('/chat');
        await page.getByRole('button', { name: 'Collapse sidebar' }).click();
        await snap(page, 'collapsed', width, theme);
        await page.getByRole('button', { name: 'Expand sidebar' }).click();
        // Focus view as drawn: with a conversation open, so the list steps aside too.
        await page.getByRole('link', { name: /e2e-room/ }).first().click();
        await page.waitForLoadState('networkidle').catch(() => undefined);
        await page.keyboard.press('ControlOrMeta+.');
        await snap(page, 'focus', width, theme);
        await page.keyboard.press('ControlOrMeta+.');
      } else {
        await page.goto('/chat');
        await page.getByRole('navigation', { name: 'Sections', exact: true }).getByRole('button', { name: 'More' }).click();
        await snap(page, 'more', width, theme);
        await page.keyboard.press('Escape');
        await page.goto('/meetings');
        await page.waitForLoadState('networkidle').catch(() => undefined);
        await snap(page, 'meetings', width, theme);
      }
      await page.context().close();
    }
  }
});
