/**
 * The mark a place wears when something in it is new, and how a screen reader
 * says it. Only Activity shows a red number, so red always means "for you";
 * Chat shows a dot, and Mail and Tasks a grey number.
 */
export interface NavBadge {
  count: number;
  testId: string;
  spoken: string;
  /** alert: a red number. dot: a dot, the number only spoken. count: a grey number. */
  look: 'alert' | 'dot' | 'count';
}

export interface Unread {
  chats: number;
  tasks: number;
  mail?: number;
  activity?: number;
}

const plural = (n: number, one: string, many: string) => (n === 1 ? `1 ${one}` : `${n} ${many}`);

/**
 * Activity counts unread notifications; Chat, conversations with unread
 * messages; Tasks, tasks with unread news; Mail, unread conversations in the
 * Inbox.
 */
export function navBadge(path: string, unread: Unread): NavBadge | null {
  if (path === '/activity' && (unread.activity ?? 0) > 0) {
    const n = unread.activity ?? 0;
    return { count: n, testId: 'activity-unread-badge', look: 'alert', spoken: plural(n, 'unread notification', 'unread notifications') };
  }
  if (path === '/chat' && unread.chats > 0) {
    const n = unread.chats;
    return { count: n, testId: 'chat-unread-badge', look: 'dot', spoken: plural(n, 'chat with unread messages', 'chats with unread messages') };
  }
  if (path === '/tasks' && unread.tasks > 0) {
    const n = unread.tasks;
    return { count: n, testId: 'tasks-unread-badge', look: 'count', spoken: plural(n, 'task with unread updates', 'tasks with unread updates') };
  }
  if (path === '/mail' && (unread.mail ?? 0) > 0) {
    const n = unread.mail ?? 0;
    return { count: n, testId: 'mail-unread-badge', look: 'count', spoken: plural(n, 'unread conversation in Mail', 'unread conversations in Mail') };
  }
  return null;
}

/** Activity's red number as drawn: up to 99, then 99+. */
export function alertText(n: number): string {
  return n > 99 ? '99+' : String(n);
}

/**
 * Where a section's link goes. With news on tasks it goes straight to those
 * tasks: the number said there was something to look at, and the board in
 * whatever view you left it often did not show it.
 */
export function navTarget(path: string, unread: { tasks: number }): string {
  if (path === '/tasks' && unread.tasks > 0) return '/tasks?updated=1';
  return path;
}
