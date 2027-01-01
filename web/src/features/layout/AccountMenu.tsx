import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ChevronsUpDown } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { useAuth } from '@/features/auth/AuthProvider';
import { usePresence } from '@/features/presence/usePresence';
import { AvailabilityPicker } from '@/features/presence/AvailabilityPicker';
import { PresenceDot, presenceWords } from '@/features/presence/PresenceDot';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { useLeaveRequestCount } from '@/features/leave/LeavePage';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutText } from '@/shared/shortcuts/catalogue';
import { useUIStore } from '@/shared/store';
import { cn } from '@/shared/utils/cn';
import { useOrganizationAccess } from './useOrganizationAccess';
import { useThemeChoice, type ThemeChoice } from './useThemeChoice';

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
  const waiting = requests?.pending ?? 0;

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            aria-label="Your account"
            data-tour="availability"
            title={collapsed ? `${user?.name ?? 'You'} - ${presenceWords(status, me?.note, me?.until)}` : undefined}
            className={cn(
              'h-auto min-w-0 justify-start gap-2.5 rounded-lg p-2 text-left font-normal',
              collapsed ? 'mx-auto' : 'w-full'
            )}
          >
            <span className="relative shrink-0">
              <UserAvatar name={user?.name} src={user?.avatarUrl} className="size-8" fallbackClassName="bg-primary-subtle text-caption text-primary-subtle-foreground" />
              <PresenceDot status={status} note={me?.note} className="absolute -bottom-0.5 -right-0.5 ring-sidebar" />
              {/* Leave requests waiting for you are in this menu. */}
              {waiting > 0 && <span className="absolute -right-0.5 -top-0.5 size-2.5 rounded-full bg-primary ring-2 ring-sidebar" aria-hidden="true" />}
            </span>
            {!collapsed && (
              <>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-small font-semibold">{user?.name}</span>
                  <span className="truncate text-caption text-muted-foreground">{presenceWords(status, me?.note, me?.until)}</span>
                </span>
                <ChevronsUpDown className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              </>
            )}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent side={collapsed ? 'right' : 'top'} align="start" className="w-64">
          <DropdownMenuLabel className="font-normal">
            <span className="block truncate font-semibold">{user?.name}</span>
            <span className="block truncate text-caption text-muted-foreground">
              <EmailAddress value={user?.signInEmail || user?.email || ''} />
            </span>
          </DropdownMenuLabel>
          <DropdownMenuItem onSelect={() => setPicking(true)}>
            <PresenceDot status={status} note={me?.note} className="mr-2 ring-0" />
            Set your availability
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-caption font-medium text-muted-foreground">Theme</DropdownMenuLabel>
          <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as ThemeChoice)} aria-label="Theme">
            <DropdownMenuRadioItem value="light">Light</DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="dark">Dark</DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="system">Same as this device</DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => setFocusView(true)}>
            Focus view
            <DropdownMenuShortcut>{shortcutText('view.focus')}</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => navigate('/whats-new')}>What&rsquo;s new</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => showShortcuts(true)}>
            Keyboard shortcuts
            <DropdownMenuShortcut>?</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => navigate('/settings')}>Settings</DropdownMenuItem>
          {mayAdminister && <DropdownMenuItem onSelect={() => navigate('/organization')}>Organization</DropdownMenuItem>}
          <DropdownMenuItem onSelect={() => navigate('/leave')}>Leave</DropdownMenuItem>
          {requests?.approver && (
            <DropdownMenuItem onSelect={() => navigate('/leave/requests')}>
              Leave requests
              {waiting > 0 && (
                <span className="ml-auto rounded-full bg-primary px-1.5 text-caption font-semibold leading-5 text-primary-foreground tabular-nums" aria-label={`${waiting} waiting`}>
                  {waiting}
                </span>
              )}
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onSelect={() => navigate('/status')}>Service status</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={logout} className="text-destructive focus:text-destructive">
            Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {/* Remounted each time so it opens showing where you actually are. */}
      {picking && <AvailabilityPicker open onOpenChange={setPicking} current={me} />}
    </>
  );
}
