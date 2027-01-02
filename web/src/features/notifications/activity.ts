import { dayLabelKey } from '@/features/calendar/layout';
import { sharedNotificationPath } from '@/features/drive/sharing';
import { feedAlertPath } from '@/features/feeds/alertLink';

/**
 * What the Activity page knows about a notification: which tab it belongs
 * under, where it opens, the small line naming where it came from, and the
 * day it is listed under. Kept apart from the page so each rule is tested on
 * its own.
 */

export interface ActivityItem {
  id: string;
  type: string;
  title: string;
  body: string;
  data?: Record<string, unknown> | null;
  readAt?: string | null;
  createdAt: string;
}

export type ActivityTab = 'all' | 'mentions' | 'approvals' | 'tasks' | 'calls' | 'feeds' | 'saved';

/** The tabs on a computer, as drawn: approvals open beside the list there. */
export const ACTIVITY_TABS: { id: ActivityTab; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'mentions', label: 'Mentions' },
  { id: 'approvals', label: 'Approvals' },
  { id: 'feeds', label: 'Feeds' },
  // What you saved for later, with its reminders: not notifications, but kept with them.
  { id: 'saved', label: 'Saved' },
];

/** The tabs on a phone, as drawn. */
export const PHONE_TABS: { id: ActivityTab; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'mentions', label: 'Mentions' },
  { id: 'tasks', label: 'Tasks' },
  { id: 'calls', label: 'Calls' },
  { id: 'feeds', label: 'Feeds' },
  { id: 'saved', label: 'Saved' },
];

/** Every tab either screen has, for reading one from the address. */
export const ALL_TABS: ActivityTab[] = ['all', 'mentions', 'approvals', 'tasks', 'calls', 'feeds', 'saved'];

/** Somebody asks you to decide something: leave, access to a project, a password reset. */
const APPROVALS = new Set(['leave.asked', 'access.requested', 'password.reset_requested']);

/** The tab an item belongs under besides All, if any (Tasks and Calls aside, which a phone adds). */
export function tabOf(type: string): Exclude<ActivityTab, 'all' | 'tasks' | 'calls' | 'saved'> | null {
  if (type.endsWith('.mention')) return 'mentions';
  if (APPROVALS.has(type)) return 'approvals';
  // Events from the tools the team uses: a feed's alerts, and pull requests and builds.
  if (type.startsWith('feed.') || type.startsWith('code.')) return 'feeds';
  return null;
}

export function inTab(item: Pick<ActivityItem, 'type'>, tab: ActivityTab): boolean {
  if (tab === 'all') return true;
  // Saved lists what you saved, not notifications.
  if (tab === 'saved') return false;
  // A mention in a task is a mention; the phone's Tasks and Calls hold the rest of each.
  if (tab === 'tasks') return item.type.startsWith('task.') && !item.type.endsWith('.mention');
  if (tab === 'calls') return item.type.startsWith('call.') || item.type.startsWith('recording.');
  return tabOf(item.type) === tab;
}

/** The calendar, on the day the meeting is, when the notification says which. */
function calendarLink(startsAt: unknown) {
  const date = typeof startsAt === 'string' ? new Date(startsAt) : null;
  return date && !Number.isNaN(date.getTime()) ? `/meetings?date=${dayLabelKey(date)}` : '/meetings';
}

export type Destination = { path: string } | { url: string } | null;

/**
 * Where an item opens: a page of the app, a web address (a pull request no
 * task names), or nowhere, for news with no page of its own.
 */
export function destination(n: ActivityItem): Destination {
  const data = n.data ?? {};
  const str = (key: string) => (typeof data[key] === 'string' ? (data[key] as string) : undefined);
  const taskId = str('taskId');
  const channelId = str('channelId');
  const callId = str('callId');
  const feedPath = feedAlertPath(n);
  const drivePath = n.type === 'drive.shared' || n.type === 'drive.handover' ? sharedNotificationPath(n.data as Parameters<typeof sharedNotificationPath>[0]) : null;
  if (taskId) return { path: `/tasks/${taskId}` };
  // A reminder of something saved opens it where it is.
  if (n.type === 'saved.reminder') {
    const kind = str('kind');
    const itemId = str('itemId');
    if (kind === 'file' && itemId) return { path: `/drive/f/${itemId}` };
    if (kind === 'email' && itemId && str('mailboxId')) return { path: `/mail/${str('mailboxId')}/${itemId}` };
  }
  // A reply, and a reminder of a message, open at the message itself.
  if ((n.type === 'chat.thread_reply' || n.type === 'saved.reminder') && channelId && str('messageId')) {
    return { path: `/chat/${channelId}?message=${encodeURIComponent(str('messageId')!)}` };
  }
  // A feed's alert from a change's thread opens there.
  if (feedPath) return { path: feedPath };
  if (channelId) return { path: `/chat/${channelId}` };
  if (n.type.startsWith('meeting.')) return { path: calendarLink(data.startsAt) };
  if (n.type === 'call.knock' && callId) return { path: `/calls/${callId}` };
  // A missed call from a conversation opened there, above; any other, the calls list.
  if (n.type === 'call.missed') return { path: '/meetings/calls' };
  if (n.type.startsWith('minutes.') && callId) return { path: `/calls/${callId}/minutes` };
  // A recording ready, or failed: the call's log, where its recordings are.
  if (n.type.startsWith('recording.') && callId) return { path: `/meetings/calls?log=${callId}` };
  // Access to a project is asked for, given and taken away under Projects.
  if (n.type.startsWith('access.')) return { path: '/projects' };
  // Somebody asked for leave you decide: today's page to approve or decline it.
  if (n.type === 'leave.asked') return { path: '/leave/requests' };
  // Yours was decided, or a manager or administrator wrote it.
  if (n.type === 'leave.decided' || n.type === 'leave.changed') return { path: '/leave' };
  // One of your API keys expires within a week.
  if (n.type === 'apikey.expiring') return { path: '/settings?tab=api-keys' };
  // Something in Drive was shared with you: a folder opens, a file opens over its folder.
  if (drivePath) return { path: drivePath };
  // Somebody forgot their password and there is no mail to send them a link.
  if (n.type === 'password.reset_requested') return { path: '/organization?tab=members' };
  // A pull request no task names opens on GitHub or Bitbucket.
  const url = str('url');
  if (n.type.startsWith('code.') && url && /^https:\/\//.test(url)) return { url };
  return null;
}

const PLACES: [string, string][] = [
  ['chat.', 'Chat'],
  ['task.', 'Tasks'],
  ['leave.', 'Leave'],
  ['feed.', 'Feed'],
  ['meeting.', 'Meetings'],
  ['call.', 'Calls'],
  ['minutes.', 'Meeting notes'],
  ['recording.', 'Calls'],
  ['drive.', 'Drive'],
  ['code.', 'Code'],
  ['access.', 'Projects'],
  ['apikey.', 'API keys'],
  ['mail.', 'Mail'],
  ['password.', 'Members'],
];

/** The small line under an item: the part of TeamUp it came from. */
export function placeOf(type: string): string | null {
  return PLACES.find(([prefix]) => type.startsWith(prefix))?.[1] ?? null;
}

function sameDay(a: Date, b: Date) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

function dayLabel(day: Date, now: Date): string {
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(day, now)) return 'Today';
  if (sameDay(day, yesterday)) return 'Yesterday';
  return day.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', ...(day.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) });
}

/** Items, newest first, under a heading for each day. */
export function byDay<T extends Pick<ActivityItem, 'createdAt'>>(items: T[], now = new Date()): { label: string; items: T[] }[] {
  const sorted = [...items].sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime());
  const days: { label: string; items: T[] }[] = [];
  for (const it of sorted) {
    const label = dayLabel(new Date(it.createdAt), now);
    const last = days[days.length - 1];
    if (last?.label === label) last.items.push(it);
    else days.push({ label, items: [it] });
  }
  return days;
}

const monthDay = (ymd: string) => new Date(`${ymd}T12:00:00`).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });

/**
 * The line under an item's title: for leave, its dates and type as drawn
 * ("Jan 5 - Jan 7 · Casual leave"), when the server sent them; otherwise the
 * item's own words.
 */
export function detailOf(n: ActivityItem): string {
  const data = n.data ?? {};
  const start = typeof data.startsOn === 'string' ? data.startsOn : '';
  if (n.type.startsWith('leave.') && start) {
    const end = typeof data.endsOn === 'string' ? data.endsOn : '';
    const part = typeof data.part === 'string' ? data.part : 'full';
    let dates = monthDay(start);
    if (part === 'morning' || part === 'afternoon') dates += `, ${part}`;
    else if (!end) dates = `From ${dates}`;
    else if (end !== start) dates += ` - ${monthDay(end)}`;
    const type = typeof data.typeName === 'string' && data.typeName ? `${data.typeName} leave` : '';
    return [dates, type].filter(Boolean).join(' · ');
  }
  return n.body ?? '';
}

/**
 * The small line naming where an item is, as the Activity board prints it:
 * the conversation ("# platform") when the server said which, Meetings for a
 * missed call on a computer, "Needs your approval" for a request waiting for
 * you, else the part of TeamUp it came from.
 */
export function whereOf(n: ActivityItem, wide: boolean): string | null {
  const data = n.data ?? {};
  const named = typeof data.channelName === 'string' ? data.channelName : typeof data.where === 'string' ? data.where : '';
  if (named) return named;
  if (n.type === 'call.missed') return wide ? 'Meetings' : 'Calls';
  if (APPROVALS.has(n.type)) return 'Needs your approval';
  return placeOf(n.type);
}

export interface SaveTarget {
  kind: 'message' | 'task' | 'file';
  itemId: string;
  place?: string;
  label: string;
}

/** The one thing an item is about, which swiping it right saves for later; null for news with none. */
export function saveTargetOf(n: ActivityItem): SaveTarget | null {
  const data = n.data ?? {};
  const str = (key: string) => (typeof data[key] === 'string' && data[key] !== '' ? (data[key] as string) : undefined);
  const taskId = str('taskId');
  if (taskId) return { kind: 'task', itemId: taskId, label: n.title };
  const channelId = str('channelId');
  const messageId = str('messageId');
  if (channelId && messageId) return { kind: 'message', itemId: messageId, place: channelId, label: n.body || n.title };
  const itemId = str('itemId');
  if (itemId && str('itemKind') === 'file') return { kind: 'file', itemId, label: n.title };
  return null;
}
