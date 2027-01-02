// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

// The search box at the top of the sidebar (ticket 05): its key shows while it
// is empty, and once words are in it a clear button of TeamUp's own takes the
// key's place, not the browser's blue cross.

vi.mock('@/shared/api/client', () => ({
  orgApi: { listUsers: () => Promise.resolve({ data: [] }) },
  channelsApi: { list: () => Promise.resolve({ data: [] }) },
  messagesApi: { search: () => Promise.resolve({ data: [] }), searchFiles: () => Promise.resolve({ data: [] }) },
  tasksApi: { find: () => Promise.resolve({ data: [] }), list: () => Promise.resolve({ data: [] }) },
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

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

async function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <SearchBox variant="sidebar" />
        </MemoryRouter>
      </QueryClientProvider>
    );
  });
  return host.querySelector<HTMLInputElement>('input[type="search"]')!;
}

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

const kbd = () => host!.querySelector('kbd');
const clear = () => host!.querySelector<HTMLButtonElement>('button[aria-label="Clear search"]');

describe('the sidebar search box', () => {
  it('shows its key while empty, and a clear button in its place once words are in it', async () => {
    const input = await mount();
    expect(kbd()?.textContent).toMatch(/^(⌘K|Ctrl K)$/);
    expect(clear()).toBeNull();
    await type(input, 'ali');
    expect(kbd()).toBeNull();
    expect(clear()).not.toBeNull();
    // The browser's own cross is hidden, so there is one way to clear, in TeamUp's colours.
    expect(input.className).toContain('[&::-webkit-search-cancel-button]:hidden');
  });

  it('clears the words and keeps the box focused to type again', async () => {
    const input = await mount();
    await type(input, 'ali');
    await act(async () => clear()!.click());
    expect(input.value).toBe('');
    expect(document.activeElement).toBe(input);
    expect(kbd()?.textContent).toMatch(/^(⌘K|Ctrl K)$/);
  });
});
