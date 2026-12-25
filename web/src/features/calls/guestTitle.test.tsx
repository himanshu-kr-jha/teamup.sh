// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { RoomContext } from '@livekit/components-react';
import type { Room } from 'livekit-client';
import { afterEach, describe, expect, it, vi } from 'vitest';

const meeting = vi.hoisted(() => vi.fn());
vi.mock('@/shared/api/client', () => ({ guestApi: { meeting } }));

import { GuestTitle } from './GuestJoinPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// A guest has no socket: a rename reaches them as a packet in the room, and one
// made while they were offline is caught up by reading the meeting again. In a browser test
// (25 December) LiveKit came back from a drop without ever emitting Reconnected,
// so the guest kept the old name; the browser coming back online is read too.

/** Only what GuestTitle asks of a Room: on, off, and a way to fire an event. */
class EventEmitter {
  private handlers = new Map<string, Set<(...args: unknown[]) => void>>();
  on(event: string, fn: (...args: unknown[]) => void) {
    if (!this.handlers.has(event)) this.handlers.set(event, new Set());
    this.handlers.get(event)!.add(fn);
    return this;
  }
  off(event: string, fn: (...args: unknown[]) => void) {
    this.handlers.get(event)?.delete(fn);
    return this;
  }
  emit(event: string, ...args: unknown[]) {
    this.handlers.get(event)?.forEach((fn) => fn(...args));
  }
}

let host: HTMLElement | null = null;
let root: ReturnType<typeof createRoot> | null = null;

async function render(room: EventEmitter) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <RoomContext.Provider value={room as unknown as Room}>
        <GuestTitle link="lnk" initial="Planning" />
      </RoomContext.Provider>
    );
  });
  return host;
}

afterEach(async () => {
  await act(async () => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  meeting.mockReset();
});

describe('the meeting name a guest sees', () => {
  it('is read again when the browser comes back online, even if LiveKit says nothing', async () => {
    meeting.mockResolvedValue({ data: { title: 'Renamed while away' } });
    const shown = await render(new EventEmitter());
    expect(shown.textContent).toBe('Planning');
    await act(async () => {
      window.dispatchEvent(new Event('online'));
    });
    expect(meeting).toHaveBeenCalledWith('lnk');
    expect(shown.textContent).toBe('Renamed while away');
  });

  it('is read again when LiveKit reconnects', async () => {
    meeting.mockResolvedValue({ data: { title: 'Renamed again' } });
    const room = new EventEmitter();
    const shown = await render(room);
    await act(async () => {
      room.emit('reconnected');
    });
    expect(shown.textContent).toBe('Renamed again');
  });

  it('stops listening once it is gone', async () => {
    meeting.mockResolvedValue({ data: { title: 'Later' } });
    await render(new EventEmitter());
    await act(async () => root!.unmount());
    root = null;
    window.dispatchEvent(new Event('online'));
    expect(meeting).not.toHaveBeenCalled();
  });
});
