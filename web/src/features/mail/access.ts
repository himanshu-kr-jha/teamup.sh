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

/** One thing done in an opened or left mailbox, as the audit list gives it. */
export interface AccessAction {
  kind: 'read' | 'listed' | 'searched' | 'downloaded' | 'changed' | 'copied' | 'ended';
  /**
   * The conversation's subject (read), the folder (listed), what was searched for, the attachment's name, the change
   * ("read", "unread", "move:archive", "restore"), where it was copied ("task", "chat", "drive"), or why it ended.
   */
  what: string;
  at: string;
  /** The conversations a listed or searched page showed. */
  subjects?: string[];
}

/** One opening in the audit list, or one receiver's reading of a leaver's mailbox, with what was done in it. */
export interface AccessEntry {
  id: string;
  /** "access" for an opening, "left" for a receiver reading a leaver's mailbox (no reason; startedAt and until are its first and last action). */
  kind?: 'access' | 'left';
  /** The session, which End now ends (openings only). */
  sessionId?: string;
  /** Who opened it, or the receiver. */
  actorId?: string;
  actorName: string;
  /** Whose mailbox. */
  mailboxName: string;
  reason: string;
  startedAt: string;
  until: string;
  /** Whether the opening is still open. */
  active?: boolean;
  actions: AccessAction[];
  /** Older actions not listed. */
  moreActions?: number;
}

/** What the entry says happened: "Lena opened Asha's mailbox", or "Ravi read Leo's mail (left)". */
export function entryTitle(e: AccessEntry): { actor: string; verb: string; mailbox: string; tail: string } {
  return e.kind === 'left'
    ? { actor: e.actorName, verb: 'read', mailbox: e.mailboxName, tail: "'s mail (left)" }
    : { actor: e.actorName, verb: 'opened', mailbox: e.mailboxName, tail: "'s mailbox" };
}

const FOLDERS: Record<string, string> = { inbox: 'Inbox', sent: 'Sent', drafts: 'Drafts', archive: 'Archive', trash: 'Trash', junk: 'Spam' };

/** One action in words: "Read Q3 numbers", "Listed 12 conversations in Inbox", "Moved to Archive". */
export function actionWords(a: AccessAction): string {
  const what = a.what || 'Untitled';
  switch (a.kind) {
    case 'read':
      return `Read ${what}`;
    case 'listed': {
      const n = a.subjects?.length ?? 0;
      return `Listed ${count(n, 'conversation', 'conversations')} in ${a.what || 'Inbox'}`;
    }
    case 'searched':
      return `Searched for ${what}`;
    case 'downloaded':
      return `Downloaded ${what}`;
    case 'changed': {
      if (a.what === 'read') return 'Marked read';
      if (a.what === 'unread') return 'Marked unread';
      if (a.what === 'restore') return 'Put messages back';
      if (a.what.startsWith('move:')) {
        const to = a.what.slice(5);
        if (to === 'junk') return 'Marked as spam';
        if (to === 'notjunk') return 'Marked as not spam';
        return `Moved to ${FOLDERS[to] ?? to}`;
      }
      return `Changed: ${what}`;
    }
    case 'copied':
      return a.what === 'task' ? 'Made a task from a message' : a.what === 'chat' ? 'Shared a message to chat' : 'Saved attachments to Drive';
    case 'ended':
      return a.what === 'permission removed' ? 'Ended: the permission was taken away' : 'Ended early';
  }
  return what;
}

function count(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** "3 conversations read, 2 pages listed, 1 search, 1 attachment downloaded, 1 change", or "Nothing read" when the box was opened and left alone. */
export function actionsSummary(actions: AccessAction[]): string {
  const n = (kind: AccessAction['kind']) => actions.filter((a) => a.kind === kind).length;
  const read = n('read');
  const listed = n('listed');
  const searched = n('searched');
  const got = n('downloaded');
  const changed = n('changed') + n('copied');
  if (read + listed + searched + got + changed === 0) return 'Nothing read';
  return [
    read > 0 && `${count(read, 'conversation', 'conversations')} read`,
    listed > 0 && `${count(listed, 'page', 'pages')} listed`,
    searched > 0 && count(searched, 'search', 'searches'),
    got > 0 && `${count(got, 'attachment', 'attachments')} downloaded`,
    changed > 0 && count(changed, 'change', 'changes'),
  ]
    .filter(Boolean)
    .join(', ');
}

/** A day and time for the list: "26 Dec 2026, 14:30". */
export function whenWords(iso: string): string {
  const at = parseISO(iso);
  return Number.isNaN(at.getTime()) ? '' : format(at, 'd MMM yyyy, HH:mm');
}

/** When an entry last happened, for the order: an opening when it was made, a receiver's reading at its latest action. */
function entryAt(e: AccessEntry): string {
  return e.kind === 'left' ? e.until : e.startedAt;
}

/** Newest first, whatever order the list came in. */
export function newestFirst(entries: AccessEntry[]): AccessEntry[] {
  return [...entries].sort((a, b) => entryAt(b).localeCompare(entryAt(a)));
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

/** What an ended opening says in place of the mailbox. */
export function endedSentence(name: string): string {
  return `Your access to ${name || 'that'}'s mail has ended.`;
}

const OPENED_KEY = 'teamup.mail.opened';

/** Remembers the mailboxes opened for reading this session, by id, so that once one has ended the page can still say whose it was. */
export function rememberOpened(boxes: Array<{ id: string; kind?: string; name?: string; address?: string }>): void {
  try {
    const known = JSON.parse(sessionStorage.getItem(OPENED_KEY) ?? '{}') as Record<string, string>;
    let changed = false;
    for (const b of boxes) {
      if (b.kind === 'access' && known[b.id] !== bareName(b.name || b.address || '')) {
        known[b.id] = bareName(b.name || b.address || '');
        changed = true;
      }
    }
    if (changed) sessionStorage.setItem(OPENED_KEY, JSON.stringify(known));
  } catch {
    // Storage refused: the page then only says the mailbox is gone.
  }
}

/** The name of a mailbox opened for reading this session that is no longer listed, or ''. */
export function endedAccessName(boxId: string | undefined): string {
  if (!boxId) return '';
  try {
    return (JSON.parse(sessionStorage.getItem(OPENED_KEY) ?? '{}') as Record<string, string>)[boxId] ?? '';
  } catch {
    return '';
  }
}

/** Whether an opening's time is over. */
export function accessOver(until: string | undefined, now: Date = new Date()): boolean {
  if (!until) return false;
  const at = parseISO(until);
  return !Number.isNaN(at.getTime()) && at.getTime() <= now.getTime();
}
