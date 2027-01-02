/**
 * The words and rules of TeamUp Mail's screens (.scratch/mail/spec.md, section
 * 3): how a row reads, how a time is said, which messages of a conversation
 * are open, what an empty folder says. Pure: no React, no requests, so each can
 * be tested on its own.
 */
import { format, isThisYear, parseISO } from 'date-fns';
import type { MailInvite } from './invites';
import { formatBytes } from '@/features/storage/storage';

/** Somebody on a message: a name when the mail had one, and always an address. */
export interface Person {
  name?: string;
  address: string;
  /** A sender the server knows as a colleague: their TeamUp picture, this server's own address for it. */
  picture?: string;
  /** A sender the server knows as the organization itself (noreply@, a shared inbox, a team address): shown with its logo. */
  organization?: boolean;
  /** The message claims an address the server knows (a colleague's, the organization's), but the mail server could not confirm it. */
  unconfirmed?: boolean;
}

export type FolderRole = 'inbox' | 'sent' | 'drafts' | 'archive' | 'junk' | 'trash';

/** In the order the folders are listed: the order the spec names them. */
export const FOLDER_ROLES: FolderRole[] = ['inbox', 'sent', 'drafts', 'archive', 'junk', 'trash'];

/** Words for each folder; the junk folder is called Spam wherever people see it. */
export const FOLDER_LABEL: Record<FolderRole, string> = {
  inbox: 'Inbox',
  sent: 'Sent',
  drafts: 'Drafts',
  archive: 'Archive',
  junk: 'Spam',
  trash: 'Trash',
};

/** How long Archive, Trash and Report spam offer Undo. */
export const MAIL_UNDO_MS = 10_000;

/** How often an open screen asks again, in case a live update was missed. */
export const MAIL_REFRESH_MS = 5 * 60 * 1000;

/** The sentence the server gives when the mail engine is down. */
export const MAIL_UNREACHABLE = 'Mail is not reachable just now. Try again in a minute.';

export function isFolderRole(value: string | undefined): value is FolderRole {
  return !!value && (FOLDER_ROLES as string[]).includes(value);
}

/**
 * A folder besides the six, such as one an import of old mail made ("Other folders"): in the address bar as
 * `folder-<the engine's id>`.
 */
export type OtherFolderKey = `folder-${string}`;

/** A folder in the address bar: one of the six by its role, or another by its id. */
export type FolderKey = FolderRole | OtherFolderKey;

export function isOtherFolder(value: string | undefined): value is OtherFolderKey {
  return !!value && value.startsWith('folder-') && value.length > 'folder-'.length;
}

export function isFolderKey(value: string | undefined): value is FolderKey {
  return isFolderRole(value) || isOtherFolder(value);
}

export function otherFolderKey(id: string): OtherFolderKey {
  return `folder-${id}`;
}

/** What the server is told for a folder: its role, or another folder's id. */
export function apiFolder(key: FolderKey): string {
  return isOtherFolder(key) ? key.slice('folder-'.length) : key;
}

/** What a folder is called: one of the six by its label, another by its name (its path, when nested). */
export function folderLabel(key: FolderKey, others?: { id: string; name: string }[]): string {
  if (!isOtherFolder(key)) return FOLDER_LABEL[key];
  return others?.find((f) => f.id === apiFolder(key))?.name ?? 'Folder';
}

/** A row of the list: one conversation. */
export interface ThreadItem {
  id: string;
  subject: string;
  from: Person[];
  snippet: string;
  receivedAt: string;
  unread: boolean;
  hasAttachments: boolean;
  /** How many messages the conversation holds. */
  count: number;
  /** Its messages, oldest first, to act on the row without opening it. */
  messageIds?: string[];
}

export interface MailAttachment {
  id: string;
  name: string;
  type: string;
  size: number;
  /** Whether the server shows it in place; otherwise it downloads. */
  inline?: boolean;
}

/** A message of an opened conversation. */
export interface MailMessage {
  id: string;
  from: Person[] | Person;
  to?: Person[];
  cc?: Person[];
  date: string;
  subject: string;
  html?: string;
  text?: string;
  attachments?: MailAttachment[];
  unread: boolean;
  hasOutsidePictures?: boolean;
  /** The server vouches for the sender's address (DMARC pass, or mail of this server). */
  senderVerified?: boolean;
  /** The date the sender's mail put on it; `date` is when it arrived. */
  sentAt?: string | null;
  /** The calendar invitation this message carries, when it carries one. */
  invite?: MailInvite | null;
}

/** Whoever the server names, as a list: it may send one person or several. */
export function peopleOf(value: Person[] | Person | undefined | null): Person[] {
  if (!value) return [];
  return Array.isArray(value) ? value : [value];
}

/** What somebody is called: their name, or their address when the mail gave none. */
export function personLabel(p: Person | undefined): string {
  if (!p) return '';
  return p.name?.trim() || p.address;
}

/**
 * The sender column of a row: the people in the conversation, each once, as
 * many as fit in words ("Ravi Kumar, Asha Patel +2"), with the conversation's
 * size after it when it holds more than one message.
 */
export function senderLine(from: Person[], count = 1, shown = 2): string {
  const seen = new Set<string>();
  const names: string[] = [];
  for (const p of from) {
    const key = p.address.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    names.push(personLabel(p));
  }
  if (names.length === 0) return 'Unknown sender';
  const head = names.slice(0, shown).join(', ');
  const more = names.length > shown ? ` +${names.length - shown}` : '';
  const size = count > 1 ? ` (${count})` : '';
  return `${head}${more}${size}`;
}

/** The subject of a row, or the words for a mail that had none. */
export function subjectLine(subject: string | undefined): string {
  return subject?.trim() || '(no subject)';
}

/**
 * When a row's mail arrived, as short as it can be said: the time for today,
 * the day and month for this year, the year too before that. Drive says the
 * same.
 */
export function rowTime(iso: string, now: Date = new Date()): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  const sameDay =
    d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
  if (sameDay) return format(d, 'HH:mm');
  return format(d, d.getFullYear() === now.getFullYear() ? 'd MMM' : 'd MMM yyyy');
}

/** A message's time in full, for the top of an opened message. */
export function fullTime(iso: string): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  return format(d, isThisYear(d) ? 'EEE d MMM, HH:mm' : 'EEE d MMM yyyy, HH:mm');
}

/** The dot on an unread row, and what a screen reader says in its place. */
export function unreadDot(item: Pick<ThreadItem, 'unread'>): { shown: boolean; spoken: string } {
  return item.unread ? { shown: true, spoken: 'Unread' } : { shown: false, spoken: '' };
}

/** The paper-clip's words for a screen reader. */
export function attachmentNote(item: Pick<ThreadItem, 'hasAttachments'>): string {
  return item.hasAttachments ? 'Has attachments' : '';
}

/**
 * The words of an empty list. A search says it found nothing; each folder says
 * what it is for. The first four are the spec's; the rest follow their manner.
 */
export function emptyWords(role: FolderKey, searching: boolean): string {
  if (searching) return 'Nothing matches.';
  if (isOtherFolder(role)) return 'Nothing in this folder.';
  switch (role) {
    case 'inbox':
      return 'No mail yet.';
    case 'junk':
      return 'No spam. Spam is deleted after 30 days.';
    case 'trash':
      return 'Trash is empty. Mail in the trash is deleted after 30 days.';
    case 'sent':
      return 'Nothing sent yet.';
    case 'drafts':
      return 'No drafts.';
    case 'archive':
      return 'Nothing archived.';
  }
}

/** Where a folder, or a conversation in it, lives in the address bar. */
export function mailHref(box: string, folder: FolderKey, thread?: string, q?: string): string {
  const base = `/mail/${box}/${folder}${thread ? `/${thread}` : ''}`;
  return q?.trim() ? `${base}?q=${encodeURIComponent(q.trim())}` : base;
}

/** The unread number on Mail's tab, and how a screen reader says it. */
export function mailBadgeSpoken(n: number): string {
  return n === 1 ? '1 unread conversation in Mail' : `${n} unread conversations in Mail`;
}

/** The title of the frame holding a message's body. */
export function frameTitle(from: Person | undefined): string {
  return `Message from ${personLabel(from) || 'unknown sender'}`;
}

/**
 * Which messages of a conversation show their body: the newest, and every
 * unread one. The others are one line each, opened by a click.
 */
export function openMessages(messages: Pick<MailMessage, 'unread'>[]): boolean[] {
  return messages.map((m, i) => i === messages.length - 1 || m.unread);
}

/** A collapsed message's one line: who, and the start of what they said. */
export function collapsedLine(m: Pick<MailMessage, 'from' | 'text' | 'html'>, max = 120): { who: string; said: string } {
  const who = personLabel(peopleOf(m.from)[0]) || 'Unknown sender';
  const plain = (m.text?.trim() ? m.text : stripTags(m.html ?? '')).replace(/\s+/g, ' ').trim();
  return { who, said: plain.length > max ? `${plain.slice(0, max - 1).trimEnd()}…` : plain };
}

export function stripTags(html: string): string {
  return html
    .replace(/<(style|script)[\s\S]*?<\/\1>/gi, ' ')
    .replace(/<[^>]*>/g, ' ')
    .replace(/&nbsp;/g, ' ')
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>');
}

/** Where J and K go: one row along, staying on the first or last row at the ends. */
export function stepCursor(ids: string[], current: string | null | undefined, delta: 1 | -1): string | null {
  if (ids.length === 0) return null;
  const at = current ? ids.indexOf(current) : -1;
  if (at < 0) return delta === 1 ? ids[0] : ids[ids.length - 1];
  return ids[Math.min(ids.length - 1, Math.max(0, at + delta))];
}

/** Where the route can move mail to. */
export type MoveTo = 'archive' | 'inbox' | 'trash' | 'junk' | 'notjunk';

/** What a move is called in the toast that offers to take it back. */
export function movedWords(to: MoveTo): string {
  switch (to) {
    case 'archive':
      return 'Archived.';
    case 'trash':
      return 'Moved to trash.';
    case 'junk':
      return 'Reported as spam.';
    case 'notjunk':
      return 'Moved to Inbox. Not spam.';
    case 'inbox':
      return 'Moved to Inbox.';
  }
}

/** Whether a folder offers Archive; mail already archived, in the trash or in spam has other ways out. */
export function offersArchive(role: FolderKey): boolean {
  return role === 'inbox' || isOtherFolder(role);
}

/**
 * Whether a folder's mail can be moved at all: a move never touches the
 * person's own mail in Sent or Drafts (the server leaves it where it is).
 */
export function offersMoves(role: FolderKey): boolean {
  return role !== 'sent' && role !== 'drafts';
}

/** The filters over the list (MailMain board): every conversation, the unread, those from people, those with files. */
export type ListFilter = 'all' | 'unread' | 'people' | 'attachments';

export const LIST_FILTERS: { key: ListFilter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'unread', label: 'Unread' },
  { key: 'people', label: 'From people' },
  { key: 'attachments', label: 'Attachments' },
];

/** Addresses that machines send from: alerts, notifications, no-reply and the like. */
const AUTOMATIC = /^(no-?reply|do-?not-?reply|notifications?|notify|alerts?|mailer-daemon|postmaster|bounces?|billing|info|news(letter)?|updates?|support|hello)([+.-].*)?@/i;

/** Whether a conversation's newest sender is a person, not a machine or the organization itself. */
export function fromPerson(item: Pick<ThreadItem, 'from'>): boolean {
  const sender = item.from[item.from.length - 1] ?? item.from[0];
  if (!sender) return false;
  if (sender.organization) return false;
  return !AUTOMATIC.test(sender.address);
}

/** The conversations a filter keeps, in their order. */
export function filterThreads(items: ThreadItem[], filter: ListFilter): ThreadItem[] {
  switch (filter) {
    case 'unread':
      return items.filter((t) => t.unread);
    case 'attachments':
      return items.filter((t) => t.hasAttachments);
    case 'people':
      return items.filter(fromPerson);
    default:
      return items;
  }
}

/** Where the open conversation is in the list, "3 of 40", counting the folder's total when known; empty when it is not listed. */
export function positionWords(ids: string[], id: string, total: number): string {
  const at = ids.indexOf(id);
  if (at < 0) return '';
  return `${at + 1} of ${Math.max(total, ids.length).toLocaleString('en')}`;
}

/** The foot of the folder column: how much of the person's space their mail and Drive use (MailMain board). */
export function mailStorageLine(used: number, quota: number | null): string {
  return quota === null ? `Mail and Drive: ${formatBytes(used)} used` : `Mail and Drive: ${formatBytes(used)} of ${formatBytes(quota)}`;
}
