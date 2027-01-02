import { addDays, format, isSameDay } from 'date-fns';

interface When {
  startedAt?: string;
  endedAt?: string;
  scheduledStart?: string;
  scheduledEnd?: string;
  createdAt: string;
}

/** "Today ", "Yesterday ", "Tomorrow ", or "Dec 29 · " (with the year when it is another one). */
function dayPart(day: Date, now: Date): string {
  if (isSameDay(day, now)) return 'Today ';
  if (isSameDay(day, addDays(now, -1))) return 'Yesterday ';
  if (isSameDay(day, addDays(now, 1))) return 'Tomorrow ';
  return `${format(day, day.getFullYear() === now.getFullYear() ? 'MMM d' : 'MMM d, yyyy')} · `;
}

/** "11:00 – 11:42 AM", or "11:30 AM – 12:15 PM" across noon; the end's day when it is another. */
function range(start: Date, end: Date, now: Date): string {
  if (!isSameDay(start, end)) return `${format(start, 'h:mm a')} – ${dayPart(end, now)}${format(end, 'h:mm a')}`;
  const sameHalf = format(start, 'a') === format(end, 'a');
  return sameHalf ? `${format(start, 'h:mm')} – ${format(end, 'h:mm a')}` : `${format(start, 'h:mm a')} – ${format(end, 'h:mm a')}`;
}

/**
 * When a call was, in the short line of its row on the Side5Meetings board:
 * "Today 11:00 – 11:42 AM", "Dec 29 · 4:00 – 5:02 PM", and what became of one
 * that never happened after it: "Today 10:58 AM · missed".
 */
export function callWhen(call: When, now: Date, outcome?: string): string {
  const tail = outcome ? ` · ${outcome}` : '';
  if (call.startedAt && !outcome) {
    const start = new Date(call.startedAt);
    if (!call.endedAt) return `${dayPart(start, now)}from ${format(start, 'h:mm a')}`;
    return `${dayPart(start, now)}${range(start, new Date(call.endedAt), now)}`;
  }
  if (call.scheduledStart) {
    const start = new Date(call.scheduledStart);
    const body = call.scheduledEnd ? range(start, new Date(call.scheduledEnd), now) : format(start, 'h:mm a');
    return `${dayPart(start, now)}${body}${tail}`;
  }
  const at = new Date(call.startedAt ?? call.createdAt);
  return `${dayPart(at, now)}${format(at, 'h:mm a')}${tail}`;
}
