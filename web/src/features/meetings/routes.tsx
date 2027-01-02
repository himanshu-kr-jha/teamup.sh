import { Navigate, useLocation, type RouteObject } from 'react-router-dom';
import { CalendarPage } from '@/features/calendar/CalendarPage';
import { CallsPage } from '@/features/calls/CallsPage';
import { StandupsPage } from '@/features/calls/standing/StandingMeetings';
import { StandupDayPage } from '@/features/calls/standing/StandupDayPage';
import { MeetingNotesPage } from '@/features/calls/MeetingNotesPage';
import { MeetingsPage } from './MeetingsPage';
import { TodayPage } from './TodayPage';

/** An old address of one of the tabs, keeping whatever the link asked of it (?date=, ?log=). */
function IntoTab({ path }: { path: string }) {
  const { search, hash } = useLocation();
  return <Navigate to={`${path}${search}${hash}`} replace />;
}

/**
 * The Meetings page and its tabs, and the three addresses it replaced: they
 * are in bookmarks, old messages, notifications and Google's sign-in return.
 * A call itself (/calls/:room) and its minutes keep their addresses.
 */
export const meetingsRoutes: RouteObject[] = [
  {
    path: 'meetings',
    element: <MeetingsPage />,
    children: [
      { index: true, element: <CalendarPage /> },
      { path: 'today', element: <TodayPage /> },
      { path: 'standups', element: <StandupsPage /> },
      // One stand-up's day: your drafted update and the team's (Idea 14).
      { path: 'standups/:id', element: <StandupDayPage /> },
      { path: 'calls', element: <CallsPage /> },
      { path: 'notes', element: <MeetingNotesPage /> },
    ],
  },
  { path: 'calendar', element: <IntoTab path="/meetings" /> },
  { path: 'calls', element: <IntoTab path="/meetings/calls" /> },
  { path: 'meeting-notes', element: <IntoTab path="/meetings/notes" /> },
];
