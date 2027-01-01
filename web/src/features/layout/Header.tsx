import { Sun, Moon } from 'lucide-react';
import { BrandMark } from '@/features/branding/BrandMark';
import { Link, useNavigate } from 'react-router-dom';
import { usePresence } from '@/features/presence/usePresence';
import { AvailabilityButton } from '@/features/presence/AvailabilityPicker';
import { useAuth } from '@/features/auth/AuthProvider';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { Button } from '@/shared/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, DropdownMenuSeparator } from '@/shared/components/ui/dropdown-menu';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { NotificationBell } from '@/features/notifications/NotificationBell';
import { SearchBox } from '@/features/search/SearchBox';
import { applyTheme, useIsDark } from '@/shared/theme';
import { useOrganizationAccess } from './useOrganizationAccess';
import { useLeaveRequestCount } from '@/features/leave/LeavePage';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';
import { useHasMailbox } from '@/features/mail/readApi';

export function Header() {
  const { user, logout } = useAuth();
  const { personOf } = usePresence([user?.id]);
  const navigate = useNavigate();
  const { allowed: mayAdminister } = useOrganizationAccess();
  // Whoever decides somebody's leave has their requests a click away.
  const { data: requests } = useLeaveRequestCount();
  const hasMailbox = useHasMailbox();
  const isDark = useIsDark();
  const showShortcuts = useShortcutPanels((s) => s.setHelp);

  return (
    // z-50, above the channel list: sticky positioning makes this a stacking
    // context, so the search results inside it could never rise above their
    // parent no matter what z-index they carried — they came out behind the
    // conversations.
    <header className="sticky top-0 z-50 flex h-16 items-center gap-4 border-b border-border bg-background/95 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/60 md:px-6">
      {/* min-w-0 lets the search box give up width: between a phone and a laptop
          there is no sidebar, and at full width it pushed the buttons off the right edge. */}
      <div className="flex min-w-0 flex-1 items-center gap-4">
        {/* Below a large screen there is no sidebar to carry the name, and with
            the menu button gone this corner was simply empty. */}
        {/* It gives up width before the controls do: a long name is cut short rather than running under them. */}
        <Link to="/chat" className="flex min-w-0 shrink items-center lg:hidden" aria-label="Home">
          <BrandMark size="sm" />
        </Link>
        <SearchBox />
      </div>

      <div className="flex shrink-0 items-center gap-2">
        <span data-tour="availability" className="flex">
          <AvailabilityButton current={personOf(user?.id)} />
        </span>
        {/* Theme toggle */}
        <Button
          variant="ghost"
          size="icon"
          onClick={() => applyTheme(isDark ? 'light' : 'dark')}
          aria-label={isDark ? 'Switch to light mode' : 'Switch to dark mode'}
        >
          {isDark ? <Sun className="h-5 w-5" /> : <Moon className="h-5 w-5" />}
        </Button>

        {/* Notifications: real unread count and list */}
        <NotificationBell />

        {/* User menu */}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" className="relative h-9 w-9 rounded-full" aria-label="User menu">
              <UserAvatar name={user?.name} src={user?.avatarUrl} className="h-9 w-9" fallbackClassName="text-sm" />
              {/* Leave requests waiting for you are in this menu. */}
              {!!requests?.pending && (
                <span className="absolute right-0 top-0 h-2.5 w-2.5 rounded-full bg-primary ring-2 ring-background" aria-hidden="true" />
              )}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <div className="p-2 border-b border-border">
              <p className="font-medium">{user?.name}</p>
              <p className="text-sm text-muted-foreground">
                <EmailAddress value={user?.signInEmail || user?.email || ''} />
              </p>
            </div>
            <DropdownMenuSeparator />
            {/* These did nothing at all before. They are also the only way to
                the Organization screen on a phone, which no longer has a
                drawer to hold it. */}
            <DropdownMenuItem onSelect={() => navigate('/settings')}>Profile</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => navigate('/leave')}>Leave</DropdownMenuItem>
            {requests?.approver && (
              <DropdownMenuItem onSelect={() => navigate('/leave/requests')}>
                Leave requests
                {requests.pending > 0 && (
                  <span
                    className="ml-auto rounded-full bg-primary px-1.5 text-xs font-semibold leading-5 text-primary-foreground tabular-nums"
                    aria-label={`${requests.pending} waiting`}
                  >
                    {requests.pending}
                  </span>
                )}
              </DropdownMenuItem>
            )}
            {/* With a mailbox, Mail takes Settings' place along the bottom of a phone. */}
            {hasMailbox && (
              <DropdownMenuItem className="lg:hidden" onSelect={() => navigate('/settings')}>
                Settings
              </DropdownMenuItem>
            )}
            {mayAdminister && (
              <DropdownMenuItem onSelect={() => navigate('/organization')}>Organization</DropdownMenuItem>
            )}
            <DropdownMenuItem onSelect={() => navigate('/whats-new')}>What&rsquo;s new</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => showShortcuts(true)}>
              Keyboard shortcuts
              <kbd className="ml-auto pl-4 font-sans text-xs text-muted-foreground">?</kbd>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => navigate('/status')}>Service status</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={logout} className="text-destructive focus:text-destructive">
              Log out
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </header>
  );
}
