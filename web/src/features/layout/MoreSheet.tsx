import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Activity, FolderGit2, HardDrive, Inbox, Keyboard, LogOut, Plane, Settings, Sparkles, Users, type LucideIcon } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Sheet, SheetContent } from '@teamup/ui/sheet';
import { SegmentedControl } from '@teamup/ui/segmented-control';
import { useAuth } from '@/features/auth/AuthProvider';
import { usePresence } from '@/features/presence/usePresence';
import { AvailabilityPicker } from '@/features/presence/AvailabilityPicker';
import { PresenceDot, presenceWords } from '@/features/presence/PresenceDot';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { useLeaveRequestCount } from '@/features/leave/LeavePage';
import { morePlaces, type MorePlace } from './places';
import { useOrganizationAccess } from './useOrganizationAccess';
import { useThemeChoice, type ThemeChoice } from './useThemeChoice';
import { MovedNotice } from './MovedNotice';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';

const ICONS: Record<MorePlace['id'], LucideIcon> = {
  drive: HardDrive,
  projects: FolderGit2,
  leave: Plane,
  organization: Users,
  'whats-new': Sparkles,
  settings: Settings,
};

const THEMES: { value: ThemeChoice; label: string }[] = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'Device' },
];

/**
 * More, on a phone: the places without a tab of their own, and what the
 * account menu holds on a computer (availability, theme, signing out).
 */
export function MoreSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { user, logout } = useAuth();
  const { personOf } = usePresence([user?.id]);
  const me = personOf(user?.id);
  const status = me?.status ?? 'available';
  const { allowed: mayAdminister } = useOrganizationAccess();
  const { data: requests } = useLeaveRequestCount();
  const [theme, setTheme] = useThemeChoice();
  const [picking, setPicking] = useState(false);
  const close = () => onOpenChange(false);
  const showShortcuts = useShortcutPanels((s) => s.setHelp);
  const waiting = requests?.pending ?? 0;

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent side="bottom" title="More" hideTitle>
          <div className="space-y-4">
            <Button
              variant="ghost"
              aria-label="Set your availability"
              data-tour="availability"
              className="h-auto w-full justify-start gap-3 rounded-lg p-2 text-left font-normal"
              onClick={() => {
                close();
                setPicking(true);
              }}
            >
              <span className="relative shrink-0">
                <UserAvatar name={user?.name} src={user?.avatarUrl} className="size-11" fallbackClassName="bg-primary-subtle text-primary-subtle-foreground" />
                <PresenceDot status={status} note={me?.note} className="absolute -bottom-0.5 -right-0.5" />
              </span>
              <span className="flex min-w-0 flex-col">
                <span className="truncate text-body font-semibold">{user?.name}</span>
                <span className="truncate text-small text-muted-foreground">{presenceWords(status, me?.note, me?.until)} · tap to change</span>
              </span>
            </Button>

            <MovedNotice frame="phone" />

            <ul className="grid grid-cols-3 gap-2">
              {morePlaces({ mayAdminister }).map((place) => {
                const Icon = ICONS[place.id];
                return (
                  <li key={place.id}>
                    <Link
                      to={place.path}
                      onClick={close}
                      className="flex min-h-[4.5rem] flex-col items-center justify-center gap-1.5 rounded-xl bg-muted px-1 py-3 text-center text-small font-medium transition-colors duration-fast hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <Icon className="size-5" aria-hidden="true" />
                      {place.label}
                    </Link>
                  </li>
                );
              })}
            </ul>

            <div className="flex items-center justify-between gap-3">
              <span className="text-small font-medium">
                Theme
              </span>
              <SegmentedControl value={theme} onChange={setTheme} options={THEMES} label="Theme" />
            </div>

            <div className="flex flex-col divide-y divide-border rounded-xl border border-border">
              {requests?.approver && (
                <Button asChild variant="ghost" className="h-12 justify-start gap-3 rounded-none px-3 font-normal">
                  <Link to="/leave/requests" onClick={close}>
                    <Inbox aria-hidden="true" />
                    Leave requests
                    {waiting > 0 && (
                      <>
                        <span className="ml-auto rounded-full bg-primary px-1.5 text-caption font-semibold leading-5 text-primary-foreground tabular-nums" aria-hidden="true">
                          {waiting}
                        </span>
                        <span className="sr-only">, {waiting} waiting</span>
                      </>
                    )}
                  </Link>
                </Button>
              )}
              {/* A tablet, or a phone with a keyboard, has the keys too. */}
              <Button
                variant="ghost"
                className="h-12 justify-start gap-3 rounded-none px-3 font-normal"
                onClick={() => {
                  close();
                  showShortcuts(true);
                }}
              >
                <Keyboard aria-hidden="true" />
                Keyboard shortcuts
              </Button>
              <Button asChild variant="ghost" className="h-12 justify-start gap-3 rounded-none px-3 font-normal">
                <Link to="/status" onClick={close}>
                  <Activity aria-hidden="true" />
                  Service status
                </Link>
              </Button>
              <Button
                variant="ghost"
                className="h-12 justify-start gap-3 rounded-none px-3 font-normal text-destructive hover:text-destructive"
                onClick={() => {
                  close();
                  void logout();
                }}
              >
                <LogOut aria-hidden="true" />
                Sign out
              </Button>
            </div>
          </div>
        </SheetContent>
      </Sheet>
      {picking && <AvailabilityPicker open onOpenChange={setPicking} current={me} />}
    </>
  );
}
