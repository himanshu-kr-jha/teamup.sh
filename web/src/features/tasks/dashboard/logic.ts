import type {
  ContributionPerson,
  DashboardScope,
  TaskBuckets,
  TaskCounts,
  TaskSummary,
} from '@/shared/types/dashboard';
import { formatDate } from '@/shared/utils/cn';

export type TabId = 'overview' | 'person' | 'scrum' | 'history' | 'contribution';

/** The reports, in the order their tabs read, at /tasks/reports. */
export const REPORT_TABS = ['overview', 'person', 'scrum', 'history', 'contribution'] as const satisfies readonly TabId[];

export const TAB_LABELS: Record<TabId, string> = {
  overview: 'Overview',
  person: 'By person',
  scrum: 'Scrum',
  history: 'History',
  contribution: 'Contribution',
};

/** Which tabs somebody gets is the server's call, made by the scope it returns. */
export function tabsForScope(scope: DashboardScope): TabId[] {
  return scope === 'self' ? ['overview'] : [...REPORT_TABS];
}

/**
 * The tab to show for what the address asks. With the scope still unknown a real
 * tab is honoured, so a reload of a manager's deep link does not bounce to
 * Overview; anything else, or a tab this person does not get, is Overview.
 */
export function resolveTab(requested: string | null, scope: DashboardScope | undefined): TabId {
  if (!requested || !(requested in TAB_LABELS)) return 'overview';
  const tab = requested as TabId;
  if (!scope) return tab;
  return tabsForScope(scope).includes(tab) ? tab : 'overview';
}

const PRIORITY_RANK: Record<string, number> = { urgent: 0, high: 1, medium: 2, low: 3 };

type Orderable = Pick<TaskSummary, 'title' | 'priority' | 'overdue' | 'dueDate'>;

/** Most pressing first: overdue, then priority, then nearest due date. */
export function orderTasks<T extends Orderable>(tasks: T[]): T[] {
  const dueAt = (t: T) => (t.dueDate ? new Date(t.dueDate).getTime() : Infinity);
  return [...tasks].sort(
    (a, b) =>
      Number(b.overdue) - Number(a.overdue) ||
      (PRIORITY_RANK[a.priority] ?? 9) - (PRIORITY_RANK[b.priority] ?? 9) ||
      (dueAt(a) === dueAt(b) ? 0 : dueAt(a) - dueAt(b)) ||
      a.title.localeCompare(b.title)
  );
}

function latestFinishedFirst<T extends { completedAt: string | null }>(tasks: T[]): T[] {
  const at = (t: T) => (t.completedAt ? new Date(t.completedAt).getTime() : 0);
  return [...tasks].sort((a, b) => at(b) - at(a));
}

/** Overdue is left out of the sum because those tasks are already counted in their status. */
function hasWork(c: TaskCounts): boolean {
  return c.pending + c.ongoing + c.blocked + c.completed + (c.addedTo ?? 0) > 0;
}

/** Whoever is stuck comes up first and whoever has nothing last, alphabetical otherwise. */
export function orderPeople<T extends { name: string; counts: TaskCounts }>(people: T[]): T[] {
  const rank = (p: T) => (p.counts.blocked > 0 ? 0 : hasWork(p.counts) ? 1 : 2);
  return [...people].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

export function orderContributions(people: ContributionPerson[]): ContributionPerson[] {
  return [...people].sort(
    (a, b) => b.completed - a.completed || b.involved - a.involved || a.name.localeCompare(b.name)
  );
}

export interface BucketSection {
  key: keyof TaskBuckets;
  label: string;
  tasks: TaskSummary[];
}

/** One person's tasks under the spec's headings, in the order the tiles read. */
export function bucketSections(buckets: TaskBuckets): BucketSection[] {
  const all: BucketSection[] = [
    { key: 'pending', label: 'To Do', tasks: orderTasks(buckets.pending) },
    { key: 'ongoing', label: 'In Progress', tasks: orderTasks(buckets.ongoing) },
    { key: 'blocked', label: 'Blocked', tasks: orderTasks(buckets.blocked) },
    { key: 'overdue', label: 'Overdue', tasks: orderTasks(buckets.overdue) },
    // Somebody else's task they are on, so it stays apart from their own work.
    { key: 'addedTo', label: 'Following', tasks: orderTasks(buckets.addedTo ?? []) },
    { key: 'completed', label: 'Done', tasks: latestFinishedFirst(buckets.completed) },
  ];
  return all.filter((section) => section.tasks.length > 0);
}

export interface DateRange {
  /** Local calendar days, as a date input reads them: YYYY-MM-DD. */
  from: string;
  to: string;
}

const RANGE_DAYS = 30;

function toDayString(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

export function defaultRange(now: Date = new Date()): DateRange {
  const from = new Date(now);
  from.setDate(from.getDate() - RANGE_DAYS);
  return { from: toDayString(from), to: toDayString(now) };
}

function isDay(value: string | null): value is string {
  if (!value || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  return toDayString(new Date(`${value}T00:00:00`)) === value;
}

/** The range in the address, with the default standing in for anything that is not a date. */
export function readRange(from: string | null, to: string | null, now: Date = new Date()): DateRange {
  const fallback = defaultRange(now);
  return { from: isDay(from) ? from : fallback.from, to: isDay(to) ? to : fallback.to };
}

export function rangeProblem(range: DateRange): string | null {
  return range.from > range.to ? 'The start date must be on or before the end date.' : null;
}

/** Whole local days, as the instants the API takes. */
export function rangeToApi(range: DateRange): { from: string; to: string } {
  return {
    from: new Date(`${range.from}T00:00:00.000`).toISOString(),
    to: new Date(`${range.to}T23:59:59.999`).toISOString(),
  };
}

/** Where the next page of a list starts, or undefined if that page was the last. */
export function nextBefore(page: { createdAt: string }[], limit: number): string | undefined {
  return page.length === limit ? page[page.length - 1].createdAt : undefined;
}

export const NOTES_MAX_BYTES = 5000;

/** The server limits notes in bytes, and a non-Latin script uses several per letter. */
export function notesByteLength(notes: string): number {
  return new TextEncoder().encode(notes).length;
}

export function scrumLabel(scrum: { teamName: string | null; scope: 'team' | 'org' }): string {
  if (scrum.teamName) return scrum.teamName;
  return scrum.scope === 'org' ? 'Whole organization' : 'All their teams';
}

/** Completed means something different per scope, so the tile has to say which. */
export function completedCaption(scope: DashboardScope, lastScrumAt: string | null): string {
  if (scope === 'self') return 'Done counts the last 7 days. In Progress includes In Review.';
  if (!lastScrumAt) return 'Done counts the last 7 days, as no scrum has been saved yet. In Progress includes In Review.';
  return `Done counts work since the last scrum on ${formatDate(lastScrumAt)}. In Progress includes In Review.`;
}

export { hiddenSides } from '@/shared/utils/hiddenSides';
