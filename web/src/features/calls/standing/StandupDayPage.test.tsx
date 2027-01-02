// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// A stand-up that writes itself (Idea 14): your drafted update to check, edit
// and post or skip, beside what the team posted. A draft is yours alone.

const state = vi.hoisted(() => ({
  day: null as Record<string, unknown> | null,
  calls: [] as { kind: string; args: unknown[] }[],
  toasts: [] as string[],
  draftFails: false,
}));

vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'me', name: 'Himanshu Jha' } }),
}));
vi.mock('@/features/websocket/WSProvider', () => ({
  useWebSocket: () => ({ on: () => () => {} }),
}));
vi.mock('./StandingMeetings', () => ({
  useJoinStanding: () => ({ joinStanding: vi.fn(), joining: null }),
}));
vi.mock('@teamup/ui/use-toast', () => ({
  useToast: () => ({
    success: (m: string) => state.toasts.push(m),
    error: (m: string) => state.toasts.push(m),
  }),
}));
const draft = {
  id: 'u1',
  date: '2027-01-04',
  userId: 'me',
  yesterday: '- Moved PHO-208 to In review',
  today: '- PHO-212 Fix reconnect (due today)',
  blocked: 'Nothing',
  writtenBy: 'list',
  state: 'draft',
  sources: [
    {
      kind: 'pr',
      text: 'Pull request #296 Search speed-up merged',
      at: '2027-01-03T18:20:00Z',
      part: 'yesterday',
    },
    {
      kind: 'task',
      text: 'Moved PHO-208 to In review',
      at: '2027-01-03T16:05:00Z',
      link: '/tasks/t1',
      part: 'yesterday',
    },
  ],
};
vi.mock('@/shared/api/client', () => ({
  standupApi: {
    day: () => Promise.resolve(state.day),
    draft: (...args: unknown[]) => {
      state.calls.push({ kind: 'draft', args });
      return state.draftFails ? Promise.reject(new Error('The server is busy')) : Promise.resolve(draft);
    },
    post: (...args: unknown[]) => {
      state.calls.push({ kind: 'post', args });
      return Promise.resolve({
        ...draft,
        state: 'posted',
        postedAt: '2027-01-04T09:12:00Z',
      });
    },
    save: (...args: unknown[]) => {
      state.calls.push({ kind: 'save', args });
      return Promise.resolve(draft);
    },
    skip: (...args: unknown[]) => {
      state.calls.push({ kind: 'skip', args });
      return Promise.resolve({ ...draft, state: 'skipped' });
    },
  },
}));

import { StandupDayPage } from './StandupDayPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

const baseDay = (extra: Record<string, unknown> = {}) => ({
  meetingId: 's1',
  name: 'Platform stand-up',
  date: '2027-01-04',
  startsAt: '2027-01-04T10:00:00',
  draftsOn: true,
  canPost: true,
  aiAvailable: false,
  mine: draft,
  team: [
    { userId: 'me', name: 'Himanshu Jha', status: 'notYet' },
    {
      userId: 'mia',
      name: 'Mia Kapoor',
      status: 'posted',
      update: {
        id: 'u2',
        date: '2027-01-04',
        userId: 'mia',
        yesterday: 'Release notes',
        today: 'Acme call at 3.',
        blocked: 'Nothing',
        state: 'posted',
        postedAt: '2027-01-04T09:12:00',
      },
    },
    { userId: 'pat', name: 'Pat Lee', status: 'onLeave' },
    { userId: 'sam', name: 'Sam Okafor', status: 'notYet' },
  ],
  ...extra,
});

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const router = createMemoryRouter([{ path: '/meetings/standups/:id', element: <StandupDayPage /> }], {
    initialEntries: ['/meetings/standups/s1'],
  });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
  );
  await act(async () => new Promise((r) => setTimeout(r, 0)));
  await act(async () => new Promise((r) => setTimeout(r, 0)));
}

const text = () => host!.textContent ?? '';
const button = (name: string) =>
  Array.from(host!.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.trim() === name);

beforeEach(() => {
  state.calls = [];
  state.toasts = [];
  state.draftFails = false;
  state.day = baseDay();
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('A stand-up that writes itself', () => {
  it('shows your draft with what it was built from, and posts it as it is', async () => {
    await render();
    expect(text()).toContain('Platform stand-up');
    expect(text()).toContain('Your update, listed from your work');
    expect(host!.querySelector('[data-testid="my-yesterday"]')!.textContent).toContain('PHO-208');
    expect(text()).toContain('Built from');
    expect(text()).toContain('Pull request #296 Search speed-up merged');
    expect(text()).toContain('Nothing is posted until you press Post');
    await act(async () => button('Post update')!.click());
    expect(state.calls.find((c) => c.kind === 'post')?.args).toEqual([
      's1',
      {
        date: '2027-01-04',
        yesterday: draft.yesterday,
        today: draft.today,
        blocked: 'Nothing',
      },
    ]);
    expect(state.toasts).toContain('Your update is posted.');
  });

  it('asks for your draft when the page opens before it was written', async () => {
    state.day = baseDay({ mine: null });
    await render();
    expect(state.calls.filter((c) => c.kind === 'draft')).toHaveLength(1);
    expect(state.calls[0].args).toEqual(['s1', false]);
  });

  it('says when the draft could not be written, and tries again', async () => {
    state.day = baseDay({ mine: null });
    state.draftFails = true;
    await render();
    const alert = host!.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain('Your draft could not be written');
    expect(text()).not.toContain('Writing your update');
    state.draftFails = false;
    state.day = baseDay();
    await act(async () => button('Try again')!.click());
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(state.calls.filter((c) => c.kind === 'draft')).toHaveLength(2);
    expect(host!.querySelector('[data-testid="my-yesterday"]')?.textContent).toContain('PHO-208');
  });

  it('edits the draft before posting, and can skip the day', async () => {
    await render();
    await act(async () => button('Edit')!.click());
    const today = host!.querySelector<HTMLTextAreaElement>('textarea[aria-label="Today"]')!;
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!;
      set.call(today, 'Review Alice’s PR.');
      today.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await act(async () => button('Keep as draft')!.click());
    expect(state.calls.find((c) => c.kind === 'save')?.args[1]).toMatchObject({
      today: 'Review Alice’s PR.',
    });
    await act(async () => button('Skip today')!.click());
    expect(state.calls.some((c) => c.kind === 'skip')).toBe(true);
  });

  it('lists the team: who posted and what, who is away, who has not yet', async () => {
    await render();
    expect(text()).toContain('Team · 1 of 3 posted');
    const rows = Array.from(host!.querySelectorAll('[data-testid="standup-person"]')).map((r) => r.textContent);
    expect(rows.find((r) => r?.includes('Mia Kapoor'))).toContain('Acme call at 3.');
    expect(rows.find((r) => r?.includes('Pat Lee'))).toContain('On leave');
    expect(rows.find((r) => r?.includes('Sam Okafor'))).toContain('Not yet');
  });

  it('says so when the drafts are off, and when it is not one of yours', async () => {
    state.day = baseDay({ draftsOn: false, canPost: false, mine: null });
    await render();
    expect(text()).toContain('Updates are off for this stand-up');
    expect(state.calls).toHaveLength(0);
    act(() => root?.unmount());
    host?.remove();
    state.day = baseDay({ canPost: false, mine: null });
    await render();
    expect(text()).toContain('Not one of your stand-ups');
    expect(button('Join the call')).toBeUndefined();
  });
});
