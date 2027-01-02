// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

// Activity had its own listener while it was the bell's dropdown, always in
// the frame. As a page it is not always mounted, so what keeps the list and
// the red number live is here, mounted once for the whole app.

const handlers = vi.hoisted(() => new Map<string, (msg: { payload: unknown }) => void>());
const refresh = vi.hoisted(() => vi.fn());

vi.mock('@/features/websocket/WSProvider', () => ({
  useWebSocket: () => ({
    on: (type: string, fn: (msg: { payload: unknown }) => void) => {
      handlers.set(type, fn);
      return () => handlers.delete(type);
    },
  }),
}));
vi.mock('@/shared/hooks/useChime', () => ({ useChime: () => ({ ping: vi.fn() }) }));
vi.mock('@/shared/hooks/useDesktopNotifications', () => ({ useDesktopNotifications: () => ({ notify: vi.fn() }) }));
vi.mock('@/features/tasks/liveQuery', () => ({ refreshTasksFor: refresh }));

import { TaskNotifications } from './TaskNotifications';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;

afterEach(() => {
  act(() => root?.unmount());
  handlers.clear();
});

describe('keeping Activity live', () => {
  it('asks again for the notifications and their count when one arrives, and refreshes its task', async () => {
    const client = new QueryClient();
    const invalidate = vi.spyOn(client, 'invalidateQueries');
    root = createRoot(document.createElement('div'));
    await act(async () =>
      root!.render(
        <QueryClientProvider client={client}>
          <MemoryRouter>
            <TaskNotifications />
          </MemoryRouter>
        </QueryClientProvider>
      )
    );
    const payload = { type: 'chat.mention', title: 'Hi', data: { channelId: 'c1' } };
    await act(async () => handlers.get('notification.new')!({ payload }));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['notifications'] });
    expect(refresh).toHaveBeenCalledWith(client, payload);
  });
});
