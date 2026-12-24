import type { FeedCardData, FeedCardKind, FeedStatus } from './types';

/** A status's colour. A rollback that did not fail has one of its own: violet. */
export type CardTone = FeedStatus | 'rollback';

export interface CardRow {
  label: string;
  value: string;
}

/** What the card draws, worked out once so the component only lays it out. */
export interface CardView {
  kind: FeedCardKind;
  tone: CardTone;
  statusLabel: string;
  project?: string;
  title: string;
  rows: CardRow[];
  text?: string;
  url?: string;
}

const KINDS: FeedCardKind[] = ['build', 'image', 'deploy', 'plain'];

const STATUS_LABEL: Record<FeedStatus, string> = {
  pending: 'Waiting',
  running: 'Running',
  success: 'Succeeded',
  failure: 'Failed',
  cancelled: 'Cancelled',
  warning: 'Warning',
  info: 'Info',
};

/** Worst first, so the list reads from what matters most. */
const SEVERITY_ORDER = ['Critical', 'High', 'Medium', 'Low', 'None', 'Unknown'];

const isRollback = (card: FeedCardData) => card.event.startsWith('rollback.');

export function cardTone(card: FeedCardData): CardTone {
  if (isRollback(card) && card.status !== 'failure') return 'rollback';
  return card.status;
}

/** "45s", "2m 10s", "2m", "1h 3m". */
export function formatDuration(totalSeconds: number): string {
  const seconds = Math.max(0, Math.round(totalSeconds));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    const rest = seconds % 60;
    return rest ? `${minutes}m ${rest}s` : `${minutes}m`;
  }
  const hours = Math.floor(minutes / 60);
  const restMinutes = minutes % 60;
  return restMinutes ? `${hours}h ${restMinutes}m` : `${hours}h`;
}

export const shortCommit = (commit: string) => commit.slice(0, 7);

/** "sha256:0123456789abcdef..." as "sha256:0123456789ab". */
function shortDigest(digest: string): string {
  const colon = digest.indexOf(':');
  return colon < 0 ? digest.slice(0, 12) : digest.slice(0, colon + 1) + digest.slice(colon + 1, colon + 13);
}

/** "1 Critical, 2 High, 3 Low": nothing for a severity with none. */
export function scanCounts(counts: Record<string, number> | undefined): string {
  if (!counts) return '';
  const known = SEVERITY_ORDER.filter((s) => counts[s] > 0);
  const others = Object.keys(counts).filter((s) => !SEVERITY_ORDER.includes(s) && counts[s] > 0);
  return [...known, ...others].map((s) => `${counts[s]} ${s}`).join(', ');
}

function present(label: string, value: string | undefined | false): CardRow[] {
  return value ? [{ label, value }] : [];
}

function buildRows(card: FeedCardData): CardRow[] {
  const p = card.pipeline;
  return [
    ...present('Pipeline', [p?.name, p?.run].filter(Boolean).join(' · ')),
    ...present('Task', [p?.task, p?.step].filter(Boolean).join(' · ')),
    ...present('Duration', card.durationSeconds != null && formatDuration(card.durationSeconds)),
    ...present('Branch', card.branch),
    ...present('Commit', card.commit && shortCommit(card.commit)),
  ];
}

function imageRows(card: FeedCardData): CardRow[] {
  const image = card.image;
  let name = '';
  if (image?.repository) {
    if (image.tag) name = `${image.repository}:${image.tag}`;
    else if (image.digest) name = `${image.repository}@${shortDigest(image.digest)}`;
    else name = image.repository;
  } else if (image?.digest) {
    name = shortDigest(image.digest);
  }
  const scan = card.scan;
  const counts = scanCounts(scan?.counts);
  const result = [scan?.severity, counts].filter(Boolean).join(': ');
  return [...present('Image', name), ...present('Scan', result), ...present('Scanner', scan?.scanner)];
}

function deployRows(card: FeedCardData): CardRow[] {
  let version = card.version ?? '';
  if (card.version && card.previous) {
    version = `${card.previous} ${isRollback(card) ? 'back to' : 'to'} ${card.version}`;
  }
  return [
    ...present('Environment', [card.environment, card.server].filter(Boolean).join(' · ')),
    ...present('Version', version),
    ...present('Duration', card.durationSeconds != null && formatDuration(card.durationSeconds)),
  ];
}

/** Only a link a browser opens as a page: never `javascript:` or the like. */
function safeUrl(url: string | undefined): string | undefined {
  return url && /^https?:\/\//i.test(url) ? url : undefined;
}

export function viewOf(card: FeedCardData): CardView {
  // A later stage's kind, or version, falls back to the plain card.
  const kind: FeedCardKind = card.v === 1 && KINDS.includes(card.kind) ? card.kind : 'plain';
  const tone = cardTone(card);
  const rows = kind === 'build' ? buildRows(card) : kind === 'image' ? imageRows(card) : kind === 'deploy' ? deployRows(card) : [];
  return {
    kind,
    tone,
    statusLabel: tone === 'rollback' ? 'Rolled back' : STATUS_LABEL[card.status] ?? 'Info',
    // A title that is the project (a CloudEvent's subject, say) would read "billing-api: billing-api".
    project: card.project && card.project !== card.title ? card.project : undefined,
    title: card.title,
    rows,
    text: card.text || undefined,
    url: safeUrl(card.url),
  };
}

/**
 * The time an event happened, when that is not the time the message arrived:
 * within a minute of it the card says nothing.
 */
export function happenedAt(card: FeedCardData, messageAt: string): string | null {
  const happened = new Date(card.occurredAt).getTime();
  const posted = new Date(messageAt).getTime();
  if (Number.isNaN(happened) || Number.isNaN(posted)) return null;
  if (Math.abs(happened - posted) <= 60_000) return null;
  return new Date(happened).toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}
