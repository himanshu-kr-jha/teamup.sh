import { differenceInDays, format, parseISO } from 'date-fns';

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
  /** The monitor's last look; notChecked says it is too old to say anything of now, or there is none. */
  checkedAt: string | null;
  notChecked: boolean;
  /** The organization's time zone, which times are shown in, as the alerts do. */
  timeZone: string;
  /** Blocked in the last 30 days, by source. */
  blocked: Record<string, number>;
}

export const VIRUS_SCANNING_KEY = ['mail', 'virus-scanning'] as const;

/** Signatures older than this are out of date, as the monitor's alert says. */
const STALE_DAYS = 3;

/** A moment in the organization's time zone: "14:05" today there, "30 December, 23:40" before. */
function whenIn(iso: string, timeZone: string, now: Date): string | null {
  const at = parseISO(iso);
  if (Number.isNaN(at.getTime())) return null;
  let zone = timeZone || 'UTC';
  try {
    new Intl.DateTimeFormat('en-GB', { timeZone: zone });
  } catch {
    zone = 'UTC';
  }
  const day = (d: Date) => new Intl.DateTimeFormat('en-GB', { timeZone: zone, year: 'numeric', month: 'numeric', day: 'numeric' }).format(d);
  const clock = new Intl.DateTimeFormat('en-GB', { timeZone: zone, hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(at);
  if (day(at) === day(now)) return clock;
  return `${new Intl.DateTimeFormat('en-GB', { timeZone: zone, day: 'numeric', month: 'long' }).format(at)}, ${clock}`;
}

/** The state line: "Working", "Not answering since 14:05", "Not checked since 14:05", or "Off on this server". */
export function stateWords(
  v: Pick<VirusScanning, 'state' | 'since' | 'checkedAt' | 'notChecked' | 'timeZone'>,
  now: Date = new Date()
): string {
  if (v.state === 'working') return 'Working';
  if (v.state === 'off') return 'Off on this server';
  if (v.notChecked) {
    const at = v.checkedAt ? whenIn(v.checkedAt, v.timeZone, now) : null;
    return at ? `Not checked since ${at}` : 'Not checked yet';
  }
  const since = v.since ? whenIn(v.since, v.timeZone, now) : null;
  return since ? `Not answering since ${since}` : 'Not answering';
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
