import { Link } from 'react-router-dom';
import { BrandMark } from '@/features/branding/BrandMark';
import { NotificationBell } from '@/features/notifications/NotificationBell';
import { SearchBox } from '@/features/search/SearchBox';
import { useHasMailbox } from '@/features/mail/readApi';
import { useIsWide } from './useIsWide';

/**
 * The bar across the top of a phone: the organization's name, search and,
 * when Mail has taken Activity's tab, Activity as a bell. On a computer the
 * sidebar carries all of this, so the bar is not there at all; your
 * availability, the theme and the rest of the account menu are under More.
 */
export function Header() {
  const hasMailbox = useHasMailbox();
  const wide = useIsWide();
  // Mounted only on a phone, so the sidebar's search box is the only one on a computer.
  if (wide) return null;
  return (
    // z-50, above the page: sticky positioning makes this a stacking context,
    // so the search results inside it could never rise above their parent
    // otherwise - they came out behind the conversations.
    <header className="sticky top-0 z-50 flex h-14 shrink-0 items-center gap-2 border-b border-border bg-background px-3 lg:hidden">
      {/* It gives up width before the controls do: a long name is cut short rather than running under them. */}
      <Link to="/chat" className="flex min-w-0 shrink items-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-label="Home">
        <BrandMark size="sm" />
      </Link>
      <div className="flex min-w-0 flex-1 items-center justify-end gap-1">
        <SearchBox />
        {hasMailbox && <NotificationBell />}
      </div>
    </header>
  );
}
