import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import type { Locator, Page } from '@playwright/test';
import { expect, test, type Session } from './support/fixtures';
import { apiAs, createCall, idOf, joinCall, leaveCall, prejoinScreen, restoreCallAllowance, sql } from './support/meetings';
import { PEOPLE } from './support/people';

// Call recording, acceptance tests written before the build from
// .scratch/call-recording-live/spec.md. Each test names the criteria it proves.
//
// Tests marked "real stack" need LiveKit Egress running beside the test LiveKit
// (scripts/test-services.sh starts <prefix>-egress) and the server started with
// TEAMUP_RECORDING_ENABLED=true (web/e2e/run.sh). The others put a recording's
// row in place with SQL, which the browser cannot tell from a real one, so they
// do not depend on the recorder at all.

const NAME = (k: keyof typeof PEOPLE) => PEOPLE[k].name;
const notice = (p: Page) => p.getByTestId('recording-notice');
const recordButton = (p: Page) => p.getByRole('button', { name: /^(Start|Stop) recording$/ });
const prompt = (p: Page) => p.getByRole('dialog', { name: 'This call is now being recorded' });
const recMark = (p: Page) => p.getByTestId('rec-mark');
const PREJOIN_LINE = 'This call is being recorded. By joining you agree to be recorded.';
const GUEST_LINE = 'By joining you agree that this meeting is recorded.';

async function setRecording(enabled: boolean, retentionDays: number | null = 90) {
  const owner = await apiAs('owner');
  await owner.put('/recording-settings', { enabled, retentionDays });
  await owner.dispose();
}

/**
 * A recording's row, as the server would have written it, for setup the UI cannot do without a recorder.
 * It has no egress id: the server's sweep asks LiveKit about every recording that has one, and would mark
 * a made-up one lost within a minute. The row is also what an unfinished start looks like.
 */
function seedRecording(
  callId: string,
  startedBy: string,
  status: 'starting' | 'recording' | 'finalising' | 'ready' | 'failed',
  error: string | null = null
): string {
  const ended = status === 'ready' || status === 'failed' ? "now() - interval '1 minute'" : 'NULL';
  const out = sql(`
    INSERT INTO call_recordings (org_id, call_id, egress_id, object_key, status, started_by, started_at, ended_at,
      duration_ms, size_bytes, error, expires_at)
    SELECT c.org_id, c.id, NULL,
      'org-' || c.org_id || '/recordings/' || c.id || '/seed-' || gen_random_uuid() || '.mp4',
      '${status}', '${startedBy}', now() - interval '10 minutes', ${ended},
      ${status === 'ready' ? 540000 : 'NULL'}, ${status === 'ready' ? 52428800 : 'NULL'},
      ${error ? `'${error.replace(/'/g, "''")}'` : 'NULL'},
      ${status === 'ready' ? "now() + interval '90 days'" : 'NULL'}
    FROM calls c WHERE c.id = '${callId}' RETURNING id`);
  return out.split('\n')[0].trim();
}

/** Lets a guest into a call by its direct link, and returns their session once they are in. */
async function guestInto(as: (who: 'sam', o: { signedOut: true }) => Promise<Session>, callId: string, name: string) {
  const owner = await apiAs('owner');
  const link = await owner.put(`/calls/${callId}/guest-link`, { enabled: true });
  await owner.dispose();
  const guest = await as('sam', { signedOut: true });
  await guest.page.goto(link.directPath as string);
  await guest.page.getByLabel('Your name').fill(name);
  return { guest, path: link.directPath as string };
}

async function guestJoins(guest: Session) {
  await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
  await expect(guest.page.getByRole('button', { name: 'Leave' })).toBeVisible({ timeout: 30_000 });
}

/** Presses Start recording and confirms. */
async function startRecording(page: Page) {
  await page.getByRole('button', { name: 'Start recording' }).click();
  const ask = page.getByRole('dialog', { name: 'Start recording?' });
  await expect(ask).toContainText('Everybody in the call, including guests, will be told.');
  await ask.getByRole('button', { name: 'Start recording' }).click();
}

async function waitForStatus(callId: string, status: RegExp, timeout = 60_000) {
  const owner = await apiAs('owner');
  try {
    await expect
      .poll(async () => ((await owner.get(`/calls/${callId}/recordings`)).recordings ?? []).map((r: { status: string }) => r.status).join(','), {
        timeout,
        intervals: [1_000],
        message: `the recording's status matches ${status}`,
      })
      .toMatch(status);
  } finally {
    await owner.dispose();
  }
}

async function waitForReady(callId: string, timeout = 180_000) {
  const owner = await apiAs('owner');
  try {
    await expect
      .poll(async () => ((await owner.get(`/calls/${callId}/recordings`)).recordings ?? []).map((r: { status: string }) => r.status).join(','), {
        timeout,
        intervals: [2_000],
        message: 'the recording is saved and ready',
      })
      .toMatch(/ready/);
  } finally {
    await owner.dispose();
  }
}

/**
 * A call with its people invited, but not ringing: a ring lasts 45 seconds whether or not anybody joins, and
 * would show "Incoming video call" over the next test's page for the same person.
 */
async function quietCall(owner: Awaited<ReturnType<typeof apiAs>>, title: string, invitees: string[]) {
  const call = await createCall(owner, title, invitees);
  // Only somebody in the call may cancel a ring through the API, and an invitation rings while the call is
  // under 45 seconds old (RingWindow, PendingInvitationsFor), so the call is made older where it is kept.
  sql(`UPDATE calls SET started_at = now() - interval '5 minutes' WHERE id = '${call.id}'`);
  return call;
}

/** Waits until the recorder has really begun (it needs somebody publishing), so a stop is not sent to a job that is still starting. */
async function waitForRecording(callId: string, timeout = 60_000) {
  const owner = await apiAs('owner');
  try {
    await expect
      .poll(async () => ((await owner.get(`/calls/${callId}/recordings`)).recordings ?? []).map((r: { status: string }) => r.status).join(','), {
        timeout,
        intervals: [1_000],
        message: 'the recorder is recording',
      })
      .toMatch(/recording/);
  } finally {
    await owner.dispose();
  }
}

function overlaps(a: { x: number; y: number; width: number; height: number } | null, b: { x: number; y: number; width: number; height: number } | null) {
  if (!a || !b) return false;
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
}

/** The contrast between an element's text and the background it is drawn on, as WCAG computes it. */
async function contrast(el: Locator): Promise<number> {
  return el.evaluate((node) => {
    const parse = (c: string) => (c.match(/[\d.]+/g) ?? ['0', '0', '0', '0']).map(Number);
    const lum = ([r, g, b]: number[]) => {
      const f = (v: number) => {
        const s = v / 255;
        return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
    };
    let bg: number[] | null = null;
    for (let n: Element | null = node; n; n = n.parentElement) {
      const c = parse(getComputedStyle(n).backgroundColor);
      if (c.length < 4 || c[3] > 0.5) {
        bg = c;
        break;
      }
    }
    bg ??= parse(getComputedStyle(document.body).backgroundColor);
    const fg = parse(getComputedStyle(node).color);
    const [a, b] = [lum(fg), lum(bg)].sort((x, y) => y - x);
    return (a + 0.05) / (b + 0.05);
  });
}

/** Restarts or stops the test Egress container. */
function egress(action: 'stop' | 'start') {
  const name = `${process.env.E2E_SERVICES_PREFIX ?? 'teamup-cal-test'}-egress`;
  execFileSync('docker', [action, name], { stdio: 'ignore' });
}

/** A call made by the run, kept for the tests after it that need a real recording. */
let recordedCallId = '';

test.describe('call recording', () => {
  // The tests that record for real start a headless Chrome in the recorder, and on a
  // two-core CI runner its page now and then misses LiveKit's deadline ("page load
  // error: websocket url timeout reached"). Another go is a fair test of the
  // product; a recording that fails three times is a real failure.
  test.describe.configure({ retries: 2 });

  // A call or two per test, as the same few people: the calls the run made before this spec must not use up
  // their hourly allowance for it, nor this spec's calls the allowance of the specs after it.
  test.beforeAll(restoreCallAllowance);

  test.beforeEach(() => {
    // A seeded recording that is still "running" would use up the server's one place for a real start.
    sql(`UPDATE call_recordings SET status = 'failed', error = 'test cleanup', ended_at = now(), expires_at = now() + interval '1 day'
         WHERE egress_id IS NULL AND status IN ('starting', 'recording')`);
  });

  test.afterAll(async () => {
    // Later specs' calls are not recorded, and the organization is as it was.
    await setRecording(false);
    await restoreCallAllowance();
  });

  test('an admin turns recording on in Organization settings', async ({ as }) => {
    // S4.
    await setRecording(false);
    const olivia = await as('owner');
    await olivia.page.goto('/organization?tab=calls');
    const section = olivia.page.getByRole('region', { name: 'Call recording' });
    await expect(section).toBeVisible();
    const toggle = section.getByRole('switch', { name: /Record calls/ });
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
    await expect(section).toContainText('Everybody in a call is told');
    await expect(section).toContainText('90 days');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    const owner = await apiAs('owner');
    expect((await owner.get('/recording-settings')).enabled).toBe(true);
    await owner.dispose();

    const alice = await as('alice');
    await alice.page.goto('/organization?tab=calls');
    await expect(alice.page.getByRole('switch', { name: /Record calls/ })).toHaveCount(0);
  });

  test('an admin sets how long recordings are kept', async ({ as }) => {
    // G3.
    await setRecording(true, 90);
    const olivia = await as('owner');
    await olivia.page.goto('/organization?tab=calls');
    const section = olivia.page.getByRole('region', { name: 'Call recording' });
    const keep = section.getByLabel('Keep recordings for');
    const choose = async (label: string) => {
      if ((await keep.evaluate((n) => n.tagName)) === 'SELECT') await keep.selectOption({ label });
      else {
        await keep.click();
        await olivia.page.getByRole('option', { name: label, exact: true }).click();
      }
    };
    // The five choices, 90 days chosen.
    await expect(keep).toContainText('90 days');
    for (const label of ['30 days', '180 days', '1 year', 'Keep forever', '90 days']) await choose(label);
    const owner = await apiAs('owner');
    await choose('Keep forever');
    await expect.poll(async () => (await owner.get('/recording-settings')).retentionDays).toBeNull();
    await choose('1 year');
    await expect.poll(async () => (await owner.get('/recording-settings')).retentionDays).toBe(365);
    await choose('90 days');
    await expect.poll(async () => (await owner.get('/recording-settings')).retentionDays).toBe(90);
    await owner.dispose();
  });

  test('while recording is off for the organization, only admins see why', async ({ as }) => {
    // S5.
    test.setTimeout(120_000);
    await setRecording(false);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Not recorded ${Date.now()}`, [idOf('mia')]);
    const mia = await as('mia');
    const olivia = await as('owner');
    await joinCall(mia.page, call.id);
    await joinCall(olivia.page, call.id);
    await expect(mia.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible();
    await expect(recordButton(mia.page)).toHaveCount(0);
    const button = olivia.page.getByRole('button', { name: 'Start recording' });
    await expect(button).toBeVisible();
    await expect(button).toBeDisabled();
    await expect(button).toHaveAccessibleDescription('Turn on recording in Organization settings');
    await leaveCall(mia.page);
    await leaveCall(olivia.page);
    await owner.dispose();
  });

  test('a manager in the call sees Start recording', async ({ as }) => {
    // A1 (real stack: the server must say it can record).
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Can record ${Date.now()}`, [idOf('mia')]);
    const mia = await as('mia');
    await joinCall(mia.page, call.id);
    const button = mia.page.getByRole('button', { name: 'Start recording' });
    await expect(button).toBeVisible();
    await expect(button).toBeEnabled();
    await expect(button).toHaveAttribute('aria-pressed', 'false');
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('a member and a guest see no record button', async ({ as }) => {
    // A2 (real stack).
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `No button ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    const { guest } = await guestInto(as, call.id, 'Pat Partner');
    await guestJoins(guest);
    await expect(mia.page.getByRole('button', { name: 'Start recording' })).toBeVisible();
    await expect(recordButton(alice.page)).toHaveCount(0);
    await expect(recordButton(guest.page)).toHaveCount(0);
    await guest.page.getByRole('button', { name: 'Leave' }).click();
    await leaveCall(alice.page);
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('the button says why when the server cannot record', async ({ as }) => {
    // A3. What the server says is stood in for, so this runs on any server.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Cannot record ${Date.now()}`, [idOf('mia')]);
    const mia = await as('mia');
    await mia.page.route('**/api/recording-settings', (route) =>
      route.fulfill({ json: { enabled: true, retentionDays: 90, mayChange: false, available: false } })
    );
    await joinCall(mia.page, call.id);
    const button = mia.page.getByRole('button', { name: 'Start recording' });
    await expect(button).toBeDisabled();
    await expect(button).toHaveAccessibleDescription('Recording is not available on this server yet');
    await button.hover({ force: true });
    await expect(mia.page.getByRole('tooltip')).toHaveText('Recording is not available on this server yet');
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('cancelling the confirmation starts nothing', async ({ as }) => {
    // A5.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Cancelled ${Date.now()}`, [idOf('mia')]);
    const mia = await as('mia');
    const asked: string[] = [];
    mia.page.on('request', (r) => {
      if (r.url().includes(`/api/calls/${call.id}/record`)) asked.push(r.method());
    });
    await joinCall(mia.page, call.id);
    await mia.page.getByRole('button', { name: 'Start recording' }).click();
    const ask = mia.page.getByRole('dialog', { name: 'Start recording?' });
    await expect(ask).toContainText('Everybody in the call, including guests, will be told.');
    await ask.getByRole('button', { name: 'Cancel' }).click();
    await expect(ask).toHaveCount(0);
    await mia.page.waitForTimeout(1_000);
    expect(asked, 'no request was sent').toEqual([]);
    await expect(mia.page.getByRole('button', { name: 'Start recording' })).toHaveAttribute('aria-pressed', 'false');
    await expect(notice(mia.page)).toHaveCount(0);
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('start, then stop, records a playable file', async ({ as }) => {
    // A4, D1 (real stack).
    test.setTimeout(300_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const title = `Recorded ${Date.now()}`;
    const call = await quietCall(owner, title, [idOf('mia'), idOf('alice')]);
    recordedCallId = call.id;
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    await mia.page.getByRole('button', { name: 'Turn your camera on' }).click().catch(() => undefined);

    await startRecording(mia.page);
    const stop = mia.page.getByRole('button', { name: 'Stop recording' });
    await expect(stop).toBeVisible({ timeout: 15_000 });
    await expect(stop).toHaveAttribute('aria-pressed', 'true');
    await expect(notice(mia.page)).toContainText('This call is being recorded');
    // Everybody is told at once, but the recorder can take seconds to join on a
    // slow machine: count the seconds from when it is really recording.
    await waitForStatus(call.id, /recording/);
    await mia.page.waitForTimeout(8_000);
    await stop.click();
    await expect(mia.page.getByText('Recording stopped').first()).toBeVisible({ timeout: 10_000 });
    await expect(mia.page.getByRole('button', { name: 'Start recording' })).toBeVisible();
    await waitForReady(call.id);

    // The call log lists it, with when, how long, how big and who, and plays it.
    await mia.page.getByRole('button', { name: 'Show the call log' }).click();
    const list = mia.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    await expect(list).toBeVisible({ timeout: 15_000 });
    await expect(list).toContainText(NAME('mia'));
    await expect(list).toContainText(/\d+:\d{2}/); // its length
    await expect(list).toContainText(/\d+(\.\d+)? (KB|MB|GB)/); // its size
    await expect(list).toContainText(/Deleted on /);
    await list.getByRole('button', { name: 'Play' }).first().click();
    const video = list.locator('video');
    await expect(video).toBeVisible();
    await expect.poll(() => video.evaluate((v: HTMLVideoElement) => v.currentTime), { timeout: 30_000 }).toBeGreaterThan(1);

    const [download] = await Promise.all([mia.page.waitForEvent('download'), list.getByRole('link', { name: 'Download' }).or(list.getByRole('button', { name: 'Download' })).first().click()]);
    expect(download.suggestedFilename()).toMatch(new RegExp(`^${title} \\d{4}-\\d{2}-\\d{2} \\d{2}\\.\\d{2}\\.mp4$`));
    const file = await download.path();
    const head = readFileSync(file).subarray(4, 8).toString('latin1');
    expect(head, 'a valid MP4 starts with an ftyp box').toBe('ftyp');
    await mia.page.keyboard.press('Escape');
    await leaveCall(alice.page);
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('the player fits a phone', async ({ as }) => {
    // H3 (real stack: uses the recording made above).
    test.skip(!recordedCallId, 'needs the recording "start, then stop" made');
    test.setTimeout(120_000);
    const mia = await as('mia', { width: 375, height: 812 });
    await mia.page.goto('/calls');
    const owner = await apiAs('owner');
    const call = await owner.get(`/calls/${recordedCallId}`);
    await owner.dispose();
    const heading = mia.page.getByRole('heading', { name: call.displayTitle ?? call.title, level: 3 });
    const logName = `Show the log of ${call.displayTitle ?? call.title}`;
    const logButton = mia.page.getByRole('button', { name: logName });
    await mia.page.locator('div').filter({ has: heading }).filter({ has: logButton }).last().getByRole('button', { name: logName }).click();
    const list = mia.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    await list.getByRole('button', { name: 'Play' }).first().click();
    const video = list.locator('video');
    const box = await video.boundingBox();
    expect(box && box.x >= 0 && box.x + box.width <= 375, `the player fits 375px: ${JSON.stringify(box)}`).toBe(true);
    await expect.poll(() => video.evaluate((v: HTMLVideoElement) => v.currentTime), { timeout: 30_000 }).toBeGreaterThan(1);
    expect(await mia.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });

  test('everybody, guests included, is told when recording starts', async ({ as }) => {
    // B1, C1 (real stack).
    test.setTimeout(240_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Everybody told ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    const { guest } = await guestInto(as, call.id, 'Pat Partner');
    await guestJoins(guest);

    await startRecording(mia.page);
    for (const page of [mia.page, alice.page, guest.page]) {
      const told = prompt(page);
      await expect(told).toBeVisible({ timeout: 3_000 + 7_000 /* the recorder's own start */ });
      await expect(told).toContainText(NAME('mia'));
      await expect(told.getByRole('button', { name: 'OK' })).toBeVisible();
      await expect(told.getByRole('button', { name: 'Leave call' })).toBeVisible();
      await expect(notice(page)).toContainText('This call is being recorded');
    }
    // The call goes on behind the prompt: microphones and cameras are untouched.
    await expect(alice.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible();
    for (const page of [mia.page, alice.page, guest.page]) await prompt(page).getByRole('button', { name: 'OK' }).click();

    // C1: the starter leaves, and it goes on being recorded.
    await leaveCall(mia.page);
    await alice.page.waitForTimeout(5_000);
    await expect(notice(alice.page)).toContainText('This call is being recorded');
    await expect(notice(guest.page)).toBeVisible();
    const api = await apiAs('owner');
    const list = (await api.get(`/calls/${call.id}/recordings`)).recordings;
    expect(list.map((r: { status: string }) => r.status)).toContain('recording');
    await api.del(`/calls/${call.id}/record`);
    await guest.page.getByRole('button', { name: 'Leave' }).click();
    await leaveCall(alice.page);
    await api.dispose();
    await owner.dispose();
  });

  test('the notice is announced to screen readers', async ({ as }) => {
    // B10, B11 (real stack).
    test.setTimeout(240_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Announced ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    await startRecording(mia.page);
    await expect(notice(alice.page)).toBeVisible({ timeout: 10_000 });
    await expect(notice(alice.page)).toHaveAttribute('role', 'status');
    await expect(alice.page.getByRole('status').filter({ hasText: 'This call is being recorded' })).toHaveCount(1);
    await prompt(alice.page).getByRole('button', { name: 'OK' }).click();

    await mia.page.getByRole('button', { name: 'Stop recording' }).click();
    // B11: everybody is told who stopped it, and the marks go within 3 seconds.
    for (const page of [mia.page, alice.page]) {
      await expect(page.getByText('Recording stopped').first()).toBeVisible({ timeout: 3_000 });
      await expect(page.getByText(new RegExp(`Recording stopped.*${NAME('mia')}`)).first()).toBeVisible();
      await expect(notice(page)).toHaveCount(0, { timeout: 3_000 });
      await expect(recMark(page)).toHaveCount(0);
    }
    await expect(alice.page.getByRole('status').filter({ hasText: 'Recording stopped' })).toHaveCount(1);
    await leaveCall(alice.page);
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('everybody is told when recording stops', async ({ as }) => {
    // B11 for a stop nobody pressed: the call's last person leaving (real stack).
    test.setTimeout(240_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Stopped by itself ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    await mia.page.getByRole('button', { name: 'Turn your camera on' }).click().catch(() => undefined);
    await startRecording(mia.page);
    await expect(notice(alice.page)).toBeVisible({ timeout: 10_000 });
    await waitForRecording(call.id);
    // Nobody can end a call for everybody else, so the stop nobody pressed is the
    // last person leaving (C2): while one person is left it goes on.
    await leaveCall(mia.page);
    await alice.page.waitForTimeout(3_000);
    await expect(notice(alice.page)).toBeVisible();
    await leaveCall(alice.page);
    await waitForReady(call.id);
    await owner.dispose();
  });

  test('a host stopping it from elsewhere tells everybody', async ({ as }) => {
    // B11 for a stop pressed by somebody who is not in the call (real stack).
    test.setTimeout(240_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Stopped from elsewhere ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    const mia = await as('mia');
    const alice = await as('alice');
    await joinCall(mia.page, call.id);
    await joinCall(alice.page, call.id);
    await mia.page.getByRole('button', { name: 'Turn your camera on' }).click().catch(() => undefined);
    await startRecording(mia.page);
    await expect(notice(alice.page)).toBeVisible({ timeout: 10_000 });
    await waitForRecording(call.id);
    await owner.del(`/calls/${call.id}/record`);
    for (const page of [mia.page, alice.page]) {
      await expect(page.getByText('Recording stopped').first()).toBeVisible({ timeout: 3_000 });
      await expect(notice(page)).toHaveCount(0, { timeout: 3_000 });
      await expect(recMark(page)).toHaveCount(0);
    }
    await waitForReady(call.id);
    await leaveCall(alice.page);
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('the pre-join screen says the call is being recorded', async ({ as }) => {
    // B5.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Already recorded ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const alice = await as('alice');
    await alice.page.goto(`/calls/${call.id}`);
    await expect(prejoinScreen(alice.page)).toBeVisible({ timeout: 30_000 });
    await expect(alice.page.getByText(PREJOIN_LINE)).toBeVisible();
    await owner.dispose();
  });

  test('a guest is told before joining', async ({ as }) => {
    // B6.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Guest told ${Date.now()}`, [idOf('mia')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const { guest } = await guestInto(as, call.id, 'Pat Partner');
    await expect(guest.page.getByText(GUEST_LINE)).toBeVisible();
    await owner.dispose();
  });

  test('somebody who joins later is told on joining', async ({ as }) => {
    // B7: a rejoin after a refresh has no pre-join screen, and gets the prompt.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Joined later ${Date.now()}`, [idOf('alice')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const alice = await as('alice');
    await joinCall(alice.page, call.id);
    await alice.page.reload();
    await expect(alice.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible({ timeout: 30_000 });
    await expect(prompt(alice.page)).toBeVisible({ timeout: 10_000 });
    await expect(prompt(alice.page)).toContainText(NAME('mia'));
    await expect(notice(alice.page)).toContainText('This call is being recorded');
    await leaveCall(alice.page).catch(() => undefined);
    await owner.dispose();
  });

  test('OK keeps the notice, Leave call leaves', async ({ as }) => {
    // B2.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `OK or leave ${Date.now()}`, [idOf('alice')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const alice = await as('alice');
    await joinCall(alice.page, call.id);
    await alice.page.reload();
    await prompt(alice.page).getByRole('button', { name: 'OK' }).click({ timeout: 30_000 });
    await expect(prompt(alice.page)).toHaveCount(0);
    await expect(notice(alice.page)).toBeVisible();
    await expect(alice.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible();

    await alice.page.reload();
    await prompt(alice.page).getByRole('button', { name: 'Leave call' }).click({ timeout: 30_000 });
    await expect(alice.page.getByRole('button', { name: 'Leave the call' })).toHaveCount(0, { timeout: 15_000 });
    await owner.dispose();
  });

  test('the corner window and pop-out show REC', async ({ as }) => {
    // B8.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `REC mark ${Date.now()}`, [idOf('mia')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const mia = await as('mia');
    await joinCall(mia.page, call.id);
    await prompt(mia.page).getByRole('button', { name: 'OK' }).click({ timeout: 10_000 }).catch(() => undefined);
    await mia.page.getByRole('button', { name: 'Minimise the call' }).click();
    const corner = mia.page.getByTestId('call-window');
    await expect(corner).toBeVisible();
    await expect(corner.getByTestId('rec-mark')).toHaveText('REC');
    const red = await corner.getByTestId('rec-mark').evaluate((n) => getComputedStyle(n).color + ' ' + getComputedStyle(n).backgroundColor);
    expect(red, 'the mark is red').toMatch(/rgb\((1[5-9]\d|2\d\d), (\d|[1-9]\d), (\d|[1-9]\d)\)/);

    const [pip] = await Promise.all([mia.page.context().waitForEvent('page'), mia.page.getByRole('button', { name: 'Pop out the call' }).click()]);
    await expect(pip.getByTestId('call-popout')).toBeVisible();
    await expect(pip.getByTestId('rec-mark')).toHaveText('REC');
    await pip.close();
    await leaveCall(mia.page).catch(() => undefined);
    await owner.dispose();
  });

  test('saving and failed recordings say so', async ({ as }) => {
    // D2.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Saving and failed ${Date.now()}`, [idOf('mia')]);
    seedRecording(call.id, idOf('mia'), 'finalising');
    seedRecording(call.id, idOf('mia'), 'failed', 'Chrome crashed');
    const mia = await as('mia');
    await joinCall(mia.page, call.id);
    await mia.page.getByRole('button', { name: 'Show the call log' }).click();
    const list = mia.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    await expect(list).toContainText('Saving...');
    await expect(list).toContainText('Chrome crashed');
    await expect(list.getByRole('button', { name: 'Play' })).toHaveCount(0);
    await mia.page.keyboard.press('Escape');
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test("on a phone, a failed recording's Delete sits at the right like a saving one's", async ({ as }) => {
    // QA finding 6: a long reason pushed Delete onto a line of its own.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Phone delete ${Date.now()}`, [idOf('mia')]);
    seedRecording(call.id, idOf('mia'), 'finalising');
    seedRecording(call.id, idOf('mia'), 'failed', 'It was stopped before the recorder had joined the call, so nothing was recorded.');
    const mia = await as('mia', { width: 375, height: 812 });
    await joinCall(mia.page, call.id);
    await mia.page.getByRole('button', { name: 'Show the call log' }).click();
    const list = mia.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    const saving = list.getByRole('listitem').filter({ hasText: 'Saving...' });
    const failed = list.getByRole('listitem').filter({ hasText: 'Not saved' });
    await expect(failed).toBeVisible();
    // The dialog zooms in as it opens, so measure once its animations have finished.
    // The Saving spinner turns forever, so only animations that end are waited for.
    await mia.page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => undefined)),
      ),
    );
    const savingDelete = await saving.getByRole('button', { name: 'Delete' }).boundingBox();
    const failedDelete = await failed.getByRole('button', { name: 'Delete' }).boundingBox();
    const reason = await failed.getByText('Not saved', { exact: false }).boundingBox();
    const sameEdge = !!savingDelete && !!failedDelete && Math.abs(savingDelete.x + savingDelete.width - (failedDelete.x + failedDelete.width)) <= 1;
    expect(sameEdge, `the same right edge: ${JSON.stringify([savingDelete, failedDelete])}`).toBe(true);
    expect(!!failedDelete && !!reason && failedDelete.y < reason.y, `beside the words, not under them: ${JSON.stringify([failedDelete, reason])}`).toBe(true);
    await mia.page.keyboard.press('Escape');
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('the starter can delete a recording', async ({ as }) => {
    // D9.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Delete one ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    seedRecording(call.id, idOf('mia'), 'ready');
    const alice = await as('alice');
    await joinCall(alice.page, call.id);
    await alice.page.getByRole('button', { name: 'Show the call log' }).click();
    const aliceList = alice.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    await expect(aliceList.getByRole('button', { name: 'Play' })).toHaveCount(1);
    await expect(aliceList.getByRole('button', { name: 'Delete' })).toHaveCount(0);
    await alice.page.keyboard.press('Escape');

    const mia = await as('mia');
    await joinCall(mia.page, call.id);
    await mia.page.getByRole('button', { name: 'Show the call log' }).click();
    const list = mia.page.getByRole('dialog', { name: 'Call log' }).getByTestId('call-recordings');
    await list.getByRole('button', { name: 'Delete' }).click();
    const sure = mia.page.getByRole('alertdialog', { name: 'Delete this recording?' }).or(mia.page.getByRole('dialog', { name: 'Delete this recording?' }));
    await sure.getByRole('button', { name: 'Delete' }).click();
    await expect(sure).toHaveCount(0);
    await expect(list.getByRole('button', { name: 'Play' })).toHaveCount(0);
    expect((await owner.get(`/calls/${call.id}/recordings`)).recordings).toEqual([]);
    // An Escape pressed while the question is still closing can be lost, and the
    // open log then hides the Leave button, so press it until the log is gone.
    const log = mia.page.getByRole('dialog', { name: 'Call log' });
    await expect(async () => {
      await mia.page.keyboard.press('Escape');
      await expect(log).toHaveCount(0, { timeout: 1_000 });
    }).toPass({ timeout: 10_000 });
    await leaveCall(mia.page);
    await leaveCall(alice.page);
    await owner.dispose();
  });

  test('call history marks recorded calls only for those who may watch', async ({ as }) => {
    // D7.
    test.setTimeout(120_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const stamp = Date.now();
    const recorded = await quietCall(owner, `History recorded ${stamp}`, [idOf('mia'), idOf('alice')]);
    const plain = await quietCall(owner, `History plain ${stamp}`, [idOf('mia'), idOf('alice')]);
    seedRecording(recorded.id, idOf('mia'), 'ready');
    for (const id of [recorded.id, plain.id]) sql(`UPDATE calls SET status = 'ended', ended_at = now() WHERE id = '${id}'`);
    const mark = (page: Page, title: string) => page.getByRole('heading', { name: title, level: 3 }).locator('xpath=..').getByLabel('Recorded');

    const alice = await as('alice');
    await alice.page.goto('/calls');
    await expect(alice.page.getByRole('heading', { name: `History plain ${stamp}`, level: 3 })).toBeVisible({ timeout: 20_000 });
    await expect(mark(alice.page, `History recorded ${stamp}`)).toBeVisible();
    await expect(mark(alice.page, `History plain ${stamp}`)).toHaveCount(0);

    // Who may not watch it sees no mark: that rule is the server's list (TestWhoMayWatchARecording).
    await owner.dispose();
  });

  test('recording on a phone', async ({ as }) => {
    // H1.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Phone recording ${Date.now()}`, [idOf('mia')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    const mia = await as('mia', { width: 375, height: 812 });
    await joinCall(mia.page, call.id);
    await prompt(mia.page).getByRole('button', { name: 'OK' }).click({ timeout: 10_000 });
    const leave = mia.page.getByRole('button', { name: 'Leave the call' }).first();

    await expect(notice(mia.page)).toHaveText('Recording');
    const n = await notice(mia.page).boundingBox();
    expect(n && n.height <= 40, `one line: ${JSON.stringify(n)}`).toBe(true);
    expect(overlaps(n, await leave.boundingBox()), 'the notice does not cover the call controls').toBe(false);
    // On a phone recording is under More (round one, ticket 09).
    await mia.page.getByRole('button', { name: 'More call controls' }).click();
    await expect(recordButton(mia.page)).toBeInViewport();
    await mia.page.keyboard.press('Escape');
    expect(await mia.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), 'no sideways scroll').toBe(true);
    await mia.page.screenshot({ path: 'test-results/recording-phone.png' });

    // The prompt, for somebody who comes back, does not cover them either.
    await mia.page.reload();
    const told = prompt(mia.page);
    await expect(told).toBeVisible({ timeout: 30_000 });
    expect(overlaps(await told.boundingBox(), await leave.boundingBox()), 'the prompt does not cover the call controls').toBe(false);
    await mia.page.screenshot({ path: 'test-results/recording-phone-prompt.png' });
    await told.getByRole('button', { name: 'OK' }).click();
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('the notice reads in light and dark', async ({ as }) => {
    // H2.
    test.setTimeout(150_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `Light and dark ${Date.now()}`, [idOf('mia'), idOf('alice')]);
    seedRecording(call.id, idOf('mia'), 'recording');
    // Both stay in until both have been checked: the last person out ends the call.
    const sessions: Session[] = [];
    for (const theme of ['light', 'dark'] as const) {
      const who = theme === 'light' ? 'mia' : 'alice';
      const s = await as(who, { theme });
      sessions.push(s);
      await joinCall(s.page, call.id);
      await prompt(s.page).getByRole('button', { name: 'OK' }).click({ timeout: 10_000 });
      await expect(notice(s.page)).toBeVisible();
      const ratio = await contrast(notice(s.page).getByText('This call is being recorded'));
      expect(ratio, `${theme}: the notice's text against its background`).toBeGreaterThanOrEqual(4.5);
      await s.page.screenshot({ path: `test-results/recording-notice-${theme}.png` });
    }
    for (const s of sessions) await leaveCall(s.page);
    await owner.dispose();
  });

  test('without Egress the button explains, not a 500', async ({ as }) => {
    // E1 (real stack, with the recorder stopped for the test).
    test.setTimeout(180_000);
    await setRecording(true);
    const owner = await apiAs('owner');
    const call = await quietCall(owner, `No recorder ${Date.now()}`, [idOf('mia')]);
    const mia = await as('mia');
    await joinCall(mia.page, call.id);
    egress('stop');
    try {
      await startRecording(mia.page);
      await expect(
        mia.page.getByText('The recorder is not running right now, so this call cannot be recorded. Try again in a few minutes.').first()
      ).toBeVisible({ timeout: 30_000 });
      await expect(mia.page.getByRole('button', { name: 'Start recording' })).toHaveAttribute('aria-pressed', 'false');
      await expect(notice(mia.page)).toHaveCount(0);
      await expect(prompt(mia.page)).toHaveCount(0);
      expect((await owner.get(`/calls/${call.id}/recordings`)).recordings).toEqual([]);
    } finally {
      egress('start');
    }
    await leaveCall(mia.page);
    await owner.dispose();
  });

  test('no secret is logged', async () => {
    // F9 (real stack: after the recordings above).
    test.skip(!recordedCallId, 'needs the recording "start, then stop" made');
    const secret = process.env.TEAMUP_MINIO_SECRET_KEY ?? 'minioadmin';
    const name = `${process.env.E2E_SERVICES_PREFIX ?? 'teamup-cal-test'}-egress`;
    const egressLogs = execFileSync('docker', ['logs', name], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
    expect(egressLogs.includes(secret), 'the storage secret is not in the recorder\'s logs').toBe(false);
    const serverLog = process.env.E2E_SERVER_LOG ?? `${process.env.TMPDIR ?? '/tmp'}/teamup-e2e-server-${process.env.E2E_PORT}.log`;
    if (existsSync(serverLog)) {
      const lines = readFileSync(serverLog, 'utf8').split('\n').filter((l) => /record|egress/i.test(l));
      expect(lines.filter((l) => l.includes(secret)), 'the storage secret is not in the app\'s recording logs').toEqual([]);
    }
  });
});
