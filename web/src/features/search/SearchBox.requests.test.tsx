// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// What the top-bar box asks of the server as somebody types. At 1,000 users the
// box saturated PostgreSQL (load test, 28 Dec 2026): six requests per search,
// a message search and a board-sized task search fired at a three-letter
// prefix, and nothing cancelled when the words changed. People and groups come
// from lists the app already holds and must still answer the first letter.

const api = vi.hoisted(() => ({
  search: vi.fn(),
  searchFiles: vi.fn(),
  findTasks: vi.fn(),
  listTasks: vi.fn(),
}));

vi.mock('@/shared/api/client', () => ({
  orgApi: {
    listUsers: () =>
      Promise.resolve({ data: [{ id: 'd1', name: 'Dee Deploy', email: 'dee@x.test' }] }),
  },
  channelsApi: { list: () => Promise.resolve({ data: [{ id: 'g1', name: 'deploys', type: 'public' }] }) },
  messagesApi: { search: api.search, searchFiles: api.searchFiles },
  tasksApi: { find: api.findTasks, list: api.listTasks },
}));
vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'me', name: 'Me Myself', email: 'me@x.test' } }),
}));
vi.mock('@/shared/shortcuts/ShortcutsProvider', () => ({ useShortcut: () => {} }));
vi.mock('@/shared/components/UserAvatar', () => ({ PersonAvatar: () => null }));
vi.mock('./useOpenChat', () => ({ useOpenChat: () => async () => null }));

import { SearchBox } from './SearchBox';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
/** Every request the box made, and the signal it was made with. */
let requests: { kind: string; q: string; signal?: AbortSignal }[] = [];
/** How long the server takes to answer. */
let serverMs = 100;

const answer = (kind: string) => (params: { q?: string; search?: string }, opts?: { signal?: AbortSignal }) => {
  requests.push({ kind, q: params.q ?? params.search ?? '', signal: opts?.signal });
  // Answers a moment later, as a server does, so a request can still be in
  // flight when the words change.
  return new Promise((resolve) => setTimeout(() => resolve({ data: [] }), serverMs));
};

beforeEach(() => {
  vi.useFakeTimers();
  requests = [];
  serverMs = 100;
  api.search.mockImplementation(answer('messages'));
  api.searchFiles.mockImplementation(answer('files'));
  api.findTasks.mockImplementation(answer('tasks'));
  api.listTasks.mockImplementation(answer('board'));
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  vi.useRealTimers();
});

/**
 * Lets time pass, a little at a time: React applies what a timer changed when
 * each act ends, so one long act would answer every request before the box
 * saw the words change.
 */
async function wait(ms: number) {
  for (let left = ms; left >= 0; left -= 25) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.min(25, left));
    });
  }
}

async function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <SearchBox />
        </MemoryRouter>
      </QueryClientProvider>
    );
  });
  await wait(10);
  return host.querySelector<HTMLInputElement>('input[type="search"]')!;
}

/** Sets the box to this text, as one keystroke does. */
async function key(input: HTMLInputElement, value: string) {
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
    set.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

/** Types a word a letter at a time, `gap` ms apart, from what is there. */
async function type(input: HTMLInputElement, word: string, gap = 150) {
  for (let i = input.value.length + 1; i <= word.length; i++) {
    await key(input, word.slice(0, i));
    await wait(gap);
  }
}

const kinds = () => requests.map((r) => `${r.kind}:${r.q}`).sort();
const options = () => Array.from(document.querySelectorAll('[role="option"]')).map((o) => o.getAttribute('aria-label'));

describe('the top-bar search box', () => {
  it('shows people and groups from the first letter without asking the server', async () => {
    const input = await mount();
    await key(input, 'd');
    await wait(0);
    expect(options()).toContain('Dee Deploy');
    expect(options()).toContain('deploys');
    await wait(2000);
    expect(requests).toEqual([]);
  });

  it('asks nothing for two letters', async () => {
    const input = await mount();
    await type(input, 'de');
    await wait(2000);
    expect(requests).toEqual([]);
  });

  it('asks once for a word typed at an even pace: messages, files and the light task search', async () => {
    const input = await mount();
    await type(input, 'deploy', 150);
    await wait(2000);
    expect(kinds()).toEqual(['files:deploy', 'messages:deploy', 'tasks:deploy']);
    // Never the board's query.
    expect(api.listTasks).not.toHaveBeenCalled();
  });

  it('a short hesitation inside a word does not search the prefix', async () => {
    const input = await mount();
    await type(input, 'dep', 150);
    await wait(150); // with the last letter's 150, a 300 ms pause: under the box's 400
    await type(input, 'deploy', 150);
    await wait(2000);
    expect(kinds()).toEqual(['files:deploy', 'messages:deploy', 'tasks:deploy']);
  });

  it('cancels what it asked for a prefix once the words change', async () => {
    serverMs = 1500; // a busy server
    const input = await mount();
    await type(input, 'dep', 150);
    await wait(300); // the prefix is asked...
    const prefix = requests.filter((r) => r.q === 'dep');
    expect(prefix.map((r) => r.kind).sort()).toEqual(['files', 'messages', 'tasks']);
    await key(input, 'depl'); // ...and typing goes on before it is answered
    await wait(2000);
    for (const r of prefix) expect(r.signal?.aborted, `${r.kind} for the prefix`).toBe(true);
  });

  it('does not ask again for words it has just asked about', async () => {
    const input = await mount();
    await type(input, 'deploy', 150);
    await wait(1000);
    expect(requests).toHaveLength(3);
    // Back to "dep", long enough to see what it finds, and forward again.
    for (const v of ['deplo', 'depl', 'dep']) {
      await key(input, v);
      await wait(150);
    }
    await wait(1000);
    await type(input, 'deploy', 150);
    await wait(2000);
    expect(kinds()).toEqual(['files:dep', 'files:deploy', 'messages:dep', 'messages:deploy', 'tasks:dep', 'tasks:deploy']);
  });
});
