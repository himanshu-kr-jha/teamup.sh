import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { accountEntry, activityItem, activityList, openAccount, openActivity } from './support/frame';
import { apiAs, idOf, sql } from './support/meetings';
import { PEOPLE } from './support/people';

// Leave approvals and allowances: the owner's decision of 29 November 2026. An
// administrator sets the leave types; somebody's own leave is asked for, and
// their manager on the chart approves it. Sam is in Sales, under Max.

const NAME = (k: keyof typeof PEOPLE) => PEOPLE[k].name;

const clean = () =>
  sql(`DELETE FROM leave_changes; DELETE FROM leave_periods; DELETE FROM leave_allowance_changes;
       DELETE FROM leave_types; DELETE FROM leave_settings; DELETE FROM org_holidays;
       DELETE FROM notifications WHERE type LIKE 'leave.%'`);

const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const daysText = (n: number) => `${Math.round(n * 100) / 100} ${Math.abs(n) === 1 ? 'day' : 'days'}`;

/** Next week's Monday. */
function aMonday(): Date {
  const d = new Date();
  d.setHours(12, 0, 0, 0);
  d.setDate(d.getDate() + ((8 - d.getDay()) % 7 || 7));
  return d;
}

/**
 * Whether next week's fortnight still falls in this year. These specs need
 * leave that is asked for, in the future, against this year's allowance; in
 * the last days of December there is none. A past fortnight is no stand-in:
 * past dates are leave being recorded, approved at once with no quote, a
 * different flow from asking.
 */
function aFortnightLeftThisYear(): boolean {
  const end = aMonday();
  end.setDate(end.getDate() + 9);
  return end.getFullYear() === new Date().getFullYear();
}

const plus = (d: Date, days: number) => {
  const out = new Date(d);
  out.setDate(out.getDate() + days);
  return ymd(out);
};

async function askForLeave(page: Page, type: string, first: string, last: string) {
  await page.goto('/leave');
  await page.getByRole('button', { name: 'Ask for leave' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Type of leave').click();
  await page.getByRole('option', { name: type }).click();
  await dialog.getByLabel('First day').fill(first);
  await dialog.getByLabel('Last day').fill(last);
  return dialog;
}

test.describe('leave approvals', () => {
  test.skip(!aFortnightLeftThisYear(), 'no future fortnight is left in this year to ask for leave in');
  test.beforeEach(() => clean());
  test.afterAll(() => clean());

  test('an admin makes a type, Sam asks, his manager approves one and turns down one over the allowance', async ({ as }) => {
    test.setTimeout(180_000);
    const year = new Date().getFullYear();
    // Sam has been here all year, so he has earned a day for every month so far.
    sql(`UPDATE users SET created_at = '${year}-01-01' WHERE email = '${PEOPLE.sam.email}'`);

    // 1. The owner adds Casual, 12 days a year, under Organization.
    const olivia = await as('owner');
    await olivia.page.goto('/organization?tab=leave');
    const types = olivia.page.getByRole('region', { name: 'Leave types' });
    await expect(types.getByText('No leave types yet.')).toBeVisible();
    await types.getByRole('button', { name: 'Add type' }).click();
    const typeDialog = olivia.page.getByRole('dialog');
    await typeDialog.getByLabel('Name').fill('Casual');
    await typeDialog.getByLabel('Days a year').fill('12');
    await typeDialog.getByLabel('Carry over up to').fill('0');
    await typeDialog.getByRole('button', { name: 'Add type' }).click();
    await expect(typeDialog).toHaveCount(0);
    await expect(types.getByText('12 days a year, unused days lapse on 31 December')).toBeVisible();
    // Made at the start of the year, so it has been earning since January.
    sql(`UPDATE leave_types SET created_at = '${year}-01-01'`);
    // And 3 days brought over from before TeamUp, so the 3 he asks for fit on
    // any day of the year, January's 1 earned day included.
    const owner = await apiAs('owner');
    const casual = (await owner.get('/leave/types')).types[0].id as string;
    await owner.post('/leave/allowances/adjust', { userId: idOf('sam'), typeId: casual, days: 3, year, reason: 'Opening balance' });

    // 2. Sam asks for Monday to Wednesday, and is told how many days and what is left.
    const monday = aMonday();
    // Checked against what will have been earned by the end of the month it ends in.
    const month = Math.max(new Date().getMonth() + 1, Number(plus(monday, 2).slice(5, 7)));
    const earnedNow = new Date().getMonth() + 1;
    const sam = await as('sam');
    let dialog = await askForLeave(sam.page, 'Casual', plus(monday, 0), plus(monday, 2));
    await expect(dialog.getByTestId('leave-quote')).toHaveText(`3 days. ${daysText(month + 3 - 3)} left after this.`);
    await dialog.getByLabel(/^Note/).fill('Family visit');
    await dialog.getByRole('button', { name: 'Ask for leave' }).click();
    await expect(dialog).toHaveCount(0);
    const upcoming = (page: Page) => page.getByRole('main').getByRole('listitem').filter({ hasText: 'Family visit' });
    await expect(upcoming(sam.page)).toContainText('Leave asked');
    await expect(upcoming(sam.page)).toContainText('Casual, 3 days');
    const balance = sam.page.getByRole('listitem', { name: 'Casual balance' });
    await expect(balance).toContainText(`${daysText(earnedNow + 3 - 3)} left`);
    await expect(balance).toContainText('3 days asked');

    // 3. Max is told, finds it under Leave requests from his profile menu, and approves it.
    const max = await as('max');
    await max.page.goto('/chat');
    await openActivity(max.page);
    // It waits under Approvals too.
    await max.page.getByRole('tab', { name: /^Approvals/ }).click();
    await expect(activityList(max.page).getByText(`${NAME('sam')} asked for leave`)).toBeVisible();
    await (await accountEntry(max.page, /^Leave requests/)).click();
    await expect(max.page).toHaveURL(/\/leave\/requests$/);
    const waiting = max.page.getByRole('region', { name: 'Waiting' });
    const request = waiting.getByRole('listitem').filter({ hasText: 'Family visit' });
    await expect(request).toContainText(`${NAME('sam')}:`);
    await expect(request).toContainText('Casual');
    await expect(request).toContainText(`${daysText(month + 3 - 3)} left after`);
    await request.getByRole('button', { name: 'Approve' }).click();
    await max.page.getByRole('dialog').getByLabel(/^Note/).fill('Enjoy');
    await max.page.getByRole('dialog').getByRole('button', { name: 'Approve' }).click();
    await expect(waiting.getByText('Nothing waiting.')).toBeVisible();
    await expect(max.page.getByRole('region', { name: 'Decided lately' })).toContainText('Approved by Max Manager');

    // 4. Sam sees it approved, and his balance drops.
    await sam.page.goto('/leave');
    await expect(upcoming(sam.page)).toContainText(`Approved by ${NAME('max')} on`);
    await expect(upcoming(sam.page)).toContainText('Enjoy');
    await expect(upcoming(sam.page)).not.toContainText('Leave asked');
    await expect(balance).toContainText(`${daysText(earnedNow + 3 - 3)} left`);
    await expect(balance).toContainText('3 days used');
    const notes = (await (await apiAs('sam')).get('/notifications')).notifications;
    expect(notes.some((n: { type: string; title: string }) => n.type === 'leave.decided' && n.title === `${NAME('max')} approved your leave`)).toBe(true);

    // 5. A second request goes over: Sam has his own 1 day a year, and the 3 brought
    // over are taken, so at most 1 day is left for the 2 he asks, in any month.
    await owner.post('/leave/allowances/rate', { userId: idOf('sam'), typeId: casual, days: 1, reason: 'Part time' });
    await owner.dispose();
    dialog = await askForLeave(sam.page, 'Casual', plus(monday, 7), plus(monday, 8));
    await expect(dialog.getByTestId('leave-quote')).toContainText('2 days. Over the allowance by');
    await expect(dialog.getByTestId('leave-quote')).toContainText('You can still ask; whoever approves it decides.');
    await dialog.getByLabel(/^Note/).fill('Long weekend');
    await dialog.getByRole('button', { name: 'Ask for leave' }).click();
    await expect(dialog).toHaveCount(0);

    await max.page.goto('/leave/requests');
    const over = waiting.getByRole('listitem').filter({ hasText: 'Long weekend' });
    const asked = (await (await apiAs('max')).get('/leave/requests')).pending[0];
    await expect(over.getByTestId('over-allowance')).toHaveText(`Over the allowance by ${daysText(asked.overBy)}`);
    await over.getByRole('button', { name: 'Turn down' }).click();
    await max.page.getByRole('dialog').getByLabel(/^Note/).fill('Release week');
    await max.page.getByRole('dialog').getByRole('button', { name: 'Turn down' }).click();
    await expect(waiting.getByText('Nothing waiting.')).toBeVisible();

    // Sam reads why, and the days are his again.
    await sam.page.goto('/leave');
    const refused = sam.page.getByRole('main').getByRole('listitem').filter({ hasText: 'Long weekend' });
    await expect(refused).toContainText('Turned down');
    await expect(refused).toContainText(`Turned down by ${NAME('max')} on`);
    await expect(refused).toContainText('Release week');
    await expect(balance).not.toContainText('asked');
  });

  test('his manager approves in place, beside the Activity list, as drawn', async ({ as }) => {
    test.setTimeout(120_000);
    const year = new Date().getFullYear();
    const owner = await apiAs('owner');
    const casual = (await owner.post('/leave/types', { name: 'Casual', daysPerYear: 12, carryOverMax: 0 })).id as string;
    await owner.post('/leave/allowances/adjust', { userId: idOf('sam'), typeId: casual, days: 3, year, reason: 'Opening balance' });
    const monday = aMonday();
    await (await apiAs('sam')).post('/leave', { startsOn: plus(monday, 0), endsOn: plus(monday, 2), part: 'full', note: 'Family visit', typeId: casual });

    const max = await as('max', { width: 1280, height: 860 });
    await max.page.goto('/chat');
    await openActivity(max.page);
    await activityItem(max.page, `${NAME('sam')} asked for leave`).click();
    const details = max.page.getByRole('region', { name: 'Details' });
    await expect(details.getByRole('heading', { name: `${NAME('sam')} asked for 3 days off` })).toBeVisible();
    await expect(details).toContainText('Leave request · needs your approval');
    await expect(details).toContainText('Family visit');
    await expect(details.getByRole('button', { name: 'Message Sam' })).toBeVisible();
    await details.getByRole('button', { name: 'Approve' }).click();
    await expect(details).toContainText('Leave request · approved');
    await expect(details.getByRole('button', { name: 'Approve' })).toHaveCount(0);
    const decided = (await (await apiAs('max')).get('/leave/requests')).recent;
    expect(decided.map((r: { status: string }) => r.status)).toEqual(['approved']);
  });

  test('Sam withdraws a request, and somebody who manages nobody has no Leave requests', async ({ as }) => {
    const sam = await apiAs('sam');
    const day = plus(aMonday(), 1);
    const asked = await sam.post('/leave', { startsOn: day, endsOn: day });
    expect(asked.status).toBe('pending');

    const session = await as('sam');
    await session.page.goto('/leave');
    const row = session.page.getByRole('main').getByRole('listitem').filter({ hasText: 'Leave asked' });
    await row.getByRole('button', { name: /^Withdraw / }).click();
    await session.page.getByRole('dialog').getByRole('button', { name: 'Withdraw' }).click();
    await expect(session.page.getByText('No leave coming up.')).toBeVisible();

    await openAccount(session.page);
    await expect(session.page.getByRole('menuitem', { name: 'Leave', exact: true })).toBeVisible();
    await expect(session.page.getByRole('menuitem', { name: /^Leave requests/ })).toHaveCount(0);
    expect(await sam.status('post', `/leave/${asked.id}/approve`, {})).toBe(404);
    await sam.dispose();
  });
});
