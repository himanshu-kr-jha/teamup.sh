import { execFileSync } from 'node:child_process';
import { connect } from 'node:net';
import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { Api } from './api';
import { OWNER, PASSWORD, PEOPLE, readState, type Person, type PersonKey } from './people';
import type { Session } from './fixtures';

/** The people the specs for meetings add beyond the seed, so a call can reach nine. */
export const EXTRA: Record<'zoe' | 'zed' | 'olga', Person & { key: string }> = {
  zoe: { key: 'zoe', name: 'Zoe Zero', email: 'zoe@e2e.test', password: 'E2e-pass-12345!' },
  zed: { key: 'zed', name: 'Zed Zone', email: 'zed@e2e.test', password: 'E2e-pass-12345!' },
  // Lives in a second organization; see addOtherOrg.
  olga: { key: 'olga', name: 'Olga Other', email: 'olga@other.test', password: 'E2e-pass-12345!' },
};

export async function apiAs(who: PersonKey | Person): Promise<Api> {
  const p = typeof who === 'string' ? PEOPLE[who] : who;
  return Api.signIn(p.email, p.password);
}

export const idOf = (who: PersonKey) => readState().ids[who];

/** Runs SQL against the database the server under test uses. For setup the UI cannot do, never for assertions about behaviour. */
export function sql(statement: string): string {
  const url = process.env.E2E_DATABASE_URL;
  if (!url) throw new Error('E2E_DATABASE_URL is not set; run through web/e2e/run.sh or run-meetings.sh');
  return execFileSync('psql', [url, '-At', '-v', 'ON_ERROR_STOP=1', '-c', statement], { encoding: 'utf8' }).trim();
}

/** Sends one command to the Redis database the server under test uses, and returns its raw answer. */
function redisCommand(args: string[]): Promise<string> {
  const url = process.env.E2E_REDIS_URL ?? '';
  const m = url.match(/^redis:\/\/([^:/@]+):(\d+)\/([1-9]\d*)$/);
  // Only a numbered e2e database, as run.sh only ever empties one.
  if (!m) throw new Error(`E2E_REDIS_URL is not an e2e Redis database: '${url}'`);
  const encode = (parts: string[]) => `*${parts.length}\r\n${parts.map((a) => `$${Buffer.byteLength(a)}\r\n${a}\r\n`).join('')}`;
  return new Promise((resolve, reject) => {
    const socket = connect(Number(m[2]), m[1]);
    let answer = '';
    socket.on('data', (d) => (answer += d.toString()));
    socket.on('error', reject);
    socket.on('end', () => resolve(answer));
    socket.write(encode(['SELECT', m[3]]) + encode(args) + encode(['QUIT']));
  });
}

/**
 * Gives the seeded people back their hourly allowance of new calls and recording starts (cmd/teamup/limits.go:
 * 120 calls and 30 starts an hour each), and nothing else. A spec that makes many calls as the same few people
 * calls it before and after itself, so that neither it nor a spec after it in the same run is turned away with a
 * 429 because of the calls the run made before. The limits themselves are tested in Go.
 */
export async function restoreCallAllowance(): Promise<void> {
  const ids = Object.values(readState().ids);
  const patterns = ids.flatMap((id) => [`rl:new-call:u:${id}:*`, `rl:record:u:${id}:*`]);
  const script =
    "local n = 0 for _, p in ipairs(ARGV) do for _, k in ipairs(redis.call('KEYS', p)) do n = n + redis.call('UNLINK', k) end end return n";
  const answer = await redisCommand(['EVAL', script, '0', ...patterns]);
  if (answer.includes('-ERR')) throw new Error(`could not restore the call allowance: ${answer}`);
}

const extraIds: Record<string, string> = {};

/** Adds an ordinary member, settled the way a person does on first sign-in. Idempotent. */
export async function ensureMember(person: Person & { key: string }): Promise<string> {
  if (extraIds[person.key]) return extraIds[person.key];
  const owner = await Api.signIn(OWNER.email, OWNER.password);
  try {
    const list: any = await owner.get('/users');
    const found = (list.users ?? list.data ?? list).find((u: any) => u.email === person.email);
    if (found) return (extraIds[person.key] = found.id);
    const created = await owner.post('/users', { name: person.name, email: person.email });
    const them = await Api.signIn(person.email, created.temporaryPassword);
    await them.post('/auth/password', { currentPassword: created.temporaryPassword, newPassword: person.password });
    await them.dispose();
    return (extraIds[person.key] = created.user.id);
  } finally {
    await owner.dispose();
  }
}

/** A second organization with one person, made with SQL because the product has one organization per install. */
export async function ensureOtherOrg(): Promise<string> {
  const existing = sql(`SELECT id FROM users WHERE email = '${EXTRA.olga.email}'`);
  if (existing) return existing;
  // Borrow Alice's password hash: everybody in the seed signs in with the same password.
  sql(`
    WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Other Org', 'other') RETURNING id)
    INSERT INTO users (org_id, name, email, password_hash, role, is_admin, is_active)
    SELECT o.id, '${EXTRA.olga.name}', '${EXTRA.olga.email}', (SELECT password_hash FROM users WHERE email = '${PEOPLE.alice.email}'), 'admin', true, true FROM o`);
  return sql(`SELECT id FROM users WHERE email = '${EXTRA.olga.email}'`);
}

export const iso = (d: Date) => d.toISOString();
/** A time today (or offset days from today) in the browser's, and so this machine's, zone. */
export function at(dayOffset: number, hour: number, minute = 0): Date {
  const d = new Date();
  d.setDate(d.getDate() + dayOffset);
  d.setHours(hour, minute, 0, 0);
  return d;
}
/** The value a datetime-local input takes. */
export function localInput(d: Date): string {
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}
export const dayParam = (d: Date) => localInput(d).slice(0, 10);

/** Someone who calls the log "no data": webhooks never reached the server. */
export const WEBHOOKS_DOWN =
  'WEBHOOKS NEVER ARRIVED: LiveKit did not call POST /api/livekit/webhook, so no attendance was recorded. ' +
  'This is a setup fault, not a product bug. Check the LiveKit container posts to the port the server listens on ' +
  '(web/e2e/README-services.md; web/e2e/run-meetings.sh checks it before starting).';

export interface LogShape {
  events: { type: string; userId: string; userName?: string; actorId?: string; at: string }[];
  sessions: { userId: string; userName?: string; joinedAt: string | null; leftAt: string | null }[];
  attendanceRecorded: boolean;
}

/**
 * Polls a call's log until the webhooks have produced what the check wants.
 * If they never produced anything at all, says so as a setup fault; if they
 * produced something else, it is the product's.
 */
export async function waitForLog(
  api: Api,
  callId: string,
  what: string,
  check: (log: LogShape) => boolean,
  timeoutMs = 30_000
): Promise<LogShape> {
  const deadline = Date.now() + timeoutMs;
  let log: LogShape = { events: [], sessions: [], attendanceRecorded: false };
  while (Date.now() < deadline) {
    log = await api.get(`/calls/${callId}/log`);
    if (check(log)) return log;
    await new Promise((r) => setTimeout(r, 500));
  }
  if (!log.attendanceRecorded && log.sessions.length === 0) throw new Error(`${WEBHOOKS_DOWN}\nWaiting for: ${what}`);
  throw new Error(`Webhooks arrive (${log.sessions.length} sessions, ${log.events.length} events) but this never happened: ${what}\n${JSON.stringify(log, null, 2)}`);
}

/** Counts the chime. Call before the page that joins loads. The chime is two oscillators. */
export async function spyOnAudio(session: Session) {
  await session.context.addInitScript(() => {
    const w = window as unknown as { __oscillators: number; __oscillatorAt: string[] };
    w.__oscillators = 0;
    w.__oscillatorAt = [];
    const original = AudioContext.prototype.createOscillator;
    AudioContext.prototype.createOscillator = function (this: AudioContext) {
      w.__oscillators++;
      w.__oscillatorAt.push(`${performance.now() | 0}ms ${new Error().stack?.split('\n').slice(2, 5).join(' | ')}`);
      return original.call(this);
    };
  });
}
/** Forget sounds so far: an invited person's phone may ring a moment while they follow the link, and that is not the chime. */
export const resetOscillators = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { __oscillators: number; __oscillatorAt: string[] };
    w.__oscillators = 0;
    w.__oscillatorAt = [];
  });
export const oscillators = (page: Page) => page.evaluate(() => (window as unknown as { __oscillators?: number }).__oscillators ?? 0);

/**
 * Follows a call's link and waits to be in it, pressing Join on the screen before
 * a video call or a meeting (PreJoinScreen), with the microphone and camera as it
 * starts them: off, for a browser that has not joined before.
 */
export async function joinCall(page: Page, callId: string) {
  await page.goto(`/calls/${callId}`);
  await passPrejoin(page);
  await expect(page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible({ timeout: 30_000 });
}
/** The button that joins from the screen before a call, and starts a scheduled meeting. */
export const lobbyJoin = (page: Page) => page.getByRole('button', { name: /^Join( now)?$/ });
/** The screen before a video call or a meeting. */
export const prejoinScreen = (page: Page) => page.getByRole('heading', { name: 'Ready to join?' });

/**
 * Presses Join on the screen before a call, once it is there. A voice call, or a
 * call you are already in, has no such screen, and then this only waits for the call.
 */
export async function passPrejoin(page: Page) {
  const leave = page.getByRole('button', { name: 'Leave the call' }).first();
  const ready = prejoinScreen(page);
  await expect(leave.or(ready).first()).toBeVisible({ timeout: 30_000 });
  if (await ready.isVisible()) await lobbyJoin(page).click();
}

export const leaveCall = (page: Page) => page.getByRole('button', { name: 'Leave the call' }).click();

/**
 * Somebody to call who never answers: a member who never signs in and is never
 * on leave. Nobody can start a call with only themselves in it, so a test that
 * wants a room of its own calls them.
 */
export const STANDBY = { key: 'standby', name: 'Quinn Standby', email: 'standby@e2e.test', password: PASSWORD };
export const standbyId = () => ensureMember(STANDBY);

/** A call by api to the invitees, or to Quinn Standby when nobody is named. */
export async function createCall(api: Api, title: string, invitees: string[] = []) {
  return api.post('/calls', { title, callType: 'video', invitees: invitees.length ? invitees : [await standbyId()] });
}

export async function requestStatus(ctx: APIRequestContext, path: string) {
  return (await ctx.get(`/api${path}`)).status();
}

/**
 * Opens a meeting from a day's calendar (today's unless told), also when it is
 * folded among others at the same time, as it is once the test database holds
 * many meetings at that hour.
 */
export async function openOnCalendar(page: Page, title: string, day: Date = new Date()) {
  await page.goto(`/calendar?view=day&date=${dayParam(day)}`);
  const main = page.getByRole('main');
  const direct = main.getByRole('button', { name: new RegExp(`^${title}`) });
  const chips = main.getByRole('button', { name: /more at this time/ });
  await expect.poll(async () => (await direct.count()) + (await chips.count()), { message: `${title} or a fold` }).toBeGreaterThan(0);
  if (await direct.count()) return direct.first().click();
  for (let i = 0; i < (await chips.count()); i++) {
    await chips.nth(i).click();
    const listed = page.getByRole('dialog').getByRole('button', { name: new RegExp(`^${title}`) });
    if (await listed.count()) return listed.first().click();
    await page.keyboard.press('Escape');
  }
  throw new Error(`${title} is not on the calendar for ${dayParam(day)}`);
}

/**
 * A call's row in Meetings, Past calls (ticket 08): found by its name. Its
 * status is `getByTestId('call-status')` inside it, Join is a button beside it.
 */
export const callRow = (page: Page, title: string) =>
  page.getByTestId('call-row').filter({ has: page.getByTestId('call-name').filter({ hasText: title }) });

/** Opens a call in Past calls: beside the list on a laptop, over it on a phone. */
export async function openCallRow(page: Page, title: string) {
  await callRow(page, title).first().getByTestId('call-name').click();
  return page.getByTestId('call-detail');
}

/**
 * Something from the calendar's Create button (ticket 08): Create meeting is
 * the button itself on a laptop; Block time and Add entry are behind the arrow
 * beside it. On a phone all three are behind the round + over the day.
 */
export async function createOnCalendar(page: Page, what: 'Create meeting' | 'Block time' | 'Add entry') {
  const main = page.getByRole('main');
  const fab = main.getByRole('button', { name: 'Create', exact: true });
  // One of the two is there once a dialog that just closed has given the page back.
  await expect(fab.or(main.getByRole('button', { name: 'Create meeting' })).first()).toBeVisible();
  if (await fab.isVisible()) {
    await fab.click();
    return page.getByRole('menuitem', { name: what }).click();
  }
  if (what === 'Create meeting') return main.getByRole('button', { name: 'Create meeting' }).click();
  await main.getByRole('button', { name: 'More ways to create' }).click();
  await page.getByRole('menuitem', { name: what }).click();
}

/** The arrow beside Create meeting, there only on your own calendar. */
export const ownCalendarMark = (page: Page) => page.getByRole('main').getByRole('button', { name: 'More ways to create' });

/**
 * One of the event box's actions behind its "..." (Log, Notes, Cancel meeting,
 * Remove), as on the calendar board: the box shows Join now and Edit, and the rest in a menu.
 */
export async function eventMenu(page: Page, action: 'Log' | 'Notes' | 'Cancel meeting' | 'Remove') {
  await page.getByRole('dialog').getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: action }).click();
}

/**
 * Opens the call log: a title-bar button on a laptop; on a phone it is under
 * More, then the call's options (PhoneCall board).
 */
export async function openCallLog(page: Page) {
  const direct = page.getByRole('button', { name: 'Show the call log' });
  if (await direct.isVisible()) return direct.click();
  await page.getByRole('button', { name: 'More call controls' }).click();
  await page.getByTestId('call-more-sheet').getByRole('button', { name: 'More call options' }).click();
  await page.getByRole('menuitem', { name: 'Show the call log' }).click();
}

/** Opens the meeting chat: a button in the bar on a laptop, under More on a phone (PhoneCall board). */
export async function openMeetingChat(page: Page) {
  const direct = page.getByTestId('meeting-chat-button');
  if (await direct.first().isVisible()) return direct.first().click();
  await page.getByRole('button', { name: 'More call controls' }).click();
  await page.getByTestId('call-more-sheet').getByTestId('meeting-chat-button').click();
}
