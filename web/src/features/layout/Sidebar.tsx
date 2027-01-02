import { Link, useLocation } from 'react-router-dom';
import { Bell, CalendarDays, HardDrive, Mail, MessageSquare, PanelLeftClose, PanelLeftOpen, Search, SquareCheckBig, type LucideIcon } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { useUIStore } from '@/shared/store';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { cn } from '@/shared/utils/cn';
import { BrandMark } from '@/features/branding/BrandMark';
import { useBranding } from '@/features/branding/useBranding';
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
import { useCallOnNow } from './useCallOnNow';
import { PinnedSection } from '@/features/saved/PinnedSection';

/** The sidebar's width open, as drawn (232 px); the page starts after it. */
export const SIDEBAR_WIDTH = 'w-[14.5rem]';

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
  if (red) {
    return (
      <span
        className={cn(
          'flex items-center justify-center rounded-full bg-destructive font-bold leading-none text-destructive-foreground tabular-nums',
          collapsed ? 'absolute right-[3px] top-[3px] h-4 min-w-4 px-[3px] text-tiny' : 'ml-auto h-5 min-w-5 px-1.5 text-tiny'
        )}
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
        className={cn('size-2 shrink-0 rounded-full bg-foreground', collapsed ? 'absolute right-1.5 top-1.5 ring-2 ring-sidebar' : 'ml-auto')}
        data-testid={badge.testId}
        data-count={badge.count}
        aria-hidden="true"
      />
    );
  }
  return (
    <span className="ml-auto text-caption font-semibold tabular-nums text-muted-foreground" data-testid={badge.testId} aria-hidden="true">
      {badgeText(badge.count)}
    </span>
  );
}

/** "Now" beside Meetings while a call is on, in the success tone, as drawn. Collapsed, a green dot. */
function NowMark({ collapsed }: { collapsed: boolean }) {
  if (collapsed) {
    return <span className="absolute right-1.5 top-1.5 size-2 rounded-full bg-success ring-2 ring-sidebar" data-testid="meetings-now-badge" aria-hidden="true" />;
  }
  return (
    <span
      className="ml-auto rounded-lg bg-success-subtle px-[7px] py-px text-caption font-bold leading-4 text-success-subtle-foreground"
      data-testid="meetings-now-badge"
      aria-hidden="true"
    >
      Now
    </span>
  );
}

/**
 * The organization at the top: its logo when it has one, else TeamUp's mark
 * in a rounded square of the main colour with the organization's name beside
 * it, as drawn.
 */
function SidebarBrand({ collapsed }: { collapsed: boolean }) {
  const branding = useBranding();
  if (branding?.logoUrl) return <BrandMark size="sm" showName={!collapsed} className={cn(collapsed && 'mx-auto')} />;
  const name = branding?.name.trim() || 'TeamUp';
  return (
    <span className={cn('flex min-w-0 items-center gap-2.5', collapsed && 'mx-auto')}>
      <span
        className={cn(
          'grid shrink-0 place-items-center bg-primary font-bold text-primary-foreground',
          collapsed ? 'size-8 rounded-[9px]' : 'size-7 rounded-lg'
        )}
        aria-hidden="true"
      >
        #
      </span>
      {collapsed ? <span className="sr-only">{name}</span> : <span className="min-w-0 truncate text-body font-bold">{name}</span>}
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
  const callOnNow = useCallOnNow();
  const { pathname } = useLocation();
  const places = sidebarPlaces({ hasMailbox });
  const current = currentPlace(pathname, places);
  const collapsed = !sidebarOpen;
  const wide = useIsWide();
  const shown = wide && !focusView;

  // Ctrl+K (Cmd+K) goes to the search box while the sidebar shows it, as its key
  // says. Pressed again there, or with the box out of sight, it is the palette's.
  useShortcut(
    'palette',
    () => {
      const box = document.querySelector<HTMLInputElement>('aside[aria-label="Main navigation"] [role="combobox"]');
      if (!box || document.activeElement === box) return false;
      box.focus();
    },
    { priority: 1, enabled: shown && sidebarOpen }
  );

  // Only on a large screen, and not in focus view. Mounted only then, so its
  // search box is the only one bound to its keys.
  if (!shown) return null;

  const toggle = (
    <IconButton
      label={sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar'}
      aria-expanded={sidebarOpen}
      {...shortcutHint('view.sidebar', sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar')}
      onClick={toggleSidebar}
      size="sm"
      className={cn('text-muted-foreground', collapsed ? 'mx-auto h-9 w-10 rounded-[10px]' : 'ml-auto size-7 rounded-md')}
    >
      {sidebarOpen ? <PanelLeftClose aria-hidden="true" /> : <PanelLeftOpen aria-hidden="true" />}
    </IconButton>
  );

  return (
    <aside
      className={cn(
        // Not on a phone, which has the tabs along the bottom instead.
        'fixed left-0 top-0 z-50 hidden h-viewport flex-col border-r border-border bg-sidebar py-3 transition-[width] duration-200 lg:flex',
        sidebarOpen ? cn(SIDEBAR_WIDTH, 'gap-0.5 px-2.5') : 'w-16 items-center gap-1.5 px-0'
      )}
      aria-label="Main navigation"
    >
      <div className={cn('flex items-center', sidebarOpen ? 'gap-2.5 px-2 pb-3 pt-1.5' : 'mb-1.5 justify-center')}>
        <Link to="/chat" className="flex min-w-0 items-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-label="Home">
          <SidebarBrand collapsed={collapsed} />
        </Link>
        {sidebarOpen && toggle}
      </div>

      <NewMenu collapsed={collapsed} />
      {sidebarOpen ? (
        <div className="mb-3 mt-1.5">
          <SearchBox variant="sidebar" />
        </div>
      ) : (
        // Collapsed, a bordered box as drawn. The search box needs room: the
        // sidebar opens and the box takes the focus.
        <IconButton
          label="Search or jump to"
          title="Search or jump to"
          variant="ghost"
          className="mb-2 size-10 rounded-xl border border-border bg-background text-muted-foreground hover:bg-accent"
          onClick={() => {
            setSidebarOpen(true);
            requestAnimationFrame(() => document.querySelector<HTMLInputElement>('aside [role="combobox"]')?.focus());
          }}
        >
          <Search aria-hidden="true" />
        </IconButton>
      )}

      {sidebarOpen && <MovedNotice className="mb-2" />}

      <nav className={cn('flex min-h-0 flex-1 flex-col overflow-y-auto', sidebarOpen ? 'gap-0.5' : 'items-center gap-1.5')} aria-label="Main">
        {places.map((place) => {
          const Icon = ICONS[place.id]!;
          const path = place.path!;
          const here = current?.id === place.id;
          const badge = navBadge(path, counts);
          const now = place.id === 'meetings' && callOnNow;
          const go = GO_KEYS[place.id];
          return (
            <Link
              key={place.id}
              to={navTarget(path, counts)}
              data-tour={place.id}
              aria-current={here ? 'page' : undefined}
              title={go ? shortcutHint(go, place.label).title : place.label}
              className={cn(
                'relative flex shrink-0 items-center transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                here ? 'bg-sidebar-active font-semibold text-foreground' : 'font-medium text-foreground/80 hover:bg-accent hover:text-foreground',
                collapsed ? 'h-10 w-11 justify-center rounded-[10px]' : 'h-9 gap-2.5 rounded-lg px-2.5 text-small'
              )}
            >
              <Icon className="size-[1.125rem] shrink-0" aria-hidden="true" />
              {collapsed ? <span className="sr-only">{place.label}</span> : <span className="min-w-0 flex-1 truncate">{place.label}</span>}
              {badge ? <Mark badge={badge} collapsed={collapsed} /> : now && <NowMark collapsed={collapsed} />}
              {badge && <span className="sr-only">, {badge.spoken}</span>}
              {now && <span className="sr-only">, a call is on now</span>}
            </Link>
          );
        })}
        {/* The person's own pins under the places, as drawn; collapsed to icons there is no room for them. */}
        {sidebarOpen && <PinnedSection />}
      </nav>

      <div className={cn('flex flex-col gap-1 pt-2', collapsed && 'items-center')}>
        {collapsed && toggle}
        <AccountMenu collapsed={collapsed} />
      </div>
    </aside>
  );
}
