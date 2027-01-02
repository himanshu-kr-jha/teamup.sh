import { test, expect } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';

// A stand-up that writes itself (Idea 14 of the revamp's boards): everybody a
// stand-up is for gets a draft of Yesterday, Today and Blocked from their own
// work, checks it, edits it and posts it. A draft is theirs alone; what they
// post the team reads on the stand-up's page and in the attendance. Whoever
// manages the stand-up can switch the drafts off.

test('a drafted stand-up update is checked, edited and posted, and the team reads it', async ({ as }) => {
  test.setTimeout(120_000);
  const stamp = Date.now();
  const name = `Platform sync ${stamp}`;
  const owner = await apiAs('owner');
  const made = await owner.post('/standing-meetings', {
    name,
    // Early in the day, so today's attendance is already there to read.
    timeOfDay: '00:05',
    timeZone: 'UTC',
    weekdays: [1, 2, 3, 4, 5, 6, 7],
    personIds: [idOf('alice'), idOf('owner')],
  });
  const meetingId = made.standingMeeting.id as string;
  // Made days ago, so today counts for its attendance.
  sql(`UPDATE standing_meetings SET created_at = now() - interval '3 days' WHERE id = '${meetingId}'`);
  sql(`UPDATE standing_meeting_schedules SET effective_at = now() - interval '3 days' WHERE standing_meeting_id = '${meetingId}'`);

  // Alice's own work since the last stand-up: a task she moved to review.
  const alice = await apiAs('alice');
  const task = await alice.post('/tasks', { title: `Reconnect loops ${stamp}`, assigneeId: idOf('alice') });
  await alice.patch(`/tasks/${task.id}`, { status: 'in_review' });
  await alice.dispose();

  // She opens it from the Stand-ups tab; her draft is written from her work.
  const a = await as('alice');
  await a.page.goto('/meetings/standups');
  await a.page.getByRole('link', { name: `Updates for ${name}` }).click();
  await expect(a.page).toHaveURL(new RegExp(`/meetings/standups/${meetingId}$`));
  await expect(a.page.getByRole('heading', { name, level: 2 })).toBeVisible();
  const mine = a.page.getByTestId('my-standup');
  await expect(mine.getByText('Draft', { exact: true })).toBeVisible();
  await expect(mine.getByTestId('my-yesterday')).toContainText(`Reconnect loops ${stamp}`);
  await expect(mine.getByTestId('my-yesterday')).toContainText('In review');
  await expect(mine.getByRole('list', { name: 'Built from' })).toContainText(`Reconnect loops ${stamp}`);
  await expect(mine).toContainText('Nothing is posted until you press Post');
  await a.page.setViewportSize({ width: 1440, height: 900 });
  await a.page.screenshot({ path: test.info().outputPath('standup-draft-1440.png') });

  // Until she posts, the owner sees only that she has not yet.
  const o = await as('owner');
  await o.page.goto(`/meetings/standups/${meetingId}`);
  const aliceRow = o.page.getByTestId('standup-person').filter({ hasText: 'Alice Archer' });
  await expect(aliceRow).toContainText('Not yet');
  await expect(aliceRow).not.toContainText('Reconnect loops');

  // She edits Today and posts.
  await mine.getByRole('button', { name: 'Edit' }).click();
  await mine.getByLabel('Today', { exact: true }).fill('Testing the reconnect fix on 2G after lunch.');
  await mine.getByRole('button', { name: 'Post update' }).click();
  await expect(mine.getByText(/^Posted/)).toBeVisible();
  await expect(mine.getByTestId('my-today')).toHaveText('Testing the reconnect fix on 2G after lunch.');
  await expect(mine).toContainText('The team sees this update');

  // The owner's page follows without a reload.
  await expect(aliceRow).toContainText('Posted');
  await expect(aliceRow).toContainText('Testing the reconnect fix on 2G after lunch.');
  await expect(o.page.getByRole('heading', { name: /Team · 1 of 2 posted/ })).toBeVisible();
  await o.page.setViewportSize({ width: 1440, height: 900 });
  await o.page.screenshot({ path: test.info().outputPath('standup-team-1440.png') });

  // The same page on a phone, a tablet and a laptop, light and dark, for the record.
  for (const v of [
    { tag: '360-light', theme: 'light' as const, width: 360, height: 800, phone: 'android' as const },
    { tag: '360-dark', theme: 'dark' as const, width: 360, height: 800, phone: 'android' as const },
    { tag: '768-light', theme: 'light' as const, width: 768, height: 1024 },
    { tag: '768-dark', theme: 'dark' as const, width: 768, height: 1024 },
    { tag: '1280-light', theme: 'light' as const, width: 1280, height: 800 },
    { tag: '1280-dark', theme: 'dark' as const, width: 1280, height: 800 },
  ]) {
    const s = await as('alice', { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
    await s.page.goto(`/meetings/standups/${meetingId}`);
    await expect(s.page.getByTestId('my-standup')).toBeVisible();
    await s.page.screenshot({ path: test.info().outputPath(`standup-${v.tag}.png`), fullPage: true });
  }

  // And the attendance shows what she posted under her name.
  await o.page.goto(`/calls/standing/${meetingId}/attendance`);
  await expect(o.page.getByTestId('attendance-standup').filter({ hasText: 'Testing the reconnect fix' }).first()).toBeVisible();

  // Drafts switched off in the stand-up's dialog.
  await o.page.goto('/meetings/standups');
  await o.page.getByRole('button', { name: `Edit ${name}` }).click();
  const dialog = o.page.getByRole('dialog');
  const drafts = dialog.getByRole('switch', { name: /Draft everybody’s update/ });
  await expect(drafts).toBeChecked();
  await drafts.click();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(o.page.getByRole('link', { name: `Updates for ${name}` })).toHaveCount(0);
  await a.page.reload();
  await expect(a.page.getByText('Updates are off for this stand-up')).toBeVisible();

  await owner.del(`/standing-meetings/${meetingId}`);
  await owner.dispose();
});
