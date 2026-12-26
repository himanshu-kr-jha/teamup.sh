import type { Page } from '@playwright/test';
import type { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { layoutProblems } from './support/layout';
import { clearMail, deliver, mailAdmin, mailboxesReady, ours, provenDomain, turnMailboxesOff, turnMailboxesOn } from './support/mail';
import { apiAs, dayParam, ensureMember, iso } from './support/meetings';
import { PASSWORD } from './support/people';

// TeamUp Mail, stage 7: calendar invitations by mail (.scratch/mail/spec.md section 7,
// criteria MC-6 and MC-7). The test ids, labels and words are in
// .scratch/mail/stage-7-test-contract.md; where that file is silent the choices made
// here are listed in the stage's report so that the screens match them.
//
// Set up as the stage 4 spec: the server under test talks to the test mail engine,
// cmd/fakedns answers for DNS, mail from "outside" is delivered over SMTP, and mail
// leaving for an outside domain is relayed by the engine to Mailpit.
//
// Stalwart refuses more than 25 messages an hour from one sender domain to one
// recipient; this file delivers one message from each of two outside addresses.

const ASHA = { key: 'asha-patel', name: 'Asha Patel', email: 'asha.patel@e2e.test', password: PASSWORD };
const RAVI = { key: 'ravi-kumar', name: 'Ravi Kumar', email: 'ravi.kumar@e2e.test', password: PASSWORD };
const DOMAIN = `e2e-${Date.now().toString(36)}-invites.test`;
const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';

const shot = (page: Page, name: string) => page.screenshot({ path: `test-results/mail-invites-${name}.png`, fullPage: false });

let serial = 0;
/** A title and an address found in no other test (or run). */
function unique(label: string) {
  const tag = `${Date.now().toString(36)}${(serial++).toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  return { title: `${label} ${tag}`, tag };
}

const thread = (page: Page, subject: string) => page.locator('[data-testid="mail-thread"]', { hasText: subject });
const conversation = (page: Page) => page.getByTestId('mail-conversation');

async function openMail(page: Page) {
  await page.goto('/mail');
  await expect(page.getByRole('navigation', { name: 'Mail folders' })).toBeVisible();
}

/** Opens the conversation and waits until it shows. */
async function openConversation(page: Page, subject: string) {
  await thread(page, subject).click();
  await expect(conversation(page)).toContainText(subject);
}

/**
 * The time of the event: three days ahead, at 10:00 UTC. Always in the future, and a date in January is as
 * good as any (events made from mail ask for no leave allowance, which is what the year end spoils for the leave specs).
 */
function eventStart() {
  const d = new Date();
  d.setUTCDate(d.getUTCDate() + 3);
  d.setUTCHours(10, 0, 0, 0);
  return d;
}

/** A date-time as iCalendar writes it in UTC: 20261229T100000Z. */
const icsTime = (d: Date) => d.toISOString().replace(/[-:]/g, '').replace(/\.\d{3}/, '');

/** What a client's invitation says, with the organizer, the attendee, the place and the UID given. */
function request(o: { uid: string; title: string; start: Date; organizer: { name: string; address: string }; attendee: string }) {
  const end = new Date(o.start.getTime() + 30 * 60_000);
  return [
    'BEGIN:VCALENDAR',
    'PRODID:-//Outside Calendar//EN',
    'VERSION:2.0',
    'CALSCALE:GREGORIAN',
    'METHOD:REQUEST',
    'BEGIN:VEVENT',
    `UID:${o.uid}`,
    `DTSTAMP:${icsTime(new Date())}`,
    `DTSTART:${icsTime(o.start)}`,
    `DTEND:${icsTime(end)}`,
    'SEQUENCE:0',
    `SUMMARY:${o.title}`,
    'LOCATION:Board room',
    `ORGANIZER;CN=${o.organizer.name}:mailto:${o.organizer.address}`,
    `ATTENDEE;CN=${o.attendee};ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:${o.attendee}`,
    'STATUS:CONFIRMED',
    'END:VEVENT',
    'END:VCALENDAR',
    '',
  ].join('\r\n');
}

interface Caught {
  ID: string;
  Subject: string;
  From: { Address: string };
  To: Array<{ Address: string }>;
}

/** The messages Mailpit caught for a recipient. */
async function caughtFor(address: string): Promise<Caught[]> {
  const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${address}"`)}`);
  if (!res.ok) throw new Error(`Mailpit answered ${res.status}`);
  return ((await res.json()) as { messages: Caught[] }).messages ?? [];
}

/**
 * The calendar a message carries, unfolded: the first part Mailpit has decoded that holds a VCALENDAR,
 * whether it came as the alternative part or as the invite.ics attachment.
 */
async function calendarOf(id: string): Promise<string> {
  const message = (await (await fetch(`${MAILPIT}/api/v1/message/${id}`)).json()) as {
    Attachments?: Array<{ PartID: string }>;
    Inline?: Array<{ PartID: string }>;
  };
  for (const part of [...(message.Attachments ?? []), ...(message.Inline ?? [])]) {
    const text = await (await fetch(`${MAILPIT}/api/v1/message/${id}/part/${part.PartID}`)).text();
    if (text.includes('BEGIN:VCALENDAR')) return text.replace(/\r?\n[ \t]/g, '');
  }
  throw new Error(`message ${id} carries no calendar`);
}

/** One property's line, with its parameters, from an unfolded calendar. */
const line = (ics: string, name: string) => ics.split(/\r?\n/).find((l) => l.startsWith(`${name}:`) || l.startsWith(`${name};`)) ?? '';

test.describe('TeamUp Mail stage 7: calendar invitations by mail', () => {
  test.describe.configure({ mode: 'serial' });

  let mia: Api;
  let ashaId: string;
  let raviId: string;
  let ashaAddress = '';
  let mailboxesOn = false;

  test.beforeAll(async () => {
    test.setTimeout(240_000);
    ashaId = await ensureMember(ASHA);
    raviId = await ensureMember(RAVI);
    mia = await mailAdmin();
    await provenDomain(mia, DOMAIN);
    await turnMailboxesOn(mia);
    mailboxesOn = true;
    await mailboxesReady([ashaId, raviId]);
    const asha = await apiAs(ASHA);
    try {
      await expect.poll(async () => (await asha.get<{ on: boolean }>('/mail/me')).on).toBe(true);
      ashaAddress = (await asha.get<{ addresses: Array<{ address: string }> }>('/mail/me')).addresses[0].address;
    } finally {
      await asha.dispose();
    }
  });

  test.afterAll(async () => {
    test.setTimeout(120_000);
    // Leave the server as other specs expect it: no mail, no mailboxes, no domain.
    if (mailboxesOn) await turnMailboxesOff(mia).catch((e) => console.error(`could not turn mailboxes off: ${e}`));
    await ours(mia, DOMAIN)
      .then((d) => mia.del(`/mail/admin/domains/${d.id}`))
      .catch(() => undefined);
    await mia.dispose();
  });

  // Every test starts from empty mailboxes (drafts included).
  test.beforeEach(async () => {
    await clearMail([ashaId, raviId]);
  });

  test('MC-6: an invitation in the Inbox shows Accept, Maybe and Decline, Accept puts it on the calendar and sends the REPLY, phone and dark', async ({ as }) => {
    test.setTimeout(180_000);
    const { title, tag } = unique('Budget review');
    const organizer = { name: 'Priya Outside', address: `priya-${tag}@outside.test` };
    const uid = `${tag}@outside.test`;
    const start = eventStart();
    const subject = `Invitation: ${title}`;
    await deliver({
      to: ashaAddress,
      from: organizer,
      subject,
      text: `${organizer.name} invited you to ${title}.`,
      calendar: { method: 'REQUEST', ics: request({ uid, title, start, organizer, attendee: ashaAddress }) },
    });

    const { page } = await as(ASHA);
    await openMail(page);
    await expect(thread(page, subject)).toBeVisible({ timeout: 30_000 });
    await openConversation(page, subject);

    // The invitation shows what and where, and the three answers.
    const card = conversation(page).getByTestId('invite-card');
    await expect(card).toBeVisible({ timeout: 20_000 });
    await expect(card).toContainText(title);
    await expect(card).toContainText('Board room');
    for (const name of ['Accept', 'Maybe', 'Decline']) await expect(card.getByRole('button', { name, exact: true })).toBeVisible();
    await shot(page, 'laptop-light-invite');

    // The same screen on a phone and in the dark, before it is answered.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme });
      await openMail(phone.page);
      await openConversation(phone.page, subject);
      const phoneCard = conversation(phone.page).getByTestId('invite-card');
      await expect(phoneCard).toBeVisible({ timeout: 20_000 });
      await expect(phoneCard.getByRole('button', { name: 'Accept', exact: true })).toBeVisible();
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-invite`);
    }

    // Accept answers for the person: the REPLY leaves from Asha's own address, to the organizer, as ACCEPTED.
    await card.getByRole('button', { name: 'Accept', exact: true }).click();
    let caught: Caught[] = [];
    await expect
      .poll(async () => (caught = await caughtFor(organizer.address)).length, { message: 'Mailpit caught the reply', timeout: 45_000 })
      .toBeGreaterThan(0);
    expect(caught[0].From.Address).toBe(ashaAddress);
    const reply = await calendarOf(caught[0].ID);
    expect(reply).toContain('METHOD:REPLY');
    expect(line(reply, 'UID')).toBe(`UID:${uid}`);
    expect(line(reply, 'ATTENDEE')).toContain('PARTSTAT=ACCEPTED');
    expect(line(reply, 'ATTENDEE')).toContain(`mailto:${ashaAddress}`);

    // The event is on the calendar, as Accepted.
    await page.goto(`/calendar?view=day&date=${dayParam(start)}`);
    const event = page.getByRole('main').getByRole('button', { name: new RegExp(`^${title}`) }).first();
    await expect(event).toBeVisible({ timeout: 30_000 });
    // The state is on the event itself or in the dialog it opens; the page says it either way.
    const state = page.getByTestId('invite-state');
    if ((await state.count()) === 0) await event.click();
    await expect(state.first()).toHaveText(/Accepted/, { timeout: 20_000 });
    await shot(page, 'laptop-light-calendar');

    // The calendar on a phone, light and dark.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme });
      await phone.page.goto(`/calendar?view=day&date=${dayParam(start)}`);
      await expect(phone.page.getByRole('main').getByRole('button', { name: new RegExp(`^${title}`) }).first()).toBeVisible({ timeout: 30_000 });
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-calendar`);
    }
  });

  test('MC-7: an outside guest invited by an organizer with mailboxes on declines by mail, and the guest list says Declined', async ({ as }) => {
    test.setTimeout(180_000);
    const { title, tag } = unique('Supplier call');
    const guest = { name: 'Gita Guest', address: `gita-${tag}@outside.test` };
    const start = eventStart();

    // Asha schedules a meeting and invites the guest by email.
    const asha = await apiAs(ASHA);
    type Invites = { invites: Array<{ email: string; response?: string }> };
    try {
      const created = await asha.post('/meetings', {
        title,
        startsAt: iso(start),
        endsAt: iso(new Date(start.getTime() + 30 * 60_000)),
        inviteeIds: [raviId],
      });
      const id = created.meeting.id as string;
      await asha.post(`/calls/${id}/guest-invites`, { emails: [guest.address], timeZone: 'UTC' });

      // The invitation left from Asha's own address, with her as its organizer.
      let caught: Caught[] = [];
      await expect
        .poll(async () => (caught = await caughtFor(guest.address)).length, { message: 'Mailpit caught the invitation', timeout: 45_000 })
        .toBeGreaterThan(0);
      expect(caught[0].From.Address).toBe(ashaAddress);
      const invitation = await calendarOf(caught[0].ID);
      expect(invitation).toContain('METHOD:REQUEST');
      expect(line(invitation, 'ORGANIZER')).toContain(`mailto:${ashaAddress}`);
      const uid = line(invitation, 'UID').slice('UID:'.length);
      expect(uid).not.toBe('');
      const sequence = line(invitation, 'SEQUENCE') || 'SEQUENCE:0';

      // Before any answer there is none on the guest's row.
      const before = await asha.get<Invites>(`/calls/${id}/guest-link`);
      expect(before.invites.find((i) => i.email === guest.address)?.response ?? '').toBe('');

      // The guest declines in their calendar, which mails the REPLY to the organizer's address.
      const reply = [
        'BEGIN:VCALENDAR',
        'PRODID:-//Outside Calendar//EN',
        'VERSION:2.0',
        'METHOD:REPLY',
        'BEGIN:VEVENT',
        `UID:${uid}`,
        `DTSTAMP:${icsTime(new Date())}`,
        `DTSTART:${icsTime(start)}`,
        sequence,
        `ORGANIZER:mailto:${ashaAddress}`,
        `ATTENDEE;CN=${guest.name};PARTSTAT=DECLINED:mailto:${guest.address}`,
        'END:VEVENT',
        'END:VCALENDAR',
        '',
      ].join('\r\n');
      await deliver({
        to: ashaAddress,
        from: guest,
        subject: `Declined: ${title}`,
        text: `${guest.name} has declined this invitation.`,
        calendar: { method: 'REPLY', ics: reply },
      });

      // TeamUp reads it on delivery and records it on the guest's row.
      await expect
        .poll(async () => (await asha.get<Invites>(`/calls/${id}/guest-link`)).invites.find((i) => i.email === guest.address)?.response, {
          message: 'the guest is recorded as declined',
          timeout: 45_000,
        })
        .toBe('declined');
    } finally {
      await asha.dispose();
    }

    // The meeting's guest list shows the answer.
    const { page } = await as(ASHA);
    await page.goto(`/calendar?view=day&date=${dayParam(start)}`);
    await page.getByRole('main').getByRole('button', { name: new RegExp(`^${title}`) }).first().click();
    const response = page.getByRole('dialog').getByTestId('guest-response');
    await expect(response).toHaveText(/Declined/, { timeout: 30_000 });
    await expect(response).toHaveCount(1);
    await shot(page, 'laptop-light-guest-list');

    // The same list on a phone, light and dark.
    for (const theme of ['light', 'dark'] as const) {
      const phone = await as(ASHA, { phone: 'android', width: 360, height: 800, theme });
      await phone.page.goto(`/calendar?view=day&date=${dayParam(start)}`);
      await phone.page.getByRole('main').getByRole('button', { name: new RegExp(`^${title}`) }).first().click();
      await expect(phone.page.getByRole('dialog').getByTestId('guest-response')).toHaveText(/Declined/, { timeout: 30_000 });
      expect((await layoutProblems(phone.page, { phone: true })).problems).toEqual([]);
      await shot(phone.page, `phone-${theme}-guest-list`);
    }
  });
});
