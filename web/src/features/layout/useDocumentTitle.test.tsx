// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, useNavigate } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

// Ticket 71: a title per page, such as "Chat - #release - TeamUp".

vi.mock('@/features/branding/useBranding', () => ({ useBranding: () => null }));

import { useDocumentTitle } from './useDocumentTitle';
import { useUIStore } from '@/shared/store';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let go: (to: string) => void = () => {};

function Probe() {
  useDocumentTitle();
  go = useNavigate();
  return null;
}

async function render(path: string, channels?: unknown[]) {
  const client = new QueryClient();
  if (channels) client.setQueryData(['channels'], { data: channels });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[path]}>
          <Probe />
        </MemoryRouter>
      </QueryClientProvider>
    )
  );
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the browser tab', () => {
  it('names the page', async () => {
    await render('/tasks');
    expect(document.title).toBe('Tasks - TeamUp');
  });

  it('follows the page as you move', async () => {
    await render('/tasks');
    await act(async () => go('/drive'));
    expect(document.title).toBe('Drive - TeamUp');
  });

  it('names a channel with its # and a direct message with the person', async () => {
    await render('/chat/c1', [
      { id: 'c1', name: 'release', type: 'public' },
      { id: 'd1', name: 'Mia Kapoor', type: 'dm' },
    ]);
    expect(document.title).toBe('Chat - #release - TeamUp');
    await act(async () => go('/chat/d1'));
    expect(document.title).toBe('Chat - Mia Kapoor - TeamUp');
  });

  it('says which call you are in while one is open, whatever the page, and the page again after', async () => {
    await render('/tasks');
    await act(async () => useUIStore.getState().setTabTitle('Call with Pat Lee - TeamUp'));
    expect(document.title).toBe('Call with Pat Lee - TeamUp');
    await act(async () => go('/drive'));
    expect(document.title).toBe('Call with Pat Lee - TeamUp');
    await act(async () => useUIStore.getState().setTabTitle(null));
    expect(document.title).toBe('Drive - TeamUp');
  });

  it('gives the tab back to plain TeamUp when the frame goes, as on signing out or opening Service status', async () => {
    await render('/settings');
    expect(document.title).toBe('Settings - TeamUp');
    act(() => root?.unmount());
    root = null;
    expect(document.title).toBe('TeamUp');
  });
});
