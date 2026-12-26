/**
 * The rules of shared inboxes in Mail (.scratch/mail/spec.md, section 5):
 * who may answer, how the handled line reads, which address Compose offers.
 * Pure: no React and no requests, so each can be tested on its own.
 */
import { format, parseISO } from 'date-fns';

/** What a grant lets somebody do in a shared inbox. */
export type GrantRole = 'read' | 'reply';

export const GRANT_LABEL: Record<GrantRole, string> = {
  read: 'Read',
  reply: 'Read and reply',
};

/** A box as the list of boxes names it, with only what these rules look at. */
export interface BoxKind {
  id: string;
  address?: string;
  /** "access" is somebody's mailbox opened for reading with a reason, "left" the mailbox of somebody who has left. */
  kind?: 'personal' | 'shared' | 'access' | 'left';
  role?: GrantRole;
}

export const isShared = (box: BoxKind | undefined): boolean => box?.kind === 'shared';

/** The person's own mailbox: not a shared inbox, not somebody else's opened or left behind. */
export const isOwn = (box: BoxKind | undefined): boolean => !!box && (box.kind === undefined || box.kind === 'personal');

/** A mailbox opened under audited access (spec section 8): read-only, with nothing changed by reading. */
export const isAccess = (box: BoxKind | undefined): boolean => box?.kind === 'access';

/** Whether the person may answer in this box: always in their own, only with a reply grant in a shared one, never in one that is read-only for them. */
export function mayAnswer(box: BoxKind | undefined): boolean {
  if (!box) return false;
  if (box.kind === 'access' || box.kind === 'left') return false;
  return !isShared(box) || box.role === 'reply';
}

/** Whether the person may archive, move, flag or mark mail in this box: not in one opened for reading, where nothing is touched. */
export const mayTidy = (box: BoxKind | undefined): boolean => !!box && !isAccess(box);

/** Who answered or handled a conversation, as the server says it. */
export interface Handled {
  state: 'replied' | 'handled';
  /** The person's name ("a former member" once their account is gone). */
  byName: string;
  /** When, as an ISO time. */
  at: string;
}

/** "Replied by Asha Patel, 14:05" or "Handled by Ravi Kumar". */
export function handledLine(h: Handled | null | undefined): string {
  if (!h) return '';
  const who = h.byName.trim() || 'somebody';
  if (h.state === 'handled') return `Handled by ${who}`;
  const at = parseISO(h.at);
  return Number.isNaN(at.getTime()) ? `Replied by ${who}` : `Replied by ${who}, ${format(at, 'HH:mm')}`;
}

/** The addresses Compose's From offers: the main ones first, then each shared address the person may reply as, each once. */
export function fromChoices(options: string[], boxes: BoxKind[]): string[] {
  const seen = new Set(options.map((a) => a.toLowerCase()));
  const out = [...options];
  for (const b of boxes) {
    if (!isShared(b) || b.role !== 'reply' || !b.address) continue;
    if (seen.has(b.address.toLowerCase())) continue;
    seen.add(b.address.toLowerCase());
    out.push(b.address);
  }
  return out;
}

/** The unread count of the sidebar badge: the person's own mailbox only, never a shared inbox. */
export function ownUnread(
  counts: { total: number; boxes?: Array<{ id: string; unread: number }> } | undefined,
  ownId: string | undefined
): number {
  // Only the person's own mailbox: without one, or without a word on it, nothing counts.
  if (!counts || !ownId || !counts.boxes) return 0;
  return counts.boxes.find((b) => b.id === ownId)?.unread ?? 0;
}

/** One grant row as the editor holds it, and as the server takes it. */
export interface GrantInput {
  userId?: string;
  teamId?: string;
  role: GrantRole;
}

/** The people on an alias must be at least one, each once. */
export function aliasPeopleProblem(ids: string[]): string {
  if (ids.length === 0) return 'Choose at least one person.';
  return new Set(ids).size === ids.length ? '' : 'Each person may be added only once.';
}

/** The local part of an address, trimmed and lower case; empty when it holds an "@" or a space. */
export function cleanLocalPart(text: string): string {
  const t = text.trim().toLowerCase();
  return /[@\s]/.test(t) ? '' : t;
}

/** Whether the person can write a new message at all: from their own mailbox, or from a shared inbox they may reply from. */
export function canWrite(boxes: BoxKind[]): boolean {
  return boxes.some((b) => isOwn(b) || (isShared(b) && b.role === 'reply'));
}

/**
 * The box a new message started while looking at `here` is written in: a shared inbox the person may reply
 * from is its own; anywhere else it is the person's own mailbox, or failing that the first shared inbox they
 * may reply from.
 */
export function newMessageBox<B extends BoxKind>(here: B | undefined, boxes: B[]): B | undefined {
  if (here && isShared(here) && here.role === 'reply') return here;
  return boxes.find(isOwn) ?? boxes.find((b) => isShared(b) && b.role === 'reply');
}
