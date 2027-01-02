import type { PinnedItem, SavedItem } from '@/shared/api/client';

/**
 * Save for later and Pinned, without React: where each thing opens, the
 * "remind me" choices, and how a reminder time is said. Private to each
 * person (owner decisions of 2 January 2027).
 */

/** Where a saved thing opens. An email's item id is "<folder>/<thread>", its place the mailbox. */
export function savedPath(item: Pick<SavedItem, 'kind' | 'itemId' | 'place'>): string | null {
  switch (item.kind) {
    case 'message':
      return item.place ? `/chat/${item.place}?message=${encodeURIComponent(item.itemId)}` : null;
    case 'task':
      return `/tasks/${item.itemId}`;
    case 'file':
      return `/drive/f/${item.itemId}`;
    case 'email':
      return item.place ? `/mail/${item.place}/${item.itemId}` : null;
  }
  return null;
}

/** Where a pinned thing opens. */
export function pinPath(pin: Pick<PinnedItem, 'kind' | 'itemId' | 'key'>): string {
  switch (pin.kind) {
    case 'conversation':
    case 'channel':
      return `/chat/${pin.itemId}`;
    case 'project':
      return pin.key ? `/tasks?projects=${encodeURIComponent(pin.key)}` : '/projects';
    case 'view':
      return `/tasks?view=${pin.itemId}`;
  }
}

export interface RemindChoice {
  id: 'hour' | 'tonight' | 'tomorrow' | 'week';
  label: string;
  at: Date;
}

/** 9 in the morning of a day, local time. */
function morningOf(d: Date): Date {
  const out = new Date(d);
  out.setHours(9, 0, 0, 0);
  return out;
}

/**
 * The "remind me" choices from now: in an hour, this evening (while it is
 * still before 5 pm), tomorrow morning, and next Monday morning.
 */
export function remindChoices(now = new Date()): RemindChoice[] {
  const choices: RemindChoice[] = [{ id: 'hour', label: 'In 1 hour', at: new Date(now.getTime() + 60 * 60 * 1000) }];
  if (now.getHours() < 17) {
    const evening = new Date(now);
    evening.setHours(18, 0, 0, 0);
    choices.push({ id: 'tonight', label: 'This evening', at: evening });
  }
  const tomorrow = new Date(now);
  tomorrow.setDate(now.getDate() + 1);
  choices.push({ id: 'tomorrow', label: 'Tomorrow morning', at: morningOf(tomorrow) });
  const monday = new Date(now);
  monday.setDate(now.getDate() + (((8 - now.getDay()) % 7) || 7));
  choices.push({ id: 'week', label: 'Next week', at: morningOf(monday) });
  return choices;
}

/** "Today 18:00", "Tomorrow 09:00", "Mon 5 Jan 09:00": when a reminder goes off. */
export function remindText(iso: string, now = new Date()): string {
  const d = new Date(iso);
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  const tomorrow = new Date(now);
  tomorrow.setDate(now.getDate() + 1);
  if (d.toDateString() === now.toDateString()) return `Today ${time}`;
  if (d.toDateString() === tomorrow.toDateString()) return `Tomorrow ${time}`;
  const day = d.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' });
  return `${day} ${time}`;
}

/** The key a saved thing is known by in the list: its kind and id. */
export const savedKey = (kind: string, itemId: string) => `${kind}:${itemId}`;

/** What the small square beside a saved thing says it is. */
export const SAVED_KIND_WORDS: Record<SavedItem['kind'], string> = {
  message: 'Message',
  task: 'Task',
  file: 'File',
  email: 'Email',
};
