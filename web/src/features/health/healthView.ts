import { format } from 'date-fns';
import type { HealthReport, HealthSettings, HealthStandup } from '@/shared/api/client';

export const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

/** The week the check covers, as "28 Dec to 4 Jan". */
export function weekText(from: string, to: string): string {
  return `${format(new Date(from), 'd MMM')} to ${format(new Date(to), 'd MMM')}`;
}

/** When the weekly email goes, or that it is off. */
export function scheduleText(s: HealthSettings): string {
  if (!s.emailOn) return 'weekly email off';
  return `emailed to administrators every ${WEEKDAYS[s.weekday] ?? 'Monday'} at ${s.time}`;
}

/** Everybody present over everybody expected, across every stand-up; null when nobody was. */
export function averageRate(standups: HealthStandup[]): number | null {
  const expected = standups.reduce((n, s) => n + s.expected, 0);
  if (expected === 0) return null;
  return Math.floor((100 * standups.reduce((n, s) => n + s.present, 0)) / expected);
}

/** Storage used as a share of the organization's quota; null with no quota. */
export function storagePercent(s: HealthReport['storage']): number | null {
  if (!s.quotaBytes) return null;
  return Math.floor((100 * s.usedBytes) / s.quotaBytes);
}

export interface ScheduleForm {
  emailOn: boolean;
  weekday: number;
  time: string;
}

/** What the Save bar says changed. */
export function settingsChanges(saved: ScheduleForm, form: ScheduleForm): string[] {
  const out: string[] = [];
  if (saved.emailOn !== form.emailOn) out.push('Weekly email');
  if (saved.weekday !== form.weekday) out.push('Day');
  if (saved.time !== form.time) out.push('Time');
  return out;
}
