/**
 * Mail and the rest of TeamUp (.scratch/mail/spec.md, section 6): the words a
 * task made from a mail starts with, the card a shared mail is in a chat, and
 * where a task's source opens. Pure: no React, no requests.
 */
import { format, parseISO } from 'date-fns';
import { mailHref, stripTags, subjectLine, type FolderRole, type MailMessage, type Person } from './list';

/** The most a chat card says of the text, "..." included; the server holds the same number. */
export const CARD_EXCERPT_MAX = 300;

/** The longest a task's title may be. */
const TITLE_MAX = 500;

/** The most of a message a task's description keeps, first line included. */
const DESCRIPTION_MAX = 10000;

/** A message's text as one block of plain text: the text part, or the html without its tags. */
export function messageText(m: Pick<MailMessage, 'text' | 'html'>): string {
  if (m.text?.trim()) return m.text.trim();
  if (!m.html?.trim()) return '';
  const withBreaks = m.html
    .replace(/<(style|script)[\s\S]*?<\/\1>/gi, ' ')
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<\/(p|div|h[1-6]|li|tr|blockquote)>/gi, '\n\n');
  return stripTags(withBreaks)
    .split('\n')
    .map((line) => line.replace(/[ \t\xa0]+/g, ' ').trim())
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

/**
 * The start of a message for a chat card: its lines folded into spaces, and
 * when it is longer than the card holds, cut at a word with "..." after it, so
 * the whole is never more than 300 characters.
 */
export function cardExcerpt(text: string): string {
  const flat = text.replace(/\s+/g, ' ').trim();
  if (flat.length <= CARD_EXCERPT_MAX) return flat;
  const room = CARD_EXCERPT_MAX - 3;
  const head = flat.slice(0, room + 1);
  const space = head.lastIndexOf(' ');
  // One long word with no space to cut at is cut where it must be.
  const cut = space > 0 ? head.slice(0, space) : flat.slice(0, room);
  return `${cut.trimEnd()}...`;
}

/** The title of a task made from a mail: its subject. */
export function taskTitle(subject: string | undefined): string {
  return subjectLine(subject).slice(0, TITLE_MAX);
}

function dayWords(iso: string): string {
  const d = parseISO(iso);
  return Number.isNaN(d.getTime()) ? '' : format(d, 'd MMMM yyyy');
}

/**
 * What a task made from a mail starts with: "From mail: <subject>, sent by
 * <name> (<address>) on <date>", a blank line, and the message's text.
 */
export function taskDescription(input: { subject: string; from: Person | undefined; date: string; text: string }): string {
  const sender = input.from;
  const who = !sender ? 'an unknown sender' : sender.name?.trim() ? `${sender.name.trim()} (${sender.address})` : sender.address;
  const day = dayWords(input.date);
  const first = `From mail: ${subjectLine(input.subject)}, sent by ${who}${day ? ` on ${day}` : ''}`;
  const body = input.text.trim();
  if (!body) return first;
  return `${first}\n\n${body}`.slice(0, DESCRIPTION_MAX).trimEnd();
}

/** What GET /tasks/:id says of the mail a task was made from. */
export interface TaskMailSource {
  subject: string;
  /** Whether the person looking may open the mailbox the mail is in. */
  canOpen: boolean;
  mailboxId?: string;
  threadId?: string;
  /** Where the mail is now; the Inbox when the server does not say. */
  folder?: FolderRole;
}

/** The line on a task's page, and where it opens; nothing for a task made some other way. */
export function sourceOf(source: TaskMailSource | null | undefined): { line: string; href: string | null } | null {
  if (!source) return null;
  if (!source.canOpen) return { line: 'From a mail you cannot open', href: null };
  const href = source.mailboxId && source.threadId ? mailHref(source.mailboxId, source.folder ?? 'inbox', source.threadId) : null;
  return { line: `From mail: ${subjectLine(source.subject)}`, href };
}

/** The card a shared mail is in a chat: no link into the mailbox, because its readers may not have one. */
export interface MailCard {
  from: string;
  subject: string;
  date: string;
  excerpt: string;
}

/** The card in a chat message of kind mail_card, from its content (JSON) or an object; nothing when it is neither. */
export function parseMailCard(value: unknown): MailCard | null {
  let raw: unknown = value;
  if (typeof value === 'string') {
    try {
      raw = JSON.parse(value);
    } catch {
      return null;
    }
  }
  if (!raw || typeof raw !== 'object') return null;
  const c = raw as Record<string, unknown>;
  if (typeof c.subject !== 'string' || typeof c.from !== 'string') return null;
  return {
    from: c.from,
    subject: c.subject,
    date: typeof c.date === 'string' ? c.date : '',
    excerpt: typeof c.excerpt === 'string' ? c.excerpt : '',
  };
}
