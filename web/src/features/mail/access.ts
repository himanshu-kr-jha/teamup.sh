/**
 * Audited access and leavers in the web (.scratch/mail/spec.md, section 8):
 * what the "Read a mailbox" form asks for, the words it and the red band use,
 * and how the audit list sums up what was read. Pure: no React, no requests.
 */
import { format, isSameDay, parseISO } from 'date-fns';

/** The fewest characters a reason may have; the server holds the same number. */
export const REASON_MIN = 10;

/** The longest a reason may be, so a paste cannot grow without end. */
export const REASON_MAX = 1000;

/** How long an opened mailbox stays open: 1 hour to 7 days. */
export const ACCESS_CHOICES = [
  { label: '1 hour', hours: 1 },
  { label: '1 day', hours: 24 },
  { label: '7 days', hours: 168 },
] as const;

export type AccessHours = (typeof ACCESS_CHOICES)[number]['hours'];

/** The length of a reason as a person counts it: without the spaces around it, in letters rather than code units. */
export function reasonLength(reason: string): number {
  return [...reason.trim()].length;
}

/** The line under the Reason box: how many more characters it needs, or that it is enough. */
export function reasonHelp(reason: string): string {
  const n = reasonLength(reason);
  if (n === 0) return `Say why, in at least ${REASON_MIN} characters. It is kept with the opening for good.`;
  if (n < REASON_MIN) return `${n} of ${REASON_MIN} characters. ${REASON_MIN - n} more, please.`;
  if (n > REASON_MAX) return `${n} characters. Keep it to ${REASON_MAX}.`;
  return `${n} characters.`;
}

/** Why the form cannot be sent yet, or '' when it can. */
export function accessProblem(f: { userId: string; reason: string }): string {
  if (!f.userId) return 'Choose whose mailbox to read.';
  const n = reasonLength(f.reason);
  if (n < REASON_MIN) return `Write a reason of at least ${REASON_MIN} characters.`;
  if (n > REASON_MAX) return `Keep the reason to ${REASON_MAX} characters.`;
  return '';
}

/** The first word of a name: how the confirmation says who is not told. */
export function firstName(name: string): string {
  return name.trim().split(/\s+/)[0] || 'They';
}

/** The sentence the person confirms before a mailbox opens. */
export function confirmSentence(name: string): string {
  return `Opening ${name}'s mail is recorded permanently with your reason. ${firstName(name)} is not told.`;
}

/** The red band over a mailbox opened this way. */
export function bandText(name: string): string {
  return `You are reading ${name}'s mail. This is recorded.`;
}

/** A box's person without the words the list may already have added to it. */
export function bareName(name: string): string {
  return name.replace(/\s*\((?:read-only|left)\)\s*$/i, '').trim();
}

/** What a box is called where mailboxes are listed, which says it is read-only or that the person has left. */
export function accessTitle(kind: 'access' | 'left', name: string): string {
  return `${bareName(name)} (${kind === 'access' ? 'read-only' : 'left'})`;
}

/** "until 14:30" today, "until 27 Dec, 14:30" another day, "ended" once it has. */
export function untilWords(until: string | undefined, now: Date = new Date()): string {
  if (!until) return '';
  const at = parseISO(until);
  if (Number.isNaN(at.getTime())) return '';
  if (at.getTime() <= now.getTime()) return 'ended';
  return isSameDay(at, now) ? `until ${format(at, 'HH:mm')}` : `until ${format(at, 'd MMM, HH:mm')}`;
}

/** One thing done in an opened mailbox, as the audit list gives it. */
export interface AccessAction {
  kind: 'read' | 'searched' | 'downloaded';
  /** The conversation's subject, what was searched for, or the attachment's name. */
  what: string;
  at: string;
}

/** One opening in the audit list, with what was read during it. */
export interface AccessEntry {
  id: string;
  /** Who opened it. */
  actorName: string;
  /** Whose mailbox. */
  mailboxName: string;
  reason: string;
  startedAt: string;
  until: string;
  actions: AccessAction[];
}

function count(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** "3 conversations read, 1 search, 1 attachment downloaded", or "Nothing read" when the box was opened and left alone. */
export function actionsSummary(actions: AccessAction[]): string {
  const read = actions.filter((a) => a.kind === 'read').length;
  const searched = actions.filter((a) => a.kind === 'searched').length;
  const got = actions.filter((a) => a.kind === 'downloaded').length;
  if (read === 0 && searched === 0 && got === 0) return 'Nothing read';
  return [
    read > 0 && `${count(read, 'conversation', 'conversations')} read`,
    searched > 0 && count(searched, 'search', 'searches'),
    got > 0 && `${count(got, 'attachment', 'attachments')} downloaded`,
  ]
    .filter(Boolean)
    .join(', ');
}

/** A day and time for the list: "26 Dec 2026, 14:30". */
export function whenWords(iso: string): string {
  const at = parseISO(iso);
  return Number.isNaN(at.getTime()) ? '' : format(at, 'd MMM yyyy, HH:mm');
}

/** Newest opening first, whatever order the list came in. */
export function newestFirst(entries: AccessEntry[]): AccessEntry[] {
  return [...entries].sort((a, b) => b.startedAt.localeCompare(a.startedAt));
}

/** How the person leaving is said to be dealt with: the three choices of "Their mail". */
export type LeaverMode = 'forward' | 'keep' | 'close';

export const LEAVER_DEFAULT: LeaverMode = 'forward';

/** The three choices, in the spec's words; `receiver` is who gets or reads the mail. */
export function leaverChoices(receiver: string): Array<{ mode: LeaverMode; label: string }> {
  const who = receiver.trim() || 'the receiver';
  return [
    { mode: 'forward', label: `Forward new mail to ${who} for 30 days, with an automatic reply, then keep it read-only for them` },
    { mode: 'keep', label: `Keep receiving, read-only for ${who}` },
    { mode: 'close', label: 'Stop receiving' },
  ];
}

/** The query of DELETE /users/:id for a person with a mailbox; "Stop receiving" has no receiver to name. */
export function leaverParams(mode: LeaverMode, receiverId: string): { mail: LeaverMode; mailTo?: string } {
  return mode === 'close' || !receiverId ? { mail: mode } : { mail: mode, mailTo: receiverId };
}
