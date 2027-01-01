import { PanelLeftOpen } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint, shortcutText } from '@/shared/shortcuts/catalogue';
import { useUIStore } from '@/shared/store';
import { navBadge } from './navBadge';
import { useFrameCounts } from './useFrameCounts';
import { useIsWide } from './useIsWide';

/** Ctrl+\ collapses or opens the sidebar; Ctrl+. turns focus view on or off. Only where there is a sidebar. */
export function FrameKeys() {
  const wide = useIsWide();
  const toggleSidebar = useUIStore((s) => s.toggleSidebar);
  const toggleFocusView = useUIStore((s) => s.toggleFocusView);
  useShortcut('view.sidebar', () => toggleSidebar(), { enabled: wide });
  useShortcut('view.focus', () => toggleFocusView(), { enabled: wide });
  return null;
}

/**
 * While focus view is on: a small note in the corner that it is, with the
 * way back. Activity's number stays in it, so nothing for you is missed while
 * the sidebar is away.
 */
export function FocusViewBar() {
  const focusView = useUIStore((s) => s.focusView);
  const setFocusView = useUIStore((s) => s.setFocusView);
  const wide = useIsWide();
  const counts = useFrameCounts();
  if (!focusView || !wide) return null;
  const badge = navBadge('/activity', counts);
  const label = `Show the sidebar${badge ? `, ${badge.spoken}` : ''}`;
  return (
    <div className="fixed bottom-4 left-4 z-40 flex items-center gap-2 rounded-lg bg-foreground py-1.5 pl-3 pr-1.5 text-small text-background shadow-menu" role="status">
      <span>
        Focus view <span className="opacity-70">· {shortcutText('view.focus')} to leave</span>
      </span>
      <Button
        size="sm"
        variant="ghost"
        aria-label={label}
        {...shortcutHint('view.focus', 'Show the sidebar')}
        onClick={() => setFocusView(false)}
        className="relative h-7 px-2 text-background hover:bg-background/15 hover:text-background"
      >
        <PanelLeftOpen aria-hidden="true" />
        {badge && (
          <span className="flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-tiny font-semibold leading-none text-destructive-foreground tabular-nums" aria-hidden="true">
            {badge.count > 99 ? '99+' : badge.count}
          </span>
        )}
      </Button>
    </div>
  );
}
