import { createContext, useContext, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Link, Outlet, useLocation } from 'react-router-dom';
import { CalendarClock, CalendarDays, NotebookPen, Sun, Video } from 'lucide-react';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useAuth } from '@/features/auth/AuthProvider';
import { readsNotes } from '@/shared/permissions';
import { cn } from '@/shared/utils/cn';

/**
 * Meetings, round one of the new look (ticket 08): the calendar, the calls that
 * happened and their notes, once three places in the sidebar, are three tabs
 * of one page. The tab is in the address, so a link, a reload and the back
 * button all land on it.
 */

export type MeetingsTab = 'today' | 'calendar' | 'standups' | 'calls' | 'notes';

const TABS: { id: MeetingsTab; label: string; path: string; icon: typeof Video }[] = [
  // A phone's first tab, as on its board: today's meetings in a list.
  { id: 'today', label: 'Today', path: '/meetings/today', icon: Sun },
  { id: 'calendar', label: 'Calendar', path: '/meetings', icon: CalendarDays },
  // The standing meetings, once at the top of Past calls (owner, 2 January 2027).
  { id: 'standups', label: 'Stand-ups', path: '/meetings/standups', icon: CalendarClock },
  { id: 'calls', label: 'Past calls', path: '/meetings/calls', icon: Video },
  { id: 'notes', label: 'Notes', path: '/meetings/notes', icon: NotebookPen },
];

export function currentTab(pathname: string): MeetingsTab {
  if (pathname.startsWith('/meetings/standups')) return 'standups';
  if (pathname.startsWith('/meetings/calls')) return 'calls';
  if (pathname.startsWith('/meetings/notes')) return 'notes';
  if (pathname.startsWith('/meetings/today')) return 'today';
  return 'calendar';
}

/** Where a tab puts its buttons: the right of the page header. */
const ActionsSlot = createContext<HTMLElement | null>(null);

/**
 * What the open tab offers, drawn in the page header beside the tabs. Each tab
 * brings its own, since each has its own main button and its own dialogs.
 */
export function MeetingsActions({ children }: { children: ReactNode }) {
  const slot = useContext(ActionsSlot);
  return slot ? createPortal(children, slot) : null;
}

export function MeetingsPage() {
  const { pathname } = useLocation();
  const tab = currentTab(pathname);
  const notes = readsNotes(useAuth().user);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const phone = !useMediaQuery('(min-width: 768px)');
  const tabs = TABS.filter((t) => (t.id !== 'notes' || notes) && (t.id !== 'today' || phone || tab === 'today'));

  return (
    <div className="flex h-full min-w-0 flex-col bg-background">
      <header className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-b border-border px-4 py-2 md:h-14 md:flex-nowrap md:py-0 lg:px-6">
        <h1 className="text-page font-semibold tracking-tight">Meetings</h1>
        <div
          ref={setSlot}
          data-testid="meetings-actions"
          className="ml-auto flex min-w-0 items-center gap-2 md:order-last"
        />
        <nav
          aria-label="Meetings views"
          className="order-last grid w-full auto-cols-fr grid-flow-col rounded-lg bg-muted p-1 md:order-none md:inline-grid md:w-auto md:auto-cols-auto"
        >
          {tabs.map((t) => {
            const on = t.id === tab;
            return (
              <Link
                key={t.id}
                to={t.path}
                aria-current={on ? 'page' : undefined}
                className={cn(
                  'inline-flex h-8 min-w-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-3 text-small font-medium transition-colors duration-fast coarse:h-10',
                  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                  on ? 'bg-background text-foreground shadow-raised' : 'text-muted-foreground hover:text-foreground'
                )}
              >
                <t.icon className="hidden size-4 shrink-0 sm:block" aria-hidden="true" />
                {t.label}
              </Link>
            );
          })}
        </nav>
      </header>
      <ActionsSlot.Provider value={slot}>
        <div className="min-h-0 flex-1">
          <Outlet />
        </div>
      </ActionsSlot.Provider>
    </div>
  );
}
