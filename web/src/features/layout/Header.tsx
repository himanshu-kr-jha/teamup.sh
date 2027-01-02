import { useUIStore } from '@/shared/store';
import { Link, useLocation } from 'react-router-dom';
import { Bell } from 'lucide-react';
import { buttonVariants } from '@teamup/ui/button';
import { BrandMark } from '@/features/branding/BrandMark';
import { SearchBox } from '@/features/search/SearchBox';
import { useHasMailbox } from '@/features/mail/readApi';
import { cn } from '@/shared/utils/cn';
import { alertText, navBadge } from './navBadge';
import { useFrameCounts } from './useFrameCounts';
import { useIsWide } from './useIsWide';

/** Activity as a bell, with its red number: a link to the Activity page. */
function ActivityBell() {
  const counts = useFrameCounts();
  const { pathname } = useLocation();
  const badge = navBadge('/activity', counts);
  const here = pathname === '/activity';
  return (
    <Link
      to="/activity"
      data-tour="activity"
      aria-label={badge ? `Activity, ${badge.spoken}` : 'Activity'}
      aria-current={here ? 'page' : undefined}
      className={cn(buttonVariants({ variant: 'ghost', size: 'icon' }), 'relative', here && 'text-primary')}
    >
      <Bell aria-hidden="true" />
      {badge && (
        <span
          className="absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-tiny font-semibold leading-none text-destructive-foreground tabular-nums"
          data-testid={badge.testId}
          aria-hidden="true"
        >
          {alertText(badge.count)}
        </span>
      )}
    </Link>
  );
}

/**
 * The bar across the top of a phone: the organization's name, search and,
 * when Mail has taken Activity's tab, Activity as a bell. On a computer the
 * sidebar carries all of this, so the bar is not there at all; your
 * availability, the theme and the rest of the account menu are under More.
 */
export function Header() {
  const hasMailbox = useHasMailbox();
  const wide = useIsWide();
  const fullScreen = useUIStore((s) => s.fullScreenPage);
  // Mounted only on a phone, so the sidebar's search box is the only one on a computer,
  // and not over a page that takes the whole screen, such as an open conversation.
  if (wide || fullScreen) return null;
  return (
    // z-50, above the page: sticky positioning makes this a stacking context,
    // so the search results inside it could never rise above their parent
    // otherwise - they came out behind the conversations.
    <header className="sticky top-0 z-50 flex h-16 shrink-0 items-center gap-2 border-b border-border bg-background px-3 lg:hidden">
      {/* It gives up width before the controls do: a long name is cut short rather than running under them. */}
      <Link to="/chat" className="flex min-w-0 shrink items-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-label="Home">
        <BrandMark size="sm" />
      </Link>
      <div className="flex min-w-0 flex-1 items-center justify-end gap-1">
        <SearchBox />
        {hasMailbox && <ActivityBell />}
      </div>
    </header>
  );
}
