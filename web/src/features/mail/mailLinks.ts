/**
 * Mail and the rest of TeamUp (.scratch/mail/spec.md, section 6): the words a
 * task made from a mail starts with, the card a shared mail is in a chat, and
 * where a task's source opens. Pure: no React, no requests.
 */
import { format, parseISO } from 'date-fns';
import { escapeMarkdown } from '@/shared/richText/format';
import { mailHref, stripTags, subjectLine, type FolderKey, type MailMessage, type Person } from './list';

/** The most characters of text a chat card keeps before its "..."; the server holds the same number. */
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
 * What the task form's description starts as for a task made from a mail: the
 * message's text, written so that a task's description, which is Markdown,
 * shows it as the sender wrote it rather than reading its stars, hashes and
 * dashes as formatting.
 */
export function taskFormDescription(m: Pick<MailMessage, 'text' | 'html'>): string {
  return escapeMarkdown(messageText(m));
}

/**
 * The start of a message for a chat card, as the server cuts it: its lines
 * folded into spaces, and when it is longer than 300 characters, cut at the
 * last word within them (or at 300 for one long word) with "..." after it.
 */
export function cardExcerpt(text: string): string {
  const flat = text.replace(/\s+/g, ' ').trim();
  const chars = Array.from(flat);
  if (chars.length <= CARD_EXCERPT_MAX) return flat;
  let cut = chars.slice(0, CARD_EXCERPT_MAX).join('');
  if (chars[CARD_EXCERPT_MAX] !== ' ') {
    const space = cut.lastIndexOf(' ');
    // One long word with no space to cut at is cut where it must be.
    if (space > 0) cut = cut.slice(0, space);
  }
  // "forecast...." reads as a slip: a stop or comma before the dots goes.
  return `${cut.replace(/[\s.,;:]+$/, '')}...`;
}

/** The title of a task made from a mail: its subject. */
export function taskTitle(subject: string | undefined): string {
  return subjectLine(subject).slice(0, TITLE_MAX);
}

function dayWords(iso: string): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  // With its zone, as the server writes it ("IST", or "GMT+5:30" where the browser has no short name).
  const zone = new Intl.DateTimeFormat('en-GB', { timeZoneName: 'short' }).formatToParts(d).find((p) => p.type === 'timeZoneName')?.value;
  return `${format(d, "d MMMM yyyy 'at' HH:mm")}${zone ? ` ${zone}` : ''}`;
}

/**
 * The first line of a task made from a mail, as the server writes it: "From
 * mail: <subject>, sent by <name> <address> on <date>", the date when the
 * mail arrived, in the reader's time.
 */
export function taskFirstLine(input: { subject: string; from: Person | undefined; date: string }): string {
  const sender = input.from;
  const who = !sender ? 'an unknown sender' : [sender.name?.trim(), sender.address].filter(Boolean).join(' ');
  const day = dayWords(input.date);
  return `From mail: ${subjectLine(input.subject)}, sent by ${who}${day ? ` on ${day}` : ''}`;
}

/** What a task made from a mail says: its first line, a blank line, and the message's text. */
export function taskDescription(input: { subject: string; from: Person | undefined; date: string; text: string }): string {
  const first = taskFirstLine(input);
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
  folder?: FolderKey;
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

/** A shared mail in the words of a preview or a notification, never its JSON. */
export function mailCardPreview(content: unknown): string {
  const card = parseMailCard(content);
  return card?.subject.trim() ? `Mail: ${card.subject.trim()}` : 'Mail';
}
