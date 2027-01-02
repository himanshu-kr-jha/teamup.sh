// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The Stand-ups tab of Meetings (owner, 2 January 2027): the standing meetings
// on a page of their own, with New for whoever may make one, and a stand-up
// that takes no attendance offers no Attendance.

const state = vi.hoisted(() => ({
  meetings: [] as Record<string, unknown>[],
  canCreate: false,
  seesAttendance: true,
}));

vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'me', name: 'Me' } }) }));
vi.mock('@/shared/permissions', () => ({ PERMS: {}, can: () => state.seesAttendance }));
vi.mock('./FieldWork', () => ({ FieldWorkBar: () => <div data-testid="field-work-bar" /> }));
vi.mock('./StandingMeetingDialog', () => ({
  StandingMeetingDialog: ({ open }: { open: boolean }) => (open ? <div data-testid="standing-dialog" /> : null),
}));
vi.mock('@/shared/api/client', () => ({
  standingApi: {
    listWithRights: () => Promise.resolve({ meetings: state.meetings, canCreate: state.canCreate }),
    archive: () => Promise.resolve({}),
  },
}));

import { StandupsPage } from './StandingMeetings';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

const meeting = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  name,
  timeOfDay: '09:30',
  timeZone: 'UTC',
  weekdays: [1, 2, 3, 4, 5],
  durationMinutes: 15,
  inAudience: true,
  canManage: true,
  takeAttendance: true,
  audience: { everyone: true, teams: [], people: [] },
  ...extra,
});

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: '/meetings/standups', element: <StandupsPage /> }], {
    initialEntries: ['/meetings/standups'],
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

const text = () => host!.textContent ?? '';
const cards = () => Array.from(host!.querySelectorAll<HTMLElement>('[data-testid="standing-card"]'));
const card = (name: string) => cards().find((c) => c.querySelector('h3')?.textContent === name)!;
const button = (name: string, within: ParentNode = host!) =>
  Array.from(within.querySelectorAll<HTMLButtonElement>('button')).find(
    (b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name
  );

beforeEach(() => {
  state.meetings = [];
  state.canCreate = false;
  state.seesAttendance = true;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('the Stand-ups tab', () => {
  it('is headed Stand-ups and lists every standing meeting with its buttons', async () => {
    state.canCreate = true;
    state.meetings = [meeting('s1', 'Morning scrum'), meeting('s2', 'Design sync')];
    await render();
    expect(host!.querySelector('h2')!.textContent).toBe('Stand-ups');
    expect(cards().map((c) => c.querySelector('h3')!.textContent)).toEqual(['Morning scrum', 'Design sync']);
    const scrum = card('Morning scrum');
    expect(button('Edit Morning scrum', scrum)).toBeTruthy();
    expect(button('Archive Morning scrum', scrum)).toBeTruthy();
    expect(button('Join Morning scrum', scrum)).toBeTruthy();
    expect(scrum.querySelector('a[aria-label="Attendance for Morning scrum"]')!.getAttribute('href')).toBe('/calls/standing/s1/attendance');
    expect(host!.querySelector('[data-testid="field-work-bar"]')).toBeTruthy();
  });

  it('offers New to whoever may make one, and it opens the dialog', async () => {
    state.canCreate = true;
    state.meetings = [meeting('s1', 'Morning scrum')];
    await render();
    await act(async () => button('New stand-up')!.click());
    expect(host!.querySelector('[data-testid="standing-dialog"]')).toBeTruthy();
  });

  it('has no New for somebody who may not make one', async () => {
    state.meetings = [meeting('s1', 'Morning scrum', { canManage: false })];
    await render();
    expect(button('New stand-up')).toBeUndefined();
    expect(button('Edit Morning scrum')).toBeUndefined();
  });

  it('with none yet, says what a stand-up is and offers to make one', async () => {
    state.canCreate = true;
    await render();
    expect(text()).toContain('No stand-ups yet');
    expect(text()).toContain('one room');
    expect(button('New stand-up')).toBeTruthy();
  });

  it('with none and no right to make one, says an admin sets them up', async () => {
    await render();
    expect(text()).toContain('No stand-ups yet');
    expect(text()).toContain('An admin or your team');
    expect(button('New stand-up')).toBeUndefined();
  });

  it('shows no Attendance and no attendance badges for a stand-up that takes none', async () => {
    state.meetings = [
      meeting('s1', 'Morning scrum', { cameraRequired: true }),
      meeting('s2', 'Coffee', { takeAttendance: false, cameraRequired: true }),
    ];
    await render();
    const scrum = card('Morning scrum');
    const coffee = card('Coffee');
    expect(scrum.querySelector('[data-testid="attendance-badge"]')).toBeTruthy();
    expect(scrum.textContent).toContain('Camera on');
    expect(coffee.querySelector('a[aria-label="Attendance for Coffee"]')).toBeNull();
    expect(coffee.querySelector('[data-testid="attendance-badge"]')).toBeNull();
    expect(coffee.textContent).not.toContain('Camera on');
    expect(button('Join Coffee', coffee)).toBeTruthy();
  });

  it('has no Field work bar when none of your stand-ups takes attendance', async () => {
    state.meetings = [meeting('s2', 'Coffee', { takeAttendance: false })];
    await render();
    expect(host!.querySelector('[data-testid="field-work-bar"]')).toBeNull();
  });
});
