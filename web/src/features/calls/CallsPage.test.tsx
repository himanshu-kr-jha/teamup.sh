// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The Past calls tab of Meetings (ticket 08): a list of calls, a call on now
// as a banner with Join, and the chosen call beside the list on a laptop with
// its recording, chat and log (in a dialog on a phone). The chosen call is in
// the address (?call=), and the bell's old ?log= link still opens one.

const state = vi.hoisted(() => ({
  calls: [] as Record<string, unknown>[],
  fail: false,
  wide: true,
  readsNotes: true,
  // A call read on its own, as a link to one outside the list asks for it.
  one: null as Record<string, unknown> | null,
}));

vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'me', name: 'Me' } }) }));
vi.mock('@/shared/permissions', () => ({ readsNotes: () => state.readsNotes }));
vi.mock('@/features/websocket/WSProvider', () => ({ useWebSocket: () => ({ on: () => () => {} }) }));
vi.mock('@/shared/hooks/useMediaQuery', () => ({ useMediaQuery: () => state.wide }));
vi.mock('./standing/StandingMeetings', () => ({ StandingMeetings: () => null }));
vi.mock('@/features/meetings/CallNow', () => ({ CallNow: () => null }));
vi.mock('@/features/meetings/ScheduleButton', () => ({ ScheduleButton: () => null }));
vi.mock('@/shared/components/UserAvatar', () => ({ PersonAvatar: ({ name }: { name: string }) => <span>{name}</span> }));
vi.mock('./CallLogDialog', () => ({
  CallLogBody: ({ callId }: { callId: string }) => <div data-testid="log-body">log of {callId}</div>,
  CallLogDialog: () => null,
}));
vi.mock('@/shared/api/client', () => ({
  callsApi: {
    list: () => (state.fail ? Promise.reject(new Error('')) : Promise.resolve({ data: state.calls })),
    get: (id: string) => (state.one?.id === id ? Promise.resolve({ data: state.one }) : Promise.reject(new Error('not found'))),
  },
  channelsApi: { list: () => Promise.resolve({ data: [] }) },
}));

import { CallsPage } from './CallsPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let router: ReturnType<typeof createMemoryRouter>;

const ended = (id: string, title: string, extra: Record<string, unknown> = {}) => ({
  id,
  roomName: id,
  title,
  callType: 'video',
  status: 'ended',
  createdBy: 'pat',
  createdByName: 'Pat',
  startedAt: '2026-12-31T05:30:00Z',
  endedAt: '2026-12-31T06:12:00Z',
  durationSeconds: 2520,
  createdAt: '2026-12-31T05:30:00Z',
  participants: [{ userId: 'pat', userName: 'Pat', role: 'host' }],
  ...extra,
});

async function render(path = '/meetings/calls') {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  router = createMemoryRouter([{ path: '/meetings/calls', element: <CallsPage /> }, { path: '/calls/:id', element: <p>in the call</p> }], {
    initialEntries: [path],
  });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
  );
  await act(async () => new Promise((r) => setTimeout(r, 0)));
}

const rows = () => Array.from(host!.querySelectorAll<HTMLElement>('[data-testid="call-row"]'));
const button = (name: string, within: ParentNode = host!) =>
  Array.from(within.querySelectorAll<HTMLButtonElement>('button')).find(
    (b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name
  );
const detail = () => host!.querySelector<HTMLElement>('[data-testid="call-detail"]');

beforeEach(() => {
  state.calls = [];
  state.fail = false;
  state.wide = true;
  state.readsNotes = true;
  state.one = null;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  document.body.innerHTML = '';
});

describe('the list of calls', () => {
  it('has a row for each call, with its status in words', async () => {
    state.calls = [ended('c1', 'Release check'), ended('c2', 'Design review', { recorded: true })];
    await render();
    expect(rows().map((r) => r.querySelector('[data-testid="call-name"]')!.textContent)).toEqual(['Release check', 'Design review']);
    expect(rows()[0].querySelector('[data-testid="call-status"]')!.textContent).toBe('ended');
    expect(rows()[1].textContent).toContain('Recording');
    // As on the board: the name, when it ran, and no organizer line or status pill to the eye.
    expect(rows()[0].textContent).not.toContain('Started by');
    expect(rows()[0].querySelector('[data-testid="call-status"]')!.closest('.sr-only')).not.toBeNull();
    expect(rows()[0].textContent).toMatch(/\d:\d\d – \d{1,2}:\d\d [AP]M/);
  });

  it('draws nothing where there are no standing meetings', async () => {
    state.calls = [ended('c1', 'Release check')];
    await render();
    const strip = host!.querySelector('section[aria-label="Calls"] .overflow-y-auto > div');
    expect(strip?.className).toContain('empty:hidden');
    expect(strip?.childElementCount).toBe(0);
  });

  it('says a call nobody answered is missed, in red on its time line', async () => {
    state.calls = [ended('c4', 'Call with Mia', { createdBy: 'mia', createdByName: 'Mia', missedReason: 'no_answer', startedAt: undefined, endedAt: undefined })];
    await render();
    const line = Array.from(rows()[0].querySelectorAll('span')).find((el) => / · missed$/.test(el.textContent ?? '') && el.children.length === 0)!;
    expect(line.className).toContain('text-destructive');
  });

  it('puts a call that is on now at the top, with Join', async () => {
    state.calls = [ended('c1', 'Release check'), ended('c3', 'Platform sync', { status: 'active', endedAt: undefined })];
    await render();
    const live = host!.querySelector<HTMLElement>('[data-testid="call-row"][data-live]')!;
    expect(live.querySelector('[data-testid="call-status"]')!.textContent).toBe('active');
    expect(rows().filter((r) => !r.dataset.live)).toHaveLength(1);
    expect(live.textContent).toContain('Platform sync');
    expect(live.textContent).toContain('is on now');
    // As on the board: who is in it and how long it has been going.
    expect(live.textContent).toMatch(/Pat · \d+ min/);
    await act(async () => button('Join', live)!.click());
    expect(router.state.location.pathname).toBe('/calls/c3');
  });

  it('lists meetings to come under Coming up, soonest first, and the rest under Today and earlier, as on the board', async () => {
    const soon = new Date(Date.now() + 2 * 3_600_000).toISOString();
    const later = new Date(Date.now() + 26 * 3_600_000).toISOString();
    const plan = (id: string, title: string, start: string) =>
      ended(id, title, { status: 'scheduled', startedAt: undefined, endedAt: undefined, scheduledStart: start, scheduledEnd: new Date(new Date(start).getTime() + 1_800_000).toISOString() });
    state.calls = [plan('c5', 'Design review', later), plan('c6', 'Daily scrum', soon), ended('c1', 'Release check')];
    await render();
    const headings = Array.from(host!.querySelectorAll('section[aria-label="Calls"] h2')).map((h) => h.textContent);
    expect(headings).toEqual(['Coming up', 'Today and earlier']);
    const lists = Array.from(host!.querySelectorAll<HTMLElement>('section[aria-label="Calls"] h2 + ul'));
    const names = (list: HTMLElement) => Array.from(list.querySelectorAll('[data-testid="call-name"]')).map((n) => n.textContent);
    expect(names(lists[0])).toEqual(['Daily scrum', 'Design review']);
    expect(names(lists[1])).toEqual(['Release check']);
  });

  it('says nothing has happened yet when there are no calls', async () => {
    await render();
    expect(host!.textContent).toContain('No calls yet');
  });

  it('says what went wrong and offers to try again', async () => {
    state.fail = true;
    await render();
    const alert = host!.querySelector('[role="alert"]')!;
    expect(alert.textContent).toContain('Could not load your calls');
    expect(button('Try again', alert)).toBeDefined();
  });
});

describe('the chosen call', () => {
  it('asks you to pick one until you do', async () => {
    state.calls = [ended('c1', 'Release check')];
    await render();
    expect(detail()).toBeNull();
    expect(host!.textContent).toContain('Choose a call');
  });

  it('opens beside the list with its log, and goes in the address', async () => {
    state.calls = [ended('c1', 'Release check'), ended('c2', 'Design review')];
    await render();
    await act(async () => rows()[1].querySelector<HTMLElement>('[data-testid="call-name"]')!.closest('button')!.click());
    expect(router.state.location.search).toBe('?call=c2');
    expect(detail()!.querySelector('h2')!.textContent).toBe('Design review');
    expect(detail()!.querySelector('[data-testid="log-body"]')!.textContent).toBe('log of c2');
    expect(rows()[1].querySelector('button')!.getAttribute('aria-current')).toBe('true');
    // Who started it is said here, beside the call, not on every row.
    expect(detail()!.querySelector('[data-testid="call-starter"]')!.textContent).toBe('Started by Pat');
  });

  it('opens from the bell’s old ?log= link', async () => {
    state.calls = [ended('c1', 'Release check')];
    await render('/meetings/calls?log=c1');
    expect(detail()!.querySelector('h2')!.textContent).toBe('Release check');
  });

  it('opens a call the list does not hold, such as an older one the bell links to', async () => {
    state.calls = [ended('c1', 'Release check')];
    state.one = ended('c9', 'Quarter review', { recorded: true });
    await render('/meetings/calls?log=c9');
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(detail()!.querySelector('h2')!.textContent).toBe('Quarter review');
    expect(detail()!.querySelector('[data-testid="log-body"]')!.textContent).toBe('log of c9');
  });

  it('says so when the linked call cannot be found', async () => {
    state.calls = [ended('c1', 'Release check')];
    await render('/meetings/calls?call=gone');
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(detail()).toBeNull();
    expect(host!.textContent).toContain('This call could not be opened');
  });

  it('links to the meeting’s notes for whoever is given them', async () => {
    state.calls = [ended('c1', 'Release check')];
    await render('/meetings/calls?call=c1');
    const notes = Array.from(detail()!.querySelectorAll('a')).find((a) => a.textContent!.includes('Meeting notes'))!;
    expect(notes.getAttribute('href')).toBe('/calls/c1/minutes');
    act(() => root?.unmount());
    host?.remove();
    state.readsNotes = false;
    await render('/meetings/calls?call=c1');
    expect(Array.from(detail()!.querySelectorAll('a')).some((a) => a.textContent!.includes('Meeting notes'))).toBe(false);
  });

  it('shows no log to somebody who may not read it', async () => {
    state.calls = [ended('c1', 'Release check', { canReadLog: false })];
    await render('/meetings/calls?call=c1');
    expect(detail()!.querySelector('[data-testid="log-body"]')).toBeNull();
  });
});
