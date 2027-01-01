/** The number a section of the app wears, and how a screen reader says it. */
export interface NavBadge {
  count: number;
  testId: string;
  spoken: string;
}

/** Chat counts conversations with unread messages; Tasks, tasks with unread news; Mail, unread conversations in the Inbox. */
export function navBadge(path: string, unread: { chats: number; tasks: number; mail?: number }): NavBadge | null {
  if (path === '/chat' && unread.chats > 0) {
    const n = unread.chats;
    return { count: n, testId: 'chat-unread-badge', spoken: n === 1 ? '1 chat with unread messages' : `${n} chats with unread messages` };
  }
  if (path === '/tasks' && unread.tasks > 0) {
    const n = unread.tasks;
    return { count: n, testId: 'tasks-unread-badge', spoken: n === 1 ? '1 task with unread updates' : `${n} tasks with unread updates` };
  }
  if (path === '/mail' && (unread.mail ?? 0) > 0) {
    const n = unread.mail ?? 0;
    return { count: n, testId: 'mail-unread-badge', spoken: n === 1 ? '1 unread conversation in Mail' : `${n} unread conversations in Mail` };
  }
  return null;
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
