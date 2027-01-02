// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

// New in the sidebar, as drawn: its key, C, at its end, and C opens it.

vi.mock('@/features/mail/readApi', () => ({ useHasMailbox: () => false }));
vi.mock('@/features/mail/composeOpen', () => ({ useOpenCompose: () => ({ compose: vi.fn() }) }));
vi.mock('@/features/chat/NewDirectMessageDialog', () => ({ NewDirectMessageDialog: () => null }));
vi.mock('@/features/chat/CreateChannelDialog', () => ({ CreateChannelDialog: () => null }));
vi.mock('@/features/tasks/CreateTaskDialog', () => ({ CreateTaskDialog: () => null }));
vi.mock('@/features/calendar/ScheduleDialog', () => ({ ScheduleDialog: () => null }));

import { NewMenu } from './NewMenu';
import { ShortcutsProvider } from '@/shared/shortcuts/ShortcutsProvider';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <QueryClientProvider client={new QueryClient()}>
        <ShortcutsProvider>
          <MemoryRouter>
            <NewMenu />
          </MemoryRouter>
        </ShortcutsProvider>
      </QueryClientProvider>
    )
  );
}

describe('New', () => {
  it('shows its key at its end', async () => {
    await render();
    expect(host!.querySelector('button kbd')?.textContent).toBe('C');
  });

  it('opens on C', async () => {
    await render();
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'c', code: 'KeyC', bubbles: true }));
    });
    expect(document.querySelector('[role="menu"]')).not.toBeNull();
  });
});
