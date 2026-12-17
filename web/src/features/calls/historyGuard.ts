// The one place TeamUp writes React Router's own history entries by hand.
//
// React Router (its browser history, @remix-run/router) keeps { usr, key, idx } in
// each entry's history.state and reads its position back from there on every
// change, so an entry written in that form is one it treats as its own. The
// public way to put an entry underneath the current one, navigating to the calls
// list and back, would show the calls list for a moment and shrink the call into
// the corner and out again.
//
// historyGuard.test.ts runs this against the real router, so an upgrade that
// changes the form fails there rather than quietly breaking Back.

interface RouterEntry {
  usr?: unknown;
  key?: string;
  idx?: number;
}

/** Whether the current entry is the first this tab's router has: Back from it leaves the app. */
export function isFirstEntry(history: History = window.history): boolean {
  const state = history.state as RouterEntry | null;
  return !!state && state.idx === 0;
}

/**
 * Puts an entry for `underneath` below the current one, which must be the first,
 * so that Back goes there instead of out of the app. The page on screen does not
 * change. Says whether it did.
 */
export function putEntryUnderneath(underneath: string, history: History = window.history, location: Location = window.location): boolean {
  const state = history.state as RouterEntry | null;
  if (!state || state.idx !== 0) return false;
  const here = location.pathname + location.search + location.hash;
  try {
    history.replaceState({ usr: null, key: Math.random().toString(36).slice(2, 10), idx: 0 }, '', underneath);
    history.pushState({ ...state, idx: 1 }, '', here);
    return true;
  } catch {
    // A browser limiting history writes: Back then leaves, as it always did.
    return false;
  }
}

/** The calls list, under a call's page opened as the first page of the tab. */
export const putCallsListUnderneath = () => putEntryUnderneath('/calls');

type GuardEntry = RouterEntry & { callGuard?: boolean };

/** Whether the current entry is the one pushGuardEntry put on top. */
export function isGuardEntry(history: History = window.history): boolean {
  return (history.state as GuardEntry | null)?.callGuard === true;
}

/**
 * Puts a second entry for the page on screen on top of the current one, marked
 * as a guard, so that Back takes it off and changes nothing on screen, and the
 * page can ask before going anywhere. Written as the router's next entry, which
 * it then reads as its own. Says whether it did; not twice in a row.
 */
export function pushGuardEntry(history: History = window.history, location: Location = window.location): boolean {
  if (isGuardEntry(history)) return false;
  const state = history.state as RouterEntry | null;
  const here = location.pathname + location.search + location.hash;
  try {
    const entry: GuardEntry = {
      usr: state?.usr ?? null,
      key: Math.random().toString(36).slice(2, 10),
      idx: typeof state?.idx === 'number' ? state.idx + 1 : 1,
      callGuard: true,
    };
    history.pushState(entry, '', here);
    return true;
  } catch {
    return false;
  }
}
