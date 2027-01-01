import { Link, useSearchParams } from 'react-router-dom';
import { LeaveBalances } from '@/features/leave/LeavePage';
import { useState, useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { User, Bell, Shield, Palette, LoaderCircle, Save, Monitor, HardDrive, Mail, KeyRound } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Label } from '@/shared/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { Tabs, TabsContent, TabsTrigger } from '@/shared/components/ui/tabs';
import { ScrollTabsList } from '@/shared/components/ui/scroll-tabs-list';
import { PushSettings } from '@/features/notifications/PushSettings';
import { Separator } from '@/shared/components/ui/separator';
import { useAuth } from '@/features/auth/AuthProvider';
import { authApi, orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { FormDialog } from '@/shared/components/FormDialog';
import { FieldErrorsProvider, useFieldErrors } from '@/shared/components/FieldErrors';
import { FormField } from '@/shared/components/FormField';
import { limitProblem } from '@/shared/utils/nameLimit';
import { applyTheme } from '@/shared/theme';
import { formatRelativeTime } from '@/shared/utils/cn';
import { ProfilePicture } from './ProfilePicture';
import { ConnectedAccounts } from './ConnectedAccounts';
import { SignInFields } from './SignInFields';
import { MyFeeds } from '@/features/feeds/MyFeeds';
import { ApiKeysSettings } from '@/features/apikeys/ApiKeysSettings';
import { StorageCard } from '@/features/storage/StorageCard';
import { useMailMe } from '@/features/mail/api';
import { useMailOn } from '@/features/mail/useMailOn';
import { MailSettingsCard } from '@/features/mail/MailSettingsCard';
import { ImportCard } from '@/features/mail/ImportCard';
import { MailNotifySettings } from '@/features/mail/MailNotifySettings';
import { TourAgain } from '@/features/tour/TourAgain';
import { InstallCard } from '@/features/install/InstallApp';
import { Switch } from '@/shared/components/ui/switch';
import { setSingleKeys, useSingleKeys } from '@/shared/shortcuts/preference';
import { MOD_NAME } from '@/shared/shortcuts/catalogue';
import { forgetWords, setSuggestions, useLearned, useSuggestionsOn } from '@/shared/wordSuggestions/store';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';

export function SettingsPage() {
  const { user, refreshUser } = useAuth();
  const toast = useToast();
  const queryClient = useQueryClient();
  // The cheat sheet links straight to Appearance, where the shortcuts switch is.
  // The storage banner and an upload refused for space link straight to Storage.
  // A key's expiry warning links straight to API keys.
  const [params] = useSearchParams();
  const askedFor = params.get('tab');
  const asked =
    askedFor === 'appearance' || askedFor === 'storage' || askedFor === 'mail' || askedFor === 'api-keys' ? askedFor : null;
  const [activeTab, setActiveTab] = useState(() => asked ?? 'profile');
  // Followed from the cheat sheet or a banner while already here, too.
  useEffect(() => {
    if (asked) setActiveTab(asked);
  }, [asked, params]);
  // Mail shows only for somebody with a mailbox; a server without TeamUp Mail answers 404.
  const mailMe = useMailMe();
  const mail = mailMe.data?.on ? mailMe.data : null;
  // Asked for Mail without a mailbox: Profile, once that is known.
  const mailOn = useMailOn();
  const shownTab = activeTab === 'mail' && !mail && !(mailOn && mailMe.isPending) ? 'profile' : activeTab;
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState(user?.name || '');
  const [jobTitle, setJobTitle] = useState(user?.jobTitle || '');
  const [theme, setTheme] = useState(() => localStorage.getItem('theme') || 'system');
  const [passwordOpen, setPasswordOpen] = useState(false);
  const fields = useFieldErrors();
  const nameTooLong = limitProblem(name, 100);

  // The user may still be loading on a hard refresh; without this the name
  // field stays empty and Save is disabled even once it arrives.
  useEffect(() => {
    if (user?.name) setName((current) => current || user.name);
  }, [user?.name]);
  useEffect(() => {
    if (user?.jobTitle) setJobTitle((current) => current || user.jobTitle || '');
  }, [user?.jobTitle]);

  // The save used to PATCH a path that carried the API prefix twice, against a
  // route that does not exist, and swallow the 404 into the console, so it
  // always looked like it worked. Address the signed-in user by id.
  const handleSave = async () => {
    if (!user?.id) return;
    setSaving(true);
    fields.reset();
    try {
      await orgApi.updateUser(user.id, { name: name.trim(), jobTitle });
      await queryClient.invalidateQueries({ queryKey: ['users'] });
      await refreshUser();
      toast.success('Your profile has been saved.');
    } catch (err) {
      // What the server tied to a field shows under it; anything else is a toast.
      const unclaimed = fields.apply(err, 'Could not save your profile.');
      if (unclaimed) toast.error(unclaimed);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="flex h-full flex-col bg-background">
      <div className="flex h-16 items-center justify-between px-4 md:px-6 border-b border-border">
        <h1 className="text-2xl font-bold">Settings</h1>
        <Button onClick={handleSave} disabled={saving || !name.trim() || !!nameTooLong} title={nameTooLong || undefined}>
          {saving ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" /> : <Save className="mr-2 h-4 w-4" />}
          Save Changes
        </Button>
      </div>

      <FieldErrorsProvider api={fields.api}>
      <Tabs value={shownTab} onValueChange={setActiveTab} className="flex-1 overflow-auto">
        <div className="border-b border-border px-4 py-3 md:px-6">
        {/* Mounted again once Mail is known, so a link to it scrolls its tab into view. */}
        <ScrollTabsList key={mail ? 'with-mail' : 'without-mail'} value={shownTab} aria-label="Settings sections">
          <TabsTrigger value="profile"><User className="mr-2 h-4 w-4" />Profile</TabsTrigger>
          <TabsTrigger value="notifications"><Bell className="mr-2 h-4 w-4" />Notifications</TabsTrigger>
          <TabsTrigger value="security"><Shield className="mr-2 h-4 w-4" />Security</TabsTrigger>
          <TabsTrigger value="appearance"><Palette className="mr-2 h-4 w-4" />Appearance</TabsTrigger>
          <TabsTrigger value="storage"><HardDrive className="mr-2 h-4 w-4" />Storage</TabsTrigger>
          {mail && <TabsTrigger value="mail"><Mail className="mr-2 h-4 w-4" />Mail</TabsTrigger>}
          <TabsTrigger value="api-keys"><KeyRound className="mr-2 h-4 w-4" />API keys</TabsTrigger>
        </ScrollTabsList>
        </div>

        <TabsContent value="profile" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <Card>
            <CardHeader><CardTitle>Profile</CardTitle></CardHeader>
            <CardContent className="space-y-4">
              <ProfilePicture />
              <FormField name="name" label="Display name" error={nameTooLong}>
                <Input id="profileName" value={name} onChange={(e) => setName(e.target.value)} />
              </FormField>
              <FormField
                name="jobTitle"
                label="Company role"
                hint="What you do here. Everyone in your organization sees it beside your name."
              >
                <Input
                  id="profileJobTitle"
                  value={jobTitle}
                  maxLength={80}
                  placeholder="For example, AI/ML Engineer"
                  onChange={(e) => setJobTitle(e.target.value)}
                />
              </FormField>
              <SignInFields
                email={user?.email || ''}
                signInEmail={user?.signInEmail}
                recoveryEditable={user?.recoveryEditable}
                isOwner={!!user?.roles?.includes('owner')}
              />
            </CardContent>
          </Card>

          {/* Leave is yours, so it lives with your profile, here and in the profile menu. */}
          <Card>
            <CardHeader><CardTitle>Leave</CardTitle></CardHeader>
            <CardContent className="space-y-3">
              <p className="text-sm text-muted-foreground">
                Ask for time off, or see the leave of the people you manage, and the holidays. Leave shows on the calendar.
              </p>
              <LeaveBalances compact />
              <Button variant="outline" asChild>
                <Link to="/leave">Open Leave</Link>
              </Button>
            </CardContent>
          </Card>

          <ConnectedAccounts />
          <MyFeeds />
          <InstallCard />
          <TourAgain />
        </TabsContent>

        <TabsContent value="notifications" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <PushSettings />
          <MailNotifySettings />
        </TabsContent>

        <TabsContent value="security" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <Card>
            <CardHeader><CardTitle>Security</CardTitle></CardHeader>
            <CardContent className="space-y-4">
              <div className="space-y-2">
                <Label>Password</Label>
                <p className="text-sm text-muted-foreground">
                  Changing your password signs you out everywhere, including this device.
                </p>
                <Button variant="outline" onClick={() => setPasswordOpen(true)}>Change password</Button>
              </div>
              <Separator />
              <SessionsSection />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="storage" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <StorageCard />
        </TabsContent>

        {mail && (
          <TabsContent value="mail" className="p-4 md:p-6 space-y-6 max-w-2xl">
            <MailSettingsCard me={mail} />
            <ImportCard me={mail} />
          </TabsContent>
        )}

        <TabsContent value="api-keys" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <ApiKeysSettings />
        </TabsContent>

        <TabsContent value="appearance" className="p-4 md:p-6 space-y-6 max-w-2xl">
          <Card>
            <CardHeader><CardTitle>Appearance</CardTitle></CardHeader>
            <CardContent className="space-y-4">
              <div className="space-y-2">
                <Label htmlFor="theme">Theme</Label>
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
            </CardContent>
          </Card>
          <WordSuggestionSettings />
          <ShortcutSettings />
        </TabsContent>
      </Tabs>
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
    <Card>
      <CardHeader><CardTitle>Writing</CardTitle></CardHeader>
      <CardContent className="space-y-4">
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
      </CardContent>
    </Card>
  );
}

/** The switch for single-key shortcuts, kept on this device. */
function ShortcutSettings() {
  const on = useSingleKeys();
  const showAll = useShortcutPanels((s) => s.setHelp);
  return (
    <Card>
      <CardHeader><CardTitle>Keyboard shortcuts</CardTitle></CardHeader>
      <CardContent className="space-y-4">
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
      </CardContent>
    </Card>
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
      <Label>Active sessions</Label>
      {isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
      {!isLoading && sessions.length === 0 && (
        <p className="text-sm text-muted-foreground">No other active sessions.</p>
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
