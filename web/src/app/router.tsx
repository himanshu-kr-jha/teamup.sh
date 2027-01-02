import { createBrowserRouter, redirect, Navigate, useLocation } from 'react-router-dom';
import { Layout } from '@/features/layout/Layout';
import { LoadingScreen } from '@/shared/components/LoadingScreen';
import { LoginPage } from '@/features/auth/LoginPage';
import { ChangePasswordPage } from '@/features/auth/ChangePasswordPage';
import { ForgotPasswordPage } from '@/features/auth/ForgotPasswordPage';
import { ResetPasswordPage } from '@/features/auth/ResetPasswordPage';
import { ConfirmEmailPage } from '@/features/auth/ConfirmEmailPage';
import { WizardPage } from '@/features/wizard/WizardPage';
import { ChatPage } from '@/features/chat/ChatPage';
import { ActivityPage } from '@/features/notifications/ActivityPage';
import { CallsPage } from '@/features/calls/CallsPage';
import { SearchPage } from '@/features/search/SearchPage';
import { TasksPage } from '@/features/tasks/TasksPage';
import { ReportsPage } from '@/features/tasks/ReportsPage';
import { SettingsPage } from '@/features/settings/SettingsPage';
import { AdminPage } from '@/features/admin/AdminPage';
import { ProjectsPage } from '@/features/admin/ProjectsPage';
import { CallViewPage } from '@/features/calls/CallViewPage';
import { MinutesPage } from '@/features/calls/MinutesPage';
import { MeetingNotesPage } from '@/features/calls/MeetingNotesPage';
import { GuestJoinPage } from '@/features/calls/GuestJoinPage';
import { FieldWorkPage } from '@/features/calls/standing/FieldWorkPage';
import { AttendancePage } from '@/features/calls/standing/AttendancePage';
import { StandingPreJoinPage } from '@/features/calls/standing/StandingPreJoinPage';
import { CalendarPage } from '@/features/calendar/CalendarPage';
import { LeavePage } from '@/features/leave/LeavePage';
import { LeaveRequestsPage } from '@/features/leave/LeaveRequestsPage';
import { StatusPage } from '@/features/status/StatusPage';
import { WhatsNewPage } from '@/features/whatsnew/WhatsNew';
import { SharePage } from '@/features/share/SharePage';
import { TaskDetailPage } from '@/features/tasks/TaskDetailPage';
import { DriveShell } from '@/features/drive/DriveShell';
import { FolderPage } from '@/features/drive/FolderPage';
import { SearchPage as DriveSearchPage } from '@/features/drive/SearchPage';
import { SharedPage } from '@/features/drive/SharedPage';
import { ConversationsPage } from '@/features/drive/ConversationsPage';
import { TrashPage } from '@/features/drive/TrashPage';
import { MailPage } from '@/features/mail/MailPage';
import { NotFoundPage } from '@/features/layout/NotFoundPage';
import { useAuthStore } from '@/shared/store/authStore';
import { loginPathFor } from '@/features/auth/nextPath';
import { restoreSession } from '@/features/auth/session';
import { useOrganizationAccess } from '@/features/layout/useOrganizationAccess';

const requireAuth = async (request: Request) => {
  const { isAuthenticated, setUser } = useAuthStore.getState();
  // What this browser remembers is only a hint: the session is in the cookie, so
  // somebody whose local storage was cleared is still signed in.
  if (!isAuthenticated && !(await restoreSession(setUser))) {
    const { pathname, search } = new URL(request.url);
    return redirect(loginPathFor(pathname, search));
  }
  return null;
};

const requireSetup = async () => {
  try {
    const res = await fetch('/api/wizard/status');
    if (res.ok) {
      const data = await res.json();
      if (!data.complete) return redirect('/wizard/step/1');
    }
  } catch {
    // If wizard status fails, allow access (might be already set up)
  }
  return null;
};

// React Router only acts on a Response returned by the loader. Returning
// Promise.all([...]) handed it an array, so both redirects were silently
// dropped and a brand-new instance rendered the empty app instead of the
// wizard. Setup is checked first: logging in is impossible before it runs.
const requireSetupThenAuth = async ({ request }: { request: Request }) => {
  const setupRedirect = await requireSetup();
  if (setupRedirect) return setupRedirect;
  return requireAuth(request);
};

export const router = createBrowserRouter([
  {
    path: '/login',
    element: <LoginPage />,
    errorElement: <ErrorPage />,
  },
  // Forgotten passwords: open to anybody, since the person is not signed in.
  {
    path: '/forgot-password',
    element: <ForgotPasswordPage />,
    errorElement: <ErrorPage />,
  },
  {
    path: '/reset-password',
    element: <ResetPasswordPage />,
    errorElement: <ErrorPage />,
  },
  // The link that makes a new recovery email (mail stage 9), opened on any device.
  {
    path: '/confirm-email',
    element: <ConfirmEmailPage />,
    errorElement: <ErrorPage />,
  },
  // Open to anybody: whether something is down matters most when signing in is
  // the thing that does not work.
  {
    path: '/status',
    element: <StatusPage />,
    errorElement: <ErrorPage />,
  },
  // A meeting's guests, from outside the organization: no account, no app.
  {
    path: '/join/:token',
    element: <GuestJoinPage />,
    errorElement: <ErrorPage />,
  },
  {
    path: '/change-password',
    element: <ChangePasswordPage />,
    errorElement: <ErrorPage />,
    loader: requireSetupThenAuth,
    // Drawn while that loader asks the server: the same screen index.html shows
    // while the code downloads.
    hydrateFallbackElement: <LoadingScreen />,
  },
  {
    path: '/wizard',
    element: <Navigate to="/wizard/step/1" replace />,
    errorElement: <ErrorPage />,
  },
  {
    path: '/wizard/step/:step',
    element: <WizardPage />,
    errorElement: <ErrorPage />,
  },
  {
    path: '/',
    element: <Layout />,
    errorElement: <ErrorPage />,
    loader: requireSetupThenAuth,
    // Drawn while that loader asks the server: the same screen index.html shows
    // while the code downloads.
    hydrateFallbackElement: <LoadingScreen />,
    children: [
      { index: true, element: <Navigate to="/chat" replace /> },
      { path: 'activity', element: <ActivityPage /> },
      // The notifications were a dropdown under the bell; a guessed address for them finds the page.
      { path: 'notifications', element: <MovedTo path="/activity" /> },
      { path: 'chat', element: <ChatPage /> },
      { path: 'chat/:channelId', element: <ChatPage /> },
      { path: 'search', element: <SearchPage /> },
      { path: 'calls', element: <CallsPage /> },
      { path: 'calls/:roomName', element: <CallViewPage /> },
      { path: 'calls/:callId/minutes', element: <MinutesPage /> },
      { path: 'meeting-notes', element: <MeetingNotesPage /> },
      { path: 'calls/standing/:id/attendance', element: <AttendancePage /> },
      { path: 'calls/standing/:id/join', element: <StandingPreJoinPage /> },
      { path: 'field-work', element: <FieldWorkPage /> },
      { path: 'calendar', element: <CalendarPage /> },
      { path: 'leave', element: <LeavePage /> },
      { path: 'leave/requests', element: <LeaveRequestsPage /> },
      { path: 'tasks', element: <TasksPage /> },
      { path: 'tasks/reports', element: <ReportsPage /> },
      { path: 'tasks/:taskId', element: <TaskDetailPage /> },
      { path: 'projects', element: <ProjectsPage /> },
      {
        path: 'drive',
        element: <DriveShell />,
        children: [
          { index: true, element: <FolderPage mode="root" /> },
          { path: 'folder/:id', element: <FolderPage mode="folder" /> },
          { path: 'f/:id', element: <FolderPage mode="file" /> },
          { path: 'shared', element: <SharedPage /> },
          { path: 'conversations', element: <ConversationsPage /> },
          { path: 'trash', element: <TrashPage /> },
          { path: 'search', element: <DriveSearchPage /> },
        ],
      },
      { path: 'mail', element: <MailPage /> },
      { path: 'mail/:box/:folder', element: <MailPage /> },
      { path: 'mail/:box/:folder/:thread', element: <MailPage /> },
      { path: 'settings', element: <SettingsPage /> },
      { path: 'whats-new', element: <WhatsNewPage /> },
      { path: 'share', element: <SharePage /> },
      { path: 'organization', element: <OnlyForAdministrators /> },
      // The Organization screen's old address, still in bookmarks and old messages.
      { path: 'admin/*', element: <MovedTo path="/organization" /> },
      // Anything else is a page that does not exist, said inside the app rather than blank.
      { path: '*', element: <NotFoundPage /> },
    ],
  },
]);

/**
 * Taking the link out of the navigation is not the same as closing the door:
 * the address still works, and anybody who has been there once has it in their
 * history. Turned away rather than hidden.
 *
 * Nothing is decided until the answer is in, or a team's manager arriving from
 * a bookmark would be bounced before we knew they belonged there.
 */
function OnlyForAdministrators() {
  const { allowed, resolved } = useOrganizationAccess();
  if (!resolved) return null;
  if (!allowed) return <Navigate to="/chat" replace />;
  return <AdminPage />;
}

/** A page that moved, keeping whatever the link asked of it (?tab=...). */
function MovedTo({ path }: { path: string }) {
  const { search, hash } = useLocation();
  return <Navigate to={`${path}${search}${hash}`} replace />;
}

function ErrorPage() {
  return (
    <div className="flex h-viewport items-center justify-center bg-background">
      <div className="text-center">
        <h1 className="text-4xl font-bold text-destructive">Error</h1>
        <p className="mt-2 text-muted-foreground">Something went wrong</p>
      </div>
    </div>
  );
}
