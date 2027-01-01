import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Message } from '@/shared/types/protocol';
import { PresenceStore, type Person } from './presenceStore';

const frame = (type: Message['type'], payload: unknown): Message => ({
  id: 'f',
  type,
  payload,
  timestamp: new Date(0).toISOString(),
  version: 1,
});

const person = (userId: string, status: Person['status'] = 'available', extra: Partial<Person> = {}): Person => ({
  userId,
  name: userId.toUpperCase(),
  status,
  ...extra,
});

function setup(roster: Record<string, Person> = {}) {
  const lookups: string[][] = [];
  const sent: string[][] = [];
  const store = new PresenceStore({
    lookup: async (ids) => {
      lookups.push([...ids].sort());
      return ids.map((id) => roster[id]).filter(Boolean);
    },
    today: () => '2027-01-01',
    random: () => 0.5,
    settleMs: 100,
    fallbackMs: 60_000,
    reconnectSpreadMs: 1_000,
  });
  const send = (ids: string[]) => sent.push(ids);
  return { store, lookups, sent, send };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('the presence store', () => {
  it('reads the people shown once, together, and subscribes to them', async () => {
    const { store, lookups, sent, send } = setup({ b: person('b'), c: person('c', 'busy') });
    store.connected(send);
    store.watch(['b']);
    store.watch(['c', 'b']);
    await vi.advanceTimersByTimeAsync(150);

    expect(lookups).toEqual([['b', 'c']]);
    expect(sent[sent.length - 1]).toEqual(['b', 'c']);
    expect(store.get('c')?.status).toBe('busy');
    expect(store.get('b')?.name).toBe('B');
  });

  it('does not ask again for somebody whose answer is still on its way', async () => {
    // The board shows more cards as its columns arrive: usePresence lets go of
    // the old set of people and takes the new one, so the people in both go
    // from shown to not shown and back while the first read is unanswered.
    const roster = { b: person('b'), c: person('c'), d: person('d') };
    const lookups: string[][] = [];
    const pending: Array<() => void> = [];
    const store = new PresenceStore({
      lookup: (ids) => {
        lookups.push([...ids].sort());
        return new Promise((resolve) => pending.push(() => resolve(ids.map((id) => roster[id as keyof typeof roster]))));
      },
      today: () => '2027-01-01',
      random: () => 0.5,
      settleMs: 100,
      fallbackMs: 60_000,
    });
    store.connected(() => undefined);
    const first = store.watch(['b', 'c']);
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b', 'c']]);

    first();
    store.watch(['b', 'c', 'd']);
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b', 'c'], ['d']]);

    pending.forEach((answer) => answer());
    await vi.advanceTimersByTimeAsync(0);
    expect(store.get('b')?.name).toBe('B');
    expect(store.get('d')?.name).toBe('D');
  });

  it('still reads again on purpose while an answer is on its way', async () => {
    // A reconnect, or a change it cannot trust, means the answer on its way may
    // be older than what happened since: that read goes out regardless.
    const roster = { b: person('b') };
    const lookups: string[][] = [];
    const store = new PresenceStore({
      lookup: (ids) => {
        lookups.push([...ids].sort());
        return new Promise<Person[]>(() => undefined);
      },
      today: () => '2027-01-01',
      random: () => 0.5,
      settleMs: 100,
      fallbackMs: 60_000,
    });
    void roster;
    store.connected(() => undefined);
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    store.receive(frame('presence.changed', { userId: 'b', status: 'online' }));
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b'], ['b']]);
  });

  it('puts a change in place without reading anybody again', async () => {
    const { store, lookups, send } = setup({ b: person('b') });
    store.connected(send);
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    lookups.length = 0;

    store.receive(frame('presence.batch', { people: [{ userId: 'b', status: 'away', today: '2027-01-01' }] }));
    await vi.advanceTimersByTimeAsync(500);

    expect(store.get('b')?.status).toBe('away');
    expect(store.get('b')?.name).toBe('B');
    expect(lookups).toEqual([]);
  });

  it('asks again about one person for a frame from an older server', async () => {
    const { store, lookups, send } = setup({ b: person('b', 'busy'), c: person('c') });
    store.connected(send);
    store.watch(['b', 'c']);
    await vi.advanceTimersByTimeAsync(150);
    lookups.length = 0;

    store.receive(frame('presence.changed', { userId: 'b', status: 'online' }));
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b']]);
  });

  it('asks again about leave judged on another date', async () => {
    const { store, lookups, send } = setup({ b: person('b', 'on_leave') });
    store.connected(send);
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    lookups.length = 0;

    store.receive(frame('presence.batch', { people: [{ userId: 'b', status: 'available', today: '2026-12-31' }] }));
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b']]);
    expect(store.get('b')?.status).toBe('on_leave');
  });

  it('ignores changes about people it does not show', async () => {
    const { store, send } = setup();
    store.connected(send);
    const listener = vi.fn();
    store.subscribe(listener);
    store.receive(frame('presence.changed', { userId: 'z', status: 'available' }));
    expect(store.get('z')).toBeUndefined();
    expect(listener).not.toHaveBeenCalled();
  });

  it('does not let an older answer overwrite a newer change', async () => {
    let release: (p: Person[]) => void = () => {};
    const store = new PresenceStore({
      lookup: () => new Promise((r) => (release = r)),
      today: () => '2027-01-01',
      settleMs: 10,
    });
    store.connected(() => {});
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(20);
    store.receive(frame('presence.batch', { people: [{ userId: 'b', status: 'busy', today: '2027-01-01' }] }));
    release([person('b', 'away')]);
    await vi.advanceTimersByTimeAsync(0);
    expect(store.get('b')?.status).toBe('busy');
    expect(store.get('b')?.name).toBe('B');
  });

  it('subscribes again and reads again, at a random moment, after a reconnect', async () => {
    const { store, lookups, sent, send } = setup({ b: person('b') });
    store.connected(send);
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    lookups.length = 0;
    sent.length = 0;

    store.disconnected();
    store.connected(send);
    expect(sent).toEqual([['b']]);
    await vi.advanceTimersByTimeAsync(400);
    expect(lookups).toEqual([]);
    await vi.advanceTimersByTimeAsync(300);
    expect(lookups).toEqual([['b']]);
  });

  it('subscribes once the socket is ready, not before', async () => {
    const { store, sent, send } = setup({ b: person('b') });
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    expect(sent).toEqual([]);
    store.connected(send);
    expect(sent).toEqual([['b']]);
  });

  it('stops subscribing to people no longer shown, and reads them again if they come back', async () => {
    const { store, lookups, sent, send } = setup({ b: person('b'), c: person('c') });
    store.connected(send);
    const stop = store.watch(['b', 'c']);
    await vi.advanceTimersByTimeAsync(150);
    const keep = store.watch(['c']);
    stop();
    await vi.advanceTimersByTimeAsync(150);
    expect(sent[sent.length - 1]).toEqual(['c']);

    lookups.length = 0;
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    expect(lookups).toEqual([['b']]);
    keep();
  });

  it('reads everybody shown again as a fallback, every few minutes', async () => {
    const { store, lookups, send } = setup({ b: person('b') });
    store.connected(send);
    store.watch(['b']);
    await vi.advanceTimersByTimeAsync(150);
    lookups.length = 0;
    await vi.advanceTimersByTimeAsync(59_000);
    expect(lookups).toEqual([]);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(lookups).toEqual([['b']]);
  });
});
