// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Round one (ticket 08): one Meetings page with Calendar, Past calls and Notes
// tabs, the tab in the address. The old pages' addresses lead into the right
// tab and keep what they asked for (?date=, ?log=).

const state = vi.hoisted(() => ({ readsNotes: true }));

vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'me' } }) }));
vi.mock('@/shared/permissions', () => ({ readsNotes: () => state.readsNotes }));
vi.mock('@/features/calendar/CalendarPage', async () => {
  const { MeetingsActions } = await import('./MeetingsPage');
  return {
    CalendarPage: () => (
      <div data-testid="tab-body">
        calendar
        <MeetingsActions>
          <button type="button">Create meeting</button>
        </MeetingsActions>
      </div>
    ),
  };
});
vi.mock('@/features/calls/CallsPage', () => ({ CallsPage: () => <div data-testid="tab-body">past calls</div> }));
vi.mock('@/features/calls/standing/StandingMeetings', () => ({ StandupsPage: () => <div data-testid="tab-body">stand-ups</div> }));
vi.mock('@/features/calls/MeetingNotesPage', () => ({ MeetingNotesPage: () => <div data-testid="tab-body">notes</div> }));

import { meetingsRoutes } from './routes';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let router: ReturnType<typeof createMemoryRouter>;

async function render(path: string) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  router = createMemoryRouter(meetingsRoutes, { initialEntries: [path] });
  await act(async () => root!.render(<RouterProvider router={router} />));
}

const tabs = () => Array.from(host!.querySelectorAll<HTMLAnchorElement>('nav[aria-label="Meetings views"] a'));
const tab = (name: string) => tabs().find((a) => a.textContent!.trim() === name)!;
const body = () => host!.querySelector('[data-testid="tab-body"]')?.textContent;
const where = () => `${router.state.location.pathname}${router.state.location.search}`;

beforeEach(() => {
  state.readsNotes = true;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('the Meetings page', () => {
  it('is headed Meetings, with Calendar, Stand-ups, Past calls and Notes in that order', async () => {
    await render('/meetings');
    expect(host!.querySelector('h1')!.textContent).toBe('Meetings');
    expect(tabs().map((a) => a.textContent!.trim())).toEqual(['Calendar', 'Stand-ups', 'Past calls', 'Notes']);
    expect(tabs().map((a) => a.getAttribute('href'))).toEqual(['/meetings', '/meetings/standups', '/meetings/calls', '/meetings/notes']);
  });

  it('shows the stand-ups at /meetings/standups', async () => {
    await render('/meetings/standups');
    expect(body()).toBe('stand-ups');
    expect(tab('Stand-ups').getAttribute('aria-current')).toBe('page');
    expect(tab('Calendar').getAttribute('aria-current')).toBeNull();
  });

  it('opens on the calendar, marked as the current tab', async () => {
    await render('/meetings');
    expect(body()).toContain('calendar');
    expect(tab('Calendar').getAttribute('aria-current')).toBe('page');
    expect(tab('Past calls').getAttribute('aria-current')).toBeNull();
  });

  it('shows past calls at /meetings/calls and notes at /meetings/notes', async () => {
    await render('/meetings/calls');
    expect(body()).toBe('past calls');
    expect(tab('Past calls').getAttribute('aria-current')).toBe('page');
    act(() => root?.unmount());
    host?.remove();
    await render('/meetings/notes');
    expect(body()).toBe('notes');
    expect(tab('Notes').getAttribute('aria-current')).toBe('page');
  });

  it('moves between tabs by their links', async () => {
    await render('/meetings');
    await act(async () => tab('Past calls').click());
    expect(where()).toBe('/meetings/calls');
    expect(body()).toBe('past calls');
  });

  it('has no Notes tab for somebody not given meeting notes', async () => {
    state.readsNotes = false;
    await render('/meetings');
    expect(tabs().map((a) => a.textContent!.trim())).toEqual(['Calendar', 'Stand-ups', 'Past calls']);
  });

  it('puts what a tab offers in the page header', async () => {
    await render('/meetings');
    const header = host!.querySelector('[data-testid="meetings-actions"]')!;
    expect(header.textContent).toContain('Create meeting');
  });
});

describe('the old addresses', () => {
  it('lead the calendar, with its day and view, into the Calendar tab', async () => {
    await render('/calendar?date=2026-11-09&view=day');
    expect(where()).toBe('/meetings?date=2026-11-09&view=day');
    expect(body()).toContain('calendar');
  });

  it('lead the calls list, with the log it asked for, into Past calls', async () => {
    await render('/calls?log=c1');
    expect(where()).toBe('/meetings/calls?log=c1');
    expect(body()).toBe('past calls');
  });

  it('lead meeting notes into the Notes tab', async () => {
    await render('/meeting-notes');
    expect(where()).toBe('/meetings/notes');
    expect(body()).toBe('notes');
  });
});
