/**
 * How a meeting repeats, as the Repeats control picks it and the server keeps
 * it (internal/recurrence). The words here match the server's, so a meeting
 * reads the same in the dialog, on the calendar and in the guest's email.
 */

/** As the server sends and takes it. Weekdays are ISO: Monday 1 to Sunday 7. */
export interface Repeat {
  freq: 'daily' | 'weekly' | 'monthly';
  interval?: number;
  weekdays?: number[];
  monthlyBy?: 'day' | 'weekday' | 'lastweekday';
  /** The last date it may happen on, 2027-03-31. */
  until?: string;
  /** How many meetings in all. */
  count?: number;
}

/** The choices in the Repeats list. */
export type RepeatKind = 'none' | 'daily' | 'weekdays' | 'weekly' | 'biweekly' | 'monthly-day' | 'monthly-weekday' | 'monthly-last';

export type EndKind = 'never' | 'until' | 'count';

export const DAY_NAMES = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];
const ORDINALS = ['first', 'second', 'third', 'fourth', 'fifth'];
const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];

/** The ISO weekday of a date, Monday 1 to Sunday 7. */
export function isoDay(d: Date): number {
  return d.getDay() === 0 ? 7 : d.getDay();
}

/** "1st", "2nd", "14th", "31st". */
export function dayOfMonth(n: number): string {
  const tens = n % 100;
  let suffix = 'th';
  if (tens < 11 || tens > 13) suffix = ['th', 'st', 'nd', 'rd'][n % 10] ?? 'th';
  return `${n}${suffix}`;
}

/** "a", "a and b", "a, b and c". */
export function list(names: string[]): string {
  if (names.length <= 1) return names.join('');
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/** Whether a date is the last such weekday of its month. */
export function isLastWeekdayOfMonth(d: Date): boolean {
  const next = new Date(d);
  next.setDate(d.getDate() + 7);
  return next.getMonth() !== d.getMonth();
}

/** "the second Tuesday", "the last Friday". */
function nthOf(d: Date, last: boolean): string {
  const name = DAY_NAMES[isoDay(d) - 1];
  return last ? `the last ${name}` : `the ${ORDINALS[Math.floor((d.getDate() - 1) / 7)]} ${name}`;
}

/**
 * Each choice the list offers for a meeting starting on this date, with its
 * words. weekdays are the days picked for a weekly one, which it is worded with.
 */
export function repeatChoices(start: Date, weekdays: number[] = []): { kind: RepeatKind; label: string }[] {
  const picked = weekdays.length > 0 ? [...weekdays].sort((a, b) => a - b) : [isoDay(start)];
  const day = list(picked.map((d) => DAY_NAMES[d - 1]));
  const choices: { kind: RepeatKind; label: string }[] = [
    { kind: 'none', label: 'Does not repeat' },
    { kind: 'daily', label: 'Every day' },
    { kind: 'weekdays', label: 'Every weekday (Monday to Friday)' },
    { kind: 'weekly', label: `Weekly on ${day}` },
    { kind: 'biweekly', label: `Every 2 weeks on ${day}` },
    { kind: 'monthly-day', label: `Monthly on the ${dayOfMonth(start.getDate())}` },
  ];
  // The fifth Tuesday is always the last one, which reads better.
  if (start.getDate() <= 28) choices.push({ kind: 'monthly-weekday', label: `Monthly on ${nthOf(start, false)}` });
  if (isLastWeekdayOfMonth(start)) choices.push({ kind: 'monthly-last', label: `Monthly on ${nthOf(start, true)}` });
  return choices;
}

/**
 * The choice as the start allows it: one the date no longer offers (the last
 * Tuesday, after moving to the 8th) falls back to the same date each month.
 */
export function availableKind(kind: RepeatKind, start: Date | null): RepeatKind {
  if (!start || repeatChoices(start).some((c) => c.kind === kind)) return kind;
  return kind.startsWith('monthly') ? 'monthly-day' : kind;
}

/** Whether the choice repeats on days of the week picked by hand. */
export const picksDays = (kind: RepeatKind) => kind === 'weekly' || kind === 'biweekly';

/** The rule a choice makes, or null for one that does not repeat. */
export function repeatOf(
  kind: RepeatKind,
  weekdays: number[],
  end: { kind: EndKind; until: string; count: number }
): Repeat | null {
  let r: Repeat;
  switch (kind) {
    case 'none':
      return null;
    case 'daily':
      r = { freq: 'daily' };
      break;
    case 'weekdays':
      r = { freq: 'weekly', weekdays: [1, 2, 3, 4, 5] };
      break;
    case 'weekly':
    case 'biweekly':
      r = { freq: 'weekly', weekdays: [...weekdays].sort((a, b) => a - b), ...(kind === 'biweekly' ? { interval: 2 } : {}) };
      break;
    case 'monthly-day':
      r = { freq: 'monthly', monthlyBy: 'day' };
      break;
    case 'monthly-weekday':
      r = { freq: 'monthly', monthlyBy: 'weekday' };
      break;
    case 'monthly-last':
      r = { freq: 'monthly', monthlyBy: 'lastweekday' };
      break;
    default:
      return null;
  }
  if (end.kind === 'until' && end.until) r.until = end.until;
  if (end.kind === 'count' && end.count > 0) r.count = end.count;
  return r;
}

/** The choice and days a stored rule shows as, for editing it. */
export function choiceOf(repeat: Repeat | undefined | null): { kind: RepeatKind; weekdays: number[]; end: EndKind } {
  const end: EndKind = repeat?.until ? 'until' : repeat?.count ? 'count' : 'never';
  if (!repeat) return { kind: 'none', weekdays: [], end: 'never' };
  const interval = repeat.interval ?? 1;
  const days = [...(repeat.weekdays ?? [])].sort((a, b) => a - b);
  switch (repeat.freq) {
    case 'daily':
      return { kind: 'daily', weekdays: [], end };
    case 'weekly':
      if (interval === 1 && days.join() === '1,2,3,4,5') return { kind: 'weekdays', weekdays: days, end };
      return { kind: interval === 2 ? 'biweekly' : 'weekly', weekdays: days, end };
    case 'monthly':
      return { kind: repeat.monthlyBy === 'weekday' ? 'monthly-weekday' : repeat.monthlyBy === 'lastweekday' ? 'monthly-last' : 'monthly-day', weekdays: [], end };
  }
}

/** "31 March 2027" from "2027-03-31". */
export function longDate(isoDate: string): string {
  const [y, m, d] = isoDate.split('-').map(Number);
  return `${d} ${MONTHS[m - 1]} ${y}`;
}

/**
 * How it repeats, as the server says it: "Every Tuesday and Thursday, until 31
 * March 2027". start is the first meeting, which a monthly rule takes its day
 * from.
 */
export function describeRepeat(repeat: Repeat, start: Date): string {
  const interval = repeat.interval ?? 1;
  let pattern = '';
  switch (repeat.freq) {
    case 'daily':
      pattern = interval === 1 ? 'Every day' : `Every ${interval} days`;
      break;
    case 'weekly': {
      const days = [...(repeat.weekdays ?? [])].sort((a, b) => a - b);
      if (interval === 1 && days.join() === '1,2,3,4,5') pattern = 'Every weekday (Monday to Friday)';
      else if (interval === 1 && days.length === 7) pattern = 'Every day';
      else {
        const names = list(days.map((d) => DAY_NAMES[d - 1]));
        pattern = interval === 1 ? `Every ${names}` : `Every ${interval} weeks on ${names}`;
      }
      break;
    }
    case 'monthly': {
      const on =
        repeat.monthlyBy === 'weekday'
          ? nthOf(start, false)
          : repeat.monthlyBy === 'lastweekday'
            ? nthOf(start, true)
            : `the ${dayOfMonth(start.getDate())}`;
      pattern = interval === 1 ? `Monthly on ${on}` : `Every ${interval} months on ${on}`;
      break;
    }
  }
  if (repeat.until) return `${pattern}, until ${longDate(repeat.until)}`;
  if (repeat.count === 1) return `${pattern}, once`;
  if (repeat.count) return `${pattern}, ${repeat.count} times`;
  return pattern;
}

/** Why a rule cannot be saved, or null. */
export function repeatProblem(kind: RepeatKind, weekdays: number[], end: { kind: EndKind; until: string; count: number }, start: Date | null): string | null {
  if (kind === 'none') return null;
  if (picksDays(kind) && weekdays.length === 0) return 'Pick at least one day for it to repeat on.';
  if (end.kind === 'until') {
    if (!/^\d{4}-\d{2}-\d{2}$/.test(end.until)) return 'Pick the last date it happens on.';
    if (start && end.until < localDate(start)) return 'The last date is before the first meeting.';
  }
  if (end.kind === 'count' && (!Number.isInteger(end.count) || end.count < 1 || end.count > 999)) return 'It can end after 1 to 999 meetings.';
  return null;
}

/** "2026-12-08" in this browser's zone. */
export function localDate(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** The browser's own time zone, which a series keeps its local time in. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

/** Which meetings of a series an edit or a cancellation is for. */
export type SeriesScope = 'one' | 'following' | 'all';

export const SCOPE_LABEL: Record<SeriesScope, string> = {
  one: 'This meeting',
  following: 'This and following meetings',
  all: 'All meetings',
};
