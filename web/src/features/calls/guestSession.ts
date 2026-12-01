/**
 * What a guest's browser remembers between visits: the name they gave, and,
 * per link, the key that lets them back into a meeting they joined without the
 * passcode. All of it is a convenience; private mode simply asks again.
 */

const NAME_KEY = 'teamup.guestName';

export function rememberedName(): string {
  try {
    return localStorage.getItem(NAME_KEY) ?? '';
  } catch {
    return '';
  }
}

export function rememberName(name: string) {
  try {
    localStorage.setItem(NAME_KEY, name);
  } catch {
    // Private mode: they type it again next time.
  }
}

/** The key the server gave, and the name it was given under. */
export type Saved = { key: string; name: string };
const savedKey = (token: string) => `teamup.guest.${token}`;

export function savedJoin(token: string): Saved | null {
  try {
    const raw = localStorage.getItem(savedKey(token));
    const saved = raw ? (JSON.parse(raw) as Saved) : null;
    return saved?.key && saved.name ? saved : null;
  } catch {
    return null;
  }
}

export function saveJoin(token: string, saved: Saved | null) {
  try {
    if (saved) localStorage.setItem(savedKey(token), JSON.stringify(saved));
    else localStorage.removeItem(savedKey(token));
  } catch {
    // Private mode: they type the passcode again next time.
  }
}
