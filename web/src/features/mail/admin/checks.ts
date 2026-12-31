/**
 * The words and shapes of TeamUp Mail's setup screen (Organization, Mail),
 * kept apart from the page so they can be tested on their own
 * (.scratch/mail/spec.md, section 1).
 */

export type CheckState = 'ok' | 'missing' | 'wrong' | 'error' | 'not-yet';
export type RecordKind = 'verify' | 'host' | 'ptr' | 'spf' | 'dkim' | 'dmarc' | 'mx' | 'bimi';

export interface DnsCheck {
  record: RecordKind;
  state: CheckState;
  expected: string;
  found: string;
  fix: string;
  note?: string;
  checkedAt: string;
}

/** A check row's colour: green tick, red cross, amber note, or grey "not yet". */
export type Tone = 'green' | 'red' | 'amber' | 'grey';

const LABELS: Record<RecordKind, string> = {
  verify: 'Ownership',
  host: 'Mail host',
  ptr: 'Reverse DNS',
  spf: 'SPF',
  dkim: 'DKIM',
  dmarc: 'DMARC',
  mx: 'MX',
  bimi: 'BIMI',
};

/** What a record is called on the screen. */
export function recordLabel(record: RecordKind): string {
  return LABELS[record] ?? record.toUpperCase();
}

/** A check row's colour. A question DNS did not answer is never red. */
export function toneOf(check: Pick<DnsCheck, 'state' | 'note'>): Tone {
  switch (check.state) {
    case 'ok':
      return check.note ? 'amber' : 'green';
    case 'missing':
    case 'wrong':
      return 'red';
    case 'error':
      return 'amber';
    default:
      return 'grey';
  }
}

/** The short words beside a check's name. */
export function stateWords(check: Pick<DnsCheck, 'state' | 'note'>): string {
  switch (check.state) {
    case 'ok':
      return check.note ? 'Working, one suggestion' : 'Working';
    case 'missing':
      return 'Not found';
    case 'wrong':
      return 'Not right';
    case 'error':
      return 'Could not ask DNS just now';
    default:
      return 'Not yet';
  }
}

/** "Needs: SPF, DKIM", or nothing when nothing is missing. */
/**
 * Whether a need is a person's recovery email outside TeamUp Mail (stage 9),
 * which is fixed by that person or under Members, not on this screen.
 */
export function isRecoveryNeed(need: string): boolean {
  return need.startsWith('a recovery email outside TeamUp Mail for ') || need.startsWith('a personal email for the owner outside ');
}

export function needsText(needs: string[] | undefined): string {
  if (!needs || needs.length === 0) return '';
  // A need the server words as a whole sentence ("Virus scanning must be working first.") is said as it is.
  const items = needs.filter((n) => !n.endsWith('.'));
  const sentences = needs.filter((n) => n.endsWith('.'));
  if (sentences.length === 0) return `Needs: ${items.join(', ')}`;
  return [...(items.length > 0 ? [`Needs: ${items.join(', ')}.`] : []), ...sentences].join(' ');
}

/** One DNS record to publish: its type, its name and its value. */
export interface DnsValue {
  type: string;
  name: string;
  value: string;
}

/**
 * The records a check expects, read from its "expected" text: one line each,
 * written "TXT name = value". Anything else is shown as it is, as a value.
 */
export function dnsValues(expected: string): DnsValue[] {
  return expected
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const m = /^([A-Z]+)\s+(\S+)\s+=\s+([\s\S]+)$/.exec(line);
      if (!m) return { type: '', name: '', value: line };
      return { type: m[1], name: m[2], value: m[3] };
    });
}

/**
 * Whether a value is long enough to need its own wrapped box (a DKIM key is
 * hundreds of characters with no spaces): it is never cut off, and it breaks
 * anywhere rather than scrolling sideways.
 */
export function isLongValue(value: string): boolean {
  return value.length > 48 || /\S{32,}/.test(value);
}

const MB = 1024 * 1024;

/** Bytes as whole megabytes, for the attachment size field. */
export function bytesToMB(bytes: number): number {
  return Math.round(bytes / MB);
}

/** A megabytes field as bytes, or null when it is not a whole number from 1 to 50. */
export function mbToBytes(text: string): number | null {
  const n = Number(text.trim());
  if (!Number.isInteger(n) || n < 1 || n > 50) return null;
  return n * MB;
}

/** The daily cap typed, or null when it is not a whole number from 1 to 10,000. */
export function parseDailyCap(text: string): number | null {
  const n = Number(text.trim().replace(/,/g, ''));
  if (!Number.isInteger(n) || n < 1 || n > 10000) return null;
  return n;
}

export const ADDRESS_PATTERNS: Array<{ value: string; label: string }> = [
  { value: 'first.last', label: 'first.last (asha.patel@)' },
  { value: 'firstinitial.last', label: 'firstinitial.last (a.patel@)' },
  { value: 'first', label: 'first (asha@)' },
  { value: 'firstlast', label: 'firstlast (ashapatel@)' },
];

/** Whether a check has really been made: a row not checked yet carries the zero time. */
export function checkedAtKnown(at: string | null | undefined): boolean {
  if (!at) return false;
  const t = Date.parse(at);
  return Number.isFinite(t) && new Date(t).getUTCFullYear() > 2000;
}
