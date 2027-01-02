/**
 * Acting on several tasks at once. The server changes one task per request,
 * so each is asked for in turn, a few at a time, and whatever the server
 * refuses (a task that is not yours to change) is counted, not fatal.
 */
export async function applyToEach(ids: string[], act: (id: string) => Promise<unknown>, atOnce = 4): Promise<{ done: string[]; failed: string[] }> {
  const done: string[] = [];
  const failed: string[] = [];
  for (let i = 0; i < ids.length; i += atOnce) {
    const part = ids.slice(i, i + atOnce);
    const results = await Promise.allSettled(part.map((id) => act(id)));
    results.forEach((r, j) => (r.status === 'fulfilled' ? done : failed).push(part[j]));
  }
  return { done, failed };
}

/** "Moved to Done: 3 tasks. 1 could not be changed." */
export function bulkWords(what: string, done: number, failed: number): string {
  const ok = done > 0 ? `${what}: ${done} ${done === 1 ? 'task' : 'tasks'}.` : '';
  const bad = failed > 0 ? `${failed} could not be changed.` : '';
  return [ok, bad].filter(Boolean).join(' ');
}

/** The set with the task picked, or unpicked if it was. */
export function toggled(set: ReadonlySet<string>, id: string): Set<string> {
  const next = new Set(set);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

/** How long a deleted task can be taken back from its toast. */
export const TASK_UNDO_MS = 10_000;

/** 'Deleted "Fix login"', or "Deleted 3 tasks". */
export function deletedWords(titles: string[]): string {
  if (titles.length === 1) return titles[0] ? `Deleted "${titles[0]}"` : 'Deleted 1 task';
  return `Deleted ${titles.length} tasks`;
}
