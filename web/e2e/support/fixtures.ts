import { test as base, expect, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { BASE_URL, setFollowWorkAddresses } from './api';
import { PEOPLE, type Person, type PersonKey } from './people';

export interface Session {
  who: string;
  context: BrowserContext;
  page: Page;
  /** console.error output and uncaught exceptions seen on any page of this session. */
  problems: string[];
  /**
   * How many sign-ins in this session were refused on purpose with the work
   * address to use (mail stage 9): the browser logs each 401 as an error, and
   * that many of them are expected. A test that signs in with a personal
   * email by hand adds its own.
   */
  expectedRefusals: number;
}

export interface SessionOptions {
  width?: number;
  height?: number;
  theme?: 'light' | 'dark';
  /** Skip the login form (for the login tests themselves). */
  signedOut?: boolean;
  /**
   * Show the welcome tour as a new person would see it. Every other session is
   * told it has seen the tour already, so it does not cover what a test is about.
   */
  tour?: boolean;
  /**
   * Let What's new open by itself as it would after an update. Every other
   * session is told it has seen the newest already.
   */
  whatsNew?: boolean;
  /** A phone's browser, touch and all, rather than a narrow desktop window. */
  phone?: 'android' | 'iphone';
}

const PHONE_AGENTS = {
  android: 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36',
  iphone: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1',
};

// Network failures the browser reports as console errors even though the test
// caused them on purpose (aborted or faked requests).
const EXPECTED_NOISE = [
  /Failed to load resource: net::ERR_FAILED/,
  // A person over their storage quota is refused an upload with 413, and the page
  // says why beside where they attach it (Drive stage 1, Q-29).
  /status of 413 .*\/api\//,
  // Chrome fails whatever is in flight when the machine's network interfaces
  // change, as they do when another test run on the machine starts or stops its
  // containers (each has a Docker network). Nothing the page did; the app asks again.
  /Failed to load resource: net::ERR_NETWORK_CHANGED/,
  // TeamUp Mail's setup: a server without the engine answers 404, and a request the
  // administrator can fix (a domain typed wrong, Check again too soon) answers in words
  // the page shows (.scratch/mail/spec.md section 1).
  /status of (400|404|409|429) .*\/api\/mail\/admin\//,
  // A person's own mail: a server without the engine answers 404 to Settings' question,
  // and making an app password the server refuses (a bad label, the eleventh, the mail
  // server down) answers in words the dialog shows (.scratch/mail/spec.md section 2).
  /status of 404 .*\/api\/mail\/me$/,
  /status of (400|409|503) .*\/api\/mail\/me\/app-passwords/,
  // A mail is shown in a frame sandboxed without scripts (.scratch/mail/spec.md section 3),
  // and Chrome says so whenever a script is asked to run there, the test's own frame
  // look-ups included: the wall doing its job.
  /Blocked script execution in 'about:srcdoc' because the document's frame is sandboxed and the 'allow-scripts' permission is not set/,
  // Opening the calendar of somebody you do not manage is refused on purpose (decision 64).
  /status of 403 .*\/api\/calendar\?/,
  // Chrome's own words when the machine's sound output fails under the shared audio
  // context that plays a new message's sound (src/shared/sounds.ts). A runner has no
  // speakers, and under load its audio renderer gives up now and then; the app plays
  // sound as best effort and says everything some other way too.
  /The AudioContext encountered an error from the audio device or the WebAudio renderer/,
  // Test 39 makes the send fail with a 500 on purpose.
  /status of 500 .*\/api\/channels\/[^/]+\/messages/,
  // LiveKit's client logs this at error level whenever somebody hangs up while data is in flight.
  /DataChannel error on (lossy|reliable): User-Initiated Abort/,
  /publisher data channel '[A-Z_]+' closed unexpectedly/,
  // And this when a send races the hang-up that is closing its signal socket (seen when
  // a test's call ends as its page closes); the browser drops the message, nothing else.
  /WebSocket is already in CLOSING or CLOSED state\. .*\/assets\/livekit-/,
  // And this while it reconnects, when a renegotiation starts before the new signal connection
  // is up; the call carries on once it is, which the reconnecting guest's test in
  // meetings.y-callnames.spec.ts checks.
  /cannot send signal request before connected, type: offer/,
  // Playwright contexts are incognito, where Chrome cannot subscribe to push.
  /does not support the Push API in incognito mode/,
  // Following a private call's link meets the door: the token is refused with 403 (knock_required),
  // and asking again within a minute of a denial is refused with 429. The page handles both.
  /status of 403 .*\/api\/calls\/[^/]+\/token/,
  /status of 429 .*\/api\/calls\/[^/]+\/knock/,
  // A link to a call that has ended is refused with 409 and the page says the call has ended.
  /status of 409 .*\/api\/calls\/[^/]+\/(token|knock)/,
  // A link into another organization's call is a 404, as if the call did not exist.
  /status of 404 .*\/api\/calls\/[^/]+\/token/,
  // The page reads the call before deciding whether to join, and gets the same 404.
  /status of 404 .*\/api\/calls\/[^/]+$/,
  // Reloading a standing room asks who is knocking, and a room nobody owns answers 403.
  /status of 403 .*\/api\/calls\/[^/]+\/requests/,
  // The call log of a call you are not part of is refused with 404 and the dialog says so.
  /status of 404 .*\/api\/calls\/[^/]+\/log/,
  // A guest's wrong passcode is refused with 401, and a link that was turned off with 404;
  // the guest page says so.
  /status of 401 .*\/api\/guest\/[^/]+\/join/,
  // A guest who gets ready before the meeting starts is told, with 409, that it has
  // not started yet; the page then takes them in as soon as it does.
  /status of 409 .*\/api\/guest\/[^/]+\/join/,
  /status of 404 .*\/api\/guest\/[^/]+$/,
  // LiveKit's client logs this at error level when a track arrives before the participant it
  // belongs to, as when somebody rejoins under the same identity at once. The track is set up
  // again once the participant is known: meetings.y-guests.spec.ts checks the sound arrives.
  /Tried to add a track for a participant, that's not present/,
  // meetings.y-recording.spec.ts starts a recording with the recorder stopped on purpose (503),
  // and a second start on a call already recorded is refused with 409; the page says why.
  /status of (503|409) .*\/api\/calls\/[^/]+\/record/,
];
// Asking "who am I?" before signing in is answered 401 by design, and the browser logs every 401.
const SIGNED_OUT_PROBES = /status of 401 .*\/api\/auth\/(me|refresh)\b/;
// A sign-in refused, which the browser logs too; expected only as often as Session.expectedRefusals says.
const REFUSED_SIGN_IN = /status of 401 .*\/api\/auth\/login\b/;
// An attachment refused for a virus, or while the scanner does not answer; expected only in the virus spec.
const VIRUS_REFUSED = /status of (422|503) .*\/api\/mail\/boxes\/[^/]+\/uploads(\/drive)?\)$/;
// A chat or Drive file refused for a virus as it is finished; expected only in the file virus spec.
const FILE_VIRUS_REFUSED = /status of 422 .*\/api\/(files\/record|files\/multipart\/[^/]+\/complete|drive\/uploads\/[^/]+\/complete)\)$/;

/**
 * With mailboxes on (mail stage 9) a person signs in with their work address,
 * and signing in with their personal email is refused with the address to
 * use. Specs that turn mailboxes on call this in their describe block, so
 * that the sign-in helpers follow that refusal, as a person would; every
 * other spec keeps failing on it, so it can never hide a sign-in that broke.
 */
let followWork = false;
export function followWorkAddresses() {
  test.beforeAll(() => {
    followWork = true;
    setFollowWorkAddresses(true);
  });
  test.afterAll(() => {
    followWork = false;
    setFollowWorkAddresses(false);
  });
}

/**
 * Signs in through the real login form, in a fresh browser context, so two
 * people can be on screen at once.
 */
export async function openSession(browser: Browser, who: PersonKey | Person, options: SessionOptions = {}): Promise<Session> {
  const context = await browser.newContext({
    baseURL: BASE_URL,
    viewport: { width: options.width ?? (options.phone ? 390 : 1280), height: options.height ?? (options.phone ? 844 : 800) },
    colorScheme: options.theme ?? 'light',
    ...(options.phone ? { isMobile: true, hasTouch: true, userAgent: PHONE_AGENTS[options.phone] } : {}),
  });
  const theme = options.theme ?? 'light';
  await context.addInitScript((t) => {
    try {
      localStorage.setItem('theme', t);
    } catch {
      /* private mode */
    }
  }, theme);
  const problems: string[] = [];
  const watch = (page: Page) => {
    page.on('console', (m) => {
      if (m.type() === 'error' && !EXPECTED_NOISE.some((re) => re.test(`${m.text()} ${m.location().url}`)) && !SIGNED_OUT_PROBES.test(`${m.text()} ${m.location().url}`)) {
        problems.push(`[console] ${m.text()} (${m.location().url})`);
      }
    });
    page.on('pageerror', (e) => problems.push(`[pageerror] ${e.message}`));
    // A page in a call asks before it goes (beforeunload), and Playwright answers every
    // dialog nobody listens for with Cancel, which for that one means staying: a test
    // following a link or reloading mid-call would then never get there. Leave, as a
    // person who meant to would; any other dialog is still cancelled, as before.
    page.on('dialog', (d) => void (d.type() === 'beforeunload' ? d.accept() : d.dismiss()).catch(() => undefined));
  };
  context.on('page', watch);
  if (!options.tour || !options.whatsNew) await hideIntroductions(context, { tour: !options.tour, whatsNew: !options.whatsNew });
  const page = await context.newPage();
  // E2E_CPU_THROTTLE=6 slows each page's CPU that many times, to see locally the
  // races a slow CI machine runs into (a reload while a call is still connecting).
  if (process.env.E2E_CPU_THROTTLE) {
    const cdp = await context.newCDPSession(page);
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: Number(process.env.E2E_CPU_THROTTLE) });
  }

  const session: Session = { who: typeof who === 'string' ? who : who.name, context, page, problems, expectedRefusals: 0 };
  if (!options.signedOut) await signIn(page, who, () => session.expectedRefusals++);
  return session;
}

/**
 * Tells a browser that its person has seen the welcome tour, or What's new,
 * already, so neither covers what a test is about. Said in the answers that
 * carry the person rather than stored, so a test that wants either for the same
 * person can still have it.
 */
export async function hideIntroductions(context: BrowserContext, hide: { tour: boolean; whatsNew: boolean }) {
  await context.route(/\/api\/auth\/(me|login)$/, async (route) => {
    const response = await route.fetch();
    let body = await response.text();
    try {
      const json = JSON.parse(body);
      if (json?.user) {
        if (hide.tour && json.user.tourCompletedAt == null) json.user.tourCompletedAt = '2000-01-01T00:00:00Z';
        if (hide.whatsNew) json.user.whatsNewSeen = '9999-12-31';
        body = JSON.stringify(json);
      }
    } catch {
      // Not JSON; passed on as it is.
    }
    await route.fulfill({ response, body });
  });
}

/** The real login form: type an email and a password, press the button. */
export async function signIn(page: Page, who: PersonKey | { email: string; password: string }, onRefusal?: () => void) {
  const person = typeof who === 'string' ? PEOPLE[who] : who;
  await page.goto('/login');
  await page.getByLabel('Email').fill(person.email);
  await page.getByLabel('Password').fill(person.password);
  await page.getByRole('button', { name: /^sign in$/i }).click();
  // Signed in, refused with the work address to use (mail stage 9), or refused.
  const useWork = page.getByRole('button', { name: /^Use \S+@\S+$/ });
  const refused = page.getByRole('alert');
  await expect
    .poll(
      async () =>
        !new URL(page.url()).pathname.startsWith('/login') || (await useWork.isVisible()) || (await refused.isVisible()),
      { message: `sign-in as ${person.email} answers`, timeout: 30_000 }
    )
    .toBe(true);
  if (new URL(page.url()).pathname.startsWith('/login')) {
    if (followWork && (await useWork.isVisible())) {
      onRefusal?.();
      await useWork.click();
      await page.getByRole('button', { name: /^sign in$/i }).click();
    } else if (await refused.isVisible()) {
      throw new Error(`sign-in as ${person.email} was refused: ${(await refused.innerText()).trim()}`);
    }
  }
  // Signing in loads the whole app, which on a test machine busy with other runs
  // took more than the usual ten seconds.
  await expect(page).toHaveURL(/\/chat/, { timeout: 30_000 });
}

/**
 * Ends a session the way closing a browser tab does. A real tab runs its
 * unload handlers, and the call library says it is leaving there, so the media
 * server lets the person go at once. Closing the context outright skipped
 * that: somebody whose test had ended stayed connected to its call for the
 * seconds the media server takes to notice, and so was still in a call, and
 * busy, when the next test rang them.
 */
async function closeLikeATab(session: Session) {
  // Even so, a closing tab's "leaving" sometimes never reached the media server,
  // which then held the person for its timeout of about twenty seconds, and the
  // next test that rang them found them busy. Whoever is still in a call hangs up
  // first, as a person would.
  await Promise.all(
    session.context.pages().map(async (page) => {
      const leave = page.getByRole('button', { name: 'Leave the call' }).first();
      if (!(await leave.isVisible().catch(() => false))) return;
      await leave.click({ timeout: 5_000 }).catch(() => undefined);
      await leave.waitFor({ state: 'detached', timeout: 5_000 }).catch(() => undefined);
    })
  );
  await Promise.all(
    session.context.pages().map((page) => page.close({ runBeforeUnload: true }).catch(() => undefined))
  );
  // Long enough for "leaving" to go out on the socket before the browser goes.
  await new Promise((resolve) => setTimeout(resolve, 300));
  await session.context.close();
}

export const test = base.extend<{
  as: (who: PersonKey | Person, options?: SessionOptions) => Promise<Session>;
}>({
  as: async ({ browser }, use, testInfo) => {
    const sessions: Session[] = [];
    await use(async (who, options) => {
      const session = await openSession(browser, who, options);
      sessions.push(session);
      return session;
    });
    // The virus scanning spec uploads files carrying a virus on purpose: the
    // composer's upload is refused with 422 (or 503 with the scanner down),
    // which the browser logs, and the chip says why (stage 11).
    const virusSpec = testInfo.file.endsWith('meetings.y-virus-scan.spec.ts');
    // And meetings.y-virus-files.spec.ts drops one into a chat and into Drive:
    // finishing it is refused with 422, and the file's row says why.
    const fileVirusSpec = testInfo.file.endsWith('meetings.y-virus-files.spec.ts');
    const all = sessions.flatMap((s) => {
      // Each refusal followed on purpose logged one 401 for the login.
      let refusals = s.expectedRefusals;
      return s.problems
        .filter((p) => !(REFUSED_SIGN_IN.test(p) && refusals-- > 0))
        .filter((p) => !(virusSpec && VIRUS_REFUSED.test(p)))
        .filter((p) => !(fileVirusSpec && FILE_VIRUS_REFUSED.test(p)))
        .map((p) => `${s.who}: ${p}`);
    });
    await Promise.all(sessions.map(closeLikeATab));
    // A page that logs errors to the console is broken in a way no assertion
    // above necessarily noticed.
    expect(all, 'console errors and uncaught exceptions').toEqual([]);
  },
});

export { expect };

const REPORT_TABS = ['overview', 'person', 'scrum', 'history', 'contribution'];
const OLD_SCOPES: Record<string, string> = { all: 'all', team: 'team', mine: 'mine' };

/**
 * Opens the task board, or a report, and waits until it is drawn. Takes the
 * addresses from before the reports had their own page: ?tab=scrum opens
 * /tasks/reports?tab=scrum, and ?tab=board (which showed every task) the board
 * on Everything, or on the view its old scope names.
 */
export async function openTasks(page: Page, query = '') {
  const params = new URLSearchParams(query);
  const tab = params.get('tab');
  if (tab && REPORT_TABS.includes(tab)) {
    await page.goto(`/tasks/reports?${params}`);
    // Drawn once the server has said which reports this person gets.
    await expect(page.getByTestId('reports-header')).toHaveAttribute('aria-busy', 'false');
    await expect(page.getByTestId('view-loading')).toHaveCount(0);
    return;
  }
  if (tab === 'board') {
    params.delete('tab');
    const scope = params.get('scope');
    params.delete('scope');
    if (!params.has('view')) params.set('view', OLD_SCOPES[scope ?? 'all'] ?? 'all');
  }
  const rest = params.toString();
  await page.goto(`/tasks${rest ? `?${rest}` : ''}`);
  await expect(page.getByRole('tablist', { name: 'Views' })).toBeVisible();
}

/** The report tabs, Overview to Contribution. */
export function tabNames(page: Page) {
  return page.getByRole('tablist', { name: 'Reports' }).getByRole('tab');
}

/** The five tiles at the top of a report, by what they count. Named in the board's words. */
export async function tileCounts(page: Page): Promise<Record<string, number>> {
  const out: Record<string, number> = {};
  const tiles: [string, string][] = [
    ['pending', 'To Do'],
    ['ongoing', 'In Progress'],
    ['blocked', 'Blocked'],
    ['overdue', 'Overdue'],
    ['completed', 'Done'],
  ];
  for (const [key, label] of tiles) {
    const value = page.locator('dl > div', { has: page.getByText(label, { exact: true }) }).first().locator('dd');
    out[key] = Number(await value.innerText());
  }
  return out;
}

/** The YYYY-MM-DD of a date as the browser's local calendar sees it. */
export function localDay(offsetDays = 0): string {
  const d = new Date();
  d.setDate(d.getDate() + offsetDays);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** New task dialog, filled in the way a person would. */
export async function createTaskInUi(
  page: Page,
  task: { title: string; assignee?: string; dueDay?: string }
) {
  await page.getByRole('button', { name: /^new task$/i }).first().click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Title').fill(task.title);
  if (task.assignee) {
    await dialog.getByLabel('Assignee').click();
    await page.getByRole('option', { name: task.assignee }).click();
  }
  if (task.dueDay) await dialog.getByLabel('Due date').fill(task.dueDay);
  await dialog.getByRole('button', { name: 'Create task' }).click();
  await expect(dialog).toBeHidden();
}

/**
 * Waits for whatever is sliding or fading in to arrive, so a position is
 * measured where the thing stops rather than part way. Endless animations
 * (a spinner) are left running.
 */
export async function settled(page: Page) {
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
        .map((a) => a.finished.catch(() => undefined))
    )
  );
}
