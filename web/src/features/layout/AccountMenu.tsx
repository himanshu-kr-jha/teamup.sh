import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ChevronDown } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { useAuth } from '@/features/auth/AuthProvider';
import { usePresence } from '@/features/presence/usePresence';
import { AvailabilityPicker } from '@/features/presence/AvailabilityPicker';
import { PresenceDot, presenceWords } from '@/features/presence/PresenceDot';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { useLeaveRequestCount } from '@/features/leave/LeavePage';
import { daysText } from '@/features/leave/leave';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutText } from '@/shared/shortcuts/catalogue';
import { useUIStore } from '@/shared/store';
import { cn } from '@/shared/utils/cn';
import { useOrganizationAccess } from './useOrganizationAccess';
import { useThemeChoice, type ThemeChoice } from './useThemeChoice';
import { useLeaveLeft, useWhatsNewCount } from './useAccountNumbers';

const THEME_NAMES: Record<ThemeChoice, string> = { light: 'Light', dark: 'Dark', system: 'Same as this device' };

/** Each entry as drawn: 34 px high, its value quiet at the end. */
const ITEM = 'h-[2.125rem] rounded-lg px-2.5 py-0 text-small coarse:h-11';
const VALUE = 'ml-auto pl-3 text-caption text-muted-foreground';

/**
 * Everything about you and the app, at the bottom of the sidebar: your
 * availability, the theme, What's new, the keyboard shortcuts, settings,
 * Organization for whoever runs something there, leave, and signing out.
 * These used to be spread over the top bar; the sidebar now carries them.
 */
export function AccountMenu({ collapsed = false }: { collapsed?: boolean }) {
  const navigate = useNavigate();
  const { user, logout } = useAuth();
  const { personOf } = usePresence([user?.id]);
  const me = personOf(user?.id);
  const status = me?.status ?? 'available';
  const { allowed: mayAdminister } = useOrganizationAccess();
  const { data: requests } = useLeaveRequestCount();
  const showShortcuts = useShortcutPanels((s) => s.setHelp);
  const setFocusView = useUIStore((s) => s.setFocusView);
  const [theme, setTheme] = useThemeChoice();
  const [picking, setPicking] = useState(false);
  const [open, setOpen] = useState(false);
  const leaveLeft = useLeaveLeft(open);
  const fresh = useWhatsNewCount();
  const waiting = requests?.pending ?? 0;
  const words = presenceWords(status, me?.note, me?.until);

  return (
    <>
      <DropdownMenu open={open} onOpenChange={setOpen}>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            aria-label="Your account"
            data-tour="availability"
            title={collapsed ? `${user?.name ?? 'You'} · ${words}` : undefined}
            className={cn(
              'h-auto min-w-0 justify-start gap-2.5 rounded-[10px] text-left font-normal',
              collapsed ? 'mx-auto p-1' : 'w-full p-2'
            )}
          >
            <span className="relative shrink-0">
              <UserAvatar name={user?.name} src={user?.avatarUrl} className={collapsed ? 'size-[2.125rem]' : 'size-8'} fallbackClassName="bg-primary-subtle text-caption text-primary-subtle-foreground" />
              <PresenceDot status={status} note={me?.note} className="absolute -bottom-0.5 -right-0.5 ring-sidebar" />
              {/* Leave requests waiting for you are in this menu. */}
              {waiting > 0 && <span className="absolute -right-0.5 -top-0.5 size-2.5 rounded-full bg-primary ring-2 ring-sidebar" aria-hidden="true" />}
            </span>
            {!collapsed && (
              <>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-small font-semibold">{user?.name}</span>
                  <span className="truncate text-caption text-muted-foreground">{words}</span>
                </span>
                <ChevronDown className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              </>
            )}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent side={collapsed ? 'right' : 'top'} align="start" className="w-[16.5rem] rounded-xl p-1.5">
          <DropdownMenuItem className={ITEM} onSelect={() => setPicking(true)}>
            Set availability
            <span className={cn(VALUE, 'truncate')}>{words}</span>
          </DropdownMenuItem>
          <DropdownMenuItem className={ITEM} onSelect={() => navigate('/leave')}>
            Leave
            {leaveLeft !== null && <span className={VALUE}>{daysText(leaveLeft)} left</span>}
          </DropdownMenuItem>
          {requests?.approver && (
            <DropdownMenuItem className={ITEM} onSelect={() => navigate('/leave/requests')}>
              Leave requests
              {waiting > 0 && (
                <>
                  <span className="ml-auto rounded-full bg-primary px-1.5 text-caption font-semibold leading-5 text-primary-foreground tabular-nums" aria-hidden="true">
                    {waiting}
                  </span>
                  <span className="sr-only">, {waiting} waiting</span>
                </>
              )}
            </DropdownMenuItem>
          )}
          <DropdownMenuSeparator className="mx-0" />
          {mayAdminister && (
            <DropdownMenuItem className={ITEM} onSelect={() => navigate('/organization')}>
              Organization
            </DropdownMenuItem>
          )}
          <DropdownMenuItem className={ITEM} onSelect={() => navigate('/settings')}>
            Settings
          </DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger className={ITEM}>
              Theme
              <span className={VALUE}>{THEME_NAMES[theme]}</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="rounded-xl p-1.5">
              <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as ThemeChoice)} aria-label="Theme">
                <DropdownMenuRadioItem value="light">Light</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="dark">Dark</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="system">Same as this device</DropdownMenuRadioItem>
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSeparator className="mx-0" />
          <DropdownMenuItem className={ITEM} onSelect={() => setFocusView(true)}>
            Focus view
            <DropdownMenuShortcut className="tracking-normal">{shortcutText('view.focus')}</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuItem className={ITEM} onSelect={() => navigate('/whats-new')}>
            What&rsquo;s new
            {fresh > 0 && <span className={VALUE}>{fresh}</span>}
          </DropdownMenuItem>
          <DropdownMenuItem className={ITEM} onSelect={() => showShortcuts(true)}>
            Keyboard shortcuts
            <DropdownMenuShortcut className="tracking-normal">?</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuItem className={ITEM} onSelect={() => navigate('/status')}>
            Service status
          </DropdownMenuItem>
          <DropdownMenuSeparator className="mx-0" />
          <DropdownMenuItem onSelect={logout} className={ITEM}>
            Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {/* Remounted each time so it opens showing where you actually are. */}
      {picking && <AvailabilityPicker open onOpenChange={setPicking} current={me} />}
    </>
  );
}
