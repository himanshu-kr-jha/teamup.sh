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
  /** On a change thread's first message: the title of the event that decided its badge, when not its own. */
  latest?: string;
}

const KINDS: FeedCardKind[] = ['build', 'image', 'deploy', 'pull', 'push', 'plain'];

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

/** A change thread's badge, by its stage. */
const STAGE_LABEL: Record<string, string> = {
  pending: 'Pending',
  built: 'Built',
  scanned: 'Scanned',
  deployed: 'Deployed',
  rolled_back: 'Rolled back',
  failed: 'Failed',
  merged: 'Merged',
  closed: 'Closed',
};

/** The badge a change's thread has got to, or null for a card that is not a thread's first message. */
function changeBadge(card: FeedCardData): { tone: CardTone; label: string } | null {
  const change = card.change;
  if (!change) return null;
  const tone: CardTone = change.stage === 'rolled_back' ? 'rollback' : STATUS_LABEL[change.status] ? change.status : 'info';
  const label = STAGE_LABEL[change.stage] ?? STATUS_LABEL[change.status] ?? 'Info';
  return { tone, label };
}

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

/** A build of a pull request names it; a build of a commit, its repository. */
function codeRow(card: FeedCardData): CardRow[] {
  const code = card.code;
  if (!code?.repository) return [];
  if (code.number) return [{ label: 'Pull request', value: `${code.repository} #${code.number}` }];
  return [{ label: 'Repository', value: code.repository }];
}

function buildRows(card: FeedCardData): CardRow[] {
  const p = card.pipeline;
  return [
    ...codeRow(card),
    ...present('Pipeline', [p?.name, p?.run].filter(Boolean).join(' · ')),
    ...present(card.status === 'failure' ? 'Failed at' : 'Task', [p?.task, p?.step].filter(Boolean).join(' · ')),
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
  const rep = card.replication;
  return [
    ...present('Image', name),
    ...present('Severity', scan?.severity),
    ...present('Found', scanCounts(scan?.counts)),
    ...present('Fixable', scan?.fixable != null && scan.total != null && scan.total > 0 && `${scan.fixable} of ${scan.total}`),
    ...present('Scanner', scan?.scanner),
    ...present('From', rep?.source),
    ...present('To', rep?.destination),
    ...present('Artifacts', rep && artifactCounts(rep.succeeded, rep.failed)),
  ];
}

/** "2 copied, 1 failed": nothing for a count of none. */
function artifactCounts(succeeded = 0, failed = 0): string {
  return [succeeded > 0 && `${succeeded} copied`, failed > 0 && `${failed} failed`].filter(Boolean).join(', ');
}

const REVIEW_ORDER = ['approved', 'changes_requested', 'commented', 'requested'];
const REVIEW_LABEL: Record<string, string> = {
  approved: 'approved',
  changes_requested: 'asked for changes',
  commented: 'commented',
  requested: 'to review',
};
const CHECKS_LABEL: Record<string, string> = { passing: 'Passed', failing: 'Failed', pending: 'Running' };

/** Who did what to a pull request, as the row next to the author says it. */
const ACTOR_LABEL: Record<string, string> = {
  'pull.ready': 'Marked ready by',
  'pull.reopened': 'Reopened by',
  'pull.review_requested': 'Reviewer',
  'pull.approved': 'Approved by',
  'pull.changes_requested': 'Changes asked by',
  'pull.reviewed': 'Reviewed by',
  'pull.updated': 'Pushed by',
  'pull.merged': 'Merged by',
  'pull.closed': 'Closed by',
};

/** "ravi approved, arun asked for changes, meera to review": what each reviewer said, most decided first. */
export function reviewSummary(reviews: NonNullable<FeedCardData['code']>['reviews']): string {
  if (!reviews?.length) return '';
  const rank = (state: string) => {
    const i = REVIEW_ORDER.indexOf(state);
    return i < 0 ? REVIEW_ORDER.length : i;
  };
  return [...reviews]
    .sort((a, b) => rank(a.state) - rank(b.state))
    .map((r) => `${r.name} ${REVIEW_LABEL[r.state] ?? r.state.replace(/_/g, ' ')}`)
    .join(', ');
}

function pullRows(card: FeedCardData): CardRow[] {
  const code = card.code ?? {};
  const branches = code.head && code.base ? `${code.head} → ${code.base}` : code.head || card.branch;
  const actorLabel = ACTOR_LABEL[card.event];
  return [
    ...present('Repository', code.repository),
    ...present(code.head && code.base ? 'Branches' : 'Branch', branches),
    ...present('Author', code.author),
    ...present(actorLabel ?? 'By', code.actor && code.actor !== code.author && code.actor),
    ...present('Reviews', reviewSummary(code.reviews)),
    ...present('Checks', code.checks && (CHECKS_LABEL[code.checks] ?? code.checks)),
    ...present('Commit', code.state === 'merged' && code.mergeCommit && shortCommit(code.mergeCommit)),
  ];
}

function pushRows(card: FeedCardData): CardRow[] {
  const code = card.code;
  return [
    ...present('Repository', code?.repository),
    ...present('Branch', card.branch),
    ...present('Commit', card.commit && shortCommit(card.commit)),
    ...present('Pushed by', code?.author),
  ];
}

/** A pull card's badge says what happened to it, not only how it went. */
const PULL_LABEL: Record<string, string> = {
  'pull.opened': 'Open',
  'pull.reopened': 'Open',
  'pull.ready': 'Ready',
  'pull.review_requested': 'Review asked',
  'pull.approved': 'Approved',
  'pull.changes_requested': 'Changes asked',
  'pull.reviewed': 'Reviewed',
  'pull.updated': 'Updated',
  'pull.merged': 'Merged',
  'pull.closed': 'Closed',
};

function pullLabel(card: FeedCardData): string | undefined {
  if (card.code?.state === 'draft' && (card.event === 'pull.opened' || card.event === 'pull.updated')) return 'Draft';
  return PULL_LABEL[card.event];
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
  const change = changeBadge(card);
  const tone = change?.tone ?? cardTone(card);
  const rows =
    kind === 'build'
      ? buildRows(card)
      : kind === 'image'
        ? imageRows(card)
        : kind === 'deploy'
          ? deployRows(card)
          : kind === 'pull'
            ? pullRows(card)
            : kind === 'push'
              ? pushRows(card)
              : [];
  return {
    kind,
    tone,
    statusLabel: change
      ? change.label
      : tone === 'rollback'
        ? 'Rolled back'
        : (kind === 'pull' && pullLabel(card)) ||
          (kind === 'push' && card.status === 'info' && 'Pushed') ||
          (STATUS_LABEL[card.status] ?? 'Info'),
    // A title that is the project (a CloudEvent's subject, say) would read "billing-api: billing-api".
    project: card.project && card.project !== card.title ? card.project : undefined,
    title: card.title,
    rows,
    // A replication's text is its counts, which the Artifacts row already says.
    text: card.text && !rows.some((r) => r.label === 'Artifacts' && r.value === card.text) ? card.text : undefined,
    url: safeUrl(card.url),
    latest:
      card.change && !(card.change.event === card.event && card.change.title === card.title)
        ? card.change.title || undefined
        : undefined,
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
