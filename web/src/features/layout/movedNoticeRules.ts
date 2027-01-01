/**
 * Said once to everybody who knew the old sidebar: where its places went in
 * the new look. Somebody new is shown around by the welcome tour instead,
 * which already shows the new places.
 */

const KEY = 'teamup.movedNotice.v1';

/** The notice, a sentence a line. */
export const MOVED_NOTICE = [
  'Calls, Calendar and Meeting notes are together under Meetings.',
  'Projects are in Tasks.',
  'Leave, Settings and Organization are in your account menu, at the bottom of the sidebar.',
];

/** A phone has no sidebar: its account things and Drive are under More. */
const ON_A_PHONE = [
  'Calls, Calendar and Meeting notes are together under Meetings.',
  'Drive, Projects, Leave, Settings and Organization are under More.',
];

/** The notice for the frame somebody sees. */
export function movedNotice(frame: 'computer' | 'phone'): string[] {
  return frame === 'phone' ? ON_A_PHONE : MOVED_NOTICE;
}

function dismissed(): boolean {
  try {
    return localStorage.getItem(KEY) === 'seen';
  } catch {
    return false;
  }
}

export function shouldShowMovedNotice(user: { tourCompletedAt?: string | null } | null | undefined): boolean {
  // Null is somebody new; undefined is not known yet. Neither is told.
  if (!user?.tourCompletedAt) return false;
  return !dismissed();
}

export function dismissMovedNotice() {
  try {
    localStorage.setItem(KEY, 'seen');
  } catch {
    // Private mode: shown again next time, which is harmless.
  }
}
