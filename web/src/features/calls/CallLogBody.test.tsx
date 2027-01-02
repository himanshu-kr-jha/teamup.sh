// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/shared/api/client', () => ({
  callsApi: { log: () => new Promise(() => {}), chat: () => new Promise(() => {}) },
}));

import { CallLogBody } from './CallLogDialog';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

afterEach(() => {
  vi.useRealTimers();
  document.body.innerHTML = '';
});

describe('the log of a call while it loads', () => {
  it('shows nothing for the first 300 ms, then a quiet loading row', async () => {
    vi.useFakeTimers();
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={new QueryClient()}>
          <CallLogBody callId="c1" />
        </QueryClientProvider>
      )
    );
    expect(host.querySelector('[role="status"]')).not.toBeNull();
    expect(host.textContent).not.toContain('Loading the log');
    expect(host.querySelector('.animate-spin')).toBeNull();
    await act(async () => vi.advanceTimersByTime(350));
    expect(host.textContent).toContain('Loading the log');
    act(() => root.unmount());
  });
});
