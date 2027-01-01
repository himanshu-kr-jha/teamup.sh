import { useEffect, useRef, useState } from 'react';
import { PanelLeftOpen } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint, shortcutText } from '@/shared/shortcuts/catalogue';
import { useUIStore } from '@/shared/store';
import { navBadge } from './navBadge';
import { useFrameCounts } from './useFrameCounts';
import { useIsWide } from './useIsWide';
import { cn } from '@/shared/utils/cn';

/** Ctrl+\ collapses or opens the sidebar; Ctrl+. turns focus view on or off. Only where there is a sidebar. */
export function FrameKeys() {
  const wide = useIsWide();
  const toggleSidebar = useUIStore((s) => s.toggleSidebar);
  const toggleFocusView = useUIStore((s) => s.toggleFocusView);
  useShortcut('view.sidebar', () => toggleSidebar(), { enabled: wide });
  useShortcut('view.focus', () => toggleFocusView(), { enabled: wide });
  return null;
}

/** How long the note says focus view is on before it steps aside to the edge. */
export const FOCUS_NOTE_MS = 4000;

/**
 * While focus view is on: a small note in the corner that it is, with the way
 * back. After a few seconds it steps aside to a thin edge at the left, so it
 * covers nothing of the page; hovering or focusing the edge brings it back.
 * Activity's number stays in sight (the edge turns red), so nothing for you
 * is missed while the sidebar is away.
 */
export function FocusViewBar() {
  const focusView = useUIStore((s) => s.focusView);
  if (!focusView) return null;
  return <FocusNote />;
}

function FocusNote() {
  const setFocusView = useUIStore((s) => s.setFocusView);
  const wide = useIsWide();
  const counts = useFrameCounts();
  const [shown, setShown] = useState(true);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const hideLater = () => {
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setShown(false), FOCUS_NOTE_MS);
  };
  const show = () => {
    clearTimeout(timer.current);
    setShown(true);
  };
  useEffect(() => {
    hideLater();
    return () => clearTimeout(timer.current);
  }, []);
  if (!wide) return null;
  const badge = navBadge('/activity', counts);
  const label = `Show the sidebar${badge ? `, ${badge.spoken}` : ''}`;
  const back = (
    <Button
      size="sm"
      variant="ghost"
      aria-label={label}
      {...shortcutHint('view.focus', 'Show the sidebar')}
      onClick={() => setFocusView(false)}
      onFocus={show}
      onBlur={hideLater}
      className={cn(
        shown
          ? 'relative h-7 px-2 text-background hover:bg-background/15 hover:text-background'
          : cn('h-10 w-1.5 min-w-0 rounded-l-none rounded-r-md p-0 opacity-70 hover:opacity-100', badge ? 'bg-destructive hover:bg-destructive' : 'bg-foreground/40 hover:bg-foreground/60')
      )}
    >
      {shown && <PanelLeftOpen aria-hidden="true" />}
      {shown && badge && (
        <span className="flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-tiny font-semibold leading-none text-destructive-foreground tabular-nums" aria-hidden="true">
          {badge.count > 99 ? '99+' : badge.count}
        </span>
      )}
    </Button>
  );
  return (
    <div
      role="status"
      onMouseEnter={show}
      onMouseLeave={hideLater}
      className={cn(
        'fixed bottom-4 z-40 flex items-center',
        shown ? 'left-4 gap-2 rounded-lg bg-foreground py-1.5 pl-3 pr-1.5 text-small text-background shadow-menu' : 'left-0'
      )}
    >
      {shown && (
        <span>
          Focus view <span className="opacity-70">· {shortcutText('view.focus')} to leave</span>
        </span>
      )}
      {back}
    </div>
  );
}
