import { useSyncExternalStore } from 'react';
import { emptyLearned, learn, type Learned, type Use } from './engine';

/**
 * What a person's word suggestions have learned, kept in this browser and sent
 * nowhere. It is under their own user id, so somebody else signing in here is
 * never offered it, and it stays when they sign out so it is there when they
 * come back (the owner's decision); Settings can turn it off or clear it.
 */
const ON_KEY = 'teamup.wordSuggestions';
const keyOf = (userId: string) => `teamup.words.${userId}`;

type StoredUse = [count: number, day: number, form?: string];
interface Stored {
  v: 1;
  words: Array<[string, StoredUse]>;
  pairs: Array<[string, Array<[string, StoredUse]>]>;
}

const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
/** What was last read or written, by user; all there is where storage is refused. */
const held = new Map<string, Learned>();
let chosen: boolean | null = null;

const pack = (u: Use): StoredUse => (u.form ? [u.count, u.day, u.form] : [u.count, u.day]);

export function serialize(known: Learned): string {
  const stored: Stored = {
    v: 1,
    words: [...known.words].map(([w, u]) => [w, pack(u)]),
    pairs: [...known.pairs].map(([w, after]) => [w, [...after].map(([n, u]): [string, StoredUse] => [n, pack(u)])]),
  };
  return JSON.stringify(stored);
}

/** What was stored, or nothing at all if it cannot be read. */
export function parse(raw: string | null): Learned {
  if (!raw) return emptyLearned();
  const unpack = ([count, day, form]: StoredUse): Use => {
    if (typeof count !== 'number' || typeof day !== 'number') throw new Error('not a use');
    return { count, day, ...(typeof form === 'string' ? { form } : {}) };
  };
  try {
    const stored = JSON.parse(raw) as Stored;
    if (stored.v !== 1) return emptyLearned();
    return {
      words: new Map(stored.words.map(([w, u]) => [String(w), unpack(u)])),
      pairs: new Map(
        stored.pairs.map(([w, after]) => [String(w), new Map(after.map(([n, u]) => [String(n), unpack(u)]))])
      ),
    };
  } catch {
    return emptyLearned();
  }
}

function read(userId: string): Learned {
  try {
    return parse(localStorage.getItem(keyOf(userId)));
  } catch {
    return held.get(userId) ?? emptyLearned();
  }
}

export function learnedOf(userId: string): Learned {
  let known = held.get(userId);
  if (!known) {
    known = read(userId);
    held.set(userId, known);
  }
  return known;
}

/** Learns from a message they sent. Read afresh first: another tab may have learned since. */
export function learnFrom(userId: string, message: string, now = Date.now()) {
  if (!suggestionsOn()) return;
  const known = learn(read(userId), message, now);
  held.set(userId, known);
  try {
    localStorage.setItem(keyOf(userId), serialize(known));
  } catch {
    // Refused or full: this tab still remembers.
  }
  changed();
}

/** Forgets everything learned for this person in this browser. */
export function forgetWords(userId: string) {
  held.set(userId, emptyLearned());
  try {
    localStorage.removeItem(keyOf(userId));
  } catch {
    // Then nothing was kept there either.
  }
  changed();
}

export function suggestionsOn(): boolean {
  try {
    return localStorage.getItem(ON_KEY) !== 'off';
  } catch {
    return chosen ?? true;
  }
}

export function setSuggestions(on: boolean) {
  chosen = on;
  try {
    if (on) localStorage.removeItem(ON_KEY);
    else localStorage.setItem(ON_KEY, 'off');
  } catch {
    // Not remembered, but this tab keeps to it.
  }
  changed();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  const onStorage = (e: StorageEvent) => {
    if (e.key === null || e.key === ON_KEY || e.key.startsWith(keyOf(''))) {
      // Another tab learned something, or cleared it.
      held.clear();
      listener();
    }
  };
  window.addEventListener('storage', onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener('storage', onStorage);
  };
}

export function useSuggestionsOn(): boolean {
  return useSyncExternalStore(subscribe, suggestionsOn, () => true);
}

const NOTHING = emptyLearned();

export function useLearned(userId: string | undefined): Learned {
  return useSyncExternalStore(subscribe, () => (userId ? learnedOf(userId) : NOTHING), () => NOTHING);
}
