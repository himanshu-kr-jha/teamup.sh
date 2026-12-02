import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, dayParam, iso, idOf, localInput, openOnCalendar, sql } from './support/meetings';

// Recurring meetings (docs/adr/0001-recurring-meetings.md): scheduled from the
// calendar with a Repeats choice, on everybody's calendar every week, one moved
// and one cancelled on their own, this and the following changed, one joined,
// and the guest from outside sent one invitation with the rule in it and each
// change as a calendar understands it.

const SMTP_PORT = Number(process.env.E2E_MAILPIT_SMTP_PORT ?? 55480);
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';

const addDays = (d: Date, n: number) => {
  const out = new Date(d);
  out.setDate(out.getDate() + n);
  return out;
};
/** "9:05 AM", as an email says it. */
const clock = (d: Date) => d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' });
/** "09:05 AM", as the calendar says it. */
const calClock = (d: Date) => d.toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit' });
const icsTime = (d: Date) => localInput(d).replace(/[-:]/g, '') + '00';

/** Every message Mailpit has for this address whose subject starts so, with its calendar part read back. */
async function mailTo(address: string, subject: string): Promise<{ subject: string; text: string; ics: string }[]> {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${address}"`)}`);
  const found = ((await res.json()).messages ?? []) as Array<{ ID: string; Subject: string }>;
  const out = [];
  for (const m of found.filter((x) => x.Subject.startsWith(subject))) {
    const message = await (await fetch(`${MAILPIT}/api/v1/message/${m.ID}`)).json();
    const raw = await (await fetch(`${MAILPIT}/api/v1/message/${m.ID}/raw`)).text();
    const part = raw.split(/Content-Type: text\/calendar; charset=utf-8; method=(?:REQUEST|CANCEL)/)[1] ?? '';
    const ics = Buffer.from(part.split('\r\n\r\n')[1]?.split('\r\n--')[0]?.replace(/\s+/g, '') ?? '', 'base64')
      .toString('utf8')
      .replace(/\r\n /g, '');
    out.push({ subject: m.Subject, text: message.Text as string, ics });
  }
  return out;
}

async function oneMail(address: string, subject: string) {
  let got: { subject: string; text: string; ics: string } | undefined;
  await expect
    .poll(async () => {
      got = (await mailTo(address, subject))[0];
      return !!got;
    }, { timeout: 30_000, message: `an email "${subject}" to ${address}` })
    .toBe(true);
  return got!;
}

/**
 * The names of everything on the day the page shows, including what is folded
 * into "more at this time": a whole run fills today so much that a meeting is
 * often not on the grid itself.
 */
async function namesOnDay(page: Page): Promise<string[]> {
  const main = page.getByRole('main');
  const names = await main.getByRole('button', { name: / to \d/ }).evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') ?? ''));
  const chips = main.getByRole('button', { name: /more at this time/ });
  for (let i = 0; i < (await chips.count()); i++) {
    await chips.nth(i).click();
    const pile = page.getByRole('dialog');
    names.push(...(await pile.getByRole('button', { name: / to \d/ }).evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') ?? ''))));
    await page.keyboard.press('Escape');
    await expect(pile).toHaveCount(0);
  }
  return names;
}

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/** Waits for a repeating meeting with this name, at this time, on the day the address names. */
async function expectOnDay(page: Page, day: Date, title: string, time: string) {
  await page.goto(`/calendar?view=day&date=${dayParam(day)}`);
  const wanted = new RegExp(`^${escape(title)}, repeats, ${time} to`);
  await expect.poll(async () => (await namesOnDay(page)).some((n) => wanted.test(n)), { message: `${title} at ${time} on ${dayParam(day)}` }).toBe(true);
}

/** Whether a meeting with this name is on somebody's calendar that day, read from the server. */
async function onCalendar(api: { get: (path: string) => Promise<any> }, day: Date, title: string): Promise<boolean> {
  const from = new Date(day);
  from.setHours(0, 0, 0, 0);
  const items = (await api.get(`/calendar?from=${iso(from)}&to=${iso(addDays(from, 1))}`)).items as Array<{ title?: string }>;
  return items.some((i) => i.title === title);
}

async function chooseScope(page: Page, scope: 'This meeting' | 'This and following meetings' | 'All meetings', confirm: string) {
  const ask = page.getByRole('dialog').filter({ has: page.getByRole('radiogroup') });
  await expect(ask).toBeVisible();
  await ask.getByRole('radio', { name: scope }).check();
  await ask.getByRole('button', { name: confirm }).click();
}

test.describe('recurring meetings', () => {
  test('a weekly meeting: on every calendar, one moved, one cancelled, this and following changed, joined, and the guest kept in step', async ({ as }) => {
    test.setTimeout(240_000);
    const owner = await apiAs('owner');
    await owner.put('/org/mail', { host: '127.0.0.1', port: SMTP_PORT, user: 'teamup', password: 'mailpit-accepts-any', from: 'TeamUp <teamup@e2e.test>' });
    const guestEmail = `partner-${Date.now()}@outside.test`;
    const title = `Design sync ${Date.now()}`;
    const crowding: string[] = [];
    try {
      const start = new Date(Date.now() + 10 * 60_000);
      start.setSeconds(0, 0);
      const weekday = start.toLocaleDateString('en-US', { weekday: 'long' });
      const week = (n: number) => addDays(start, 7 * n);

      // A whole run fills today around now, as CI's did: three other meetings
      // of Alice's overlap the first one, so the day folds it away.
      for (const i of [1, 2, 3]) {
        const at = new Date(start.getTime() - (10 - i) * 60_000);
        const crowd = await owner.post('/meetings', {
          title: `Crowd ${i} ${title}`,
          startsAt: iso(at),
          endsAt: iso(new Date(at.getTime() + 60 * 60_000)),
          inviteeIds: [idOf('alice')],
        });
        crowding.push(crowd.meeting.id);
      }

      // Olivia schedules it from the calendar, weekly, with Alice and a guest.
      const olivia = await as('owner');
      await olivia.page.goto(`/calendar?date=${dayParam(start)}`);
      await olivia.page.getByRole('button', { name: 'Schedule', exact: true }).click();
      const dialog = olivia.page.getByRole('dialog');
      await dialog.getByLabel('Name', { exact: true }).fill(title);
      await dialog.getByLabel('Starts', { exact: true }).fill(localInput(start));
      await dialog.getByLabel('Find people').fill('Alice');
      await dialog.getByRole('checkbox', { name: /Alice/ }).first().check();
      await dialog.getByLabel('Guests from outside').fill(guestEmail);
      await dialog.getByLabel('Guests from outside').press('Enter');
      await expect(dialog.getByLabel('Ends', { exact: true })).toHaveCount(0);
      await dialog.getByLabel('Repeats', { exact: true }).click();
      await olivia.page.getByRole('option', { name: `Weekly on ${weekday}` }).click();
      // Its day is picked for it, and it says how it will go.
      await expect(dialog.getByRole('button', { name: weekday, exact: true })).toHaveAttribute('aria-pressed', 'true');
      await expect(dialog.getByTestId('repeat-summary')).toContainText(`Every ${weekday}. Always at ${calClock(start)}`);
      await dialog.getByRole('button', { name: /^Schedule( anyway)?$/ }).click();
      await expect(olivia.page.getByText(new RegExp(`Every ${weekday}\\. .*guest has been emailed an invitation`)).first()).toBeVisible();

      // Alice has it in each of the next weeks, at the same time.
      const alice = await as('alice');
      const aliceApi = await apiAs('alice');
      for (const n of [0, 1, 3]) await expectOnDay(alice.page, week(n), title, calClock(week(n)));
      const occurrences = (n: number) =>
        sql(`SELECT id FROM calls WHERE title LIKE '${title}%' AND status <> 'cancelled' ORDER BY scheduled_start`).split('\n')[n];
      expect(Number(sql(`SELECT COUNT(*) FROM calls WHERE title = '${title}'`))).toBeGreaterThanOrEqual(52);

      // The guest gets one invitation, with the rule, in the meeting's zone.
      const invitation = await oneMail(guestEmail, `Invitation: ${title} @ Every ${weekday}, `);
      expect(invitation.text).toContain(`Repeats:   Every ${weekday}, ${clock(start)} - ${clock(new Date(start.getTime() + 30 * 60_000))}`);
      expect(invitation.ics).toContain('METHOD:REQUEST');
      expect(invitation.ics).toMatch(new RegExp(`\\r\\nRRULE:FREQ=WEEKLY;BYDAY=${weekday.slice(0, 2).toUpperCase()};WKST=MO\\r\\n`));
      expect(invitation.ics).toMatch(new RegExp(`\\r\\nDTSTART;TZID=[^:]+:${icsTime(start)}\\r\\n`));
      expect(invitation.ics).toContain('BEGIN:VTIMEZONE');
      expect((await mailTo(guestEmail, 'Invitation: ')).length).toBe(1);

      // The second week's moves an hour later on its own.
      await openOnCalendar(olivia.page, title, week(1));
      await expect(olivia.page.getByTestId('event-repeats')).toHaveText(`Every ${weekday}`);
      await olivia.page.getByRole('button', { name: 'Edit' }).click();
      await expect(dialog.getByLabel('Repeats', { exact: true })).toHaveText(`Weekly on ${weekday}`);
      const moved = new Date(week(1).getTime() + 60 * 60_000);
      await dialog.getByLabel('Starts', { exact: true }).fill(localInput(moved));
      await dialog.getByRole('button', { name: 'Save' }).click();
      await chooseScope(olivia.page, 'This meeting', 'Save');
      await expect(olivia.page.getByText('Meeting saved').first()).toBeVisible();
      // An hour later can be the next day, near midnight.
      await expectOnDay(alice.page, moved, title, calClock(moved));
      await expectOnDay(alice.page, week(2), title, calClock(week(2)));
      const movedMail = await oneMail(guestEmail, `Updated: ${title} @ `);
      expect(movedMail.ics).toMatch(new RegExp(`\\r\\nRECURRENCE-ID;TZID=[^:]+:${icsTime(week(1))}\\r\\n`));
      expect(movedMail.ics).toMatch(new RegExp(`\\r\\nDTSTART;TZID=[^:]+:${icsTime(moved)}\\r\\n`));
      // One meeting does not repeat (the zone's own yearly rules aside).
      expect(movedMail.ics).not.toMatch(/\r\nRRULE:FREQ=(DAILY|WEEKLY|MONTHLY)/);

      // The third week's is cancelled on its own; the fourth stays.
      await openOnCalendar(olivia.page, title, week(2));
      await olivia.page.getByRole('button', { name: 'Cancel meeting' }).click();
      await chooseScope(olivia.page, 'This meeting', 'Cancel meetings');
      await expect(olivia.page.getByText('This meeting is cancelled. The others in the series go ahead').first()).toBeVisible();
      expect(await onCalendar(aliceApi, week(2), title)).toBe(false);
      await aliceApi.dispose();
      await expectOnDay(alice.page, week(3), title, calClock(week(3)));
      const cancelMail = await oneMail(guestEmail, `Cancelled: ${title} @ `);
      expect(cancelMail.ics).toContain('METHOD:CANCEL');
      expect(cancelMail.ics).toMatch(new RegExp(`\\r\\nRECURRENCE-ID;TZID=[^:]+:${icsTime(week(2))}\\r\\n`));

      // From the fourth on: a new name and the afternoon.
      const renamed = `${title} (afternoons)`;
      const afternoon = new Date(week(3));
      afternoon.setHours(15, 0, 0, 0);
      await openOnCalendar(olivia.page, title, week(3));
      await olivia.page.getByRole('button', { name: 'Edit' }).click();
      await dialog.getByLabel('Name', { exact: true }).fill(renamed);
      await dialog.getByLabel('Starts', { exact: true }).fill(localInput(afternoon));
      await dialog.getByRole('button', { name: 'Save' }).click();
      await chooseScope(olivia.page, 'This and following meetings', 'Save');
      await expect(olivia.page.getByText('Meeting saved').first()).toBeVisible();
      for (const n of [3, 4]) await expectOnDay(alice.page, week(n), renamed, '03:00 PM');
      await expectOnDay(alice.page, week(0), title, calClock(start));
      // The guest: the old series now ends, and the new one is invited to.
      await oneMail(guestEmail, `Invitation: ${renamed} @ Every ${weekday}, 3:00 PM`);
      const ending = (await mailTo(guestEmail, `Updated: ${title} @ Every `))[0];
      expect(ending?.ics).toMatch(/\r\nRRULE:FREQ=WEEKLY;BYDAY=\w\w;UNTIL=\d{8}T\d{6}Z;WKST=MO\r\n/);
      expect(ending?.ics).toMatch(new RegExp(`\\r\\nEXDATE;TZID=[^:]+:${icsTime(week(2))}\\r\\n`));

      // The calls list shows each series once, by its next meeting.
      await alice.page.goto('/calls');
      const cards = alice.page.getByTestId('call-repeats');
      await expect(cards.filter({ hasText: `Every ${weekday}` }).first()).toBeVisible();
      await expect(alice.page.getByText(title, { exact: true })).toHaveCount(1);

      // Alice joins the first one, which is today, like any meeting.
      const first = occurrences(0);
      await openOnCalendar(alice.page, title, start);
      await alice.page.getByRole('button', { name: 'Join' }).click();
      await expect(alice.page).toHaveURL(new RegExp(`/calls/${first}`));
      await alice.page.getByRole('button', { name: /^Join( now)?$/ }).click();
      await expect(alice.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
      expect(sql(`SELECT status FROM calls WHERE id = '${first}'`)).toBe('active');
      expect(sql(`SELECT COUNT(*) FROM calls WHERE title = '${title}' AND status = 'active'`)).toBe('1');
      await alice.page.getByRole('button', { name: 'Leave the call' }).click();

      // The guest's link opens the meeting that is on, and says how it repeats.
      const link = (await owner.get(`/calls/${first}/guest-link`)) as { directPath: string };
      const guest = await as('sam', { signedOut: true });
      await guest.page.goto(link.directPath);
      await expect(guest.page.getByRole('heading', { name: title })).toBeVisible();
      await expect(guest.page.getByTestId('guest-repeats')).toHaveText(new RegExp(`^Every ${weekday}`));
    } finally {
      // Later specs share this organization's calendars: what is left of the
      // series, a year of afternoons, goes.
      const left = sql(
        `SELECT DISTINCT ON (series_id) id FROM calls WHERE title LIKE '${title}%' AND status = 'scheduled' AND scheduled_start > NOW() ORDER BY series_id, scheduled_start`
      );
      for (const id of left.split('\n').filter(Boolean)) await owner.call('delete', `/meetings/${id}?scope=all`);
      for (const id of crowding) await owner.call('delete', `/meetings/${id}`);
      sql(`DELETE FROM org_configs WHERE key = 'smtp'`);
      await owner.dispose();
    }
  });

  test('a series can be cancelled for all its meetings, and its rule changed for all of them', async ({ as }) => {
    const owner = await apiAs('owner');
    const title = `Monthly review ${Date.now()}`;
    const start = new Date();
    start.setDate(start.getDate() + 3);
    start.setHours(9, 0, 0, 0);
    const created = await owner.post('/meetings', {
      title,
      startsAt: iso(start),
      endsAt: iso(new Date(start.getTime() + 60 * 60_000)),
      inviteeIds: [idOf('alice')],
      repeat: { freq: 'monthly', monthlyBy: 'day', count: 4 },
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
    expect(created.meeting.repeats).toMatch(/^Monthly on the \d+(st|nd|rd|th), 4 times$/);
    expect(sql(`SELECT COUNT(*) FROM calls WHERE title = '${title}'`)).toBe('4');

    // All of them, to weekly on two days: a new rule cannot be for one alone.
    const olivia = await as('owner');
    await openOnCalendar(olivia.page, title, start);
    await olivia.page.getByRole('button', { name: 'Edit' }).click();
    const dialog = olivia.page.getByRole('dialog').first();
    await dialog.getByLabel('Repeats', { exact: true }).click();
    const day = start.toLocaleDateString('en-US', { weekday: 'long' });
    await olivia.page.getByRole('option', { name: `Weekly on ${day}` }).click();
    const other = day === 'Friday' ? 'Monday' : 'Friday';
    await dialog.getByRole('button', { name: other, exact: true }).click();
    await dialog.getByRole('button', { name: 'Save' }).click();
    const ask = olivia.page.getByRole('dialog').filter({ has: olivia.page.getByRole('radiogroup') });
    await expect(ask.getByRole('radio', { name: 'This meeting' })).toBeDisabled();
    await chooseScope(olivia.page, 'All meetings', 'Save');
    await expect(olivia.page.getByText('Meeting saved').first()).toBeVisible();
    await expect
      .poll(() => sql(`SELECT COUNT(DISTINCT EXTRACT(ISODOW FROM scheduled_start)) FROM calls WHERE title = '${title}' AND status = 'scheduled'`))
      .toBe('2');
    expect(sql(`SELECT COUNT(*) FROM calls WHERE title = '${title}' AND status = 'scheduled'`)).toBe('4');

    // Cancelled, all of them.
    await openOnCalendar(olivia.page, title, start);
    await olivia.page.getByRole('button', { name: 'Cancel meeting' }).click();
    await chooseScope(olivia.page, 'All meetings', 'Cancel meetings');
    await expect(olivia.page.getByText('All the meetings to come are cancelled').first()).toBeVisible();
    expect(sql(`SELECT COUNT(*) FROM calls WHERE title = '${title}' AND status = 'scheduled'`)).toBe('0');
    await owner.dispose();
  });
});
