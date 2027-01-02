/**
 * Send later (MailCompose board): the times offered beside Send, the words
 * for when a scheduled message goes, and a custom time checked before the
 * server is asked. Pure: no React, no requests.
 */
import { addDays, differenceInCalendarDays, format, isValid, parse, setHours, startOfHour, startOfDay } from 'date-fns';

export interface LaterPreset {
  label: string;
  at: Date;
}

/** How far ahead a message can be scheduled; the server holds the same. */
const MAX_AHEAD_DAYS = 366;

const at = (day: Date, hour: number) => setHours(startOfDay(day), hour);

/**
 * Later today (three hours on, on the hour, until 20:00), tomorrow morning
 * (08:00) and afternoon (13:00), and Monday morning unless tomorrow is Monday.
 */
export function laterPresets(now: Date): LaterPreset[] {
  const out: LaterPreset[] = [];
  const later = startOfHour(new Date(now.getTime() + 3 * 3_600_000));
  if (differenceInCalendarDays(later, now) === 0 && later.getHours() <= 20) out.push({ label: 'Later today', at: later });
  const tomorrow = addDays(now, 1);
  out.push({ label: 'Tomorrow morning', at: at(tomorrow, 8) });
  out.push({ label: 'Tomorrow afternoon', at: at(tomorrow, 13) });
  if (tomorrow.getDay() !== 1) {
    const toMonday = (8 - now.getDay()) % 7 || 7;
    out.push({ label: 'Monday morning', at: at(addDays(now, toMonday), 8) });
  }
  return out;
}

/** "today at 13:00", "tomorrow at 08:00", "Mon 11 Jan at 08:00". */
export function scheduledWords(when: Date, now: Date = new Date()): string {
  const days = differenceInCalendarDays(when, now);
  const time = format(when, 'HH:mm');
  if (days === 0) return `today at ${time}`;
  if (days === 1) return `tomorrow at ${time}`;
  return `${format(when, days > 300 ? 'EEE d MMM yyyy' : 'EEE d MMM')} at ${time}`;
}

/** Parses a datetime-local value ("2027-01-08T09:30"), or null. */
export function parseLocal(value: string): Date | null {
  if (!value) return null;
  const d = parse(value, "yyyy-MM-dd'T'HH:mm", new Date());
  return isValid(d) ? d : null;
}

/** What is wrong with a custom time, or null when it can be scheduled. */
export function customTimeProblem(value: string, now: Date = new Date()): string | null {
  const d = parseLocal(value);
  if (!d) return 'Choose a day and time.';
  if (d.getTime() <= now.getTime()) return 'Choose a time that has not passed yet.';
  if (d.getTime() > addDays(now, MAX_AHEAD_DAYS).getTime()) return 'A message can be scheduled at most a year ahead.';
  return null;
}
