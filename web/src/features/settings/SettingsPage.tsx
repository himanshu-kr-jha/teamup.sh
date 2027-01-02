import { Link, useSearchParams } from 'react-router-dom';
import { LeaveBalances } from '@/features/leave/LeavePage';
import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Monitor } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@teamup/ui/select';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { PushSettings } from '@/features/notifications/PushSettings';
import { useAuth } from '@/features/auth/AuthProvider';
import { authApi, orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { FormDialog } from '@/shared/components/FormDialog';
import { FieldErrorsProvider, useFieldErrors } from '@/shared/components/FieldErrors';
import { applyTheme } from '@/shared/theme';
import { formatRelativeTime } from '@/shared/utils/cn';
import { ProfilePicture } from './ProfilePicture';
import { ConnectedAccounts } from './ConnectedAccounts';
import { SignInFields } from './SignInFields';
import { ProfileDetails, type ProfileValues } from './ProfileDetails';
import { DensityChoice } from './DensityChoice';
import { SettingsBlock } from './SettingsBlock';
import { SettingsShell, useSettingsAccess } from './SettingsShell';
import { findSection, settingsGroups } from './sections';
import { MyFeeds } from '@/features/feeds/MyFeeds';
import { ApiKeysSettings } from '@/features/apikeys/ApiKeysSettings';
import { StorageCard } from '@/features/storage/StorageCard';
import { useStorageMe } from '@/features/storage/api';
import { usageLine } from '@/features/storage/storage';

const THEME_WORDS: Record<string, string> = { light: 'Light', dark: 'Dark', system: 'Same as device' };
function readTheme(): string {
  try {
    const t = localStorage.getItem('theme');
    return t && t in THEME_WORDS ? t : 'system';
  } catch {
    return 'system';
  }
}
import { useMailMe } from '@/features/mail/api';
import { MailSettingsCard } from '@/features/mail/MailSettingsCard';
import { MailNotifySettings } from '@/features/mail/MailNotifySettings';
import { TourAgain } from '@/features/tour/TourAgain';
import { InstallCard } from '@/features/install/InstallApp';
import { Switch } from '@teamup/ui/switch';
import { setSingleKeys, useSingleKeys } from '@/shared/shortcuts/preference';
import { MOD_NAME } from '@/shared/shortcuts/catalogue';
import { forgetWords, setSuggestions, useLearned, useSuggestionsOn } from '@/shared/wordSuggestions/store';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';

/**
 * Your own settings. Which section shows is in the address (?tab=), so the
 * cheat sheet, the storage banner and a key's expiry warning link straight to
 * theirs, and the grouped list on the left is plain links.
 */
export function SettingsPage() {
  const { user, refreshUser } = useAuth();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [params] = useSearchParams();
  const access = useSettingsAccess();
  // Mail shows only for somebody with a mailbox; a server without TeamUp Mail answers 404.
  const mailMe = useMailMe();
  const mail = mailMe.data?.on ? mailMe.data : null;
  const section = findSection(settingsGroups(access), 'settings', params.get('tab'))?.tab ?? 'profile';
  const [passwordOpen, setPasswordOpen] = useState(false);
  const fields = useFieldErrors();

  // The save used to PATCH a path that carried the API prefix twice, against a
  // route that does not exist, and swallow the 404 into the console, so it
  // always looked like it worked. Address the signed-in user by id.
  // What the phone list says beside Storage (PhoneSettings board); the same query as every storage meter.
  const storage = useStorageMe(!!access.storage);
  const saveProfile = async (values: ProfileValues) => {
    if (!user?.id) return;
    fields.reset();
    try {
      await orgApi.updateUser(user.id, values);
      await queryClient.invalidateQueries({ queryKey: ['users'] });
      await refreshUser();
      toast.success('Your profile has been saved.');
    } catch (err) {
      // What the server tied to a field shows under it; anything else is a toast.
      const unclaimed = fields.apply(err, 'Could not save your profile.');
      if (unclaimed) toast.error(unclaimed);
      // Thrown on, so what was typed stays on screen to try again.
      throw err;
    }
  };

  return (
    <SettingsShell
      page="settings"
      tab={params.get('tab')}
      access={access}
      user={user}
      values={{
        '/settings?tab=appearance': THEME_WORDS[readTheme()],
        '/settings?tab=storage': storage.data ? usageLine(storage.data.usedBytes, storage.data.quotaBytes) : undefined,
      }}
      description={
        section === 'mail' && mail
          ? 'Your signature and automatic reply save together with one button. Mail apps and downloads act at once.'
          : undefined
      }
    >
      <FieldErrorsProvider api={fields.api}>
        {section === 'profile' && (
          <div>
            <SettingsBlock title="About you" description="Everyone in your organization sees your picture, name and company role.">
              <ProfilePicture />
              <ProfileDetails saved={{ name: user?.name ?? '', jobTitle: user?.jobTitle ?? '' }} onSave={saveProfile} />
            </SettingsBlock>
            <SettingsBlock title="Signing in" description="The addresses you sign in with and get reset links at.">
              <SignInFields
                email={user?.email || ''}
                signInEmail={user?.signInEmail}
                recoveryEditable={user?.recoveryEditable}
                isOwner={!!user?.roles?.includes('owner')}
              />
            </SettingsBlock>
            {/* Leave is yours, so it lives with your profile, here and in the profile menu. */}
            <SettingsBlock
              title="Leave"
              description="Ask for time off, or see the leave of the people you manage, and the holidays. Leave shows on the calendar."
            >
              <LeaveBalances compact />
              <Button variant="outline" asChild>
                <Link to="/leave">Open Leave</Link>
              </Button>
            </SettingsBlock>
            <SettingsBlock title="Connected accounts and more">
              <ConnectedAccounts />
              <MyFeeds />
              <InstallCard />
              <TourAgain />
            </SettingsBlock>
          </div>
        )}

        {section === 'notifications' && (
          <div className="space-y-6">
            <PushSettings />
            <MailNotifySettings />
          </div>
        )}

        {section === 'security' && (
          <div>
            <SettingsBlock title="Password" description="Changing your password signs you out everywhere, including this device.">
              <Button variant="outline" onClick={() => setPasswordOpen(true)}>Change password</Button>
            </SettingsBlock>
            <SettingsBlock title="Active sessions" description="The devices you are signed in on. Sign out any you do not know.">
              <SessionsSection />
            </SettingsBlock>
          </div>
        )}

        {section === 'storage' && <StorageCard />}

        {section === 'mail' && mail && (
          <div className="space-y-6">
            <MailSettingsCard me={mail} />
          </div>
        )}

        {section === 'api-keys' && <ApiKeysSettings />}

        {section === 'appearance' && <AppearanceSection userId={user?.id} />}
      </FieldErrorsProvider>

      <ChangePasswordDialog
        open={passwordOpen}
        onOpenChange={setPasswordOpen}
        onChanged={() => {
          queryClient.clear();
          toast.success('Password changed. Please sign in again.');
          window.location.assign('/login');
        }}
      />
    </SettingsShell>
  );
}

/** Theme and density, writing and keyboard shortcuts. Everything here acts at once, so there is no Save. */
function AppearanceSection({ userId }: { userId: string | undefined }) {
  const [theme, setTheme] = useState(() => localStorage.getItem('theme') || 'system');
  return (
    <div>
      <SettingsBlock title="Theme" description="Light, dark, or the same as this device.">
        <div className="max-w-xs">
          {/* The part's title says Theme already; the label stays for screen readers. */}
          <Label htmlFor="theme" className="sr-only">Theme</Label>
          <Select
            value={theme}
            onValueChange={(v) => {
              setTheme(v);
              applyTheme(v);
            }}
          >
            <SelectTrigger id="theme"><SelectValue placeholder="Select theme" /></SelectTrigger>
            <SelectContent>
              <SelectItem value="system">System</SelectItem>
              <SelectItem value="light">Light</SelectItem>
              <SelectItem value="dark">Dark</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </SettingsBlock>
      <SettingsBlock
        title="Density"
        description="Comfortable has room to breathe. Compact fits more on screen, with smaller text. Remembered for you in this browser."
      >
        <DensityChoice userId={userId} />
      </SettingsBlock>
      <WordSuggestionSettings />
      <ShortcutSettings />
    </div>
  );
}

/** Word suggestions while writing a message: the switch, and what this device has learned. */
function WordSuggestionSettings() {
  const { user } = useAuth();
  const toast = useToast();
  const on = useSuggestionsOn();
  const learned = useLearned(user?.id).words.size;
  const [asking, setAsking] = useState(false);
  return (
    <SettingsBlock title="Writing" description="Help while you write a message.">
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-1">
            <Label htmlFor="wordSuggestions">Word suggestions</Label>
            <p className="text-sm text-muted-foreground">
              Up to three words offered as you write a message on a computer. Tab takes the marked one, Down marks the
              next, and Esc puts them away. They learn from the messages you send. What they learn stays in this browser,
              also after you sign out, is only offered to your account, and is never sent anywhere.
            </p>
          </div>
          <Switch id="wordSuggestions" checked={on} onCheckedChange={setSuggestions} className="mt-0.5" />
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="outline" disabled={learned === 0 || !user} onClick={() => setAsking(true)}>
            Clear learned words
          </Button>
          <p className="text-sm text-muted-foreground" data-testid="learned-words">
            {learned === 0 ? 'Nothing learned yet' : learned === 1 ? '1 word learned' : `${learned} words learned`}
          </p>
        </div>
        <FormDialog
          open={asking}
          onOpenChange={setAsking}
          title="Clear learned words?"
          description="Suggestions start again from everyday words. This cannot be undone."
          submitLabel="Clear"
          destructive
          onSubmit={async () => {
            if (user) forgetWords(user.id);
            toast.success('The learned words have been cleared.');
          }}
        />
    </SettingsBlock>
  );
}

/** The switch for single-key shortcuts, kept on this device. */
function ShortcutSettings() {
  const on = useSingleKeys();
  const showAll = useShortcutPanels((s) => s.setHelp);
  return (
    <SettingsBlock title="Keyboard shortcuts" description="Move around and act without the mouse.">
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-1">
            <Label htmlFor="singleKeys">Single-key shortcuts</Label>
            <p className="text-sm text-muted-foreground">
              Keys such as C for a new task, or G then T for tasks, when you are not typing. Shortcuts
              with {MOD_NAME} stay on either way. This is remembered on this device.
            </p>
          </div>
          <Switch id="singleKeys" checked={on} onCheckedChange={setSingleKeys} className="mt-0.5" />
        </div>
        <Button variant="outline" onClick={() => showAll(true)}>See all shortcuts</Button>
    </SettingsBlock>
  );
}

function SessionsSection() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isLoading } = useQuery({
    queryKey: ['sessions'],
    queryFn: () => authApi.listSessions(),
  });
  const sessions = data?.data ?? [];

  const revoke = async (sessionId: string) => {
    try {
      await authApi.revokeSession(sessionId);
      await queryClient.invalidateQueries({ queryKey: ['sessions'] });
      toast.success('That device has been signed out.');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not sign that device out.'));
    }
  };

  return (
    <div className="space-y-3">
      {isLoading && <SkeletonRows rows={2} label="Loading your sessions" />}
      {!isLoading && sessions.length === 0 && (
        <p className="text-small text-muted-foreground">No other active sessions.</p>
      )}
      <ul className="space-y-2">
        {sessions.map((s: any) => (
          <li key={s.sessionId} className="flex items-center gap-3 rounded-lg border border-border p-3">
            <Monitor className="h-4 w-4 flex-shrink-0 text-muted-foreground" />
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm font-medium">{s.userAgent || 'Unknown device'}</p>
              <p className="text-xs text-muted-foreground">
                {s.ipAddress || 'unknown address'} · started {formatRelativeTime(s.createdAt)}
                {s.current && ' · this device'}
              </p>
            </div>
            {!s.current && (
              <Button variant="outline" size="sm" onClick={() => revoke(s.sessionId)}>
                Sign out
              </Button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function ChangePasswordDialog({
  open,
  onOpenChange,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged: () => void;
}) {
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [confirm, setConfirm] = useState('');

  const mismatch = next !== '' && confirm !== '' && next !== confirm;
  const tooShort = next !== '' && next.length < 12;

  return (
    <FormDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          setCurrent('');
          setNext('');
          setConfirm('');
        }
        onOpenChange(o);
      }}
      title="Change password"
      description="You will be signed out on every device, including this one."
      submitLabel="Change password"
      disabledReason={
        !current || !next || !confirm
          ? 'Fill in every field'
          : tooShort
            ? 'Use at least 12 characters'
            : mismatch
              ? 'The new passwords do not match'
              : undefined
      }
      onSubmit={async () => {
        await authApi.changePassword({ currentPassword: current, newPassword: next });
        onChanged();
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="currentPassword">Current password</Label>
        <Input id="currentPassword" type="password" value={current} onChange={(e) => setCurrent(e.target.value)} />
      </div>
      <div className="space-y-2">
        <Label htmlFor="newPassword">New password</Label>
        <Input id="newPassword" type="password" value={next} onChange={(e) => setNext(e.target.value)} />
        {tooShort && <p className="text-xs text-destructive">Use at least 12 characters.</p>}
      </div>
      <div className="space-y-2">
        <Label htmlFor="confirmPassword">Confirm new password</Label>
        <Input id="confirmPassword" type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        {mismatch && <p className="text-xs text-destructive">These do not match.</p>}
      </div>
    </FormDialog>
  );
}
