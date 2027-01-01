/**
 * The words of a person's own mail settings (Settings, Mail) and of the
 * Mailboxes card on Organization, Mail, kept apart from the pages so they can
 * be tested on their own (.scratch/mail/spec.md, section 2). Pure: no React,
 * no requests.
 */
import { formatBytes } from '@/features/storage/storage';

/** How a mail app reaches the mail server, as GET /mail/me gives it. */
export interface MailConnect {
  imapHost: string;
  imapPort: number;
  smtpHost: string;
  smtpPort: number;
  smtpStartTlsPort: number;
  username: string;
}

/** The start every app password has; the rest is grouped for reading. */
const SECRET_PREFIX = 'app_';

/**
 * An app password grouped in fours for reading it out or typing it in:
 * "app_abcdefgh1234" reads "app_ abcd efgh 1234". The prefix stays whole; a
 * secret without it is grouped from its first character. Only for showing:
 * Copy always copies the secret as it is.
 */
export function groupSecret(secret: string): string {
  const prefix = secret.startsWith(SECRET_PREFIX) ? SECRET_PREFIX : '';
  const rest = secret.slice(prefix.length);
  const groups = rest.match(/.{1,4}/g) ?? [];
  return [prefix, ...groups].filter(Boolean).join(' ');
}

/** One value a mail app asks for, and its Copy button's name ('' for none). */
export interface ConnectionRow {
  label: string;
  value: string;
  copy: string;
}

export interface ConnectionGroup {
  title: string;
  rows: ConnectionRow[];
}

/** What to type into a mail app, grouped as the app asks for it. */
export function connectionSettings(c: MailConnect): ConnectionGroup[] {
  return [
    {
      title: 'Incoming mail (IMAP)',
      rows: [
        { label: 'Server', value: c.imapHost, copy: 'Copy IMAP server' },
        { label: 'Port', value: String(c.imapPort), copy: 'Copy IMAP port' },
        { label: 'Security', value: 'SSL/TLS', copy: '' },
      ],
    },
    {
      title: 'Outgoing mail (SMTP)',
      rows: [
        { label: 'Server', value: c.smtpHost, copy: 'Copy SMTP server' },
        { label: 'Port', value: String(c.smtpPort), copy: 'Copy SMTP port' },
        { label: 'Security', value: `SSL/TLS, or port ${c.smtpStartTlsPort} with STARTTLS`, copy: '' },
      ],
    },
    {
      title: 'Signing in',
      rows: [
        { label: 'User name', value: c.username, copy: 'Copy user name' },
        { label: 'Password', value: 'An app password from below', copy: '' },
      ],
    },
  ];
}

/** The same settings as plain lines, for copying all at once. */
export function connectionText(c: MailConnect): string {
  return [
    `IMAP server: ${c.imapHost}, port ${c.imapPort}, SSL/TLS`,
    `SMTP server: ${c.smtpHost}, port ${c.smtpPort}, SSL/TLS (or port ${c.smtpStartTlsPort}, STARTTLS)`,
    `User name: ${c.username}`,
    'Password: an app password',
  ].join('\n');
}

/** "Mail uses 120 MB of your 5 GB storage", or "... of your storage" with no limit. */
export function mailUsageLine(usedBytes: number, quotaBytes: number | null | undefined): string {
  const used = formatBytes(usedBytes);
  if (quotaBytes === null || quotaBytes === undefined) return `Mail uses ${used} of your storage`;
  return `Mail uses ${used} of your ${formatBytes(quotaBytes)} storage`;
}

export type AddressKind = 'main' | 'old';

/** The note beside an address; the main address needs none. */
export function addressKindNote(kind: AddressKind | string): string {
  return kind === 'old' ? 'Old address, still delivering' : '';
}

/** The longest label an app password may have. */
export const LABEL_MAX = 60;

/** Why a label cannot be used, or '' when it can. */
export function labelProblem(label: string): string {
  const t = label.trim();
  if (!t) return 'Give it a label, such as Phone or Thunderbird.';
  if ([...t].length > LABEL_MAX) return `Keep the label to ${LABEL_MAX} characters.`;
  return '';
}

/** "Turn on for 1 person", "Turn on for 4 people". */
export function turnOnLabel(n: number): string {
  return `Turn on for ${n} ${n === 1 ? 'person' : 'people'}`;
}

/** The sentence under the Mailboxes card once mailboxes are on and MX is not yet pointed. */
export function mxSentence(domain: string, mailHostname: string): string {
  return `Point MX for ${domain} to ${mailHostname}. Until you do, mail keeps going where it goes today.`;
}

/** The domain part of an address, lower case, or '' when there is none. */
export function domainOf(address: string): string {
  const at = address.lastIndexOf('@');
  return at < 0 ? '' : address.slice(at + 1).toLowerCase();
}

/** The local part of an address, or the whole of it when there is no @. */
export function localPartOf(address: string): string {
  const at = address.lastIndexOf('@');
  return at < 0 ? address : address.slice(0, at);
}

/** The longest signature a person may keep. */
export const SIGNATURE_MAX = 1000;

/** Why a signature cannot be kept, or '' when it can. */
export function signatureProblem(text: string): string {
  return [...text].length > SIGNATURE_MAX ? `Keep the signature to ${SIGNATURE_MAX} characters.` : '';
}

/** The save bar's line: which parts of Settings, Mail hold changes not saved yet. */
export function unsavedLine(parts: string[]): string {
  if (parts.length === 0) return '';
  const named = parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`;
  return `Changes to ${named} are not saved yet.`;
}
