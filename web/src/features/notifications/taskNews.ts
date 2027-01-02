// What somebody has not yet read about a task, in words for the card: "Pat
// commented", "2 new · Status: In review". A dot said only that something had
// happened, in the same blue as everything else on the board.

/** One task's unread news, as GET /notifications/unread-tasks says it. */
export interface TaskNews {
  taskId: string;
  /** How many notifications about it are unread. */
  count: number;
  /** The latest one's kind: task.comment, task.updated, task.mention... */
  type: string;
  /** Who did the latest thing; older notifications do not say. */
  actorName?: string;
  /** The status the latest change of status moved it to. */
  status?: string;
  /** Every field the unread changes touched. */
  fields: string[];
  latestAt: string;
  /** When the earliest unread news arrived. */
  since: string;
}

const STATUS_WORDS: Record<string, string> = {
  todo: 'To do',
  in_progress: 'In progress',
  in_review: 'In review',
  blocked: 'Blocked',
  done: 'Done',
};

/** What one field changing on its own is called on a card. */
const FIELD_WORDS: Record<string, string> = {
  dueDate: 'Due date changed',
  startDate: 'Start date changed',
  priority: 'Priority changed',
  assigneeId: 'Reassigned',
  title: 'Renamed',
  description: 'Description changed',
  blockedOn: 'Blocker changed',
  storyPoints: 'Story points changed',
  taskType: 'Type changed',
  parentTaskId: 'Moved under another task',
};

const CODE_WORDS: Record<string, string> = {
  'code.review_requested': 'Review requested',
  'code.review': 'Pull request reviewed',
  'code.checks_failed': 'Checks failed',
  'code.mention': 'Mentioned you',
};

/** Somebody's first name, which is what fits on a card. */
function firstName(name: string): string {
  return name.trim().split(/\s+/)[0] ?? name;
}

/** What happened, latest first, with the actor's name as given. */
function whatHappened(news: TaskNews, name: (full: string) => string): string {
  const actor = news.actorName?.trim() ? name(news.actorName.trim()) : '';
  switch (news.type) {
    case 'task.comment':
      return actor ? `${actor} commented` : 'New comment';
    case 'task.mention':
      return actor ? `${actor} mentioned you` : 'Mentioned you';
    // The card already says "Assigned to you" once it is yours, so the news
    // says who handed it over, or that it is new.
    case 'task.assigned':
      return actor ? `${actor} assigned you` : 'Newly assigned to you';
    case 'task.added':
      return actor ? `${actor} added you` : 'Added you';
    case 'task.updated': {
      // The status is the most telling change, so it is named whenever it moved.
      if (news.fields.includes('status') && news.status) return `Status: ${STATUS_WORDS[news.status] ?? news.status}`;
      if (news.fields.length === 1 && FIELD_WORDS[news.fields[0]]) return FIELD_WORDS[news.fields[0]];
      return actor ? `${actor} updated it` : 'Updated';
    }
    default:
      return CODE_WORDS[news.type] ?? 'Updated';
  }
}

/**
 * The words a card wears for a task's news, short for the card and in full
 * for a screen reader and the tooltip.
 */
export function newsLabel(news: TaskNews): { short: string; spoken: string } {
  const more = news.count > 1 ? `${news.count} new · ` : '';
  const short = more + whatHappened(news, firstName);
  const full = whatHappened(news, (n) => n);
  const spoken =
    news.count > 1 ? `${news.count} updates since you last opened it, latest: ${full}` : `Updated since you last opened it: ${full}`;
  return { short, spoken };
}

/**
 * Cards with news first, each group in the order given: what you have not
 * read about is what you came to the board to find.
 */
export function newsFirst<T extends { id: string }>(tasks: T[], news: { has: (id: string) => boolean }): T[] {
  const rank = (t: T) => (news.has(t.id) ? 0 : 1);
  return [...tasks].sort((a, b) => rank(a) - rank(b));
}

/**
 * How many tasks with news the board in front of you does not show: all of
 * them, less those its columns hold, loaded or not.
 */
export function hiddenNews(total: number, inView: Record<string, number> | undefined): number {
  if (!inView) return 0;
  const shown = Object.values(inView).reduce((n, c) => n + c, 0);
  return Math.max(0, total - shown);
}

/** How long before the earliest news a comment or change still counts as part of it. */
const LEEWAY_MS = 2_000;

/**
 * Whether a comment or change is new since you last looked: made by somebody
 * else, at or after the moment the earliest unread news arrived. The
 * notification is written just after what it is about, so a few seconds'
 * leeway keeps the thing itself on the new side of the line.
 */
export function isNewSince(item: { createdAt: string; userId?: string }, since: string | null | undefined, me: string | undefined): boolean {
  if (!since) return false;
  if (me && item.userId === me) return false;
  return Date.parse(item.createdAt) >= Date.parse(since) - LEEWAY_MS;
}

/** What a notification's or a history entry's field is shown as on the task's panel. */
export const PROPERTY_OF_FIELD: Record<string, string> = {
  status: 'status',
  blockedOn: 'status',
  assigneeId: 'assignee',
  dueDate: 'due',
  priority: 'priority',
  labels: 'labels',
  taskType: 'type',
  projectId: 'project',
  project: 'project',
};
