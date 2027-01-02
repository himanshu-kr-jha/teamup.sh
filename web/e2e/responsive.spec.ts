import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import { readState, type PersonKey } from './support/people';
import { expect, test, type Session } from './support/fixtures';
import { accountEntry, openAccount, openActivity, openAvailability } from './support/frame';
import { layoutProblems } from './support/layout';
import { apiAs, at, createCall, createOnCalendar, dayParam, ensureMember, idOf, iso, joinCall, leaveCall, sql } from './support/meetings';

/**
 * Every screen fits every screen size: no page scrolls sideways, nothing runs
 * off the edge, and dialogs and menus fit the window. Seeds long names and
 * titles first, since those are what push a layout apart.
 *
 * By default it walks every screen at a phone's width in light, which is where
 * layouts break, and fails on any problem. E2E_RESPONSIVE=all walks them at
 * every size below in light and dark and writes a screenshot of each to
 * E2E_SHOTS_DIR, for a person to look at. E2E_RESPONSIVE_SIZES=375,1280 picks
 * sizes, and E2E_RESPONSIVE_ONLY=<regex> picks screens by name.
 */
const OUT = path.join(process.env.E2E_SHOTS_DIR ?? path.resolve('e2e-shots'), 'responsive');
const EXHAUSTIVE = process.env.E2E_RESPONSIVE === 'all';
const ALL_VIEWPORTS = [
  { name: '375', width: 375, height: 812, phone: true },
  { name: '390', width: 390, height: 844, phone: true },
  { name: '768', width: 768, height: 1024, phone: false },
  { name: '1280', width: 1280, height: 800, phone: false },
  { name: '1440', width: 1440, height: 900, phone: false },
  { name: '1920', width: 1920, height: 1080, phone: false },
  // The narrowest phone round one's new look is drawn for; only in full runs.
  { name: '360', width: 360, height: 780, phone: true },
];
const SIZES = process.env.E2E_RESPONSIVE_SIZES ? process.env.E2E_RESPONSIVE_SIZES.split(',') : null;
const VIEWPORTS = SIZES ? ALL_VIEWPORTS.filter((v) => SIZES.includes(v.name)) : EXHAUSTIVE ? ALL_VIEWPORTS : ALL_VIEWPORTS.slice(0, 1);
const THEMES = EXHAUSTIVE ? (['light', 'dark'] as const) : (['light'] as const);
const only = process.env.E2E_RESPONSIVE_ONLY ? new RegExp(process.env.E2E_RESPONSIVE_ONLY) : null;

/** Fictional, and as long as real ones get. */
export const LONG = {
  person: { key: 'long', name: 'Maximiliana Bartholomew-Featherstonehaugh Wolfeschlegel', email: 'maximiliana.featherstonehaugh@e2e.test', password: 'E2e-pass-12345!' },
  channel: 'quarterly-planning-and-cross-functional-roadmap-review',
  task: 'Reconcile the quarterly infrastructure invoices with the vendor portal export before the finance review on Thursday',
  project: 'Customer onboarding experience redesign programme',
  meeting: 'Cross-functional roadmap review with platform, sales and finance',
  url: 'https://example.com/a/very/long/path/that/never/breaks/because/it/has/no/spaces/at/all/0123456789abcdefghijklmnopqrstuvwxyz',
};

interface Seeded {
  channelId: string;
  taskId: string;
  meetingId: string;
  guestPath: string | null;
  standingId: string | null;
}
let seeded: Seeded | null = null;

async function seed(): Promise<Seeded> {
  if (seeded) return seeded;
  const longId = await ensureMember(LONG.person);
  const owner = await apiAs('owner');
  try {
    const state = readState();
    const channels: any[] = ((await owner.get('/channels')) as any).channels ?? [];
    let channel = channels.find((c) => c.name === LONG.channel);
    if (!channel) {
      channel = await owner.post('/channels', { type: 'public', name: LONG.channel, description: 'Where the roadmap is argued over, line by line, before anybody commits to a date in front of customers.' });
      for (const id of [longId, state.ids.alice, state.ids.mia]) await owner.post(`/channels/${channel.id}/members`, { userId: id });
      const long = await apiAs(LONG.person);
      await long.post(`/channels/${channel.id}/messages`, { content: `The export is here: ${LONG.url}`, tempId: 'resp-1' });
      await long.post(`/channels/${channel.id}/messages`, { content: 'Thisisaverylongwordwithoutanyspacesthatsomebodypastedfromaspreadsheetcellanditmustwrapsomewhere', tempId: 'resp-2' });
      await long.dispose();
      await owner.post(`/channels/${channel.id}/messages`, { content: 'Thanks. I will go through it line by line this afternoon and come back with questions for each vendor.', tempId: 'resp-3' });
    }

    const tasks: any = await owner.get('/tasks');
    const all: any[] = tasks.tasks ?? tasks.data ?? tasks;
    let task = all.find((t) => t.title === LONG.task);
    if (!task) {
      task = await owner.post('/tasks', {
        title: LONG.task,
        assigneeId: state.ids.alice,
        status: 'in_progress',
        priority: 'high',
        dueDate: iso(at(2, 17)),
        description: `Pull the export from ${LONG.url} and match every line.`,
      });
      await owner.post(`/tasks/${task.id}/comments`, { content: `Started; the portal export is at ${LONG.url}` });
    }

    const projects: any = await owner.get('/projects');
    if (!(projects.projects ?? []).some((p: any) => p.name === LONG.project)) {
      await owner.post('/projects', { name: LONG.project, key: 'ONBOARD', description: 'Everything a new customer sees in their first thirty days, from the welcome email to the first invoice.' });
    }

    const day = at(0, 0);
    const items = (await owner.get(`/calendar?from=${iso(day)}&to=${iso(at(1, 0))}`)).items as any[];
    const meeting = items.find((i) => i.title === LONG.meeting);
    let meetingId: string;
    if (!meeting) {
      const made = await owner.post('/meetings', { title: LONG.meeting, startsAt: iso(at(0, 15)), endsAt: iso(at(0, 16)), inviteeIds: [state.ids.alice, longId] });
      meetingId = made.meeting.id;
    } else {
      meetingId = meeting.callId ?? meeting.id;
    }
    let guestPath: string | null = null;
    try {
      const link = await owner.put(`/calls/${meetingId}/guest-link`, { enabled: true, passcode: '' });
      guestPath = link?.directPath ?? link?.path ?? null;
    } catch {
      guestPath = null;
    }

    const standing = ((await owner.get('/standing-meetings')).standingMeetings as any[])[0];
    let standingId = standing?.id ?? null;
    if (!standingId) {
      const made = await owner.post('/standing-meetings', { name: 'Daily scrum', timeOfDay: '09:30', timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone, weekdays: [1, 2, 3, 4, 5, 6, 7] });
      standingId = made.id ?? made.standingMeeting?.id ?? null;
    }

    const leave: any = await owner.get(`/leave?from=${dayParam(at(-30, 0))}&to=${dayParam(at(60, 0))}`);
    if (!(leave.leave ?? []).some((l: any) => l.userId === longId)) {
      await owner.post('/leave', { userId: longId, startsOn: dayParam(at(3, 0)), endsOn: dayParam(at(7, 0)), part: 'full', note: 'Family wedding in another country, back the following Monday' });
    }
    seedActivity(state.ids.owner);
    seeded = { channelId: channel.id, taskId: task.id, meetingId, guestPath, standingId };
    return seeded;
  } finally {
    await owner.dispose();
  }
}

const q = (text: string) => `'${text.replace(/'/g, "''")}'`;

/**
 * Activity for the owner: one of each kind, with long names and words, some
 * read, over two days, and more than the page lists, so its limit shows.
 * Written straight to the table: each kind comes from a different part of the
 * app, and setting up every one through it would take minutes.
 */
function seedActivity(ownerId: string) {
  const marker = `${LONG.person.name} asked for leave`;
  if (sql(`SELECT count(*) FROM notifications WHERE user_id = ${q(ownerId)} AND title = ${q(marker)}`) !== '0') return;
  const rows: [string, string, string, Record<string, string>, boolean, string][] = [
    ['chat.mention', `You were mentioned in ${LONG.channel}`, 'Thisisaverylongwordwithoutanyspacesthatsomebodypastedfromaspreadsheetcellanditmustwrapsomewhere, can you look?', {}, false, '5 minutes'],
    ['task.assigned', `${LONG.task}`, 'Assigned to you by Olivia Owner, due Thursday', {}, false, '20 minutes'],
    ['leave.asked', marker, 'Family wedding in another country, back the following Monday', {}, false, '1 hour'],
    ['feed.alert', `#${LONG.channel}: billing-api: Deploy failed 1.4.3`, 'web tests, part 3 of 8', {}, true, '2 hours'],
    ['code.review_requested', 'Review requested on teamup#1234: Reconnect loops on 2G networks', 'Pat asked you to review', { url: 'https://github.com/example/teamup/pull/1234' }, true, '3 hours'],
    ['meeting.moved', `${LONG.meeting} moved`, 'Now tomorrow at 15:00', {}, true, '26 hours'],
    ['drive.shared', 'Ann shared Plans with you', 'You can view and change it.', {}, true, '27 hours'],
  ];
  const values = rows.map(
    ([type, title, body, data, read, ago]) =>
      `(${q(type)}, ${q(title)}, ${q(body)}, ${q(JSON.stringify(data))}::jsonb, ${read ? `now() - interval ${q(ago)}` : 'NULL'}, now() - interval ${q(ago)})`
  );
  sql(`INSERT INTO notifications (org_id, user_id, type, title, body, data, read_at, created_at)
       SELECT u.org_id, u.id, v.type, v.title, v.body, v.data, v.read_at, v.created_at
       FROM users u, (VALUES ${values.join(', ')}) AS v(type, title, body, data, read_at, created_at)
       WHERE u.id = ${q(ownerId)}`);
  sql(`INSERT INTO notifications (org_id, user_id, type, title, body, data, read_at, created_at)
       SELECT u.org_id, u.id, 'task.comment', 'Pat commented on PHO-' || n, 'Looks good to me.', '{}'::jsonb, now() - interval '3 days', now() - interval '3 days' - n * interval '1 minute'
       FROM users u, generate_series(1, 110) AS n WHERE u.id = ${q(ownerId)}`);
}

interface Screen {
  name: string;
  who: PersonKey | 'signedOut';
  /** Gets the screen up; the shot and the checks follow. */
  open: (page: Page, s: Seeded) => Promise<void>;
  /** Puts things back for the next screen of the same person. */
  close?: (page: Page) => Promise<void>;
}

/** Nothing still loading. Not every status: a list you can drag keeps one for screen readers. */
async function idle(page: Page) {
  await expect(page.getByRole('status').and(page.locator(':not([id^="DndLiveRegion"])')).and(page.locator('.animate-spin, :has(> .animate-spin)')))
    .toHaveCount(0, { timeout: 15_000 })
    .catch(() => undefined);
  await expect(page.getByTestId('view-loading')).toHaveCount(0, { timeout: 15_000 }).catch(() => undefined);
  // Spinners and "Loading..." lines that are not a status, in the page itself.
  await expect(page.locator('main .animate-spin:visible')).toHaveCount(0, { timeout: 15_000 }).catch(() => undefined);
  await expect(page.locator('main').getByText(/^Loading\b/)).toHaveCount(0, { timeout: 15_000 }).catch(() => undefined);
}
const heading = (page: Page, name: string | RegExp) => expect(page.getByRole('heading', { name, level: 1 }).first()).toBeVisible();
const go = async (page: Page, url: string) => {
  await page.goto(url);
  await expect(page.locator('#root')).not.toBeEmpty();
};
/** Leaves a screen out, with a note saying why. */
function skip(why: string): never {
  throw new Error(`SKIP ${why}`);
}
const escape = (page: Page) => page.keyboard.press('Escape');
const dialog = (page: Page) => expect(page.getByRole('dialog').first()).toBeVisible();

const SCREENS: Screen[] = [
  // Signed out.
  { name: 'login', who: 'signedOut', open: async (p) => { await go(p, '/login'); await expect(p.getByLabel('Email')).toBeVisible(); } },
  { name: 'forgot-password', who: 'signedOut', open: async (p) => { await go(p, '/forgot-password'); await expect(p.getByRole('button').first()).toBeVisible(); } },
  { name: 'status', who: 'signedOut', open: async (p) => { await go(p, '/status'); await idle(p); } },
  {
    name: 'guest-join',
    who: 'signedOut',
    open: async (p, s) => {
      if (!s.guestPath) skip('no guest link');
      await go(p, s.guestPath!);
      await expect(p.getByRole('heading', { name: LONG.meeting })).toBeVisible();
    },
  },

  { name: 'install-banner', who: 'sam', open: async (p) => { await go(p, '/chat'); await p.waitForTimeout(1000); } },

  // Chat.
  { name: 'chat-list', who: 'owner', open: async (p) => { await go(p, '/chat'); await idle(p); } },
  {
    name: 'chat-conversation',
    who: 'owner',
    open: async (p, s) => {
      await go(p, `/chat/${s.channelId}`);
      await expect(p.getByText('line by line this afternoon')).toBeVisible();
      await idle(p);
    },
  },
  {
    name: 'chat-thread',
    who: 'owner',
    open: async (p, s) => {
      await go(p, `/chat/${s.channelId}`);
      const msg = p.getByText('line by line this afternoon');
      await msg.hover();
      await p.getByRole('button', { name: 'More actions', exact: true }).last().click();
      // A menu on a laptop, a sheet from the bottom on a phone.
      await p
        .getByRole('menuitem', { name: 'Reply in thread' })
        .or(p.getByRole('dialog').getByRole('button', { name: 'Reply in thread' }))
        .click();
      await expect(p.getByRole('heading', { name: 'Thread' })).toBeVisible();
    },
  },
  {
    name: 'chat-channel-settings',
    who: 'owner',
    open: async (p, s) => {
      await go(p, `/chat/${s.channelId}`);
      await p.getByRole('button', { name: 'Channel details' }).click();
      await dialog(p);
    },
    close: escape,
  },
  {
    name: 'chat-new-channel',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      await p.getByRole('button', { name: 'New conversation' }).click();
      await p.getByRole('menuitem', { name: 'New channel' }).click();
      await dialog(p);
    },
    close: escape,
  },
  {
    name: 'chat-new-chat',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      await p.getByRole('button', { name: 'New conversation' }).click();
      await p.getByRole('menuitem', { name: 'New chat' }).click();
      await dialog(p);
    },
    close: escape,
  },

  // The frame's menus: the account menu on a computer, More on a phone.
  {
    name: 'user-menu',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      const where = await openAccount(p);
      await expect(where === 'menu' ? p.getByRole('menu') : p.getByRole('dialog', { name: 'More' })).toBeVisible();
    },
    close: escape,
  },
  // Activity, reached from the frame: the sidebar, a tab or the header's bell.
  {
    name: 'activity',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      await openActivity(p);
      await idle(p);
    },
  },
  {
    name: 'availability',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      await openAvailability(p);
      await p.waitForTimeout(300);
    },
    close: escape,
  },
  {
    name: 'search',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      const opener = p.getByRole('button', { name: 'Search people, groups, messages, files and tasks' });
      if (await opener.isVisible()) await opener.click();
      await p.getByRole('combobox', { name: 'Search people, groups, messages, files and tasks' }).fill('line');
      await p.waitForTimeout(800);
      await idle(p);
    },
    close: escape,
  },
  {
    name: 'shortcuts',
    who: 'owner',
    open: async (p) => {
      await go(p, '/chat');
      // From the account menu on a computer, from More on a tablet or a phone.
      await (await accountEntry(p, /Keyboard shortcuts/)).click();
      await dialog(p);
    },
    close: escape,
  },

  // Calls.
  { name: 'calls', who: 'owner', open: async (p) => { await go(p, '/calls'); await idle(p); } },
  {
    name: 'calls-new',
    who: 'owner',
    open: async (p) => {
      await go(p, '/calls');
      await p.getByRole('button', { name: 'Call now' }).click();
      await dialog(p);
    },
    close: escape,
  },
  {
    name: 'meeting-lobby',
    who: 'alice',
    open: async (p, s) => {
      await go(p, `/calls/${s.meetingId}`);
      await expect(p.getByRole('button', { name: /^Join( now)?$/ })).toBeVisible({ timeout: 30_000 });
      await p.waitForTimeout(500);
    },
    close: async (p) => go(p, '/chat'),
  },
  {
    name: 'standing-join',
    who: 'alice',
    open: async (p, s) => {
      if (!s.standingId) skip('no standing meeting');
      await go(p, `/calls/standing/${s.standingId}/join`);
      await p.waitForTimeout(1500);
    },
    close: async (p) => go(p, '/chat'),
  },
  {
    name: 'standing-attendance',
    who: 'owner',
    open: async (p, s) => {
      if (!s.standingId) skip('no standing meeting');
      await go(p, `/calls/standing/${s.standingId}/attendance`);
      await idle(p);
    },
  },
  { name: 'field-work', who: 'alice', open: async (p) => { await go(p, '/field-work'); await idle(p); } },
  { name: 'meeting-notes', who: 'owner', open: async (p) => { await go(p, '/meeting-notes'); await idle(p); } },
  {
    name: 'in-call',
    who: 'mia',
    open: async (p) => {
      const api = await apiAs('mia');
      const call = await createCall(api, LONG.meeting, [idOf('alice')]);
      await api.dispose();
      await joinCall(p, call.id);
      await p.waitForTimeout(1500);
    },
  },
  {
    name: 'in-call-corner-window',
    who: 'mia',
    open: async (p) => {
      // Still in the call from the screen before: away from it, it shrinks to a corner.
      await p.getByRole('button', { name: 'Minimise the call' }).click();
      await p.waitForTimeout(1500);
    },
    close: async (p) => {
      const leave = p.getByRole('button', { name: 'Leave the call' }).first();
      if (await leave.isVisible().catch(() => false)) await leaveCall(p);
    },
  },

  // Calendar.
  { name: 'calendar-month', who: 'owner', open: async (p) => { await go(p, `/calendar?view=month&date=${dayParam(at(0, 0))}`); await idle(p); } },
  { name: 'calendar-week', who: 'owner', open: async (p) => { await go(p, `/calendar?view=week&date=${dayParam(at(0, 0))}`); await idle(p); } },
  { name: 'calendar-day', who: 'owner', open: async (p) => { await go(p, `/calendar?view=day&date=${dayParam(at(0, 0))}`); await idle(p); } },
  {
    name: 'calendar-event',
    who: 'owner',
    open: async (p) => {
      await go(p, `/calendar?view=day&date=${dayParam(at(0, 0))}`);
      await p.getByRole('main').getByRole('button', { name: new RegExp(`^${LONG.meeting}`) }).first().click();
      await dialog(p);
    },
    close: escape,
  },
  {
    name: 'calendar-schedule',
    who: 'owner',
    open: async (p) => {
      await go(p, `/calendar?date=${dayParam(at(0, 0))}`);
      await createOnCalendar(p, 'Create meeting');
      await dialog(p);
    },
    close: escape,
  },
  {
    name: 'calendar-block',
    who: 'alice',
    open: async (p) => {
      await go(p, `/calendar?date=${dayParam(at(0, 0))}`);
      await createOnCalendar(p, 'Block time');
      await dialog(p);
    },
    close: escape,
  },

  // Tasks.
  ...(['overview', 'person', 'scrum', 'history', 'contribution', 'board'] as const).map<Screen>((tab) => ({
    name: `tasks-${tab}`,
    who: 'owner',
    open: async (p) => {
      await go(p, tab === 'board' ? '/tasks?view=all' : `/tasks/reports?tab=${tab}`);
      await expect(p.getByRole('tablist', { name: tab === 'board' ? 'Views' : 'Reports' })).toBeVisible();
      await idle(p);
    },
  })),
  { name: 'tasks-employee', who: 'alice', open: async (p) => { await go(p, '/tasks'); await expect(p.getByRole('tablist', { name: 'Views' })).toBeVisible(); await idle(p); } },
  { name: 'tasks-employee-board', who: 'alice', open: async (p) => { await go(p, '/tasks?view=all'); await idle(p); } },
  {
    name: 'task-page',
    who: 'alice',
    open: async (p, s) => {
      await go(p, `/tasks/${s.taskId}`);
      await expect(p.getByText(LONG.task).first()).toBeVisible();
      await idle(p);
    },
  },
  {
    name: 'task-new',
    who: 'owner',
    open: async (p) => {
      await go(p, '/tasks');
      await p.getByRole('button', { name: /^new task$/i }).first().click();
      await dialog(p);
    },
    close: escape,
  },
  { name: 'projects', who: 'owner', open: async (p) => { await go(p, '/projects'); await idle(p); } },
  { name: 'leave', who: 'owner', open: async (p) => { await go(p, '/leave'); await idle(p); } },
  { name: 'leave-employee', who: 'alice', open: async (p) => { await go(p, '/leave'); await idle(p); } },

  // Organization.
  ...(
    [
      ['members', 'Members'],
      ['roles', 'Roles'],
      ['teams', 'Teams'],
      ['leave', 'Leave and holidays'],
      ['email', 'Email'],
      ['appearance', 'Appearance and logo'],
      ['notes', 'Meeting notes'],
      ['projects', 'Projects'],
      ['integrations', 'Integrations'],
      ['system', 'System health'],
    ] as const
  ).map<Screen>(([tab, title]) => ({
    name: `organization-${tab}`,
    who: 'owner',
    open: async (p) => {
      await go(p, `/organization?tab=${tab}`);
      await heading(p, title);
      await idle(p);
    },
  })),

  // Everything else.
  { name: 'settings', who: 'alice', open: async (p) => { await go(p, '/settings'); await idle(p); } },
  { name: 'settings-owner', who: 'owner', open: async (p) => { await go(p, '/settings'); await idle(p); } },
  { name: 'whats-new', who: 'alice', open: async (p) => { await go(p, '/whats-new'); await idle(p); } },
  { name: 'not-found', who: 'alice', open: async (p) => { await go(p, '/no/such/page'); await heading(p, 'Page not found'); } },
  { name: 'share', who: 'alice', open: async (p) => { await go(p, '/share'); await idle(p); } },
];

for (const viewport of VIEWPORTS) {
  for (const theme of THEMES) {
    test(`every screen fits ${viewport.name} wide, ${theme}`, async ({ as }, info) => {
      test.setTimeout(EXHAUSTIVE ? 900_000 : 600_000);
      const s = await seed();
      mkdirSync(OUT, { recursive: true });
      const sessions = new Map<string, Session>();
      const sessionFor = async (who: Screen['who']) => {
        if (!sessions.has(who)) {
          const session = await as(who === 'signedOut' ? 'sam' : who, {
            width: viewport.width,
            height: viewport.height,
            theme,
            signedOut: who === 'signedOut',
            ...(viewport.phone ? { phone: 'iphone' as const } : {}),
          });
          // The suggestion to install floats over the foot of every page on a phone;
          // Sam keeps it, for its own shot, and everybody else has said no thanks.
          if (who !== 'sam') {
            await session.context.addInitScript(() => {
              try {
                localStorage.setItem('teamup.install.dismissed', '1');
              } catch {
                /* private mode */
              }
            });
          }
          sessions.set(who, session);
        }
        return sessions.get(who)!;
      };
      const found: string[] = [];
      const notes: string[] = [];
      for (const screen of SCREENS) {
        if (only && !only.test(screen.name)) continue;
        const { page } = await sessionFor(screen.who);
        try {
          await screen.open(page, s);
        } catch (e) {
          const message = (e as Error).message ?? String(e);
          if (message.startsWith('SKIP ')) {
            notes.push(`${screen.name}: left out: ${message.slice(5)}`);
            continue;
          }
          found.push(`${screen.name}: could not open: ${message.split('\n')[0]}`);
          continue;
        }
        await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*\bdark\b)/);
        await page.evaluate(() =>
          Promise.race([
            Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined))),
            new Promise((resolve) => setTimeout(resolve, 1000)),
          ])
        );
        if (EXHAUSTIVE || process.env.E2E_RESPONSIVE_SHOTS) {
          await page.screenshot({ path: path.join(OUT, `${screen.name}__${viewport.name}__${theme}.png`) });
        }
        const layout = await layoutProblems(page, { phone: viewport.phone });
        found.push(...layout.problems.map((p) => `${screen.name}: ${p}`));
        notes.push(...layout.notes.map((p) => `${screen.name}: ${p}`));
        if (screen.close) await screen.close(page).catch(() => undefined);
      }
      writeFileSync(
        path.join(OUT, `layout__${viewport.name}__${theme}.txt`),
        `PROBLEMS\n${found.join('\n') || 'none'}\nNOTES\n${notes.join('\n') || 'none'}\n`
      );
      await info.attach('layout problems', { body: found.join('\n') || 'none', contentType: 'text/plain' });
      expect(found, 'layout problems').toEqual([]);
    });
  }
}
