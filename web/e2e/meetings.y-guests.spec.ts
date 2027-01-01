import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, dayParam, iso, idOf, localInput, openOnCalendar, sql } from './support/meetings';

// Guests from outside the organization: the organizer makes a guest link for a
// scheduled meeting, somebody with no account opens it, gives their name and
// the passcode, waits for the meeting to start, and is in the call, marked as a
// guest, until the organizer removes them.

const minutesFromNow = (m: number) => new Date(Date.now() + m * 60_000);
const inACall = (page: Page) => page.getByRole('button', { name: 'Leave the call' });

/** A fictional organization's logo: a white peak on teal, 64 pixels square. */
const LOGO = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAYAAACqaXHeAAAAyklEQVR42u3bMQ7CMBBFQd+Am1JyfRANQgKixNiOvTtPSp8/tbeUyi63632mr/RstrHDUFYd3gQiyvgqhGjjDyFEHb8LIfr4TYQs438ipAbINv4DAQAAAHkBso5/IQA4+QeeAQCQFOA9ANkAvgUgC8BWAKID7AlAVIAjAYgGUBOAKAD/BADA4gAtArAqQMsArAbQIwCrAPQMwOwAIwIwK8DIAMwGcEbeBwAA4J2QV2IAAADwYty9gKsRd0Mux9wOuh51Q5z6orx2xwMP9+Fr03QbegAAAABJRU5ErkJggg==';

/** Whether a page is playing a live audio track from somebody else. */
const hearing = (page: Page) =>
  page.evaluate(() =>
    Array.from(document.querySelectorAll('audio')).some((el) => {
      const stream = el.srcObject as MediaStream | null;
      return !el.paused && !!stream && stream.getAudioTracks().some((t) => t.readyState === 'live');
    })
  );

test.describe('guests', () => {
  test('a guest joins a scheduled meeting by its link, name and passcode, and the organizer can remove them', async ({ as }) => {
    test.setTimeout(150_000);
    const owner = await apiAs('owner');
    const title = `Client review ${Date.now()}`;
    const created = await owner.post('/meetings', {
      title,
      startsAt: iso(minutesFromNow(10)),
      endsAt: iso(minutesFromNow(40)),
      inviteeIds: [idOf('alice')],
    });
    const id = created.meeting.id as string;

    // The organizer makes the link from the meeting in the calendar.
    const olivia = await as('owner');
    await openOnCalendar(olivia.page, title);
    const dialog = olivia.page.getByRole('dialog');
    await dialog.getByRole('button', { name: 'Make guest links' }).click();
    const url = await dialog.getByLabel('Link with passcode', { exact: true }).inputValue();
    expect(await dialog.getByLabel('Direct link', { exact: true }).inputValue()).not.toBe(url);
    const passcode = (await dialog.getByTestId('guest-passcode').textContent())!.trim();
    expect(url).toMatch(/\/join\/[A-Za-z0-9_-]{20,}$/);
    expect(passcode).toMatch(/^\d{6}$/);
    await olivia.page.keyboard.press('Escape');

    // Alice, invited, can pass it on but not change it.
    const alice = await apiAs('alice');
    const seen = await alice.get(`/calls/${id}/guest-link`);
    expect(seen.passcode).toBe(passcode);
    expect(seen.canManage).toBe(false);

    // A guest with no account opens it before the meeting has started. The link
    // that asks for a passcode names nobody until it is given.
    const guest = await as('sam', { signedOut: true });
    await guest.page.goto(new URL(url).pathname);
    await expect(guest.page.getByRole('heading', { name: title })).toBeVisible();
    await expect(guest.page.getByTestId('guest-countdown')).toHaveText(/^Starts in (9|10) minutes$/);
    await expect(guest.page.getByTestId('guest-invited')).toHaveCount(0);
    const join = guest.page.getByRole('button', { name: 'Join when it starts' });
    await expect(join).toBeDisabled();
    await guest.page.getByLabel('Your name').fill('Pat Partner');
    await guest.page.getByLabel('Passcode').fill('000000');

    // A wrong passcode is caught while waiting, not only once it starts.
    await join.click();
    await expect(guest.page.getByRole('alert')).toContainText('passcode is not right');
    await guest.page.getByLabel('Passcode').fill(passcode);
    await join.click();
    await expect(guest.page.getByTestId('guest-armed')).toContainText('You join by yourself as soon as the meeting starts');

    // The organizer starts it, and the waiting page takes the guest in.
    await olivia.page.goto(`/calls/${id}`);
    await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
    await expect(inACall(olivia.page)).toBeVisible({ timeout: 30_000 });
    await expect(guest.page.getByRole('button', { name: 'Leave' })).toBeVisible({ timeout: 30_000 });
    await expect(guest.page.getByText('Pat Partner (guest) (you)')).toBeVisible({ timeout: 20_000 });
    // A guest leaves from the end of the same control bar as everybody else.
    await expect(guest.page.getByRole('group', { name: 'Call controls' }).getByRole('button').last()).toHaveAccessibleName('Leave the call');
    await expect(guest.page.getByText('Olivia Owner', { exact: true })).toBeVisible();
    // A guest has no account to mute anybody with.
    await expect(guest.page.getByRole('button', { name: /^Mute / })).toHaveCount(0);

    // Everybody in the meeting sees who is a guest.
    await expect(olivia.page.getByText('Pat Partner (guest)', { exact: true })).toBeVisible({ timeout: 20_000 });

    // The organizer removes them, and they are told.
    await olivia.page.getByText('Pat Partner (guest)', { exact: true }).hover();
    await olivia.page.getByRole('button', { name: 'Remove Pat Partner from the meeting' }).click();
    await expect(guest.page.getByTestId('guest-notice')).toContainText('The organizer removed you from the meeting.', { timeout: 20_000 });
    await expect(guest.page.getByRole('button', { name: 'Join again' })).toHaveCount(0);

    // Turned off, the link stops working.
    await owner.put(`/calls/${id}/guest-link`, { enabled: false });
    await guest.page.reload();
    await expect(guest.page.getByTestId('guest-notice')).toContainText('This link does not work');

    await olivia.page.getByRole('button', { name: 'Leave the call' }).click();
    await Promise.all([owner.dispose(), alice.dispose()]);
  });

  test('scheduling with a guest\'s email sends them the direct link, which needs no passcode, and they can come back from the same browser', async ({ as }) => {
    test.setTimeout(150_000);
    const SMTP_PORT = Number(process.env.E2E_MAILPIT_SMTP_PORT ?? 55480);
    const MAILPIT = process.env.E2E_MAILPIT_API ?? 'http://127.0.0.1:55481';
    const owner = await apiAs('owner');
    await owner.put('/org/mail', { host: '127.0.0.1', port: SMTP_PORT, user: 'teamup', password: 'mailpit-accepts-any', from: 'TeamUp <teamup@e2e.test>' });
    try {
      const guestEmail = `client-${Date.now()}@outside.test`;
      const title = `Pitch ${Date.now()}`;

      // The organizer schedules it with an outside guest's address.
      const olivia = await as('owner');
      await olivia.page.goto(`/calendar?date=${dayParam(new Date())}`);
      await olivia.page.getByRole('button', { name: 'Schedule', exact: true }).click();
      const dialog = olivia.page.getByRole('dialog');
      await dialog.getByLabel('Name', { exact: true }).fill(title);
      await dialog.getByLabel('Starts', { exact: true }).fill(localInput(minutesFromNow(10)));
      await dialog.getByLabel('Guests from outside').fill('not-an-address');
      await expect(dialog.getByText('That does not look like an email address.')).toBeVisible();
      await dialog.getByLabel('Guests from outside').fill(guestEmail);
      await dialog.getByLabel('Guests from outside').press('Enter');
      await expect(dialog.getByRole('list', { name: 'Guests invited by email' })).toContainText(guestEmail);
      await dialog.getByRole('button', { name: /^Schedule( anyway)?$/ }).click();
      await expect(olivia.page.getByText(/guest has been emailed an invitation/).first()).toBeVisible();

      // The guest's email has the direct link, and the passcode one as a fallback,
      // as text, as HTML with a button, and as a calendar invitation.
      let body = '';
      let message: { ID: string; HTML: string; Subject: string } | undefined;
      await expect
        .poll(async () => {
          const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${guestEmail}"`)}`);
          const found = ((await res.json()).messages ?? []) as Array<{ ID: string; Subject: string }>;
          const invite = found.find((m) => m.Subject.startsWith(`Invitation: ${title} @ `));
          if (!invite) return '';
          message = await (await fetch(`${MAILPIT}/api/v1/message/${invite.ID}`)).json();
          body = (message as unknown as { Text: string }).Text;
          return body;
        }, { timeout: 30_000 })
        .toContain('no account needed');
      const links = [...body.matchAll(/https?:\/\/\S+\/join\/[A-Za-z0-9_-]+/g)].map((m) => m[0]);
      expect(links).toHaveLength(2);
      expect(body).toMatch(/enter the passcode \d{6}/);
      const direct = new URL(links[0]).pathname;
      expect(message!.Subject).toMatch(/ @ \w{3} \d{1,2} \w{3} \d{4}, \d{1,2}:\d{2} [AP]M - \d{1,2}:\d{2} [AP]M \(.+\)$/);
      expect(message!.HTML).toContain('>Join meeting</a>');
      expect(message!.HTML).toContain(`href="${links[0]}"`);
      expect(message!.HTML).toContain('Olivia Owner from');
      const raw = await (await fetch(`${MAILPIT}/api/v1/message/${message!.ID}/raw`)).text();
      expect(raw).toContain('Content-Type: text/calendar; charset=utf-8; method=REQUEST');
      expect(raw).toContain('filename="invite.ics"');
      const ics = Buffer.from(
        raw.split('Content-Type: text/calendar; charset=utf-8; method=REQUEST')[1].split('\r\n\r\n')[1].split('\r\n--')[0].replace(/\s+/g, ''),
        'base64'
      )
        .toString('utf8')
        .replace(/\r\n /g, '');
      expect(ics).toContain('METHOD:REQUEST');
      expect(ics).toContain(`SUMMARY:${title}`);
      expect(ics).toContain(`URL:${links[0]}`);
      expect(ics).toMatch(new RegExp(`ATTENDEE;.*RSVP=TRUE.*:mailto:${guestEmail.replace(/[.]/g, '\\.')}`));

      // The organizer starts it.
      const id = sql(`SELECT id FROM calls WHERE title = '${title}'`);
      await olivia.page.goto(`/calls/${id}`);
      await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
      await expect(inACall(olivia.page)).toBeVisible({ timeout: 30_000 });

      // The direct link asks only for a name.
      const guest = await as('sam', { signedOut: true });
      await guest.page.goto(direct);
      await expect(guest.page.getByRole('heading', { name: title })).toBeVisible();
      await expect(guest.page.getByLabel('Passcode')).toHaveCount(0);
      await guest.page.getByLabel('Your name').fill('Chris Client');
      await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
      await expect(guest.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
      await expect(olivia.page.getByText('Chris Client (guest)', { exact: true })).toBeVisible({ timeout: 20_000 });

      // Back from the same browser by opening the link again: one click, as the
      // same guest. (A reload goes straight back in: meetings.y-guestrefresh.)
      await guest.page.goto(direct);
      await expect(guest.page.getByTestId('guest-rejoin')).toContainText('Chris Client');
      await guest.page.getByRole('button', { name: 'Join again' }).click();
      await expect(guest.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
      await expect(olivia.page.getByText('Chris Client (guest)', { exact: true })).toHaveCount(1, { timeout: 20_000 });
      expect(sql(`SELECT COUNT(*) FROM call_guests WHERE call_id = '${id}'`)).toBe('1');
      await expect.poll(() => hearing(olivia.page), { timeout: 20_000 }).toBe(true);

      // Leaving, then joining again from the page itself.
      await guest.page.getByRole('button', { name: 'Leave the call' }).click();
      await expect(guest.page.getByTestId('guest-notice')).toContainText('You left the meeting.');
      await guest.page.getByRole('button', { name: 'Join again' }).click();
      await guest.page.getByRole('button', { name: 'Join again' }).click();
      await expect(guest.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
      await expect(olivia.page.getByText('Chris Client (guest)', { exact: true })).toBeVisible({ timeout: 20_000 });
      // Heard again, whatever LiveKit's client logs about the race on the way.
      // (Olivia joined with her microphone off, as members join meetings, so
      // there is nothing for the guest to hear.)
      await expect.poll(() => hearing(olivia.page), { timeout: 20_000 }).toBe(true);

      await olivia.page.getByRole('button', { name: 'Leave the call' }).click();
    } finally {
      sql(`DELETE FROM org_configs WHERE key = 'smtp'`);
      await owner.dispose();
    }
  });

  test('the waiting screen says what, when in the guest\'s own zone, how long to go and who, and takes the guest in when it starts', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    // A title as a guest would see one; the meeting is found by its id, not its name.
    const title = 'Quarterly review with Northwind';
    const created = await owner.post('/meetings', {
      title,
      startsAt: iso(minutesFromNow(20)),
      endsAt: iso(minutesFromNow(50)),
      inviteeIds: [idOf('alice'), idOf('pat')],
    });
    const id = created.meeting.id as string;
    // Two people from outside, listed without mail set up: the guests only counted.
    const link = await owner.post(`/calls/${id}/guest-invites`, {
      emails: [`dana-${Date.now()}@northwind.test`, `eli-${Date.now()}@northwind.test`],
      timeZone: 'UTC',
    });
    const shots = process.env.E2E_GUEST_SHOTS;

    // With the note-taker set up, joining agrees to it, and the page says so. It is
    // turned off again before anybody joins, so no call has a note-taker in it.
    const notetaker = (enabled: boolean) =>
      owner.ctx.put('/api/org/notetaker', {
        data: enabled
          ? { enabled: true, onlyWhenAsked: false, sttKey: 'sk-sarvam-test', sttBaseUrl: 'http://127.0.0.1:9', llmProvider: 'anthropic', llmKey: 'sk-ant-test', llmBaseUrl: 'http://127.0.0.1:9' }
          : { enabled: false, llmProvider: 'anthropic' },
      });
    await notetaker(true);
    // With the organization's logo too, which the page's top bar shows with its name.
    await owner.ctx.put('/api/org/branding', { data: { color: '', logo: LOGO } });
    try {
      // Every width and theme, before it starts.
      for (const view of [
        { theme: 'light' as const, width: 1280, name: 'desktop-light' },
        { theme: 'dark' as const, width: 1280, name: 'desktop-dark' },
        { theme: 'light' as const, phone: 'iphone' as const, name: 'phone-light' },
        { theme: 'dark' as const, phone: 'android' as const, name: 'phone-dark' },
      ]) {
        const look = await as('sam', { signedOut: true, theme: view.theme, width: view.width, phone: view.phone });
        await look.page.goto(link.directPath);
        await expect(look.page.getByRole('heading', { name: title })).toBeVisible();
        await expect(look.page.getByText(/^Join .+'s meeting$/)).toBeVisible();
        await expect(look.page.getByTestId('guest-brand').getByTestId('brand-logo')).toBeVisible();
        await expect(look.page.getByTestId('guest-brand')).toContainText('E2E Org');
        await expect(look.page.getByTestId('guest-countdown')).toHaveText(/^Starts in (19|20) minutes$/);
        // The browser's own zone, by name and offset.
        const zone = await look.page.evaluate(() => {
          const part = (style: 'long' | 'shortOffset') =>
            new Intl.DateTimeFormat('en-US', { timeZoneName: style }).formatToParts(new Date()).find((p) => p.type === 'timeZoneName')!.value;
          return `${part('long')} (${part('shortOffset')})`;
        });
        await expect(look.page.getByTestId('guest-zone')).toHaveText(zone);
        await expect(look.page.getByTestId('guest-consent')).toHaveText(/^By joining you agree that this meeting is transcribed\./);
        await expect(look.page.getByText('Olivia Owner', { exact: true })).toBeVisible();
        await expect(look.page.getByTestId('guest-invited').locator('li')).toHaveText(['Alice Archer', 'Pat Platform', '2 guests']);
        await expect(look.page.getByText(/northwind\.test/)).toHaveCount(0);
        await expect(look.page.getByRole('button', { name: 'Join when it starts' })).toBeDisabled();
        // Nothing runs off the side of a phone.
        expect(await look.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
        if (shots) await look.page.screenshot({ path: `${shots}/waiting-${view.name}.png`, fullPage: true });
        await look.context.close();
      }
    } finally {
      await notetaker(false);
      await owner.ctx.put('/api/org/branding', { data: { color: '', logo: '' } });
    }

    // Running late: past its start with nobody there yet.
    sql(`UPDATE calls SET scheduled_start = NOW() - interval '5 minutes 10 seconds' WHERE id = '${id}'`);
    const guest = await as('sam', { signedOut: true });
    await guest.page.goto(link.directPath);
    await expect(guest.page.getByTestId('guest-countdown')).toHaveText('Running 5 minutes late');
    await expect(guest.page.getByText('Olivia Owner has not started it yet.')).toBeVisible();
    if (shots) await guest.page.screenshot({ path: `${shots}/waiting-late-desktop-light.png`, fullPage: true });

    // Ready while waiting, and in by itself when the organizer starts it.
    await guest.page.getByLabel('Your name').fill('Dana Designer');
    await guest.page.getByRole('button', { name: 'Join when it starts' }).click();
    await expect(guest.page.getByTestId('guest-armed')).toBeVisible();
    if (shots) await guest.page.screenshot({ path: `${shots}/waiting-ready-desktop-light.png`, fullPage: true });
    const olivia = await as('owner');
    await olivia.page.goto(`/calls/${id}`);
    await olivia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
    await expect(inACall(olivia.page)).toBeVisible({ timeout: 30_000 });
    await expect(guest.page.getByRole('button', { name: 'Leave the call' })).toBeVisible({ timeout: 30_000 });
    await expect(olivia.page.getByText('Dana Designer (guest)', { exact: true })).toBeVisible({ timeout: 20_000 });
    await guest.page.getByRole('button', { name: 'Leave the call' }).click();
    await olivia.page.getByRole('button', { name: 'Leave the call' }).click();

    // A cancelled meeting says so instead.
    const other = await owner.post('/meetings', { title: 'Kickoff with Northwind', startsAt: iso(minutesFromNow(60)), endsAt: iso(minutesFromNow(90)), inviteeIds: [] });
    const otherLink = await owner.post(`/calls/${other.meeting.id}/guest-invites`, { emails: ['fay@northwind.test'], timeZone: 'UTC' });
    await owner.call('delete', `/meetings/${other.meeting.id}`);
    await guest.page.goto(otherLink.directPath);
    await expect(guest.page.getByTestId('guest-notice')).toContainText('This meeting was cancelled');
    await expect(guest.page.getByTestId('guest-notice')).toContainText('Olivia Owner cancelled it.');
    if (shots) await guest.page.screenshot({ path: `${shots}/cancelled-desktop-light.png`, fullPage: true });
    await owner.dispose();
  });
});
