import { TASK_STATUS_LOOK } from '@teamup/ui/status-icon';
import { dueLabel } from '@/features/tasks/dueDate';
import { splitTaskKeys } from './MentionUI';

/** How many tasks one message shows as cards under it; more would bury the words. */
export const MAX_UNFURLS = 3;

/**
 * The tasks a message names, each once, in the order written, as cards go
 * under it. A key inside a web address is part of the address, not a task.
 */
export function unfurlKeys(content: string, prefixes: Set<string>): string[] {
  const words = content.replace(/\bhttps?:\/\/\S+/gi, ' ');
  const keys: string[] = [];
  for (const piece of splitTaskKeys(words, prefixes)) {
    if (!('key' in piece) || keys.includes(piece.key)) continue;
    keys.push(piece.key);
    if (keys.length === MAX_UNFURLS) break;
  }
  return keys;
}

/**
 * The line under a task card's title: "In progress · Alice Archer · Due Jan 8".
 * A phone's narrower card leaves the person out.
 */
export function taskCardLine(
  task: { status: string; assigneeName?: string | null; dueDate?: string | null },
  now: Date = new Date(),
  { person = true }: { person?: boolean } = {}
): string {
  const status = (TASK_STATUS_LOOK[task.status] ?? TASK_STATUS_LOOK.todo).label;
  const due = dueLabel(task, now)?.text;
  return [status, person && task.assigneeName, due].filter(Boolean).join(' · ');
}
