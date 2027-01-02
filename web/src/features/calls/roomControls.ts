/**
 * What the server tells a room about Mute everyone and reactions
 * (internal/calls/room_controls.go). Both come only from the server, so a
 * packet another participant sent on these topics is ignored.
 */

export const MUTED_TOPIC = 'teamup.muted';
export const REACTION_TOPIC = 'teamup.reaction';

/** The reactions offered, the same six the server accepts. */
export const REACTIONS = ['👍', '👏', '❤️', '😂', '😮', '🎉'] as const;

/** How long a reaction floats over a tile. */
export const REACTION_SHOWN_MS = 4000;

/** At most this many of one person's reactions float at once. */
const PER_PERSON = 5;

function read(payload: Uint8Array): Record<string, unknown> | null {
  try {
    const v: unknown = JSON.parse(new TextDecoder().decode(payload));
    return v && typeof v === 'object' ? (v as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

/**
 * The toast for somebody muted by the host: who did it, and that their mic is
 * theirs to turn back on. Null for whoever pressed it, and for anything that
 * did not come from the server.
 */
export function mutedNotice(payload: Uint8Array, from: { identity: string } | undefined, topic: string | undefined, me: string): string | null {
  if (topic !== MUTED_TOPIC || from) return null;
  const p = read(payload);
  if (!p || p.everyone !== true) return null;
  if (String(p.byId ?? '') === me) return null;
  const by = String(p.by ?? '').trim() || 'The host';
  return `${by} muted everyone. Turn your mic back on when you want to speak.`;
}

export interface Reaction {
  userId: string;
  name: string;
  emoji: string;
}

/** A reaction the server sent, or null. */
export function reactionFromPacket(payload: Uint8Array, from: { identity: string } | undefined, topic: string | undefined): Reaction | null {
  if (topic !== REACTION_TOPIC || from) return null;
  const p = read(payload);
  if (!p) return null;
  const userId = String(p.userId ?? '');
  const emoji = String(p.emoji ?? '');
  if (!userId || !(REACTIONS as readonly string[]).includes(emoji)) return null;
  return { userId, name: String(p.name ?? ''), emoji };
}

export interface Floating extends Reaction {
  key: string;
  at: number;
  /** Where across the tile it rises, 0 to 1, so several do not stack. */
  drift: number;
}

let counter = 0;

/** The floating reactions with one more, keeping only a few of each person's. */
export function addFloating(list: Floating[], r: Reaction, now: number): Floating[] {
  counter += 1;
  const next = [...liveFloating(list, now), { ...r, at: now, key: `${now}-${counter}`, drift: (counter * 0.37) % 1 }];
  const theirs = next.filter((f) => f.userId === r.userId);
  if (theirs.length <= PER_PERSON) return next;
  const drop = new Set(theirs.slice(0, theirs.length - PER_PERSON).map((f) => f.key));
  return next.filter((f) => !drop.has(f.key));
}

/** The reactions still floating now. */
export function liveFloating(list: Floating[], now: number): Floating[] {
  return list.filter((f) => now - f.at <= REACTION_SHOWN_MS);
}
