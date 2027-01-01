/**
 * The places of the app and the order they come in: the sidebar on a computer,
 * the tabs along the bottom of a phone, and what the phone keeps under More.
 *
 * Round one of the new look (1 Jan 2027) folded eleven sidebar entries into
 * six. Calls, the calendar and meeting notes are one place, Meetings; Projects
 * went into Tasks; Leave, Settings and Organization went into the account
 * menu. Every old address still works: only the way to it moved.
 */

export type PlaceId = 'activity' | 'chat' | 'mail' | 'meetings' | 'tasks' | 'drive' | 'more';

export interface Place {
  id: PlaceId;
  label: string;
  /** Where its link goes; null for Activity, which opens the notifications in place for now. */
  path: string | null;
  /** The addresses that make it the current place. */
  prefixes: string[];
}

const ACTIVITY: Place = { id: 'activity', label: 'Activity', path: null, prefixes: [] };
const CHAT: Place = { id: 'chat', label: 'Chat', path: '/chat', prefixes: ['/chat'] };
const MAIL: Place = { id: 'mail', label: 'Mail', path: '/mail', prefixes: ['/mail'] };
// The Meetings page joins these three; their old addresses lead into its tabs.
const MEETINGS: Place = {
  id: 'meetings',
  label: 'Meetings',
  path: '/meetings',
  prefixes: ['/meetings', '/calendar', '/calls', '/meeting-notes', '/field-work'],
};
const TASKS: Place = { id: 'tasks', label: 'Tasks', path: '/tasks', prefixes: ['/tasks', '/projects'] };
const DRIVE: Place = { id: 'drive', label: 'Drive', path: '/drive', prefixes: ['/drive'] };

export interface MorePlace {
  id: 'drive' | 'projects' | 'leave' | 'organization' | 'whats-new' | 'settings';
  label: string;
  path: string;
}

/** What a phone keeps under More: the places with no tab of their own. */
export function morePlaces({ mayAdminister }: { mayAdminister: boolean }): MorePlace[] {
  return [
    { id: 'drive', label: 'Drive', path: '/drive' },
    { id: 'projects', label: 'Projects', path: '/projects' },
    { id: 'leave', label: 'Leave', path: '/leave' },
    ...(mayAdminister ? [{ id: 'organization' as const, label: 'Organization', path: '/organization' }] : []),
    { id: 'whats-new', label: 'What’s new', path: '/whats-new' },
    { id: 'settings', label: 'Settings', path: '/settings' },
  ];
}

const MORE: Place = {
  id: 'more',
  label: 'More',
  path: null,
  prefixes: morePlaces({ mayAdminister: true }).map((p) => p.path),
};

/** The sidebar, top to bottom. Mail only for somebody with a mailbox. */
export function sidebarPlaces({ hasMailbox }: { hasMailbox: boolean }): Place[] {
  return [ACTIVITY, CHAT, ...(hasMailbox ? [MAIL] : []), MEETINGS, TASKS, DRIVE];
}

/**
 * The five tabs along the bottom of a phone, which is as many as fit 360
 * pixels with their words whole. With a mailbox, Mail takes Activity's tab
 * and Activity is the bell in the header.
 */
export function phoneTabs({ hasMailbox }: { hasMailbox: boolean }): Place[] {
  return [hasMailbox ? CHAT : ACTIVITY, hasMailbox ? MAIL : CHAT, MEETINGS, { ...TASKS, prefixes: ['/tasks'] }, MORE];
}

function under(pathname: string, prefix: string) {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

/** The place an address belongs to, among these; none when it is somewhere else. */
export function currentPlace<P extends Place>(pathname: string, places: P[]): P | undefined {
  return places.find((p) => p.prefixes.some((prefix) => under(pathname, prefix)));
}
