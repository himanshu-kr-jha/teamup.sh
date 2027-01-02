import { format, parseISO } from 'date-fns';

/** What the Status column says of a member (Settings board), and the badge's tone. */
export function memberStatus(m: { isActive?: boolean; mustChangePassword?: boolean }): { label: string; tone: 'success' | 'warning' | 'neutral' } {
  if (m.isActive === false) return { label: 'Deactivated', tone: 'neutral' };
  if (m.mustChangePassword) return { label: 'Invited', tone: 'warning' };
  return { label: 'Active', tone: 'success' };
}

/** The Joined column: the month their account was made, "Mar 2024", or "Not yet" until they first sign in. */
export function joinedLabel(m: { createdAt?: string; mustChangePassword?: boolean }): string {
  if (m.mustChangePassword) return 'Not yet';
  const d = m.createdAt ? parseISO(m.createdAt) : new Date(NaN);
  return Number.isNaN(d.getTime()) ? '' : format(d, 'MMM yyyy');
}
