// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The Notes tab of Meetings (ticket 08): the minutes of meetings you were in,
// newest first by day, searchable; "no results" worded apart from "nothing
// yet"; Mine or Everyone's for whoever may read every meeting's minutes.

const state = vi.hoisted(() => ({ items: [] as unknown[], readAll: false, reads: true, lastScope: '' }));

vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'me' } }) }));
vi.mock('@/shared/permissions', () => ({
  PERMS: { notesReadAll: 'all' },
  can: () => state.readAll,
  readsNotes: () => state.reads,
}));
vi.mock('@/features/meetings/CallNow', () => ({ CallNow: () => null }));
vi.mock('@/features/meetings/ScheduleButton', () => ({ ScheduleButton: () => null }));
vi.mock('@/shared/api/client', () => ({
  notetakerApi: {
    list: ({ scope }: { scope: string }) => {
      state.lastScope = scope;
      return Promise.resolve({ data: { items: state.items, hasMore: false } });
    },
  },
}));

import { MeetingNotesPage } from './MeetingNotesPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={['/meetings/notes']}>
          <MeetingNotesPage />
        </MemoryRouter>
      </QueryClientProvider>
    )
  );
  await act(async () => new Promise((r) => setTimeout(r, 0)));
}

const note = (callId: string, title: string, extra: Record<string, unknown> = {}) => ({
  callId,
  title,
  date: '2026-12-29T10:30:00Z',
  status: 'ready',
  attended: true,
  attendees: ['Mia', 'Alice'],
  actionItems: 2,
  summary: 'Ship on Friday.',
  ...extra,
});

beforeEach(() => {
  state.items = [];
  state.readAll = false;
  state.reads = true;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  document.body.innerHTML = '';
});

describe('the Notes tab', () => {
  it('has no heading of its own: the page is Meetings', async () => {
    await render();
    expect(host!.querySelector('h1')).toBeNull();
  });

  it('lists each meeting’s minutes, linking to them', async () => {
    state.items = [note('c1', 'Release check')];
    await render();
    const row = host!.querySelector<HTMLAnchorElement>('[data-testid="meeting-note"]')!;
    expect(row.getAttribute('href')).toBe('/calls/c1/minutes');
    expect(row.textContent).toContain('Release check');
    expect(row.textContent).toContain('2 action items');
    expect(row.textContent).toContain('Ship on Friday.');
  });

  it('says what will be here when there are no notes yet', async () => {
    await render();
    const empty = host!.querySelector('[data-testid="notes-empty"]')!;
    expect(empty.textContent).toContain('No meeting notes yet');
  });

  it('offers Mine and Everyone’s as one choice to whoever may read them all', async () => {
    state.readAll = true;
    await render();
    const group = host!.querySelector('[role="radiogroup"][aria-label="Whose meetings"]')!;
    const radios = Array.from(group.querySelectorAll<HTMLButtonElement>('[role="radio"]'));
    expect(radios.map((r) => r.textContent)).toEqual(['Mine', 'Everyone’s']);
    expect(radios[0].getAttribute('aria-checked')).toBe('true');
    await act(async () => radios[1].click());
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(state.lastScope).toBe('all');
  });

  it('has no such choice for everybody else', async () => {
    await render();
    expect(host!.querySelector('[role="radiogroup"]')).toBeNull();
  });
});
