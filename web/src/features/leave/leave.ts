/** Rules about leave, as plain functions. The server checks all of it again. */
import type { LeaveBalance, LeaveChange, LeavePart, LeaveQuote, LeaveRecord, LeaveStatus, LeaveType } from '@/shared/api/client';

/** A date such as 2026-11-18, read as that day and never as an instant. */
function asDay(date: string): Date {
  return new Date(`${date}T12:00:00`);
}

/** Moves a YYYY-MM-DD date by some days. */
export function addDays(date: string, days: number): string {
  const d = asDay(date);
  d.setDate(d.getDate() + days);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** "Wed, Nov 18", with the year only when it is not this year. */
export function dayLabel(date: string, today: string): string {
  const sameYear = date.slice(0, 4) === today.slice(0, 4);
  return asDay(date).toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    ...(sameYear ? {} : { year: 'numeric' }),
  });
}

/**
 * The days the holidays list reads: this year and next, and in January last
 * December too. Without it, on New Year's day a holiday added for the week
 * before was saved and then nowhere to be seen, so nobody could take it off.
 */
export function holidayRange(today: string): { from: string; to: string } {
  const year = Number(today.slice(0, 4));
  const from = today.slice(5, 7) === '01' ? `${year - 1}-12-01` : `${year}-01-01`;
  return { from, to: `${year + 1}-12-31` };
}

const HALF: Record<LeavePart, string> = { full: '', morning: 'morning', afternoon: 'afternoon' };

/** Which days a record covers, in words. */
export function describeLeave(l: Pick<LeaveRecord, 'startsOn' | 'endsOn' | 'part'>, today: string): string {
  const first = dayLabel(l.startsOn, today);
  if (l.part !== 'full') return `${first}, ${HALF[l.part]}`;
  if (l.endsOn === null) return `From ${first}, no return date yet`;
  if (l.endsOn === l.startsOn) return first;
  return `${first} to ${dayLabel(l.endsOn, today)}`;
}

/** How many days a record covers: a half day is a half. Open-ended has none yet. */
export function leaveDays(l: Pick<LeaveRecord, 'startsOn' | 'endsOn' | 'part'>): number | null {
  if (l.part !== 'full') return 0.5;
  if (l.endsOn === null) return null;
  return Math.round((asDay(l.endsOn).getTime() - asDay(l.startsOn).getTime()) / 86_400_000) + 1;
}

/** Still to come or going on now, rather than over. */
export function isCurrentOrUpcoming(l: Pick<LeaveRecord, 'endsOn' | 'startsOn'>, today: string): boolean {
  return l.endsOn === null || l.endsOn >= today;
}

/** Current and upcoming soonest first, then the past most recent first. */
export function splitLeave(records: LeaveRecord[], today: string): { upcoming: LeaveRecord[]; past: LeaveRecord[] } {
  const upcoming = records.filter((l) => isCurrentOrUpcoming(l, today)).sort((a, b) => a.startsOn.localeCompare(b.startsOn));
  const past = records.filter((l) => !isCurrentOrUpcoming(l, today)).sort((a, b) => b.startsOn.localeCompare(a.startsOn));
  return { upcoming, past };
}

export interface LeaveDraft {
  half: boolean;
  startsOn: string;
  /** Empty for no return date yet. */
  endsOn: string;
  part: 'morning' | 'afternoon';
  note: string;
}

/** What stops a draft from being saved, said plainly, or null. */
export function leaveDraftProblem(d: LeaveDraft): string | null {
  if (!d.startsOn) return 'Pick the first day.';
  if (d.half) return null;
  if (d.endsOn && d.endsOn < d.startsOn) return 'The last day cannot be before the first.';
  if (d.endsOn && leaveDays({ startsOn: d.startsOn, endsOn: d.endsOn, part: 'full' })! > 366) {
    return 'One stretch of leave is at most a year. Add another for the rest.';
  }
  if (d.note.trim().length > 200) return 'Keep the note under 200 characters.';
  return null;
}

/** The draft as the server takes it. */
export function leaveDraftBody(d: LeaveDraft): { startsOn: string; endsOn: string | null; part: LeavePart; note: string } {
  if (d.half) return { startsOn: d.startsOn, endsOn: d.startsOn, part: d.part, note: d.note.trim() };
  return { startsOn: d.startsOn, endsOn: d.endsOn || null, part: 'full', note: d.note.trim() };
}

/** A record as a draft, for changing it. */
export function draftFrom(l: LeaveRecord): LeaveDraft {
  return {
    half: l.part !== 'full',
    startsOn: l.startsOn,
    endsOn: l.endsOn ?? '',
    part: l.part === 'afternoon' ? 'afternoon' : 'morning',
    note: l.note,
  };
}

/** Who recorded it and when, and who changed it last if somebody did. */
export function provenance(l: LeaveRecord): string {
  const at = (iso: string) => new Date(iso).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
  const added = `Added by ${l.addedBy?.name ?? 'somebody who has since left'} on ${at(l.addedAt)}`;
  const changed = new Date(l.changedAt).getTime() - new Date(l.addedAt).getTime() > 1000;
  if (!changed) return added;
  return `${added}. Changed by ${l.changedBy?.name ?? 'somebody who has since left'} on ${at(l.changedAt)}`;
}

/**
 * Leave recorded after its first day had already begun. Not wrong, people forget,
 * but worth saying, so a past absence is never quietly turned into leave.
 */
export function recordedAfterTheFact(l: Pick<LeaveRecord, 'startsOn' | 'addedAt'>): boolean {
  return new Date(l.addedAt).getTime() > asDay(l.startsOn).getTime() + 12 * 3_600_000;
}

const ACTION: Record<LeaveChange['action'], string> = {
  added: 'Added',
  changed: 'Changed',
  removed: 'Removed',
  asked: 'Asked',
  approved: 'Approved',
  rejected: 'Turned down',
  withdrawn: 'Withdrawn',
};

/** One line of a record's history. */
export function describeChange(c: LeaveChange, today: string): string {
  const who = c.actor?.name ?? 'somebody who has since left';
  return `${ACTION[c.action]} by ${who}: ${describeLeave(c, today)}`;
}

/** Where a request stands, in words. Pending is "Leave asked", as attendance says it. */
export const STATUS_TEXT: Record<LeaveStatus, string> = {
  pending: 'Leave asked',
  approved: 'Approved',
  rejected: 'Turned down',
  withdrawn: 'Withdrawn',
};

/** A number of days in words: "1 day", "2.5 days", "0.25 days". */
export function daysText(days: number): string {
  const n = Math.round(days * 100) / 100;
  return `${n} ${Math.abs(n) === 1 ? 'day' : 'days'}`;
}

/** How many days a type gives, in words. */
export function allowanceText(t: Pick<LeaveType, 'daysPerYear' | 'carryOverMax'>): string {
  if (t.daysPerYear === null) return 'No limit';
  const carry = t.carryOverMax > 0 ? `carry over up to ${daysText(t.carryOverMax)}` : 'unused days lapse on 31 December';
  return `${daysText(t.daysPerYear)} a year, ${carry}`;
}

/** What asking for some leave does, for the form: how many days, and what is left or how far over. */
export function quoteText(q: LeaveQuote): string {
  const days = q.days === 0 ? 'No working days' : daysText(q.days);
  if (q.left === null) return `${days}.`;
  if (q.overBy > 0) return `${days}. Over the allowance by ${daysText(q.overBy)}.`;
  return `${days}. ${daysText(q.left)} left after this.`;
}

/** What is in a balance, for whoever wonders where the number came from. */
export function balanceParts(b: LeaveBalance): string {
  const parts = [`${daysText(b.earned)} earned`];
  if (b.carried) parts.push(`${daysText(b.carried)} carried over`);
  if (b.adjustments) parts.push(`${b.adjustments > 0 ? '+' : ''}${daysText(b.adjustments)} adjusted`);
  parts.push(`${daysText(b.used)} used`);
  if (b.pending) parts.push(`${daysText(b.pending)} asked`);
  return parts.join(', ');
}

/** Whether somebody may still take their own leave back: a request, or approved leave not begun. */
export function ownRemoval(l: Pick<LeaveRecord, 'status' | 'startsOn'>, today: string): 'withdraw' | 'cancel' | 'clear' | null {
  if (l.status === 'pending') return 'withdraw';
  if (l.status === 'rejected') return 'clear';
  if (l.status === 'approved' && l.startsOn > today) return 'cancel';
  return null;
}

/** A plain date such as 2026-03-09 as "Mar 9, 2026". */
export function longDay(date: string): string {
  return asDay(date).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
}

/** What a joining date means for leave, in words. */
export function joiningText(j: { joinedOn: string | null; accountOn: string }): string {
  if (j.joinedOn) return `Joined on ${longDay(j.joinedOn)}. Leave is earned from that month.`;
  return `No joining date set, so leave is earned from when the account was made, ${longDay(j.accountOn)}.`;
}

/** What stops a joining date from being saved, or null. Empty clears it. */
export function joiningProblem(date: string, today: string): string | null {
  if (!date) return null;
  if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) return 'Pick a date.';
  if (date < '1970-01-01') return 'The joining date cannot be before 1970.';
  const limit = `${Number(today.slice(0, 4)) + 1}${today.slice(4)}`;
  if (date > limit) return 'The joining date can be at most a year ahead.';
  return null;
}

/** The days of the week, ISO numbered as the server keeps them. */
export const WEEKDAYS = [
  { iso: 1, short: 'Mon', long: 'Monday' },
  { iso: 2, short: 'Tue', long: 'Tuesday' },
  { iso: 3, short: 'Wed', long: 'Wednesday' },
  { iso: 4, short: 'Thu', long: 'Thursday' },
  { iso: 5, short: 'Fri', long: 'Friday' },
  { iso: 6, short: 'Sat', long: 'Saturday' },
  { iso: 7, short: 'Sun', long: 'Sunday' },
];

/** One CSV cell, safe from being read as a formula. */
function csvCell(value: string | number): string {
  let text = String(value);
  if (/^[=+\-@\t\r]/.test(text) && typeof value === 'string') text = `'${text}`;
  return /[",\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

/** Everybody's balances as a CSV, one row per person and type. */
export function balancesCsv(people: { name: string; joinedOn?: string | null; balances: LeaveBalance[] }[]): string {
  const rows: (string | number)[][] = [
    ['Name', 'Joining date', 'Type', 'Days a year', 'Carried over', 'Earned', 'Adjusted', 'Used', 'Asked', 'Left'],
  ];
  for (const p of people) {
    for (const b of p.balances) {
      rows.push([
        p.name,
        p.joinedOn ?? '',
        b.typeName,
        b.daysPerYear === null ? 'No limit' : b.daysPerYear,
        b.carried,
        b.earned,
        b.adjustments,
        b.used,
        b.pending,
        b.left === null ? '' : b.left,
      ]);
    }
  }
  return '\ufeff' + rows.map((r) => r.map(csvCell).join(',')).join('\r\n') + '\r\n';
}
