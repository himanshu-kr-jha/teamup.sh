import { differenceInCalendarDays, differenceInDays, format, parseISO } from 'date-fns';

/** GET /mail/virus-scanning: Organization, Mail, "Virus scanning" (.scratch/mail/spec.md, section 11, "The admin card"). */
export interface VirusScanning {
  state: 'working' | 'down' | 'off';
  /** When the scanner stopped answering, as the monitor first saw it; null while working or not known. */
  since: string | null;
  engineVersion: string;
  /** Empty when clamd has none of ClamAV's own signatures loaded (only signatures of the server's own). */
  databaseVersion: string;
  databaseDate: string | null;
  /** The milter is in front of the mail engine, so mail from outside and mail sent are scanned and counted. */
  mailScanned: boolean;
  /** Blocked in the last 30 days, by source. */
  blocked: Record<string, number>;
}

export const VIRUS_SCANNING_KEY = ['mail', 'virus-scanning'] as const;

/** Signatures older than this are out of date, as the monitor's alert says. */
const STALE_DAYS = 3;

/** The state line: "Working", "Not answering since 14:05", or that scanning is off. */
export function stateWords(v: Pick<VirusScanning, 'state' | 'since'>, now: Date = new Date()): string {
  if (v.state === 'working') return 'Working';
  if (v.state === 'off') return 'Virus scanning is off on this server.';
  if (!v.since) return 'Not answering';
  const since = parseISO(v.since);
  if (Number.isNaN(since.getTime())) return 'Not answering';
  const sameDay = differenceInCalendarDays(now, since) === 0;
  return `Not answering since ${format(since, sameDay ? 'HH:mm' : 'd MMMM, HH:mm')}`;
}

/** "Signatures 28210, 13 December 2026", or words of their own when clamd gives no version or date. */
export function signatureWords(v: Pick<VirusScanning, 'databaseVersion' | 'databaseDate'>): string {
  const date = v.databaseDate ? parseISO(v.databaseDate) : null;
  if (!v.databaseVersion || !date || Number.isNaN(date.getTime())) {
    return 'None of ClamAV’s own signatures are loaded, so there is no signature version or date to show.';
  }
  return `Signatures ${v.databaseVersion}, ${format(date, 'd MMMM yyyy')}`;
}

/** "Signatures are 4 days old" past 3 days, else null. */
export function staleWords(v: Pick<VirusScanning, 'databaseDate'>, now: Date = new Date()): string | null {
  if (!v.databaseDate) return null;
  const date = parseISO(v.databaseDate);
  if (Number.isNaN(date.getTime())) return null;
  if (now.getTime() - date.getTime() <= STALE_DAYS * 86_400_000) return null;
  return `Signatures are ${differenceInDays(now, date)} days old`;
}

export interface BlockedCount {
  /** The test id's part: virus-blocked-<id>. */
  id: string;
  label: string;
  count: number;
}

/** The seven counts of the card, from the nine sources. */
export function blockedCounts(blocked: Record<string, number>): BlockedCount[] {
  const n = (...sources: string[]) => sources.reduce((sum, s) => sum + (blocked[s] ?? 0), 0);
  return [
    { id: 'mail-in', label: 'Mail from outside', count: n('mail_in') },
    { id: 'mail-sent', label: 'Mail sent', count: n('mail_out', 'compose') },
    { id: 'imports', label: 'Imports', count: n('mail_import') },
    { id: 'chat-tasks', label: 'Chat and tasks', count: n('chat', 'tasks') },
    { id: 'meetings', label: 'Meetings', count: n('meeting') },
    { id: 'drive', label: 'Drive', count: n('drive') },
    { id: 'pictures', label: 'Pictures', count: n('picture') },
  ];
}
