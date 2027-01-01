import { Link, NavLink, useLocation } from 'react-router-dom';
import { CalendarDays, Mail, MessageSquare, Video, SquareCheckBig, Settings, Users, ChevronLeft, ChevronRight, NotebookPen, FolderGit2, HardDrive } from 'lucide-react';
import { useUIStore } from '@/shared/store';
import { useAuth } from '@/features/auth/AuthProvider';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { readsNotes } from '@/shared/permissions';
import { cn } from '@/shared/utils/cn';
import { useOrganizationAccess } from './useOrganizationAccess';
import { BrandMark } from '@/features/branding/BrandMark';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { badgeText, useUnreadChatCount } from '@/features/chat/useUnreadChats';
import { useUnreadTasks } from '@/features/notifications/unreadTasks';
import { navBadge, navTarget } from './navBadge';
import { useHasMailbox, useUnreadMail } from '@/features/mail/readApi';
import { shortcutHint, type ShortcutId } from '@/shared/shortcuts/catalogue';

/** The G-then-letter key for each place, shown when hovering its link. */
const GO_KEYS: Record<string, ShortcutId> = {
  '/chat': 'go.chat',
  '/mail': 'go.mail',
  '/meeting-notes': 'go.notes',
  '/calendar': 'go.calendar',
  '/tasks': 'go.tasks',
  '/drive': 'go.drive',
  '/projects': 'go.projects',
  '/organization': 'go.organization',
  '/settings': 'go.settings',
};

export function Sidebar() {
  const { sidebarOpen, toggleSidebar } = useUIStore();
  const { user, isAuthenticated, isLoading } = useAuth();

  // A member cannot change anything on the Organization screen, so it is not
  // offered to them; administrators and whoever runs a team still have it.
  const { allowed: mayAdminister } = useOrganizationAccess();
  const unreadChats = useUnreadChatCount();
  const unreadTasks = useUnreadTasks().size;
  const hasMailbox = useHasMailbox();
  const unreadMail = useUnreadMail();
  // A call's minutes live under /calls but belong with the meeting notes.
  const onMinutes = useLocation().pathname.endsWith('/minutes');

  const navItems = [
    { path: '/chat', label: 'Chat', icon: MessageSquare },
    ...(hasMailbox ? [{ path: '/mail', label: 'Mail', icon: Mail }] : []),
    { path: '/calls', label: 'Calls', icon: Video },
    ...(readsNotes(user) ? [{ path: '/meeting-notes', label: 'Meeting notes', icon: NotebookPen }] : []),
    { path: '/calendar', label: 'Calendar', icon: CalendarDays },
    { path: '/tasks', label: 'Tasks', icon: SquareCheckBig },
    { path: '/drive', label: 'Drive', icon: HardDrive },
    { path: '/projects', label: 'Projects', icon: FolderGit2 },
    ...(mayAdminister ? [{ path: '/organization', label: 'Organization', icon: Users }] : []),
    { path: '/settings', label: 'Settings', icon: Settings },
  ];

  return (
    <aside
      className={cn(
        // Not on a phone at all any more. It used to be a drawer that covered
        // the page, which is what the sections along the bottom replaced; two
        // ways to the same four places, one of them hiding what you were
        // looking at, is worse than one.
        'fixed left-0 top-0 z-50 hidden h-viewport border-r border-border bg-card transition-all duration-200 lg:block',
        sidebarOpen ? 'w-64' : 'w-16'
      )}
      aria-label="Main navigation"
    >
      <div className="flex h-full flex-col">
        {/* Logo */}
        <div className={cn('flex h-16 items-center justify-between px-4 border-b border-border', !sidebarOpen && 'justify-center')}>
          <Link to="/chat" className="flex min-w-0 items-center gap-2" aria-label="Home">
            <BrandMark showName={sidebarOpen} />
          </Link>
          <button
            onClick={toggleSidebar}
            className={cn(
              'rounded-md p-2 text-muted-foreground hover:bg-accent hover:text-accent-foreground transition-colors',
              !sidebarOpen && 'mx-auto'
            )}
            aria-label={sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar'}
            aria-expanded={sidebarOpen}
          >
            {sidebarOpen ? <ChevronLeft className="h-5 w-5" /> : <ChevronRight className="h-5 w-5" />}
          </button>
        </div>

        {/* Navigation */}
        <nav className="flex-1 overflow-y-auto p-2 space-y-1" aria-label="Main">
          {navItems.map((item) => (
            <NavLink
              key={item.path}
              to={navTarget(item.path, { tasks: unreadTasks })}
              data-tour={item.path.slice(1)}
              title={GO_KEYS[item.path] ? shortcutHint(GO_KEYS[item.path], item.label).title : sidebarOpen ? undefined : item.label}
              className={({ isActive }) =>
                cn(
                  'flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors',
                  (item.path === '/meeting-notes' ? isActive || onMinutes : isActive && !(item.path === '/calls' && onMinutes))
                    ? 'bg-primary text-primary-foreground'
                    : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground',
                  !sidebarOpen && 'justify-center px-2'
                )
              }
            >
              {({ isActive }) => {
                const badge = navBadge(item.path, { chats: unreadChats, tasks: unreadTasks, mail: unreadMail });
                return (
                  <>
                    <span className="relative flex-shrink-0">
                      <item.icon className="h-5 w-5" aria-hidden="true" />
                      {badge && !sidebarOpen && (
                        <span
                          className="absolute -right-2 -top-2 flex h-4 min-w-[1rem] items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-semibold leading-none text-destructive-foreground"
                          data-testid={badge.testId}
                        >
                          {badgeText(badge.count)}
                        </span>
                      )}
                    </span>
                    {sidebarOpen && <span className="flex-1">{item.label}</span>}
                    {badge && sidebarOpen && (
                      <span
                        className={cn(
                          'flex h-5 min-w-[1.25rem] items-center justify-center rounded-full px-1.5 text-xs font-semibold',
                          isActive ? 'bg-primary-foreground/20 text-primary-foreground' : 'bg-destructive text-destructive-foreground'
                        )}
                        data-testid={badge.testId}
                      >
                        {badgeText(badge.count)}
                      </span>
                    )}
                    {badge && <span className="sr-only">, {badge.spoken}</span>}
                  </>
                );
              }}
            </NavLink>
          ))}


        </nav>

        {/* User status - only show when authenticated and sidebar open */}
        {sidebarOpen && !isLoading && isAuthenticated && user && (
          <div className="p-4 border-t border-border">
            <div className="flex items-center gap-3">
              <div className="relative">
                <UserAvatar name={user.name} src={user.avatarUrl} className="h-10 w-10" fallbackClassName="bg-primary/20 text-primary" />
                <span className="absolute bottom-0 right-0 h-3 w-3 rounded-full bg-green-500 border-2 border-card" aria-label="Online" />
              </div>
              <div className="flex-1 min-w-0">
                <p className="text-sm font-medium truncate">{user.name}</p>
                <p className="text-xs text-muted-foreground">
                  <EmailAddress value={user.signInEmail || user.email} />
                </p>
              </div>
            </div>
          </div>
        )}
      </div>
    </aside>
  );
}
