// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/shared/api/client', () => ({
  pinsApi: {
    list: vi.fn(async () => [{ id: 'p1', kind: 'channel', itemId: 'c1', label: 'platform', channelType: 'public', position: 1, createdAt: '' }]),
    pin: vi.fn(),
    unpin: vi.fn(),
    reorder: vi.fn(),
  },
  channelsApi: { list: vi.fn(async () => ({ data: [{ id: 'c1', name: 'platform', type: 'public', unreadCount: 2 }] })) },
  projectsApi: { list: vi.fn(async () => ({ data: [] })) },
}));
vi.mock('@/features/tasks/useSavedViews', () => ({ useSavedViews: () => ({ data: [] }) }));
vi.mock('@teamup/ui/use-toast', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn() }) }));

import { PinnedSection } from './PinnedSection';

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <PinnedSection />
        </MemoryRouter>
      </QueryClientProvider>
    )
  );
  for (let i = 0; i < 5; i++) await act(async () => await new Promise((r) => setTimeout(r, 0)));
}

describe('Pinned in the sidebar', () => {
  it('is a named part of the sidebar, not a heading that every page would then carry beside its own', async () => {
    await render();
    const section = host!.querySelector('section')!;
    const labelId = section.getAttribute('aria-labelledby');
    expect(labelId && document.getElementById(labelId)?.textContent).toBe('Pinned');
    expect(host!.querySelector('h1, h2, h3, h4, h5, h6, [role="heading"]')).toBeNull();
  });

  it('lists the pins with their unread counts', async () => {
    await render();
    const link = host!.querySelector('ul[aria-label="Pinned"] a')!;
    expect(link.getAttribute('href')).toBe('/chat/c1');
    expect(link.textContent).toContain('platform');
    expect(link.querySelector('[aria-label="2 unread"]')).not.toBeNull();
  });
});
