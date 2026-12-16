// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authApi } from '@/shared/api/client';
import { useAuthStore } from '@/shared/store/authStore';
import { WSProvider } from './WSProvider';

// Backend hardening, December 2026, section 7, criterion 5: the server closes
// a socket whose access token has expired with 1008 ("token expired"). The
// client renews its session before it reconnects, as it already does for a
// socket that never opened; reconnecting on the same expired cookie would only
// be refused again.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static made: FakeSocket[] = [];
  readyState = FakeSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onclose: ((e: { code: number; reason: string; wasClean: boolean }) => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(public url: string) {
    FakeSocket.made.push(this);
  }
  send() {}
  close() {}
  open() {
    this.readyState = FakeSocket.OPEN;
    this.onopen?.();
  }
  closeWith(code: number, reason = '') {
    this.readyState = FakeSocket.CLOSED;
    this.onclose?.({ code, reason, wasClean: code !== 1006 });
  }
}

let root: Root | null = null;
let me: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  FakeSocket.made = [];
  vi.useFakeTimers();
  vi.stubGlobal('WebSocket', FakeSocket);
  useAuthStore.getState().setUser({ id: 'u1', name: 'Ann', email: 'ann@example.com', roles: [], orgId: 'o' });
  me = vi.spyOn(authApi, 'me').mockResolvedValue({} as never);
});

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function connected() {
  const el = document.createElement('div');
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root!.render(<WSProvider><span /></WSProvider>));
  const socket = FakeSocket.made[FakeSocket.made.length - 1];
  if (!socket) throw new Error('no socket was opened');
  await act(async () => socket.open());
  return socket;
}

describe('a socket closed by the server', () => {
  it('renews the session before reconnecting when the token expired (1008)', async () => {
    const socket = await connected();
    me.mockClear();
    await act(async () => socket.closeWith(1008, 'token expired'));
    expect(me).toHaveBeenCalledTimes(1);
    // ...and the renewal is asked for before the next attempt is made.
    expect(FakeSocket.made).toHaveLength(1);
  });

  it('reconnects without asking who you are after an ordinary drop', async () => {
    const socket = await connected();
    me.mockClear();
    await act(async () => socket.closeWith(1006));
    expect(me).not.toHaveBeenCalled();
  });
});
