// The call this tab is in, kept across a reload so the reload does not drop it.
//
// A refresh, by accident or to get past a stuck page, used to put you out of the
// call and in front of the screen before it, with the others watching you leave.
// The call is written down here, per tab, while you are in it, and a reload soon
// after goes straight back in with the microphone and camera as they were. The
// LiveKit token is not kept: coming back asks for a new one, which is also how
// a call that ended meanwhile, or that you were removed from, says so.
//
// A guest (somebody in a meeting by its guest link, with no account) is kept the
// same way, under a key of its own: which link, and the key that lets this
// browser back in as the same guest instead of a name and passcode.

import type { BackgroundChoice } from './background';

/** How long after the page went away a reload still goes back into the call. */
export const REJOIN_WITHIN_MS = 2 * 60_000;

/** How often the time on it is brought up to date while in the call. */
export const REMEMBER_EVERY_MS = 10_000;

/** The microphone, camera and devices a call was in with, as either kind of memory keeps them. */
export interface CallMedia {
  mic: boolean;
  camera: boolean;
  audioInput?: string;
  videoInput?: string;
  audioOutput?: string;
  background?: BackgroundChoice;
}

export interface CallMemory extends CallMedia {
  /** Whose call it is: somebody else signing in on this tab does not join it. */
  userId: string;
  callId: string;
  /** A day of a standing meeting, whose room nobody answers knocks from. */
  standing: boolean;
  /** A second camera (companion mode): it comes back as one, and is not asked again. */
  companion?: boolean;
  /** Whether its sound was off. */
  soundOff?: boolean;
  /** When it was last written, in milliseconds since 1970. */
  at: number;
}

/** A guest's meeting, kept across a reload as a member's call is. */
export interface GuestCallMemory extends CallMedia {
  /** The guest link's token: the meeting, and the page it is on. */
  link: string;
  /** The key that lets this guest back in as themselves, without name or passcode. */
  key: string;
  /** When it was last written, in milliseconds since 1970. */
  at: number;
}

const KEY = 'teamup.call.current';
const GUEST_KEY = 'teamup.guestCall.current';

const text = (value: unknown, max = 256): string | undefined =>
  typeof value === 'string' && value ? value.slice(0, max) : undefined;

const time = (value: unknown): number | undefined => (typeof value === 'number' && Number.isFinite(value) ? value : undefined);

/** Only the shapes background.ts writes; it checks the rest (a picture that exists) itself. */
function background(value: unknown): BackgroundChoice | undefined {
  if (!value || typeof value !== 'object') return undefined;
  const v = value as { kind?: unknown; strength?: unknown; id?: unknown; theme?: unknown };
  if (v.kind === 'none') return { kind: 'none' };
  if (v.kind === 'blur' && (v.strength === 'light' || v.strength === 'strong')) return { kind: 'blur', strength: v.strength };
  const id = text(v.id, 64);
  if (v.kind === 'picture' && id) return { kind: 'picture', id };
  if (v.kind === 'company' && (v.theme === 'dark' || v.theme === 'light')) return { kind: 'company', theme: v.theme };
  return undefined;
}

function media(m: Record<string, unknown>): CallMedia {
  return {
    mic: m.mic === true,
    camera: m.camera === true,
    audioInput: text(m.audioInput),
    videoInput: text(m.videoInput),
    audioOutput: text(m.audioOutput),
    background: background(m.background),
  };
}

/** The stored text as an object, or nothing. */
function object(raw: string | null): Record<string, unknown> | null {
  if (!raw) return null;
  try {
    const m = JSON.parse(raw) as unknown;
    return m && typeof m === 'object' && !Array.isArray(m) ? (m as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

/** What was stored, made safe: anything not as written reads as nothing. */
export function parseCallMemory(raw: string | null): CallMemory | null {
  const m = object(raw);
  if (!m) return null;
  const userId = text(m.userId, 64);
  const callId = text(m.callId, 64);
  const at = time(m.at);
  if (!userId || !callId || at === undefined) return null;
  return {
    userId,
    callId,
    standing: m.standing === true,
    ...(m.companion === true && { companion: true, soundOff: m.soundOff !== false }),
    ...media(m),
    at,
  };
}

/** What was stored for a guest, made safe: anything not as written reads as nothing. */
export function parseGuestCallMemory(raw: string | null): GuestCallMemory | null {
  const m = object(raw);
  if (!m) return null;
  const link = text(m.link, 128);
  const key = text(m.key, 128);
  const at = time(m.at);
  if (!link || !key || at === undefined) return null;
  return { link, key, ...media(m), at };
}

type RecallOptions = { reloaded?: boolean; storage?: Pick<Storage, 'getItem'> };

/** What is stored under a key, if this page is a reload; storage that refuses reads as nothing. */
function reloadedItem(key: string, options: RecallOptions): string | null {
  const { reloaded = wasReloaded(), storage = safeStorage() } = options;
  if (!reloaded || !storage) return null;
  try {
    return storage.getItem(key);
  } catch {
    return null;
  }
}

/** Whether a memory written at `at` is still recent enough, at `now`, to go back in by. */
function recent(at: number, now: number): boolean {
  // A clock set back since is no reason to trust it.
  return now >= at - 5_000 && now - at <= REJOIN_WITHIN_MS;
}

/**
 * The call to go back into, if this page is a reload of one you were in moments
 * ago as this person. Anything else, a new tab, a duplicated one, a link
 * followed, or a reload long after, starts afresh.
 */
export function recallCall(userId: string | undefined, now: number, options: RecallOptions = {}): CallMemory | null {
  if (!userId) return null;
  const memory = parseCallMemory(reloadedItem(KEY, options));
  if (!memory || memory.userId !== userId || !recent(memory.at, now)) return null;
  return memory;
}

/**
 * The meeting to go back into as a guest, if this page is a reload of that
 * meeting's guest page moments after being in it. A new tab, a duplicated one
 * (which, being the same guest, would put the first one out), another meeting's
 * link, or a reload long after, starts afresh.
 */
export function recallGuestCall(link: string, now: number, options: RecallOptions = {}): GuestCallMemory | null {
  if (!link) return null;
  const memory = parseGuestCallMemory(reloadedItem(GUEST_KEY, options));
  if (!memory || memory.link !== link || !recent(memory.at, now)) return null;
  return memory;
}

/** Writes down the call this tab is in. Not kept where storage is refused; then a reload simply starts afresh. */
export function rememberCall(memory: CallMemory, storage: Pick<Storage, 'setItem'> | undefined = safeStorage()): void {
  put(KEY, memory, storage);
}

/** Writes down the meeting this tab is in as a guest. */
export function rememberGuestCall(memory: GuestCallMemory, storage: Pick<Storage, 'setItem'> | undefined = safeStorage()): void {
  put(GUEST_KEY, memory, storage);
}

/** Forgets it: you left, the call ended, you were removed, or coming back failed. */
export function forgetCall(storage: Pick<Storage, 'removeItem'> | undefined = safeStorage()): void {
  remove(KEY, storage);
}

/** Forgets a guest's meeting: they left, were removed, it ended, or coming back failed. */
export function forgetGuestCall(storage: Pick<Storage, 'removeItem'> | undefined = safeStorage()): void {
  remove(GUEST_KEY, storage);
}

function put(key: string, value: unknown, storage: Pick<Storage, 'setItem'> | undefined): void {
  if (!storage) return;
  try {
    storage.setItem(key, JSON.stringify(value));
  } catch {
    // Private browsing, or storage full.
  }
}

function remove(key: string, storage: Pick<Storage, 'removeItem'> | undefined): void {
  if (!storage) return;
  try {
    storage.removeItem(key);
  } catch {
    // Nothing kept to forget.
  }
}

/**
 * Whether this page was loaded by a reload. A duplicated tab copies this tab's
 * storage too, and it must not take the call over from the tab it came from.
 */
export function wasReloaded(): boolean {
  try {
    const entry = performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming | undefined;
    return entry?.type === 'reload';
  } catch {
    return false;
  }
}

function safeStorage(): Storage | undefined {
  try {
    return typeof sessionStorage === 'undefined' ? undefined : sessionStorage;
  } catch {
    return undefined;
  }
}
