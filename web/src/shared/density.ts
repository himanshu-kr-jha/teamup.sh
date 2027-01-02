import { useSyncExternalStore } from 'react';

/**
 * How much fits on screen: Comfortable (16 px text, the default) or Compact
 * (14 px). A personal choice, kept in this browser for each person who signs
 * in on it; tokens.css reacts to data-density="compact" on <html>.
 *
 * The inline script in index.html puts the last choice made here on the page
 * before the first paint, from the `density` key; density.test.ts keeps the
 * two in step.
 */
export type Density = 'comfortable' | 'compact';

const personKey = (userId: string) => `density:${userId}`;
const LAST_KEY = 'density';

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // A browser that keeps nothing still shows the choice until the page reloads.
  }
}

const listeners = new Set<() => void>();

/** The density this person chose in this browser, Comfortable if they never did. */
export function savedDensity(userId: string | undefined): Density {
  if (!userId) return pending ?? 'comfortable';
  return read(personKey(userId)) === 'compact' ? 'compact' : 'comfortable';
}

/** A choice made before the person was known (Settings opened while they load): kept for them once they are. */
let pending: Density | null = null;

/** Puts a choice on the page at once; saved for the person now, or as soon as they are known. */
export function chooseDensity(userId: string | undefined, density: Density) {
  if (userId) {
    setDensity(userId, density);
    return;
  }
  pending = density;
  show(density);
}

/** Saves a choice made before the person was known, once they are. */
export function adoptPendingDensity(userId: string | undefined) {
  if (!userId || !pending) return;
  const choice = pending;
  pending = null;
  setDensity(userId, choice);
}

function show(density: Density) {
  if (density === 'compact') document.documentElement.dataset.density = 'compact';
  else delete document.documentElement.dataset.density;
  // What the page starts with next time, before anybody is known.
  write(LAST_KEY, density);
  listeners.forEach((l) => l());
}

/** Puts this person's choice on the page: called when somebody signs in. */
export function applyDensity(userId: string | undefined) {
  show(savedDensity(userId));
}

/** Saves this person's choice and puts it on the page at once. */
export function setDensity(userId: string, density: Density) {
  write(personKey(userId), density);
  show(density);
}

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  return () => listeners.delete(onChange);
}

/** This person's density, updated when they change it. */
export function useDensity(userId: string | undefined): Density {
  return useSyncExternalStore(subscribe, () => savedDensity(userId));
}
