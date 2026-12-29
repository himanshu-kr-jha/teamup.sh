/**
 * A task's history with runs folded: somebody setting it up changes the
 * status, the priority and the due date within a minute, and that reads as one
 * line, "changed status, priority and the due date", that opens to the three.
 */

export interface HistoryEvent {
  id: string;
  userId?: string;
  userName?: string;
  source?: string;
  viaApiKey?: string;
  field: string;
  oldValue?: string;
  newValue?: string;
  createdAt: string;
}

export type HistoryItem =
  | { kind: 'single'; event: HistoryEvent }
  /** Oldest first, as they happened. */
  | { kind: 'bundle'; id: string; events: HistoryEvent[] };

/** How far apart two changes may be and still be one run. */
export const BUNDLE_GAP_MS = 10 * 60_000;

/**
 * Moments worth a line of their own, whoever did what around them. What a
 * task is blocked on is never folded away.
 */
const ALONE = new Set(['created', 'comment', 'project', 'blockedOn']);

const actor = (e: HistoryEvent) => `${e.userId ?? ''}|${e.source ?? ''}|${e.viaApiKey ?? ''}`;

/** The history, oldest first, with consecutive runs by one person bundled. */
export function bundleHistory(events: HistoryEvent[], gapMs = BUNDLE_GAP_MS): HistoryItem[] {
  const items: HistoryItem[] = [];
  let run: HistoryEvent[] = [];
  const flush = () => {
    if (run.length === 1) items.push({ kind: 'single', event: run[0] });
    else if (run.length > 1) items.push({ kind: 'bundle', id: `bundle-${run[0].id}`, events: run });
    run = [];
  };
  for (const e of events) {
    if (ALONE.has(e.field)) {
      flush();
      items.push({ kind: 'single', event: e });
      continue;
    }
    const last = run[run.length - 1];
    const joins =
      last && actor(last) === actor(e) && Math.abs(Date.parse(e.createdAt) - Date.parse(last.createdAt)) <= gapMs;
    if (!joins) flush();
    run.push(e);
  }
  flush();
  return items;
}

const FIELD_WORDS: Record<string, string> = {
  status: 'status',
  priority: 'priority',
  assigneeId: 'the assignee',
  dueDate: 'the due date',
  startDate: 'the start date',
  storyPoints: 'story points',
  taskType: 'the type',
  parentTaskId: 'the parent task',
  title: 'the title',
  description: 'the description',
  blockedOn: 'what it is blocked on',
  position: 'its place on the board',
};

const TIMES = ['', '', ' twice', ' three times'];

function joinWords(words: string[]): string {
  if (words.length <= 1) return words.join('');
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`;
}

/** "changed status twice, priority and the due date". */
export function bundleSummary(events: HistoryEvent[]): string {
  const counts = new Map<string, number>();
  for (const e of events) counts.set(e.field, (counts.get(e.field) ?? 0) + 1);
  const words = [...counts].map(([field, count]) => {
    const word = FIELD_WORDS[field] ?? field;
    return `${word}${TIMES[count] ?? ` ${count} times`}`;
  });
  return `changed ${joinWords(words)}`;
}
