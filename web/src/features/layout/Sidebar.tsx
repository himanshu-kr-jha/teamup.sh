import { Link, useLocation } from 'react-router-dom';
import { Bell, CalendarDays, HardDrive, Mail, MessageSquare, PanelLeftClose, PanelLeftOpen, Search, SquareCheckBig, type LucideIcon } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { useUIStore } from '@/shared/store';
import { cn } from '@/shared/utils/cn';
import { BrandMark } from '@/features/branding/BrandMark';
import { badgeText } from '@/features/chat/useUnreadChats';
import { useHasMailbox } from '@/features/mail/readApi';
import { SearchBox } from '@/features/search/SearchBox';
import { shortcutHint, type ShortcutId } from '@/shared/shortcuts/catalogue';
import { alertText, navBadge, navTarget, type NavBadge } from './navBadge';
import { currentPlace, sidebarPlaces, type PlaceId } from './places';
import { useFrameCounts } from './useFrameCounts';
import { NewMenu } from './NewMenu';
import { AccountMenu } from './AccountMenu';
import { MovedNotice } from './MovedNotice';
import { useIsWide } from './useIsWide';

const ICONS: Partial<Record<PlaceId, LucideIcon>> = {
  activity: Bell,
  chat: MessageSquare,
  mail: Mail,
  meetings: CalendarDays,
  tasks: SquareCheckBig,
  drive: HardDrive,
};

/** The G-then-letter key for each place, shown when hovering its link. */
const GO_KEYS: Partial<Record<PlaceId, ShortcutId>> = {
  chat: 'go.chat',
  mail: 'go.mail',
  meetings: 'go.calendar',
  tasks: 'go.tasks',
  drive: 'go.drive',
};

/**
 * What a place shows when something in it is new: Activity's red number, a
 * grey number, or a dot with the number spoken. Collapsed to icons, a dot,
 * red for Activity.
 */
function Mark({ badge, collapsed }: { badge: NavBadge; collapsed: boolean }) {
  const red = badge.look === 'alert';
  if (red && !collapsed) {
    return (
      <span
        className="ml-auto flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-tiny font-semibold leading-none text-destructive-foreground tabular-nums"
        data-testid={badge.testId}
        aria-hidden="true"
      >
        {alertText(badge.count)}
      </span>
    );
  }
  if (badge.look === 'dot' || collapsed) {
    return (
      <span
        className={cn('size-2 shrink-0 rounded-full', red ? 'bg-destructive' : 'bg-foreground', collapsed ? 'absolute right-1.5 top-1.5 ring-2 ring-sidebar' : 'ml-auto')}
        data-testid={badge.testId}
        data-count={badge.count}
        aria-hidden="true"
      />
    );
  }
  return (
    <span className="ml-auto text-caption font-semibold tabular-nums text-foreground" data-testid={badge.testId} aria-hidden="true">
      {badgeText(badge.count)}
    </span>
  );
}

/**
 * The sidebar of a computer: New, the search box, the six places and your
 * account. Collapsed it is a column of icons (remembered); in focus view it is
 * not there at all. A phone has tabs along the bottom instead (BottomNav).
 */
export function Sidebar() {
  const { sidebarOpen, toggleSidebar, setSidebarOpen, focusView } = useUIStore();
  const hasMailbox = useHasMailbox();
  const counts = useFrameCounts();
  const { pathname } = useLocation();
  const places = sidebarPlaces({ hasMailbox });
  const current = currentPlace(pathname, places);
  const collapsed = !sidebarOpen;
  const wide = useIsWide();

  // Only on a large screen, and not in focus view. Mounted only then, so its
  // search box is the only one bound to its keys.
  if (focusView || !wide) return null;

  const toggle = (
    <IconButton
      label={sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar'}
      aria-expanded={sidebarOpen}
      {...shortcutHint('view.sidebar', sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar')}
      onClick={toggleSidebar}
      size="sm"
      className={cn('text-muted-foreground', collapsed && 'mx-auto')}
    >
      {sidebarOpen ? <PanelLeftClose aria-hidden="true" /> : <PanelLeftOpen aria-hidden="true" />}
    </IconButton>
  );

  return (
    <aside
      className={cn(
        // Not on a phone, which has the tabs along the bottom instead.
        'fixed left-0 top-0 z-50 hidden h-viewport flex-col gap-1 border-r border-border bg-sidebar py-3 transition-[width] duration-200 lg:flex',
        sidebarOpen ? 'w-60 px-2.5' : 'w-16 px-2'
      )}
      aria-label="Main navigation"
    >
      <div className={cn('flex items-center gap-2 pb-2', sidebarOpen ? 'px-1.5' : 'justify-center')}>
        <Link to="/chat" className="flex min-w-0 flex-1 items-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-label="Home">
          <BrandMark size="sm" showName={sidebarOpen} className={cn(collapsed && 'mx-auto')} />
        </Link>
        {sidebarOpen && toggle}
      </div>

      <NewMenu collapsed={collapsed} />
      {sidebarOpen ? (
        <div className="pb-2 pt-1.5">
          <SearchBox variant="sidebar" />
        </div>
      ) : (
        // Collapsed, the search box needs room: the sidebar opens and the box takes the focus.
        <IconButton
          label="Search"
          variant="ghost"
          className="mx-auto my-1 text-muted-foreground"
          onClick={() => {
            setSidebarOpen(true);
            requestAnimationFrame(() => document.querySelector<HTMLInputElement>('aside [role="combobox"]')?.focus());
          }}
        >
          <Search aria-hidden="true" />
        </IconButton>
      )}

      {sidebarOpen && <MovedNotice className="mb-2" />}

      <nav className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto" aria-label="Main">
        {places.map((place) => {
          const Icon = ICONS[place.id]!;
          const path = place.path!;
          const here = current?.id === place.id;
          const badge = navBadge(path, counts);
          const go = GO_KEYS[place.id];
          return (
            <Link
              key={place.id}
              to={navTarget(path, counts)}
              data-tour={place.id}
              aria-current={here ? 'page' : undefined}
              title={go ? shortcutHint(go, place.label).title : place.label}
              className={cn(
                'relative flex h-9 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-small transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                here ? 'bg-accent font-semibold text-foreground' : 'font-medium text-foreground/80 hover:bg-accent hover:text-foreground',
                collapsed && 'mx-auto w-10 justify-center px-0'
              )}
            >
              <Icon className="size-[1.125rem] shrink-0" aria-hidden="true" />
              {collapsed ? <span className="sr-only">{place.label}</span> : <span className="min-w-0 flex-1 truncate">{place.label}</span>}
              {badge && <Mark badge={badge} collapsed={collapsed} />}
              {badge && <span className="sr-only">, {badge.spoken}</span>}
            </Link>
          );
        })}
      </nav>

      <div className={cn('flex flex-col gap-1 pt-2', collapsed && 'items-center')}>
        {collapsed && toggle}
        <AccountMenu collapsed={collapsed} />
      </div>
    </aside>
  );
}
