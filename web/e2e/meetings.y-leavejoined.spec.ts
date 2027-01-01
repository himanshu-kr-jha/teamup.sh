import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { PEOPLE } from './support/people';
import { memberAction } from './support/settings';

// The owner's requests of 29 November 2026: leave recorded before leave types
// can be given a type, and leave is earned from a real joining date. Sam is in
// Sales, under Max.

const clean = () =>
  sql(`DELETE FROM leave_changes; DELETE FROM leave_periods; DELETE FROM leave_allowance_changes;
       DELETE FROM leave_types; DELETE FROM leave_settings; DELETE FROM org_holidays;
       DELETE FROM notifications WHERE type LIKE 'leave.%'; UPDATE users SET joined_on = NULL`);

const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const daysText = (n: number) => `${Math.round(n * 100) / 100} ${Math.abs(n) === 1 ? 'day' : 'days'}`;
const year = new Date().getFullYear();
const month = new Date().getMonth() + 1;

/** A Monday to Wednesday already gone this year: last week's, or the one after New Year's week. */
function pastWeek(): { first: string; last: string } {
  const d = new Date();
  d.setHours(12, 0, 0, 0);
  d.setDate(d.getDate() - ((d.getDay() + 6) % 7) - 7);
  if (d.getFullYear() !== year) d.setDate(d.getDate() + 14);
  const last = new Date(d);
  last.setDate(last.getDate() + 2);
  return { first: ymd(d), last: ymd(last) };
}

async function casualType(): Promise<string> {
  const owner = await apiAs('owner');
  const t = await owner.post('/leave/types', { name: 'Casual', daysPerYear: 12, carryOverMax: 0 });
  await owner.dispose();
  return t.id as string;
}

test.describe('leave from before types, and joining dates', () => {
  test.beforeEach(() => clean());
  test.afterAll(() => clean());

  test('an admin gives old approved leave a type: it stays approved and Sam\'s balance drops by its days', async ({ as }) => {
    test.setTimeout(120_000);
    sql(`UPDATE users SET created_at = '${year}-01-01' WHERE email = '${PEOPLE.sam.email}'`);
    // Max recorded it before there were leave types, so it is approved and untyped.
    const week = pastWeek();
    const max = await apiAs('max');
    const old = await max.post('/leave', { userId: idOf('sam'), startsOn: week.first, endsOn: week.last, note: 'Moving house' });
    await max.dispose();
    expect(old).toMatchObject({ status: 'approved', typeId: null });
    const casual = await casualType();
    // 3 days brought over from before TeamUp, so its 3 days fit on any day of the
    // year: in January he has earned only 1.
    const owner = await apiAs('owner');
    await owner.post('/leave/allowances/adjust', { userId: idOf('sam'), typeId: casual, days: 3, year, reason: 'Opening balance' });

    const sam = await as('sam');
    await sam.page.goto('/leave');
    const balance = sam.page.getByRole('listitem', { name: 'Casual balance' });
    await expect(balance).toContainText(`${daysText(month + 3)} left`);

    // The owner changes it under Organization: no type is the starting choice, and Casual counts it.
    const olivia = await as('owner');
    await olivia.page.goto('/organization?tab=leave');
    const row = olivia.page.getByRole('region', { name: "Everybody's leave" }).getByRole('listitem').filter({ hasText: 'Moving house' });
    await row.getByRole('button', { name: /^Change / }).click();
    const dialog = olivia.page.getByRole('dialog');
    await expect(dialog.getByLabel('Type of leave')).toHaveText('No type (not counted)');
    await expect(dialog.getByText('This leave is from before leave types')).toBeVisible();
    await expect(dialog.getByTestId('leave-quote')).toHaveText('3 days.');
    await dialog.getByLabel('Type of leave').click();
    await olivia.page.getByRole('option', { name: 'Casual' }).click();
    await expect(dialog.getByTestId('leave-quote')).toHaveText(`3 days. ${daysText(month + 3 - 3)} left after this.`);
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row).toContainText('Casual, 3 days');
    await expect(row).not.toContainText('Leave asked');

    // It stays approved, and counts against Sam's Casual.
    const list = (await owner.get(`/leave?from=${year}-01-01&to=${year}-12-31&userId=${idOf('sam')}`)).leave;
    expect(list[0]).toMatchObject({ status: 'approved', typeName: 'Casual' });
    await owner.dispose();
    await sam.page.reload();
    await expect(balance).toContainText(`${daysText(month + 3 - 3)} left`);
    await expect(balance).toContainText('3 days used');
  });

  test('the owner sets Sam\'s joining date from Members, and Sam earns from that month', async ({ as }) => {
    test.setTimeout(120_000);
    // Sam's account is from this month; he joined in January.
    sql(`UPDATE users SET created_at = date_trunc('month', now()) WHERE email = '${PEOPLE.sam.email}'`);
    const typeId = await casualType();
    sql(`UPDATE leave_types SET created_at = now() WHERE id = '${typeId}'`);

    const sam = await as('sam');
    await sam.page.goto('/leave');
    const balance = sam.page.getByRole('listitem', { name: 'Casual balance' });
    await expect(balance).toContainText('1 day left');
    await expect(sam.page.getByTestId('your-joining-date')).toContainText('No joining date set');

    const olivia = await as('owner');
    await olivia.page.goto('/organization?tab=members');
    await memberAction(olivia.page, PEOPLE.sam.name, 'Edit');
    const dialog = olivia.page.getByRole('dialog');
    await expect(dialog.getByLabel('Company role')).toBeVisible();
    await dialog.getByLabel(/^Joining date/).fill('1969-12-31');
    await expect(dialog.getByRole('alert')).toHaveText('The joining date cannot be before 1970.');
    await dialog.getByLabel(/^Joining date/).fill(`${year}-01-15`);
    await expect(dialog.getByText('Leave is earned from the month of this date.', { exact: false })).toBeVisible();
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toHaveCount(0);

    // A type made this year earns from January, so Sam has every month so far.
    await sam.page.reload();
    await expect(balance).toContainText(`${daysText(month)} left`);
    await expect(sam.page.getByTestId('your-joining-date')).toHaveText(
      `Joined on Jan 15, ${year}. Leave is earned from that month.`
    );

    // The balances table says when he joined, and so does his allowance.
    await olivia.page.goto('/organization?tab=leave');
    const table = olivia.page.getByRole('region', { name: 'Balances' });
    await expect(table.getByRole('row', { name: new RegExp(PEOPLE.sam.name) })).toContainText(`Jan 15, ${year}`);
    await olivia.page.getByLabel('Whose allowance').click();
    await olivia.page.getByRole('option', { name: PEOPLE.sam.name }).click();
    await expect(olivia.page.getByTestId('joining-date')).toHaveText(`Joined on Jan 15, ${year}. Leave is earned from that month.`);

    // Sam, who keeps no allowances, cannot set his own.
    const samApi = await apiAs('sam');
    expect(await samApi.status('put', '/leave/joining', { userId: idOf('sam'), joinedOn: '2020-01-01' })).toBe(403);
    await samApi.dispose();
  });
});
