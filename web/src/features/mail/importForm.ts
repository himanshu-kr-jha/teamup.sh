import { formatBytes } from '@/features/storage/storage';

/** The states an import is in, as the server names them. */
export type ImportState = 'queued' | 'running' | 'paused' | 'needs_you' | 'done' | 'cancelled' | 'failed';

/** An import as GET /mail/imports gives it; never its password. */
export interface MailImport {
  id: string;
  mailboxId: string;
  source: 'gmail_password' | 'imap' | 'google_workspace' | 'microsoft_365' | 'file';
  sourceAddress: string;
  host?: string;
  port?: number;
  options: { trash: boolean; markRead: boolean };
  state: ImportState;
  sentence: string;
  resumeAt?: string;
  estimateCount: number;
  estimateBytes: number;
  found: number;
  written: number;
  duplicates: number;
  tooLarge: number;
  unreadable: number;
  /** Messages the virus scanner refused (stage 11); absent from a server before it. */
  infected?: number;
  bytesWritten: number;
  createdAt: string;
  finishedAt?: string;
  catchUpUntil?: string;
  mine: boolean;
  /** The organization's connection it reads through; absent once that connection is removed. */
  connectionId?: string;
  /** On the estimate: how much more the mailbox may hold; absent when it has no limit. */
  freeBytes?: number;
}

/** A message an import did not write. */
export interface ImportProblem {
  reason: 'too_large' | 'unreadable' | 'refused' | 'infected';
  folder: string;
  receivedAt?: string;
  size: number;
  subject: string;
  /** For an infected message: the virus, and the server's "Not copied: it carries a virus (<name>)." */
  signature?: string;
  sentence?: string;
}

/** What the report says of a message that was not copied. */
export function problemWords(p: ImportProblem): string {
  if (p.reason === 'infected') return p.sentence || `Not copied: it carries a virus (${p.signature ?? 'unknown'}).`;
  return p.reason === 'too_large' ? 'too large to copy' : 'could not be read';
}

/** "About 4,210 messages, 3.1 GB." as the start screen says it. */
export function estimateLine(count: number, bytes: number): string {
  if (count <= 0) return 'There is no mail to copy.';
  const n = `${count.toLocaleString('en-US')} ${count === 1 ? 'message' : 'messages'}`;
  return bytes > 0 ? `About ${n}, ${formatBytes(bytes)}.` : `About ${n}.`;
}

/**
 * "You have 6.4 GB free." beside the estimate, and whether the old mail is
 * larger than that; null when the mailbox has no limit.
 */
export function roomLine(
  freeBytes: number | undefined,
  estimateBytes: number,
  mine: boolean,
): { line: string; over: boolean } | null {
  if (freeBytes === undefined || freeBytes === null) return null;
  const free = formatBytes(freeBytes);
  return { line: mine ? `You have ${free} free.` : `This mailbox has ${free} free.`, over: estimateBytes > freeBytes };
}

export interface GmailForm {
  address: string;
  password: string;
}

/** What is missing from the Gmail form, in the words the screen shows; null when it is whole. */
export function gmailFormProblem(f: GmailForm): string | null {
  const a = f.address.trim();
  if (!a.includes('@') || a.startsWith('@') || a.endsWith('@')) return 'Type the old Gmail address.';
  if (f.password.replace(/\s/g, '') === '') return 'Type the app password Google made for you.';
  return null;
}

export interface ImapForm {
  address: string;
  host: string;
  port: string;
  password: string;
}

/** What is missing from the IMAP form; null when it is whole. */
export function imapFormProblem(f: ImapForm): string | null {
  if (f.address.trim() === '') return 'Type the old address.';
  if (f.host.trim() === '') return 'Type the old mail server, such as imap.example.com.';
  const port = Number(f.port);
  if (!/^\d+$/.test(f.port.trim()) || port < 1 || port > 65535) return 'Type the server port, usually 993.';
  if (f.password === '') return 'Type the password of the old address.';
  return null;
}

/** A provider the IMAP form fills in. */
export interface Preset {
  id: string;
  label: string;
  host: string;
  /** A sentence shown beside it when the service cannot be copied this way. */
  note?: string;
}

export const PRESETS: Preset[] = [
  { id: 'zoho', label: 'Zoho Mail', host: 'imap.zoho.com' },
  { id: 'yahoo', label: 'Yahoo Mail', host: 'imap.mail.yahoo.com' },
  {
    id: 'outlook',
    label: 'Outlook.com',
    host: 'outlook.office365.com',
    note: "Outlook.com needs your organization's Microsoft connection or a file.",
  },
  { id: 'other', label: 'Other', host: '' },
];

/** The look of a state's sentence. */
export function importStateTone(state: ImportState): 'good' | 'warn' | 'bad' | 'busy' | 'idle' {
  switch (state) {
    case 'done':
      return 'good';
    case 'needs_you':
      return 'warn';
    case 'failed':
      return 'bad';
    case 'queued':
    case 'running':
    case 'paused':
      return 'busy';
    default:
      return 'idle';
  }
}

/** True while the worker may still change it: the card keeps listening. */
export function importIsLive(state: ImportState): boolean {
  return state === 'queued' || state === 'running' || state === 'paused';
}

/** "Show 3 messages not copied", or null when every message was copied. */
export function notCopiedLabel(im: Pick<MailImport, 'tooLarge' | 'unreadable' | 'infected'>): string | null {
  const n = im.tooLarge + im.unreadable + (im.infected ?? 0);
  if (n === 0) return null;
  return `Show ${n} ${n === 1 ? 'message' : 'messages'} not copied`;
}

/** The largest file TeamUp brings in: Google Takeout's largest archive part (the server's MailImportMaxBytes). */
export const MAX_FILE_BYTES = 50 * 1024 ** 3;

/** The kinds of file the file tile takes. */
export const FILE_ACCEPT = '.mbox,.mbx,.zip,.eml';

/** What is wrong with a chosen file, in the words the screen shows; null when it can go up. */
export function fileProblem(f: { name: string; size: number }): string | null {
  const ext = f.name.toLowerCase().match(/\.[^.]+$/)?.[0] ?? '';
  if (!['.mbox', '.mbx', '.zip', '.eml'].includes(ext)) {
    if (ext === '.pst' || ext === '.ost') {
      return 'Choose a .mbox, .zip or .eml file. Outlook files (.pst) are not read; export the mail as .mbox from Thunderbird.';
    }
    return 'Choose a .mbox, .zip or .eml file.';
  }
  if (f.size <= 0) return 'That file is empty.';
  if (f.size > MAX_FILE_BYTES) {
    return `That file is ${formatBytes(f.size)}; the largest TeamUp brings in is ${formatBytes(MAX_FILE_BYTES)}. Split it and upload the parts.`;
  }
  return null;
}

/** "takeout.zip, 3.1 GB." as the start screen says an uploaded file. */
export function fileLine(name: string, bytes: number): string {
  return `${name}, ${formatBytes(bytes)}.`;
}

/** "Uploading, 42%". */
export function uploadLine(pct: number): string {
  return `Uploading, ${Math.round(pct)}%`;
}

/**
 * How far a live import is, in percent, or null when nothing measures it yet. A server's copy counts messages
 * against the estimate; a file's measures the bytes of mail written against the mail inside it, and stays short of
 * 100 until the server says Done, since messages left out (Spam, duplicates) write nothing.
 */
export function importProgress(im: MailImport): number | null {
  if (im.source === 'file') {
    if (im.estimateBytes <= 0) return null;
    return Math.min(99, Math.round((im.bytesWritten * 100) / im.estimateBytes));
  }
  const total = Math.max(im.found, im.estimateCount);
  if (total <= 0) return null;
  return Math.min(100, Math.round(((im.written + im.duplicates) * 100) / total));
}
