import { createContext, useContext, useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from 'react';
import { localToday, presenceApi } from '@/shared/api/client';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { useAuthStore } from '@/shared/store/authStore';
import type { WSMessageType } from '@/shared/types/protocol';
import { PresenceStore, type Person, type PresenceStatus } from './presenceStore';

export type { Person, PresenceStatus } from './presenceStore';

/**
 * The frame the server sends when somebody's status changes, to a socket that
 * has not subscribed (and to this one before it has).
 *
 * Named rather than written inline because the protocol has two presence
 * types that read almost the same and travel in opposite directions:
 * `presence.update` is what a client sends the server, and this is what the
 * server sends back out. Subscribing to the wrong one is silent: the socket
 * accepts any type and simply never fires the handler.
 */
export const SERVER_PRESENCE_EVENT: WSMessageType = 'presence.changed';

/** The frame a subscribed socket is sent: its people's changes, together. */
export const SERVER_PRESENCE_BATCH: WSMessageType = 'presence.batch';

function newStore() {
  return new PresenceStore({
    lookup: (ids) => presenceApi.lookupAvailability(ids) as Promise<Person[]>,
    today: () => localToday(),
  });
}

const PresenceContext = createContext<PresenceStore | null>(null);

/** Used outside the provider, as in a component test: reads, never subscribes. */
let detached: PresenceStore | null = null;

/**
 * One store per signed-in person, fed by the socket. Mounted once, inside the
 * WebSocket provider.
 */
export function PresenceProvider({ children }: { children: ReactNode }) {
  const userId = useAuthStore((s) => s.user?.id);
  const [store, setStore] = useState(newStore);
  // Somebody else signing in on this tab starts from nothing.
  const [owner, setOwner] = useState(userId);
  if (owner !== userId) {
    setOwner(userId);
    setStore(newStore());
  }
  useEffect(() => () => store.dispose(), [store]);

  const { on, send, state } = useWebSocket();
  useEffect(() => {
    const offOne = on(SERVER_PRESENCE_EVENT, (msg) => store.receive(msg));
    const offBatch = on(SERVER_PRESENCE_BATCH, (msg) => store.receive(msg));
    return () => {
      offOne();
      offBatch();
    };
  }, [on, store]);

  useEffect(() => {
    if (state !== 'ready') {
      store.disconnected();
      return;
    }
    store.connected((userIds) => send({ type: 'presence.subscribe', payload: { userIds } }));
    // send is only ever used while ready; a new one each render must not resubscribe.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state, store]);

  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === 'visible') store.visible();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, [store]);

  return <PresenceContext.Provider value={store}>{children}</PresenceContext.Provider>;
}

function useStore(): PresenceStore {
  const store = useContext(PresenceContext);
  if (store) return store;
  detached ??= newStore();
  return detached;
}

/** Reads the people given again now, or everybody shown: after writing their status. */
export function useRefreshPresence() {
  const store = useStore();
  return (ids?: string[]) => store.refresh(ids);
}

function idsKey(ids?: Iterable<string | null | undefined>): string {
  const set = new Set<string>();
  for (const id of ids ?? []) if (id) set.add(id);
  return [...set].sort().join(',');
}

/**
 * Who is around, and what they have said about it, for the people given.
 *
 * Pass every person the component shows a status or a name for: only those
 * are read and kept up to date. Anybody else reads as away, as before the
 * first answer arrives.
 */
export function usePresence(ids?: Iterable<string | null | undefined>) {
  const store = useStore();
  // Compared by value: a new array of the same people each render changes nothing.
  const key = idsKey(ids);

  useEffect(() => (key ? store.watch(key.split(',')) : undefined), [store, key]);
  const version = useSyncExternalStore(store.subscribe, store.getVersion);

  return useMemo(
    () => ({
      statusOf: (userId?: string | null): PresenceStatus => store.get(userId)?.status || 'away',
      personOf: (userId?: string | null): Person | undefined => store.get(userId),
      everybody: store.all(),
    }),
    // version is what says the store changed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [store, version]
  );
}
