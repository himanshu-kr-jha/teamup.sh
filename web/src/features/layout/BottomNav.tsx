import { useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { CalendarDays, Mail, Menu, MessageSquare, SquareCheckBig, type LucideIcon } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import { badgeText } from '@/features/chat/useUnreadChats';
import { useHasMailbox } from '@/features/mail/readApi';
import { NotificationBell } from '@/features/notifications/NotificationBell';
import { navBadge, navTarget, type NavBadge } from './navBadge';
import { currentPlace, phoneTabs, type PlaceId } from './places';
import { useFrameCounts } from './useFrameCounts';
import { MoreSheet } from './MoreSheet';
import { useIsWide } from './useIsWide';

const ICONS: Partial<Record<PlaceId, LucideIcon>> = {
  chat: MessageSquare,
  mail: Mail,
  meetings: CalendarDays,
  tasks: SquareCheckBig,
};

const TAB = 'relative flex min-w-0 flex-1 flex-col items-center justify-center gap-0.5 px-0.5 py-2 text-caption font-medium transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring';

/** A tab's mark: a dot for Chat, with the number spoken; a small number for Mail and Tasks. */
function Mark({ badge }: { badge: NavBadge }) {
  if (badge.look === 'dot') {
    return (
      <span
        className="absolute -right-1 -top-0.5 size-2 rounded-full bg-foreground ring-2 ring-card"
        data-testid={badge.testId}
        data-count={badge.count}
        aria-hidden="true"
      />
    );
  }
  return (
    <span
      className="absolute -right-2.5 -top-1.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-foreground px-1 text-tiny font-semibold leading-none text-background tabular-nums"
      data-testid={badge.testId}
      aria-hidden="true"
    >
      {badgeText(badge.count)}
    </span>
  );
}

/**
 * The places along the bottom of a phone: five tabs, as many as fit 360
 * pixels with their words whole. With a mailbox they are Chat, Mail,
 * Meetings, Tasks and More, and Activity is the bell in the header; without
 * one Activity keeps its tab. More holds Drive, Projects, Leave, Settings and
 * what the account menu holds on a computer.
 */
export function BottomNav() {
  const hasMailbox = useHasMailbox();
  const counts = useFrameCounts();
  const { pathname } = useLocation();
  const [moreOpen, setMoreOpen] = useState(false);
  const tabs = phoneTabs({ hasMailbox });
  const current = currentPlace(pathname, tabs);
  const wide = useIsWide();
  if (wide) return null;

  return (
    <nav
      // Part of the page's column rather than floating over it, so nothing ends
      // up underneath it. The padding is for the home indicator on phones that
      // have one, and collapses to nothing on those that do not.
      className="shrink-0 border-t border-border bg-card pb-[env(safe-area-inset-bottom)] lg:hidden"
      aria-label="Sections"
    >
      <div className="flex items-stretch">
        {tabs.map((tab) => {
          if (tab.id === 'activity') return <NotificationBell key="activity" variant="tab" />;
          const here = current?.id === tab.id;
          if (tab.id === 'more') {
            return (
              <Button
                key="more"
                variant="ghost"
                aria-haspopup="dialog"
                aria-expanded={moreOpen}
                aria-current={here ? 'page' : undefined}
                onClick={() => setMoreOpen(true)}
                // The library's button draws its icon smaller than a tab's: the same size as the others here.
                className={cn(TAB, 'h-auto rounded-none hover:bg-transparent [&_svg]:size-5', here ? 'text-primary' : 'text-muted-foreground')}
              >
                <Menu className="size-5" aria-hidden="true" />
                <span className="whitespace-nowrap">More</span>
              </Button>
            );
          }
          const Icon = ICONS[tab.id]!;
          const path = tab.path!;
          const badge = navBadge(path, counts);
          return (
            <Link
              key={tab.id}
              to={navTarget(path, counts)}
              data-tour={tab.id}
              aria-current={here ? 'page' : undefined}
              // A 56px target: comfortably tappable without eating the screen.
              className={cn(TAB, here ? 'text-primary' : 'text-muted-foreground')}
            >
              <span className="relative flex">
                <Icon className={cn('size-5', here && 'fill-primary/10')} aria-hidden="true" />
                {badge && <Mark badge={badge} />}
              </span>
              <span className="whitespace-nowrap">{tab.label}</span>
              {badge && <span className="sr-only">, {badge.spoken}</span>}
            </Link>
          );
        })}
      </div>
      <MoreSheet open={moreOpen} onOpenChange={setMoreOpen} />
    </nav>
  );
}
