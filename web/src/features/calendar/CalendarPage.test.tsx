// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The Calendar tab of Meetings (ticket 08): Today, the arrows and the range,
// Day / Week / Month on the right; a left column on a laptop with the Create
// button, whose calendar and the key; on a phone a round + over the day.

const state = vi.hoisted(() => ({
  items: [] as unknown[],
  fail: false,
  groups: [] as unknown[],
}));

vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'me', name: 'Me' } }) }));
vi.mock('@/features/websocket/WSProvider', () => ({ useWebSocket: () => ({ on: () => () => {} }) }));
vi.mock('./GoogleCalendar', () => ({ GoogleCalendarButton: () => null }));
vi.mock('@/features/meetings/CallNow', () => ({ CallNow: () => null }));
vi.mock('@/shared/components/search/directory', () => ({ usePeopleDirectory: () => ({ about: () => undefined }) }));
vi.mock('@/shared/api/client', () => ({
  calendarApi: {
    getWithDays: () => (state.fail ? Promise.reject(new Error('')) : Promise.resolve({ items: state.items, days: [] })),
    people: () => Promise.resolve({ data: state.groups }),
  },
  orgApi: { listUsers: () => Promise.resolve({ data: [] }) },
  tasksApi: { due: () => Promise.resolve({ data: { tasks: [] } }) },
}));

import { CalendarPage } from './CalendarPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let wide = true;

function setWidth(isWide: boolean) {
  wide = isWide;
  window.matchMedia = ((query: string) => ({
    matches: wide,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    onchange: null,
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
}

async function render(path = '/meetings?date=2026-12-31') {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[path]}>
          <CalendarPage />
        </MemoryRouter>
      </QueryClientProvider>
    )
  );
  await act(async () => new Promise((r) => setTimeout(r, 0)));
}

const buttons = (within: ParentNode = document) => Array.from(within.querySelectorAll<HTMLButtonElement>('button'));
const named = (name: string, within: ParentNode = document) =>
  buttons(within).find((b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name);

beforeEach(() => {
  state.items = [];
  state.fail = false;
  state.groups = [];
  setWidth(true);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  document.body.innerHTML = '';
});

describe('the calendar toolbar', () => {
  it('has Today, the arrows and the week it shows', async () => {
    await render();
    expect(named('Today')).toBeDefined();
    expect(named('Previous week')).toBeDefined();
    expect(named('Next week')).toBeDefined();
    expect(host!.textContent).toContain('Dec 28, 2026 - Jan 3, 2027');
  });

  it('offers Day, Week and Month in that order, the one showing pressed', async () => {
    await render();
    const group = host!.querySelector('[role="group"][aria-label="View"]')!;
    expect(buttons(group).map((b) => b.textContent)).toEqual(['Day', 'Week', 'Month']);
    expect(named('Week', group)!.getAttribute('aria-pressed')).toBe('true');
    expect(named('Day', group)!.getAttribute('aria-pressed')).toBe('false');
  });
});

describe('the left column', () => {
  it('holds the Create button and the key', async () => {
    await render();
    const aside = host!.querySelector('aside[aria-label="Calendar options"]')!;
    expect(named('Create meeting', aside)).toBeDefined();
    expect(named('More ways to create', aside)).toBeDefined();
    expect(aside.textContent).toContain('Key');
    expect(aside.textContent).toContain('Focus time');
    expect(aside.textContent).toContain('Times in');
  });

  it('keeps the date range the only heading under Meetings, the key a labelled list', async () => {
    await render();
    const aside = host!.querySelector('aside[aria-label="Calendar options"]')!;
    expect(aside.querySelector('h1, h2, h3, h4')).toBeNull();
    expect(aside.querySelector('section[aria-labelledby="calendar-key"]')).not.toBeNull();
    expect(Array.from(host!.querySelectorAll('h2')).map((h) => h.textContent)).toEqual(['Dec 28, 2026 - Jan 3, 2027']);
  });
});

describe('on a phone', () => {
  it('opens on the day, with the week above it as a strip of days', async () => {
    setWidth(false);
    await render();
    const strip = host!.querySelector('[role="group"][aria-label="Days of this week"]')!;
    expect(buttons(strip)).toHaveLength(7);
    expect(named('Thursday, December 31', strip)!.getAttribute('aria-pressed')).toBe('true');
  });

  it('has a round + to create', async () => {
    setWidth(false);
    await render();
    expect(named('Create')).toBeDefined();
  });
});

describe('what the grid says about itself', () => {
  it('says plainly when a week has nothing on it', async () => {
    await render();
    expect(host!.textContent).toContain('Nothing on this week.');
  });

  it('says what went wrong and offers to try again', async () => {
    state.fail = true;
    await render();
    // The calendar asks once more before giving up.
    for (let i = 0; i < 40 && !host!.querySelector('[role="alert"]'); i++) await act(async () => new Promise((r) => setTimeout(r, 100)));
    const alert = host!.querySelector('[role="alert"]')!;
    expect(alert.textContent).toContain('Could not load this calendar');
    expect(named('Try again', alert)).toBeDefined();
  });
});
