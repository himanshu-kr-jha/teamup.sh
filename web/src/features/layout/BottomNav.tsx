import { NavLink } from 'react-router-dom';
import { CalendarDays, MessageSquare, Video, SquareCheckBig, HardDrive, Mail, Settings } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { badgeText, useUnreadChatCount } from '@/features/chat/useUnreadChats';
import { useUnreadTasks } from '@/features/notifications/unreadTasks';
import { navBadge, navTarget } from './navBadge';
import { useHasMailbox, useUnreadMail } from '@/features/mail/readApi';

/**
 * The places worth going, along the bottom of a phone.
 *
 * Getting anywhere used to mean opening the drawer, which covers the page, and
 * choosing from it - two taps and a moment of not being able to see where you
 * were. These are one tap and always visible, at the end of the screen a thumb
 * actually reaches.
 *
 * Organization is deliberately not here. It is for administrators, it is the
 * one destination most people never need, and six tabs is as many as fit a
 * 360-pixel screen with their words whole. Drive is one of the six because
 * files are something people reach for on a phone: a photo to share, a PDF to
 * read.
 *
 * Somebody with a mailbox has Mail as the sixth tab in place of Settings, the
 * tab people open least; Settings is then in the user menu, next to
 * Organization.
 */
const tabs = [
  { path: '/chat', label: 'Chat', icon: MessageSquare },
  { path: '/calls', label: 'Calls', icon: Video },
  { path: '/calendar', label: 'Calendar', icon: CalendarDays },
  { path: '/tasks', label: 'Tasks', icon: SquareCheckBig },
  { path: '/drive', label: 'Drive', icon: HardDrive },
  { path: '/settings', label: 'Settings', icon: Settings },
];

const mailTab = { path: '/mail', label: 'Mail', icon: Mail };

export function BottomNav() {
  const unreadChats = useUnreadChatCount();
  const unreadTasks = useUnreadTasks().size;
  const hasMailbox = useHasMailbox();
  const unreadMail = useUnreadMail();
  const shown = hasMailbox ? [...tabs.slice(0, -1), mailTab] : tabs;
  return (
    <nav
      // Part of the page's column rather than floating over it, so nothing ends
      // up underneath it. The padding is for the home indicator on phones that
      // have one, and collapses to nothing on those that do not.
      className="shrink-0 border-t border-border bg-card pb-[env(safe-area-inset-bottom)] lg:hidden"
      aria-label="Sections"
    >
      <div className="flex items-stretch">
        {shown.map((tab) => (
          <NavLink
            key={tab.path}
            to={navTarget(tab.path, { tasks: unreadTasks })}
            data-tour={tab.path.slice(1)}
            className={({ isActive }) =>
              cn(
                // A 56px target: comfortably tappable without eating the screen.
                'flex min-w-0 flex-1 flex-col items-center justify-center gap-0.5 px-0.5 py-2 text-[11px] font-medium transition-colors',
                isActive ? 'text-primary' : 'text-muted-foreground'
              )
            }
          >
            {({ isActive }) => {
              const badge = navBadge(tab.path, { chats: unreadChats, tasks: unreadTasks, mail: unreadMail });
              return (
                <>
                  <span className="relative">
                    <tab.icon
                      className={cn('h-5 w-5', isActive && 'fill-primary/10')}
                      aria-hidden="true"
                    />
                    {badge && (
                      <span
                        className="absolute -right-2.5 -top-1.5 flex h-4 min-w-[1rem] items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-semibold leading-none text-destructive-foreground"
                        data-testid={badge.testId}
                      >
                        {badgeText(badge.count)}
                      </span>
                    )}
                  </span>
                  <span className="whitespace-nowrap">{tab.label}</span>
                  {badge && <span className="sr-only">, {badge.spoken}</span>}
                </>
              );
            }}
          </NavLink>
        ))}
      </div>
    </nav>
  );
}
