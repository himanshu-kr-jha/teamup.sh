import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { OrganizationLeave } from './OrganizationLeave';
import { JoiningField } from './LeaveSettings';
import { joiningProblem } from '@/features/leave/leave';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Users,
  Shield,
  UsersRound,
  Trash,
  Plus,
  Copy,
  UserPlus,
  Download,
  Upload,
  CornerDownRight,
  Pencil,
  UserCog,
  Mail,
  Palette,
  NotebookPen,
  FolderGit2,
  Plug,
  Gauge,
  HardDrive,
  AtSign,
  TreePalm,
  Radio,
  KeyRound,
  Search,
  X,
  Video,
} from 'lucide-react';
import { filtering, memberMatches, type MemberFilter } from './memberSearch';
import { byName, indexBy, personFacts, rankBy, search, teamFacts } from '@/shared/utils/peopleSearch';
import { usePeopleDirectory } from '@/shared/components/search/directory';
import { NoMatch, SearchInput, useBrowseSearch } from '@/shared/components/search/listKeys';
import { SearchSelect, usePersonOptions, useTeamOptions } from '@/shared/components/SearchSelect';
import { MailSettingsTab, mailProblemText } from './MailSettingsTab';
import { AppearanceTab } from './AppearanceTab';
import { NotetakerTab } from './NotetakerTab';
import { CallRecordingTab } from './CallRecordingTab';
import { ProjectsTab } from './ProjectsTab';
import { IntegrationsTab } from './IntegrationsTab';
import { SystemTab } from './SystemTab';
import { FeedsAdminTab } from '@/features/feeds/FeedsAdminTab';
import { ApiKeysAdminTab } from '@/features/apikeys/ApiKeysAdminTab';
import { StorageTab } from './StorageTab';
import { MailTab } from '@/features/mail/admin/MailTab';
import { useMailOn } from '@/features/mail/useMailOn';
import { useNewMemberAddress, WorkAddressField } from './WorkAddressField';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { filesAndSize, overQuotaWarning } from '@/features/storage/storage';
import { RolesTab, roleSummary, usePermissionCatalog, withinReach } from './RolesTab';
import { PERMS, can } from '@/shared/permissions';
import { LEAVER_DEFAULT, leaverChoices, leaverParams, type LeaverMode } from '@/features/mail/access';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { Input } from '@/shared/components/ui/input';
import { Textarea } from '@/shared/components/ui/textarea';
import { Label } from '@/shared/components/ui/label';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Badge } from '@/shared/components/ui/badge';
import { Tabs, TabsContent, TabsTrigger } from '@/shared/components/ui/tabs';
import { ScrollTabsList } from '@/shared/components/ui/scroll-tabs-list';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { limitProblem } from '@/shared/utils/nameLimit';
import { PeoplePicker, addEach, addLabel } from '@/shared/components/PeoplePicker';
import { authApi, leaveApi, localToday, orgApi, tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { useAuth } from '@/features/auth/AuthProvider';
import { usePresence } from '@/features/presence/usePresence';
import { PresenceDot } from '@/features/presence/PresenceDot';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropNotice, DropOverlay } from '@/features/files/DropOverlay';

/**
 * Members, roles and teams. The whole API was implemented and tested but had
 * no screen, so the RBAC model was unreachable except by hand.
 */
export function AdminPage() {
  const { user } = useAuth();
  // Back from GitHub, the Integrations tab says how it went.
  const [params, setParams] = useSearchParams();
  const githubOutcome = params.get('github');
  const bitbucketOutcome = params.get('bitbucket');
  const [tab, setTab] = useState(() => params.get('tab') ?? (githubOutcome || bitbucketOutcome ? 'integrations' : 'members'));
  const mailOn = useMailOn();
  const may = {
    settings: can(user, PERMS.orgSettings),
    members: can(user, PERMS.members),
    roles: can(user, PERMS.roles),
    teams: can(user, PERMS.teams),
    notes: can(user, PERMS.notesSettings),
    leave: can(user, PERMS.leaveApprove),
    storage: can(user, PERMS.storage),
    // Mail is there only on a server that runs it; the Email tab is outgoing mail and stays.
    mail: mailOn && (can(user, PERMS.mail) || can(user, PERMS.mailAccess)),
    feeds: can(user, PERMS.channelsAll),
    apiKeys: can(user, PERMS.apiKeys),
  };
  const mayAnything = Object.values(may).some(Boolean);
  // A link to the Mail tab of a server without Mail lands on the first tab, not on nothing.
  const shownTab = tab === 'mail' && !may.mail ? 'members' : tab;
  // Somebody who runs a team can manage that team without administering the
  // organization, so the notice has to allow for it.
  const { data: managedData } = useQuery({
    queryKey: ['managed-teams'],
    queryFn: () => tasksApi.managedTeams(),
  });
  const managedTeamIds = new Set<string>((managedData?.data ?? []).map((t: any) => String(t.id)));

  return (
    <div className="flex h-full flex-col bg-background">
      <div className="flex h-16 items-center justify-between border-b border-border px-4 md:px-6">
        <h1 className="text-2xl font-bold">Organization</h1>
      </div>

      {!mayAnything && (
        <div className="border-b border-border bg-muted/40 px-4 py-2 text-sm text-muted-foreground md:px-6">
          {managedTeamIds.size > 0
            ? 'You can see who is here, and manage the teams you run.'
            : 'You can see who is here, but your role does not let you change anything.'}
        </div>
      )}

      <Tabs value={shownTab} onValueChange={setTab} className="flex-1 overflow-y-auto overflow-x-hidden">
        {/* Nine tabs are wider than a phone, so the row scrolls rather than the page. */}
        <div className="border-b border-border px-4 py-3 md:px-6">
        <ScrollTabsList value={shownTab} aria-label="Organization sections">
          <TabsTrigger value="members"><Users className="mr-2 h-4 w-4" />Members</TabsTrigger>
          <TabsTrigger value="roles"><Shield className="mr-2 h-4 w-4" />Roles</TabsTrigger>
          <TabsTrigger value="teams"><UsersRound className="mr-2 h-4 w-4" />Teams</TabsTrigger>
          {(may.members || may.settings || may.leave) && (
            <TabsTrigger value="leave"><TreePalm className="mr-2 h-4 w-4" />Leave &amp; holidays</TabsTrigger>
          )}
          {may.settings && <TabsTrigger value="email"><Mail className="mr-2 h-4 w-4" />Email</TabsTrigger>}
          {may.settings && <TabsTrigger value="appearance"><Palette className="mr-2 h-4 w-4" />Appearance</TabsTrigger>}
          {may.settings && <TabsTrigger value="calls"><Video className="mr-2 h-4 w-4" />Calls</TabsTrigger>}
          {may.storage && <TabsTrigger value="storage"><HardDrive className="mr-2 h-4 w-4" />Storage</TabsTrigger>}
          {may.mail && <TabsTrigger value="mail"><AtSign className="mr-2 h-4 w-4" />Mail</TabsTrigger>}
          {may.notes && <TabsTrigger value="notes"><NotebookPen className="mr-2 h-4 w-4" />Meeting notes</TabsTrigger>}
          <TabsTrigger value="projects"><FolderGit2 className="mr-2 h-4 w-4" />Projects</TabsTrigger>
          {may.settings && <TabsTrigger value="integrations"><Plug className="mr-2 h-4 w-4" />Integrations</TabsTrigger>}
          {may.feeds && <TabsTrigger value="feeds"><Radio className="mr-2 h-4 w-4" />Feeds</TabsTrigger>}
          {may.apiKeys && <TabsTrigger value="api-keys"><KeyRound className="mr-2 h-4 w-4" />API keys</TabsTrigger>}
          {may.settings && <TabsTrigger value="system"><Gauge className="mr-2 h-4 w-4" />System</TabsTrigger>}
        </ScrollTabsList>
        </div>

        <TabsContent value="members" className="p-4 md:p-6">
          <MembersTab
            canMembers={may.members}
            canRoles={may.roles}
            canLeave={may.leave}
            isOwner={user?.roles?.includes('owner') ?? false}
            currentUserId={user?.id}
            held={user?.permissions}
          />
        </TabsContent>
        <TabsContent value="roles" className="p-4 md:p-6">
          <RolesTab canManage={may.roles} />
        </TabsContent>
        <TabsContent value="teams" className="p-4 md:p-6">
          <TeamsTab isAdmin={may.teams} managedTeamIds={managedTeamIds} />
        </TabsContent>
        {(may.members || may.settings || may.leave) && (
          <TabsContent value="leave" className="p-4 md:p-6">
            <OrganizationLeave
              keepsHolidays={may.settings}
              keepsTypes={may.settings}
              keepsAllowances={may.members || may.leave}
              readsEverybody={may.members || may.leave}
            />
          </TabsContent>
        )}
        {may.settings && (
          <TabsContent value="email" className="p-4 md:p-6">
            <MailSettingsTab />
          </TabsContent>
        )}
        {may.settings && (
          <TabsContent value="appearance" className="p-4 md:p-6">
            <AppearanceTab />
          </TabsContent>
        )}
        {may.settings && (
          <TabsContent value="calls" className="p-4 md:p-6">
            <CallRecordingTab />
          </TabsContent>
        )}
        {may.notes && (
          <TabsContent value="notes" className="p-4 md:p-6">
            <NotetakerTab />
          </TabsContent>
        )}
        {may.mail && (
          <TabsContent value="mail" className="p-4 md:p-6">
            <MailTab />
          </TabsContent>
        )}
        {may.storage && (
          <TabsContent value="storage" className="p-4 md:p-6">
            <StorageTab />
          </TabsContent>
        )}
        <TabsContent value="projects" className="p-4 md:p-6">
          <ProjectsTab canManage={may.settings} userId={user?.id} />
        </TabsContent>
        {may.settings && (
          <TabsContent value="integrations" className="p-4 md:p-6">
            <IntegrationsTab
              outcome={githubOutcome}
              bitbucketOutcome={bitbucketOutcome}
              onOutcomeSeen={() =>
                setParams(
                  (current) => {
                    const next = new URLSearchParams(current);
                    next.delete('github');
                    next.delete('bitbucket');
                    return next;
                  },
                  { replace: true }
                )
              }
            />
          </TabsContent>
        )}
        {may.apiKeys && (
          <TabsContent value="api-keys" className="p-4 md:p-6">
            <ApiKeysAdminTab />
          </TabsContent>
        )}
        {may.feeds && (
          <TabsContent value="feeds" className="p-4 md:p-6">
            <FeedsAdminTab />
          </TabsContent>
        )}
        {may.settings && (
          <TabsContent value="system" className="p-4 md:p-6">
            <SystemTab />
          </TabsContent>
        )}
      </Tabs>
    </div>
  );
}

/** What stops a joining date typed in the member dialog from being saved. */
const joiningProblemText = (date: string) => joiningProblem(date, localToday());

function MembersTab({
  canMembers,
  canRoles,
  canLeave,
  isOwner,
  currentUserId,
  held,
}: {
  canMembers: boolean;
  canRoles: boolean;
  /** Approves leave, and so keeps people's joining dates. */
  canLeave: boolean;
  isOwner: boolean;
  currentUserId?: string;
  /** What the person looking holds, so they are offered only roles within reach. */
  held?: string[];
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [assignFor, setAssignFor] = useState<any | null>(null);
  // Deactivating somebody signs them out everywhere, so it is asked once first.
  const [deactivating, setDeactivating] = useState<any | null>(null);
  const [resetFor, setResetFor] = useState<any | null>(null);
  // Asking for somebody's outside recovery email (mail stage 9).
  const [recoveryFor, setRecoveryFor] = useState<any | null>(null);
  const [titleFor, setTitleFor] = useState<any | null>(null);
  const [titleDraft, setTitleDraft] = useState('');
  // The joining date, which leave is earned from, is kept by whoever manages
  // members or approves leave; null until it has loaded.
  const [joinedDraft, setJoinedDraft] = useState<string | null>(null);
  const [joinedWas, setJoinedWas] = useState<{ joinedOn: string | null; accountOn: string } | null>(null);
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<{ outcomes: ImportOutcome[]; mailProblem?: string } | null>(null);
  const [newCredentials, setNewCredentials] = useState<
    {
      name: string;
      email: string;
      password: string;
      emailed: boolean;
      mailProblem?: string;
      reset?: boolean;
      workAddress?: string;
    } | null
  >(null);
  const { data: usersData, isLoading } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const { data: rolesData } = useQuery({ queryKey: ['roles'], queryFn: () => orgApi.listRoles() });
  const users = useMemo(() => usersData?.data ?? [], [usersData]);
  // Everybody listed, so everybody's dot is read and followed: a page that lists the company subscribes to it.
  const { statusOf } = usePresence(users.map((u: { id: string }) => u.id));
  const roles = rolesData?.data ?? [];

  // Finding somebody in a long list: type, or narrow by a team or a role.
  const ANY = 'any';
  const [filter, setFilter] = useState<MemberFilter>({ query: '', team: '', role: '' });
  const searchRef = useRef<HTMLInputElement>(null);
  const teamNames = useMemo(
    () => [...new Set<string>(users.flatMap((u: any) => u.teams ?? []))].sort((a, b) => a.localeCompare(b)),
    [users],
  );
  const roleNames = useMemo(
    () => [...new Set<string>(users.flatMap((u: any) => u.roles ?? []))].sort((a, b) => a.localeCompare(b)),
    [users],
  );
  // Best matches first, by the app's one rule; in the server's order otherwise.
  const shown = useMemo(
    () => rankBy(users.filter((u: any) => memberMatches(u, filter)), filter.query, (u: any) => personFacts(u)),
    [users, filter]
  );
  // "/" anywhere on the page, but not while typing, goes to the member search
  // rather than the header's.
  useShortcut('search', () => {
    if (!searchRef.current) return false;
    searchRef.current.focus();
  });

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['users'] });

  const removeRole = async (userId: string, roleId: string) => {
    try {
      await orgApi.removeRole(userId, roleId);
      refresh();
      toast.success('Role removed.');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that role.'));
    }
  };

  // What deactivating somebody does with their Drive files: asked when the
  // dialog opens, so the receiver can be chosen beside their count and size.
  const leaverQuery = useQuery({
    queryKey: ['user-handover', deactivating?.id],
    queryFn: async () => (await orgApi.userHandover(deactivating.id)).data,
    enabled: !!deactivating,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const leaver = leaverQuery.data;
  // Empty until somebody picks: then the default receiver is chosen.
  const [filesTo, setFilesTo] = useState('');
  const filesReceiver = filesTo || leaver?.defaultReceiverId || '';
  const handsFilesOver = !!leaver && leaver.fileCount > 0;
  const chosenReceiver = handsFilesOver ? leaver.receivers.find((r) => r.id === filesReceiver) : undefined;
  // Their mail, for a person with a mailbox: what happens to new mail and who reads what is there.
  const hasMailbox = !!leaver?.mail?.hasMailbox;
  const [mailMode, setMailMode] = useState<LeaverMode>(LEAVER_DEFAULT);
  const [mailTo, setMailTo] = useState('');
  const mailReceiver = mailTo || leaver?.defaultReceiverId || '';
  const mailReceiverRow = leaver?.receivers.find((r) => r.id === mailReceiver);
  const mailReceiverName = mailReceiverRow?.name ?? '';
  // Mail is forwarded only to somebody with a mailbox; for anybody else the dialog shows, and sends, keep.
  const canForward = mailReceiverRow?.hasMailbox !== false;
  const shownMode: LeaverMode = mailMode === 'forward' && !canForward ? 'keep' : mailMode;
  const overQuota = chosenReceiver && leaver ? overQuotaWarning(chosenReceiver, leaver.bytes) : null;

  // Throws on failure, so the confirmation stays open and says why.
  const deactivate = async (userId: string) => {
    await orgApi.deactivateUser(
      userId,
      handsFilesOver ? filesReceiver : undefined,
      hasMailbox ? leaverParams(shownMode, mailReceiver) : undefined
    );
    refresh();
    toast.success('Member deactivated.');
  };

  if (isLoading) return <p className="text-sm text-muted-foreground">Loading members…</p>;

  return (
    <>
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0">
          <CardTitle>Members</CardTitle>
          {canMembers && (
            <div className="flex gap-2">
              <Button size="sm" variant="outline" onClick={() => setImporting(true)}>
                <Upload className="mr-2 h-4 w-4" />
                Import CSV
              </Button>
              <Button size="sm" onClick={() => setAdding(true)}>
                <UserPlus className="mr-2 h-4 w-4" />
                Add member
              </Button>
            </div>
          )}
        </CardHeader>
        <CardContent className="space-y-2">
          {users.length > 0 && (
            <div className="flex flex-col gap-2 pb-2 sm:flex-row sm:items-center">
              <div className="relative min-w-0 flex-1">
                <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
                <Input
                  ref={searchRef}
                  type="search"
                  value={filter.query}
                  onChange={(e) => setFilter((f) => ({ ...f, query: e.target.value }))}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') setFilter((f) => ({ ...f, query: '' }));
                  }}
                  placeholder="Search by name, email, company role or team"
                  aria-label="Search members"
                  aria-keyshortcuts="/"
                  className="pl-9"
                />
              </div>
              <div className="flex gap-2">
                {teamNames.length > 0 && (
                  <Select value={filter.team || ANY} onValueChange={(v) => setFilter((f) => ({ ...f, team: v === ANY ? '' : v }))}>
                    <SelectTrigger className="w-full sm:w-44" aria-label="Team">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={ANY}>All teams</SelectItem>
                      {teamNames.map((t) => (
                        <SelectItem key={t} value={t}>{t}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
                <Select value={filter.role || ANY} onValueChange={(v) => setFilter((f) => ({ ...f, role: v === ANY ? '' : v }))}>
                  <SelectTrigger className="w-full sm:w-36" aria-label="Role">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={ANY}>All roles</SelectItem>
                    {roleNames.map((r) => (
                      <SelectItem key={r} value={r}>{r}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
          )}
          {users.length > 0 && (
            <p className="text-xs text-muted-foreground" aria-live="polite">
              {filtering(filter)
                ? `${shown.length} of ${users.length} ${users.length === 1 ? 'member' : 'members'}`
                : `${users.length} ${users.length === 1 ? 'member' : 'members'}`}
            </p>
          )}
          {users.length === 0 && <p className="text-sm text-muted-foreground">No members yet.</p>}
          {users.length > 0 && shown.length === 0 && (
            <div className="flex flex-col items-start gap-2 py-6 text-sm text-muted-foreground">
              <p>{filter.query.trim() ? `No one matches “${filter.query.trim()}”.` : 'No one matches these filters.'}</p>
              <Button variant="outline" size="sm" onClick={() => setFilter({ query: '', team: '', role: '' })}>
                Clear the search
              </Button>
            </div>
          )}
          <div role="list" aria-label="Members" className="space-y-2">
          {shown.map((u: any) => (
            <div key={u.id} role="listitem" className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-border p-3">
              <div className="relative shrink-0">
                <UserAvatar name={u.name} src={u.avatarUrl} className="h-9 w-9" />
                <PresenceDot status={statusOf(u.id)} className="absolute -bottom-0.5 -right-0.5" />
              </div>
              <div className="min-w-0 flex-1 basis-[calc(100%-3rem)] sm:basis-[14rem]">
                <p className="truncate font-medium">{u.name}</p>
                {u.jobTitle && <p className="truncate text-sm" data-testid="member-job-title">{u.jobTitle}</p>}
                {(u.teams ?? []).length > 0 && (
                  <p className="truncate text-xs text-muted-foreground" data-testid="member-teams">{u.teams.join(', ')}</p>
                )}
                {u.workAddress ? (
                  <>
                    <p className="text-sm">
                      <span className="text-muted-foreground">Signs in with </span>
                      <EmailAddress value={u.workAddress} className="font-medium" testId="member-work-address" />
                    </p>
                    <p className="text-sm text-muted-foreground">
                      Recovery email <EmailAddress value={u.email} />
                    </p>
                  </>
                ) : (
                  <p className="text-sm text-muted-foreground">
                    <EmailAddress value={u.email} />
                  </p>
                )}
                {u.recoveryOnMail && (
                  <p className="text-xs text-amber-700 dark:text-amber-300" data-testid="member-recovery-on-mail">
                    Their email is on TeamUp Mail, so password reset links would not reach them outside it.
                  </p>
                )}
              </div>
              <div className="flex flex-wrap gap-1">
                {(u.roles ?? []).map((roleName: string) => {
                  const role = roles.find((r: any) => r.name === roleName);
                  return (
                    <Badge key={roleName} variant="secondary" className="gap-1">
                      {roleName}
                      {canRoles && role && withinReach(role, held) && (
                        <button
                          onClick={() => removeRole(u.id, role.id)}
                          aria-label={`Remove ${roleName} from ${u.name}`}
                          title={`Remove ${roleName}`}
                          // A whole hit area rather than the width of an ×,
                          // which was seven pixels and easy to miss on a phone.
                          className="-my-1 -mr-1.5 ml-0.5 inline-flex h-5 w-5 items-center justify-center rounded-full opacity-60 hover:bg-background/60 hover:opacity-100 [@media(pointer:coarse)]:h-7 [@media(pointer:coarse)]:w-7"
                        >
                          <X className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                    </Badge>
                  );
                })}
                {(u.roles ?? []).length === 0 && (
                  <span className="text-xs text-muted-foreground">no roles</span>
                )}
              </div>
              {(canMembers || canRoles || canLeave) && (
                <div className="flex flex-wrap gap-2">
                  {(canMembers || canLeave) && (
                    <Button
                      variant="outline"
                      size="sm"
                      aria-label={`Edit ${u.name}`}
                      onClick={() => {
                        setTitleDraft(u.jobTitle ?? '');
                        setJoinedDraft(null);
                        setJoinedWas(null);
                        setTitleFor(u);
                        leaveApi
                          .joining(u.id)
                          .then((j) => {
                            setJoinedWas(j);
                            setJoinedDraft(j.joinedOn ?? '');
                          })
                          .catch(() => setJoinedDraft(''));
                      }}
                    >
                      Edit
                    </Button>
                  )}
                  {canRoles && (
                    <Button variant="outline" size="sm" onClick={() => setAssignFor(u)}>
                      Assign role
                    </Button>
                  )}
                  {canMembers && u.id !== currentUserId && (isOwner || !(u.roles ?? []).includes('owner')) && (
                    <Button variant="outline" size="sm" onClick={() => setResetFor(u)}>
                      Reset password
                    </Button>
                  )}
                  {canMembers && u.id !== currentUserId && (u.workAddress || u.recoveryOnMail) &&
                    (isOwner || !(u.roles ?? []).includes('owner')) && (
                      <Button variant="outline" size="sm" onClick={() => setRecoveryFor(u)}>
                        Recovery email
                      </Button>
                    )}
                  {canMembers && u.id !== currentUserId && (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="text-muted-foreground hover:text-destructive"
                      onClick={() => setDeactivating(u)}
                      aria-label={`Deactivate ${u.name}`}
                      title="Deactivate"
                    >
                      <Trash className="h-4 w-4" />
                    </Button>
                  )}
                </div>
              )}
            </div>
          ))}
          </div>
        </CardContent>
      </Card>

      <MemberRecoveryDialog member={recoveryFor} onOpenChange={(o) => !o && setRecoveryFor(null)} />

      <FormDialog
        open={!!deactivating}
        onOpenChange={(open) => {
          if (!open) {
            setDeactivating(null);
            setFilesTo('');
            setMailTo('');
            setMailMode(LEAVER_DEFAULT);
          }
        }}
        title={`Deactivate ${deactivating?.name ?? 'this member'}?`}
        description="They are signed out everywhere and can no longer sign in. Their messages and tasks stay."
        submitLabel="Deactivate"
        destructive
        disabledReason={leaverQuery.isLoading ? 'Finding out what is in their Drive and mail' : undefined}
        onSubmit={() => deactivate(deactivating.id)}
      >
        {hasMailbox && leaver && (
          <fieldset className="space-y-2 border-0 p-0">
            <legend className="mb-1 text-sm font-medium" id="leaver-mail-legend">
              Their mail
            </legend>
            <div role="radiogroup" aria-labelledby="leaver-mail-legend">
              {leaverChoices(mailReceiverName).map((c) => {
                const off = c.mode === 'forward' && !canForward;
                return (
                  <label
                    key={c.mode}
                    className={cn('flex items-start gap-2.5 py-2.5 text-sm leading-5', off ? 'cursor-not-allowed text-muted-foreground' : 'cursor-pointer')}
                  >
                    <input
                      type="radio"
                      name="leaver-mail"
                      value={c.mode}
                      checked={shownMode === c.mode}
                      disabled={off}
                      onChange={() => setMailMode(c.mode)}
                      className="mt-0.5"
                    />
                    <span className="min-w-0 break-anywhere">{c.label}</span>
                  </label>
                );
              })}
            </div>
            {!canForward && (
              <p className="text-xs text-muted-foreground">
                {mailReceiverName} has no mailbox, so their mail cannot be forwarded there. It is kept, read-only for {mailReceiverName}.
              </p>
            )}
            {mailMode !== 'close' && (
              <div className="space-y-1.5 pt-1">
                <Label htmlFor="leaver-mail-to">Their mail goes to</Label>
                <select
                  id="leaver-mail-to"
                  value={mailReceiver}
                  onChange={(e) => setMailTo(e.target.value)}
                  className="h-10 w-full min-w-0 cursor-pointer truncate rounded-md border border-input bg-background px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  {leaver.receivers.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </select>
              </div>
            )}
            <p className="text-xs text-muted-foreground">
              {mailMode === 'close'
                ? 'New mail is refused with "This address is no longer in use." The address stays reserved and what is in the mailbox is kept.'
                : 'The address stays reserved, and the mailbox keeps counting in the organization, not against the receiver.'}
            </p>
          </fieldset>
        )}
        {handsFilesOver && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
              <Label htmlFor="leaver-files-to">Give their Drive files to</Label>
              <span data-testid="handover-summary" className="text-xs text-muted-foreground">
                {filesAndSize(leaver.fileCount, leaver.bytes)}
              </span>
            </div>
            <select
              id="leaver-files-to"
              value={filesReceiver}
              onChange={(e) => setFilesTo(e.target.value)}
              className="h-10 w-full min-w-0 cursor-pointer truncate rounded-md border border-input bg-background px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {leaver.receivers.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">
              Their My files goes into a folder named {deactivating?.name} in this person&apos;s My files, and files they keep in
              team or shared folders stay there and become this person&apos;s.
            </p>
            {overQuota && (
              <p
                data-testid="handover-over-quota"
                role="status"
                className="break-anywhere rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-950 dark:text-amber-50"
              >
                {overQuota}
              </p>
            )}
          </div>
        )}
      </FormDialog>

      <AddMemberDialog
        open={adding}
        roles={roles.filter((r: any) => withinReach(r, held))}
        onOpenChange={setAdding}
        onAdded={(credentials) => {
          refresh();
          setNewCredentials(credentials);
        }}
      />

      <FormDialog
        open={!!titleFor}
        onOpenChange={(o) => !o && setTitleFor(null)}
        title={`Edit ${titleFor?.name ?? ''}`}
        description={
          canMembers
            ? 'Their company role is seen by everyone beside their name. Their joining date is seen only by whoever sees their leave.'
            : 'Their joining date is seen only by whoever sees their leave.'
        }
        submitLabel="Save"
        disabledReason={
          joinedDraft === null ? 'Loading.' : (joiningProblemText(joinedDraft) ?? undefined)
        }
        onSubmit={async () => {
          if (canMembers && titleDraft !== (titleFor.jobTitle ?? '')) {
            await orgApi.updateUser(titleFor.id, { jobTitle: titleDraft });
          }
          if (joinedDraft !== null && (joinedDraft || null) !== (joinedWas?.joinedOn ?? null)) {
            await leaveApi.setJoining(titleFor.id, joinedDraft || null);
            void queryClient.invalidateQueries({ queryKey: ['leave'] });
          }
          refresh();
          toast.success('Saved.');
        }}
      >
        {canMembers && (
          <div className="space-y-2">
            <Label htmlFor="memberJobTitle">Company role</Label>
            <Input
              id="memberJobTitle"
              value={titleDraft}
              maxLength={80}
              placeholder="For example, AI/ML Engineer"
              onChange={(e) => setTitleDraft(e.target.value)}
            />
          </div>
        )}
        {joinedDraft !== null && (
          <JoiningField
            id="memberJoinedOn"
            value={joinedDraft}
            onChange={setJoinedDraft}
            today={localToday()}
            accountOn={joinedWas?.accountOn}
          />
        )}
      </FormDialog>

      <FormDialog
        open={!!resetFor}
        onOpenChange={(o) => !o && setResetFor(null)}
        title="Reset password"
        description={`${resetFor?.name} will be signed out everywhere and their current password will stop working. You get a temporary password to pass on.`}
        submitLabel="Reset password"
        onSubmit={async () => {
          const res = await orgApi.resetPassword(resetFor.id);
          setNewCredentials({
            name: resetFor.name,
            email: resetFor.email,
            password: res.data.temporaryPassword,
            emailed: false,
            reset: true,
            workAddress: resetFor.workAddress ?? undefined,
          });
        }}
      >
        {null}
      </FormDialog>

      <TemporaryPasswordDialog
        credentials={newCredentials}
        onClose={() => setNewCredentials(null)}
      />

      <BulkImportDialog
        open={importing}
        onOpenChange={setImporting}
        onImported={(outcomes, mailProblem) => {
          refresh();
          setImportResult({ outcomes, mailProblem });
        }}
      />

      <ImportResultDialog
        outcomes={importResult?.outcomes ?? null}
        mailProblem={importResult?.mailProblem}
        onClose={() => setImportResult(null)}
      />

      <AssignRoleDialog
        member={assignFor}
        roles={roles.filter((r: any) => withinReach(r, held) && !(assignFor?.roles ?? []).includes(r.name))}
        onOpenChange={(open) => !open && setAssignFor(null)}
        onAssigned={refresh}
      />
    </>
  );
}

/**
 * Adding somebody is the one thing the Organization screen could not do, which
 * left every installation a single-user demo. With a mail server set up under
 * Email they are sent their details; without one the administrator passes the
 * password on themselves.
 */
function AddMemberDialog({
  open,
  roles,
  onOpenChange,
  onAdded,
}: {
  open: boolean;
  roles: any[];
  onOpenChange: (open: boolean) => void;
  onAdded: (credentials: {
    name: string;
    email: string;
    password: string;
    emailed: boolean;
    mailProblem?: string;
    workAddress?: string;
  }) => void;
}) {
  const { data: mailData } = useQuery({ queryKey: ['mail-settings'], queryFn: () => orgApi.getMail(), enabled: open });
  const mailReady = mailData?.data.configured;
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [role, setRole] = useState('');
  // With mailboxes on, the person gets a work address, proposed from their
  // name until the administrator edits it (mail stage 9).
  const mailOn = useMailOn();
  const proposalQuery = useNewMemberAddress(name, open && mailOn);
  const proposal = proposalQuery.data;
  const work = proposal?.on && proposal.domain ? proposal : null;
  const [workLocal, setWorkLocal] = useState('');
  const [workEdited, setWorkEdited] = useState(false);
  // The address shown is the one for the name as typed, not one for a name
  // half typed a moment ago.
  const proposalPending = !!work && !workEdited && (proposalQuery.settled !== name.trim() || proposalQuery.isFetching);
  useEffect(() => {
    if (work && !workEdited) setWorkLocal(work.localPart ?? '');
  }, [work, workEdited]);

  const reset = () => {
    setName('');
    setEmail('');
    setRole('');
    setWorkLocal('');
    setWorkEdited(false);
  };

  return (
    <FormDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) reset();
        onOpenChange(o);
      }}
      title="Add member"
      description={
        mailReady
          ? 'Creates an account they can sign in with straight away, and emails them their sign-in details.'
          : 'Creates an account they can sign in with straight away. No mail server is set up, so you will pass the password on yourself.'
      }
      submitLabel="Add member"
      disabledReason={
        !name.trim() || !email.trim()
          ? 'Enter a name and an email address.'
          : work && !workLocal.trim()
            ? 'Enter a work address.'
            : proposalPending
              ? 'Working out their work address.'
              : undefined
      }
      onSubmit={async () => {
        const res = await orgApi.addMember({
          name: name.trim(),
          email: email.trim(),
          role: role || undefined,
          workLocalPart: work ? workLocal.trim() : undefined,
        });
        const created = {
          name: name.trim(),
          email: email.trim(),
          password: res.data.temporaryPassword,
          emailed: !!res.data.emailed,
          mailProblem: res.data.mailProblem,
          workAddress: res.data.workAddress ?? undefined,
        };
        reset();
        onAdded(created);
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="memberName">Name</Label>
        <Input
          id="memberName"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Ada Lovelace"
        />
      </div>
      <FormField
        name="email"
        label={work ? 'Personal email' : 'Email'}
        hint={work ? 'Where their welcome and password reset links go. Not an address on TeamUp Mail.' : undefined}
      >
        <Input
          id="memberEmail"
          type="email"
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder={work ? 'ada@gmail.com' : 'ada@example.com'}
        />
      </FormField>
      {work?.domain && (
        <WorkAddressField
          domain={work.domain.name}
          named={!!name.trim()}
          value={workLocal}
          onChange={(v) => {
            setWorkEdited(true);
            setWorkLocal(v);
          }}
        />
      )}
      <div className="space-y-2">
        <Label htmlFor="memberRole">Role</Label>
        <Select value={role} onValueChange={setRole}>
          <SelectTrigger id="memberRole"><SelectValue placeholder="member" /></SelectTrigger>
          <SelectContent>
            {roles.map((r: any) => (
              <SelectItem key={r.id} value={r.name}>
                <RoleOption role={r} />
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </FormDialog>
  );
}

/**
 * What the member-added or password-reset dialog says: whose account it is,
 * where any email went, and which address they sign in with (mail stage 9),
 * said once.
 */
function credentialsSentence(
  c: { name: string; email: string; emailed: boolean; reset?: boolean; workAddress?: string } | null
): string {
  if (!c) return '';
  if (c.reset) {
    return c.workAddress
      ? `Give ${c.name} this temporary password. They sign in with ${c.workAddress} and choose their own password then.`
      : `Give ${c.name} this temporary password. They will be asked to choose their own password the next time they sign in.`;
  }
  if (c.workAddress) {
    return c.emailed
      ? `${c.name} was emailed, at ${c.email}, a link to choose their password. They sign in with ${c.workAddress}.`
      : `Give ${c.name} their work address and this temporary password. They sign in with ${c.workAddress}.`;
  }
  return c.emailed
    ? `${c.name} was emailed, at ${c.email}, how to sign in. They will be asked to choose their own password the first time.`
    : `Give ${c.name} this temporary password. They sign in with ${c.email} and will be asked to choose their own password the first time.`;
}

/**
 * An administrator asks for somebody's outside recovery email (mail stage 9):
 * a link goes to it, they confirm it, and their current email is told.
 */
function MemberRecoveryDialog({ member, onOpenChange }: { member: any | null; onOpenChange: (open: boolean) => void }) {
  const toast = useToast();
  const [email, setEmail] = useState('');
  return (
    <FormDialog
      open={!!member}
      onOpenChange={(o) => {
        if (!o) setEmail('');
        onOpenChange(o);
      }}
      title="Recovery email"
      description={
        member
          ? `Password reset links for ${member.name} go to ${member.email}. Enter a personal email outside TeamUp Mail: we send a link there, and it changes once they open it. ${member.email} is told.`
          : undefined
      }
      submitLabel="Send link"
      disabledReason={!email.trim() ? 'Enter their personal email.' : undefined}
      onSubmit={async () => {
        const res = await authApi.setMemberRecoveryEmail(member.id, email.trim());
        toast.success(res.data.message);
        setEmail('');
      }}
    >
      <FormField name="email" label="New recovery email">
        <Input id="memberRecoveryEmail" type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
      </FormField>
    </FormDialog>
  );
}

/**
 * The password is stored hashed and cannot be recovered, so this is the only
 * time anybody will ever see it. Says so plainly rather than letting an
 * administrator close the dialog and find out later.
 */
function TemporaryPasswordDialog({
  credentials: given,
  onClose,
}: {
  credentials: {
    name: string;
    email: string;
    password: string;
    emailed: boolean;
    mailProblem?: string;
    reset?: boolean;
    workAddress?: string;
  } | null;
  onClose: () => void;
}) {
  const toast = useToast();
  // While the dialog fades out it still shows what it showed, rather than
  // "Pass these on to undefined" over an empty password.
  const [last, setLast] = useState(given);
  if (given && given !== last) setLast(given);
  const credentials = given ?? last;

  // A file the administrator can pass on directly. Built in the browser
  // because this password exists nowhere else — it is hashed on the server and
  // cannot be fetched again.
  const downloadCredentials = () => {
    if (!credentials) return;
    const signIn = `${window.location.origin}/login`;
    const rows = [
      ['Name', credentials.workAddress ? 'Work address' : 'Email', 'Temporary password', 'Sign in at'],
      // The address they sign in with: their work address while they have a mailbox.
      [credentials.name, credentials.workAddress ?? credentials.email, credentials.password, signIn],
    ];
    const csv = rows
      .map((row) => row.map((cell) => `"${String(cell).replace(/"/g, '""')}"`).join(','))
      .join('\r\n');

    const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = `teamup-${credentials.email.replace(/[^a-z0-9]+/gi, '-')}.csv`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <Dialog open={!!given} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{credentials?.reset ? 'Password reset' : 'Member added'}</DialogTitle>
          <DialogDescription>{credentialsSentence(credentials)}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {credentials?.workAddress && (
            <div className="space-y-2">
              <Label htmlFor="credentialsWorkAddress">Work address</Label>
              <div className="flex gap-2">
                <Input id="credentialsWorkAddress" readOnly value={credentials.workAddress} className="font-mono" />
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  aria-label="Copy work address"
                  onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(credentials?.workAddress ?? '');
                      toast.success('Work address copied.');
                    } catch {
                      toast.error('Could not copy. Select it and copy it by hand.');
                    }
                  }}
                >
                  <Copy className="h-4 w-4" />
                </Button>
              </div>
            </div>
          )}
          <div className="space-y-2">
            <Label htmlFor="temporaryPassword">Temporary password</Label>
            <div className="flex gap-2">
              <Input id="temporaryPassword" readOnly value={credentials?.password ?? ''} className="font-mono" />
              <Button
                type="button"
                variant="outline"
                size="icon"
                aria-label="Copy password"
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(credentials?.password ?? '');
                    toast.success('Password copied.');
                  } catch {
                    toast.error('Could not copy. Select it and copy it by hand.');
                  }
                }}
              >
                <Copy className="h-4 w-4" />
              </Button>
            </div>
            {credentials?.workAddress && credentials.emailed && !credentials.reset && (
              <p className="text-sm text-muted-foreground">
                Only if the link does not reach them: with it they sign in once and choose their own password.
              </p>
            )}
            <p className="text-sm text-destructive">This will not be shown again. Copy it or download it before closing.</p>
            {!credentials?.emailed && !credentials?.reset && (
              <p role="status" className="text-sm text-muted-foreground">
                {mailProblemText(credentials?.mailProblem)}
              </p>
            )}
          </div>
        </div>
        <DialogFooter className="gap-2 sm:justify-between">
          <Button variant="outline" onClick={downloadCredentials}>
            <Download className="mr-2 h-4 w-4" />
            Download as CSV
          </Button>
          <Button onClick={onClose}>Done</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type ImportOutcome = {
  row: number;
  name: string;
  email: string;
  status: 'created' | 'reissued' | 'not_attempted' | 'duplicate' | 'invalid' | 'failed';
  message?: string;
  temporaryPassword?: string;
  emailed?: boolean;
};

/**
 * Onboarding a 50-person company meant opening the add-member dialog 49 times
 * and copying 49 passwords out of it one at a time. This does the whole
 * spreadsheet in one go and hands back every password at the end.
 */
function BulkImportDialog({
  open,
  onOpenChange,
  onImported,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onImported: (outcomes: ImportOutcome[], mailProblem?: string) => void;
}) {
  const [csv, setCsv] = useState('');
  const [fileName, setFileName] = useState('');

  const reset = () => {
    setCsv('');
    setFileName('');
    drop.clearMessage();
  };
  // Read here rather than posting the file itself: the browser already has it,
  // and it lets the administrator see and correct the rows before anything is created.
  const readFile = async (file: File) => {
    setFileName(file.name);
    setCsv(await file.text());
  };
  // A spreadsheet saved as CSV, dragged onto the dialog, is read as if it were chosen.
  const drop = useFileDrop({
    enabled: open,
    accept: '.csv,text/csv',
    multiple: false,
    what: 'a CSV file, a spreadsheet saved as .csv',
    onFiles: ([file]) => void readFile(file),
  });

  return (
    <FormDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) reset();
        onOpenChange(o);
      }}
      title="Import members"
      description="One row per person. Everybody gets an account and a temporary password straight away."
      submitLabel="Import"
      disabledReason={!csv.trim() ? 'Choose a file, or paste the rows in.' : undefined}
      onSubmit={async () => {
        const res = await orgApi.importMembers(csv);
        const outcomes = res.data.outcomes ?? [];
        reset();
        onImported(outcomes, res.data.mailProblem);
      }}
    >
      <div className="relative space-y-4" data-testid="import-drop-zone" {...drop.zoneProps}>
        <DropOverlay show={drop.dragging} label="Drop the CSV file to read its rows" className="-inset-2" testId="import-drop" />
        <div className="space-y-2">
          <Label htmlFor="importFile">CSV file</Label>
          <Input
            id="importFile"
            type="file"
            accept=".csv,text/csv"
            onChange={(e) => {
              const file = e.target.files?.[0];
              drop.clearMessage();
              if (file) void readFile(file);
            }}
          />
          {fileName && <p className="text-xs text-muted-foreground">Loaded {fileName}.</p>}
          <DropNotice message={drop.message} testId="import-drop-message" />
          {!fileName && !drop.message && <p className="text-xs text-muted-foreground">Or drop the file here.</p>}
        </div>
        <div className="space-y-2">
          <Label htmlFor="importCsv">Rows</Label>
          <Textarea
            id="importCsv"
            rows={8}
            className="font-mono text-xs"
            value={csv}
            onChange={(e) => setCsv(e.target.value)}
            placeholder={'name,email,role,team\nAda Lovelace,ada@example.com,member,Platform'}
          />
          <p className="text-xs text-muted-foreground">
            The first row names the columns. <span className="font-mono">name</span> and{' '}
            <span className="font-mono">email</span> are required;{' '}
            <span className="font-mono">role</span> and <span className="font-mono">team</span> are
            optional. A row that fails is reported on its own, and the rest still go through.
          </p>
        </div>
      </div>
    </FormDialog>
  );
}

/**
 * What happened to each row, and the passwords. Same reasoning as the
 * single-member dialog: the passwords are hashed on the server and exist
 * nowhere else, so this is the only chance to keep them.
 */
export function ImportResultDialog({
  outcomes,
  mailProblem,
  onClose,
}: {
  outcomes: ImportOutcome[] | null;
  mailProblem?: string;
  onClose: () => void;
}) {
  const all = outcomes ?? [];
  // A re-imported account that nobody had used gets a new password, so it is
  // handed over like a new one: the old password no longer works.
  const withPassword = all.filter((o) => (o.status === 'created' || o.status === 'reissued') && o.temporaryPassword);
  const created = all.filter((o) => o.status === 'created');
  const reissued = all.filter((o) => o.status === 'reissued');
  const notAttempted = all.filter((o) => o.status === 'not_attempted');
  const emailed = withPassword.filter((o) => o.emailed).length;
  const failed = all.filter((o) => !['created', 'reissued', 'not_attempted'].includes(o.status));

  const downloadCredentials = () => {
    const signIn = `${window.location.origin}/login`;
    const rows = [
      ['Name', 'Email', 'Temporary password', 'Sign in at'],
      ...withPassword.map((o) => [o.name, o.email, o.temporaryPassword ?? '', signIn]),
    ];
    const csv = rows
      .map((row) => row.map((cell) => `"${String(cell).replace(/"/g, '""')}"`).join(','))
      .join('\r\n');

    const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = `teamup-new-members-${new Date().toISOString().slice(0, 10)}.csv`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  const headline = [
    `${created.length} added`,
    reissued.length > 0 ? `${reissued.length} with a new password` : '',
    notAttempted.length > 0 ? `${notAttempted.length} not attempted` : '',
    failed.length > 0 ? `${failed.length} not added` : '',
  ]
    .filter(Boolean)
    .join(', ');

  return (
    <Dialog open={!!outcomes} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{headline}</DialogTitle>
          <DialogDescription>
            {emailed > 0 && `${emailed} of ${withPassword.length} were emailed their sign-in details. `}
            Download the passwords before closing. They are stored hashed and cannot be shown again.
          </DialogDescription>
          {withPassword.length > emailed && (
            <p role="status" className="text-sm text-muted-foreground">
              {mailProblemText(mailProblem)} Pass the rest on yourself.
            </p>
          )}
          {notAttempted.length > 0 && (
            <p role="status" className="text-sm text-muted-foreground">
              Time ran out before every row was reached. Import the same file again: the people already added are
              recognised, and the rest are added.
            </p>
          )}
        </DialogHeader>

        <ul className="max-h-72 space-y-1 overflow-y-auto text-sm">
          {all.map((o) => (
            <li key={`${o.row}-${o.email}`} className="flex items-start gap-2 rounded-md border border-border p-2">
              <span className="w-8 shrink-0 text-xs text-muted-foreground">{o.row}</span>
              <div className="min-w-0 flex-1">
                <p className="break-all">{o.email || o.name || '(blank row)'}</p>
                {o.temporaryPassword ? (
                  <p className="break-all font-mono text-xs text-muted-foreground">{o.temporaryPassword}</p>
                ) : null}
                {o.message || !o.temporaryPassword ? (
                  <p
                    className={`break-words text-xs ${
                      o.status === 'reissued' || o.status === 'not_attempted' || o.status === 'created'
                        ? 'text-muted-foreground'
                        : 'text-destructive'
                    }`}
                  >
                    {o.message || o.status}
                  </p>
                ) : null}
              </div>
              {o.emailed && <Badge variant="outline">emailed</Badge>}
              <Badge
                variant={
                  o.status === 'created' || o.status === 'reissued' || o.status === 'not_attempted'
                    ? 'secondary'
                    : 'destructive'
                }
              >
                {o.status.replace('_', ' ')}
              </Badge>
            </li>
          ))}
        </ul>

        <DialogFooter className="gap-2 sm:justify-between">
          <Button variant="outline" onClick={downloadCredentials} disabled={withPassword.length === 0}>
            <Download className="mr-2 h-4 w-4" />
            Download passwords
          </Button>
          <Button onClick={onClose}>Done</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function AssignRoleDialog({
  member,
  roles,
  onOpenChange,
  onAssigned,
}: {
  member: any | null;
  roles: any[];
  onOpenChange: (open: boolean) => void;
  onAssigned: () => void;
}) {
  const [roleId, setRoleId] = useState('');
  const toast = useToast();

  return (
    <FormDialog
      open={!!member}
      onOpenChange={(o) => {
        if (!o) setRoleId('');
        onOpenChange(o);
      }}
      title={member ? `Assign a role to ${member.name}` : 'Assign a role'}
      description="A role adds to what somebody may do, straight away; they may need to reload the page to see it. Only roles within your own permissions are offered."
      submitLabel="Assign role"
      disabledReason={!roleId ? 'Pick a role' : undefined}
      onSubmit={async () => {
        await orgApi.assignRole(member.id, roleId);
        onAssigned();
        toast.success('Role assigned.');
        setRoleId('');
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="roleSelect">Role</Label>
        <Select value={roleId} onValueChange={setRoleId}>
          <SelectTrigger id="roleSelect"><SelectValue placeholder="Choose a role" /></SelectTrigger>
          <SelectContent>
            {roles.map((r: any) => (
              <SelectItem key={r.id} value={r.id}>
                <RoleOption role={r} />
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </FormDialog>
  );
}


/**
 * Radix will not accept an empty string as a Select value, and "no parent" is
 * a real choice rather than the absence of one, so it needs a stand-in.
 */
const TOP_LEVEL = '__top__';

/**
 * Teams come back as a flat array carrying parentId. Rendering that array
 * straight showed every team at the same level, so the org chart the database
 * has always stored — and walks recursively to work out who manages whom —
 * was invisible: the tree always looked one deep.
 *
 * Returns the teams in depth-first order with the depth to indent by.
 */
function asTree(teams: any[]): Array<{ team: any; depth: number }> {
  const byId = new Map<string, any>(teams.map((t) => [String(t.id), t]));
  const children = new Map<string, any[]>();
  for (const t of teams) {
    // A parent that is not in this list — deleted, or belonging to somebody
    // else — is treated as no parent, so no team can drop off the screen.
    const key = t.parentId && byId.has(String(t.parentId)) ? String(t.parentId) : '';
    children.set(key, [...(children.get(key) ?? []), t]);
  }

  const out: Array<{ team: any; depth: number }> = [];
  const placed = new Set<string>();
  const walk = (parentKey: string, depth: number) => {
    for (const t of children.get(parentKey) ?? []) {
      const id = String(t.id);
      // The server refuses to create a cycle, but the browser must not hang if
      // one ever reaches it anyway.
      if (placed.has(id)) continue;
      placed.add(id);
      out.push({ team: t, depth });
      walk(id, depth + 1);
    }
  };
  walk('', 0);
  for (const t of teams) if (!placed.has(String(t.id))) out.push({ team: t, depth: 0 });
  return out;
}

/**
 * Where a team may legally be filed: anywhere except itself and the teams
 * below it, and — for somebody who is not an administrator — only among the
 * teams they run. Mirrors the checks the server makes, so an impossible move
 * is never offered rather than being offered and then refused.
 *
 * This is convenience, not enforcement. The server decides, against the tree
 * as it stands at the moment of the write; this list is only as fresh as the
 * last time the teams were fetched.
 *
 * @param within  the ids the caller is allowed to file under at all, or
 *                undefined for an administrator, who may use any of them.
 */
function eligibleParents(teams: any[], teamId?: string, within?: Set<string>): any[] {
  const banned = new Set<string>(teamId ? [String(teamId)] : []);
  if (teamId) {
    for (let pass = 0; pass < teams.length; pass++) {
      let grew = false;
      for (const t of teams) {
        const id = String(t.id);
        if (!banned.has(id) && t.parentId && banned.has(String(t.parentId))) {
          banned.add(id);
          grew = true;
        }
      }
      if (!grew) break;
    }
  }
  return teams.filter((t) => !banned.has(String(t.id)) && (!within || within.has(String(t.id))));
}

/** The longest a team's name may be; the server holds the same number. */
const MAX_TEAM_NAME = 100;

function TeamsTab({
  isAdmin,
  managedTeamIds,
}: {
  isAdmin: boolean;
  /** Teams this person runs, which they may add to without being an admin. */
  managedTeamIds: Set<string>;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  // The top level is only an option for an administrator, so a lead starts
  // with nothing chosen rather than with a choice they are not allowed.
  const [newParentId, setNewParentId] = useState(isAdmin ? TOP_LEVEL : '');
  const [addTo, setAddTo] = useState<any | null>(null);
  const [memberIds, setMemberIds] = useState<string[]>([]);
  const [managerFor, setManagerFor] = useState<any | null>(null);
  const [movingTeam, setMovingTeam] = useState<any | null>(null);
  const [moveToId, setMoveToId] = useState(isAdmin ? TOP_LEVEL : '');
  const [viewing, setViewing] = useState<any | null>(null);
  const [deleting, setDeleting] = useState<any | null>(null);
  const [managerId, setManagerId] = useState('');
  const [renaming, setRenaming] = useState<any | null>(null);
  const [renameName, setRenameName] = useState('');
  const [renameDescription, setRenameDescription] = useState('');

  const { data, isLoading } = useQuery({ queryKey: ['teams'], queryFn: () => orgApi.listTeams() });
  const { data: usersData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const teams = useMemo(() => data?.data ?? [], [data]);
  const users = useMemo(() => usersData?.data ?? [], [usersData]);
  const tree = asTree(teams);
  // Who is on the team being added to, so the list offers only who is not.
  const { data: addToMembersData } = useQuery({
    queryKey: ['team-members', addTo?.id],
    queryFn: () => orgApi.listTeamMembers(addTo.id),
    enabled: !!addTo,
  });
  const onTeam = new Set((addToMembersData?.data ?? []).map((m: any) => m.id ?? m.userId));
  const joinable = users.filter((u: any) => !onTeam.has(u.id));

  // An administrator may file a team anywhere; a lead only underneath one they
  // run. Passing undefined rather than the whole set is what says "no limit".
  const canParent = isAdmin ? undefined : managedTeamIds;
  // A lead reshapes their own subtree, so they get the create and move
  // affordances too — but only once they actually run something.
  const canCreate = isAdmin || managedTeamIds.size > 0;
  // Whether there is anywhere this team could go. For a lead the answer is no
  // for the team at the top of their subtree: every parent they may choose
  // sits beneath it, so moving it would be a cycle. That is the server's rule
  // as well, so the button is simply not offered.
  const canMove = (t: any) =>
    isAdmin || (managedTeamIds.has(String(t.id)) && eligibleParents(teams, String(t.id), canParent).length > 0);
  const startRename = (t: any) => {
    setRenaming(t);
    setRenameName(t.name);
    setRenameDescription(t.description ?? '');
  };
  const startMove = (t: any) => {
    setMovingTeam(t);
    // A lead's current parent is often above their reach, and the top level is
    // never theirs to choose, so they start with nothing selected and have to pick.
    const current = t.parentId ? String(t.parentId) : TOP_LEVEL;
    setMoveToId(isAdmin || managedTeamIds.has(current) ? current : '');
  };
  const topLevel = isAdmin ? [{ value: TOP_LEVEL, label: 'Nothing, top level' }] : [];
  const moveParents = useMemo(
    () => eligibleParents(teams, movingTeam?.id, canParent).map((t: any) => ({ id: String(t.id), name: t.name })),
    [teams, movingTeam?.id, canParent]
  );
  const newParents = useMemo(
    () => eligibleParents(teams, undefined, canParent).map((t: any) => ({ id: String(t.id), name: t.name })),
    [teams, canParent]
  );
  const moveOptions = useTeamOptions(moveParents, topLevel);
  const newParentOptions = useTeamOptions(newParents, topLevel);
  const managerPeople = useMemo(() => [...users].sort(byName), [users]);
  const managerOptions = usePersonOptions(managerPeople);
  // Finding a team in a long tree: by its name, or by somebody on it. A search
  // lists the matches flat, best first; each still says what it sits under.
  const [teamQuery, setTeamQuery] = useState('');
  const directory = usePeopleDirectory();
  const teamIndex = useMemo(
    () => indexBy(teams, (t: any) => teamFacts({ name: t.name, members: directory.membersOf(t.name) })),
    [teams, directory]
  );
  const listedTeams = teamQuery.trim() ? search(teamIndex, teamQuery).map((team) => ({ team, depth: 0 })) : tree;
  // An administrator's new team defaults to the top level; a lead has no
  // default, because the top level is not theirs to choose.
  const defaultParentChoice = isAdmin ? TOP_LEVEL : '';

  // What deleting a team does with its Drive folder: asked when the dialog
  // opens, so the folder's receiver can be chosen beside its count and size.
  const handoverQuery = useQuery({
    queryKey: ['team-folder-handover', deleting?.id],
    queryFn: async () => (await orgApi.teamFolderHandover(deleting.id)).data,
    enabled: !!deleting,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const handover = handoverQuery.data;
  // Empty until somebody picks: then the default receiver is chosen.
  const [folderTo, setFolderTo] = useState('');
  const folderReceiver = folderTo || handover?.defaultReceiverId || '';
  const receivers = useMemo(() => managerPeople.filter((u: any) => u.isActive !== false), [managerPeople]);
  const handsOver = !!handover && handover.fileCount > 0;

  // Throws on failure, so the confirmation stays open and says why.
  const remove = async (id: string) => {
    await orgApi.deleteTeam(id, handsOver ? folderReceiver : undefined);
    queryClient.invalidateQueries({ queryKey: ['teams'] });
    toast.success('Team deleted.');
  };

  if (isLoading) return <p className="text-sm text-muted-foreground">Loading teams…</p>;

  return (
    <>
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <CardTitle>Teams</CardTitle>
          {canCreate && (
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <Plus className="mr-1 h-4 w-4" />New team
            </Button>
          )}
        </CardHeader>
        <CardContent className="space-y-2">
          {teams.length === 0 && <p className="text-sm text-muted-foreground">No teams yet.</p>}
          {teams.length > 1 && (
            <div className="pb-2">
              <SearchInput
                value={teamQuery}
                onChange={(e) => setTeamQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') setTeamQuery('');
                }}
                placeholder="Search teams, or who is on them"
                aria-label="Search teams"
              />
            </div>
          )}
          {teamQuery.trim() !== '' && listedTeams.length === 0 && <NoMatch query={teamQuery} noun="No team" />}
          {listedTeams.map(({ team: t, depth }) => (
            <div
              key={t.id}
              // Indented, and hung off a rule, so the shape of the organization
              // is legible at a glance instead of being a flat list.
              // Half as deep on a phone, where every rem of width counts.
              style={{ marginLeft: `calc(${Math.min(depth, 8)} * var(--team-indent))` }}
              className={`[--team-indent:0.75rem] sm:[--team-indent:1.5rem] flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-border p-3 ${
                depth > 0 ? 'border-l-4 border-l-primary/30' : ''
              }`}
            >
              <div className="min-w-[10rem] flex-1 basis-full sm:basis-auto">
                <p className="truncate font-medium">{t.name}</p>
                <p className="truncate text-sm text-muted-foreground">
                  {t.memberCount} {t.memberCount === 1 ? 'member' : 'members'}
                  {t.description ? ` · ${t.description}` : ''}
                </p>
                <p className="truncate text-sm text-muted-foreground">
                  Manager: {users.find((u: any) => u.id === t.managerId)?.name ?? 'nobody yet'}
                  {t.parentId
                    ? ` · under ${teams.find((p: any) => p.id === t.parentId)?.name ?? 'another team'}`
                    : ''}
                </p>
              </div>
              {(isAdmin || managedTeamIds.has(t.id)) && (
                // Two tidy rows on a phone, one run from a tablet up: the
                // single-word actions are icons there, still named for a screen
                // reader and a tooltip, and the two with a noun keep their words.
                <div className="flex flex-wrap gap-2">
                  <div className="flex gap-2 sm:contents">
                    <Button
                      variant="outline"
                      size="sm"
                      className="max-sm:w-9 max-sm:px-0"
                      aria-label="Rename"
                      title="Rename"
                      onClick={() => startRename(t)}
                    >
                      <Pencil className="h-4 w-4 sm:hidden" />
                      <span className="max-sm:hidden">Rename</span>
                    </Button>
                    {isAdmin && (
                      <Button
                        variant="outline"
                        size="sm"
                        className="max-sm:w-9 max-sm:px-0"
                        aria-label="Set manager"
                        title="Set manager"
                        onClick={() => setManagerFor(t)}
                      >
                        <UserCog className="h-4 w-4 sm:hidden" />
                        <span className="max-sm:hidden">Set manager</span>
                      </Button>
                    )}
                    {canMove(t) && (
                      <Button
                        variant="outline"
                        size="sm"
                        className="max-sm:w-9 max-sm:px-0"
                        aria-label="Move"
                        title="Move"
                        onClick={() => startMove(t)}
                      >
                        <CornerDownRight className="h-4 w-4 sm:mr-1" />
                        <span className="max-sm:hidden">Move</span>
                      </Button>
                    )}
                  </div>
                  <div className="flex gap-2 sm:contents">
                    <Button variant="outline" size="sm" onClick={() => setAddTo(t)}>Add member</Button>
                    <Button variant="outline" size="sm" onClick={() => setViewing(t)}>Members</Button>
                    {isAdmin && (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="text-muted-foreground hover:text-destructive"
                        onClick={() => setDeleting(t)}
                        aria-label={`Delete the team ${t.name}`}
                        title="Delete team"
                      >
                        <Trash className="h-4 w-4" />
                      </Button>
                    )}
                  </div>
                </div>
              )}
            </div>
          ))}
        </CardContent>
      </Card>

      <FormDialog
        open={!!movingTeam}
        onOpenChange={(o) => {
          if (!o) {
            setMovingTeam(null);
            setMoveToId(defaultParentChoice);
          }
        }}
        title={movingTeam ? `Where does ${movingTeam.name} sit?` : 'Move team'}
        description="Whoever runs the team above also runs this one, and everything beneath it."
        submitLabel="Move team"
        disabledReason={!moveToId ? 'Choose where it sits.' : undefined}
        onSubmit={async () => {
          await orgApi.updateTeam(movingTeam.id, {
            // An empty string is what tells the server to lift the team to the
            // top level; leaving the field out would mean "don't touch it".
            parentId: moveToId === TOP_LEVEL ? '' : moveToId,
          });
          queryClient.invalidateQueries({ queryKey: ['teams'] });
          queryClient.invalidateQueries({ queryKey: ['managed-teams'] });
          setMovingTeam(null);
          setMoveToId(defaultParentChoice);
          toast.success('Team moved.');
        }}
      >
        <div className="space-y-2">
          <Label htmlFor="teamParent">Sits under</Label>
          {/* Only an administrator can lift a team out of every subtree. */}
          <SearchSelect
            id="teamParent"
            value={moveToId}
            onChange={setMoveToId}
            options={moveOptions}
            placeholder="Choose a team"
            searchPlaceholder="Search teams"
            nobody="No team"
          />
          <p className="text-xs text-muted-foreground">
            A team cannot be moved underneath itself or one of the teams below it.
            {!isAdmin && ' You can only move it to another team you run.'}
          </p>
        </div>
      </FormDialog>

      <FormDialog
        open={!!renaming}
        onOpenChange={(o) => {
          if (!o) setRenaming(null);
        }}
        title={renaming ? `Rename ${renaming.name}` : 'Rename team'}
        submitLabel="Rename"
        disabledReason={limitProblem(renameName, MAX_TEAM_NAME) || (!renameName.trim() ? 'Give the team a name' : undefined)}
        onSubmit={async () => {
          await orgApi.updateTeam(renaming.id, { name: renameName.trim(), description: renameDescription.trim() });
          // The new name shows in the team list, the people pickers and the task filter.
          queryClient.invalidateQueries({ queryKey: ['teams'] });
          queryClient.invalidateQueries({ queryKey: ['managed-teams'] });
          queryClient.invalidateQueries({ queryKey: ['users'] });
          setRenaming(null);
          toast.success('Team renamed.');
        }}
      >
        <FormField name="name" label="Name" error={limitProblem(renameName, MAX_TEAM_NAME)}>
          <Input id="renameTeamName" value={renameName} onChange={(e) => setRenameName(e.target.value)} />
        </FormField>
        <FormField name="description" label="Description (optional)">
          <Input id="renameTeamDescription" value={renameDescription} onChange={(e) => setRenameDescription(e.target.value)} />
        </FormField>
      </FormDialog>

      <FormDialog
        open={!!deleting}
        onOpenChange={(open) => {
          if (!open) {
            setDeleting(null);
            setFolderTo('');
          }
        }}
        title={`Delete ${deleting?.name ?? 'this team'}?`}
        description="Its people stay in the organization, and any teams under it move up a level."
        submitLabel="Delete team"
        destructive
        disabledReason={handoverQuery.isLoading ? "Finding out what is in the team's folder" : undefined}
        onSubmit={() => remove(deleting.id)}
      >
        {handsOver && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
              <Label htmlFor="team-folder-to">Give the team's folder to</Label>
              <span data-testid="team-folder-summary" className="text-xs text-muted-foreground">
                {filesAndSize(handover.fileCount, handover.bytes)}
              </span>
            </div>
            <select
              id="team-folder-to"
              value={folderReceiver}
              onChange={(e) => setFolderTo(e.target.value)}
              className="h-10 w-full min-w-0 cursor-pointer truncate rounded-md border border-input bg-background px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {receivers.map((u: any) => (
                <option key={u.id} value={u.id}>
                  {u.name}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">
              It goes into their My files as {deleting?.name} (team folder). Its files keep their owners.
            </p>
          </div>
        )}
      </FormDialog>
      <TeamMembersDialog
        team={viewing}
        canRemove={isAdmin || (viewing ? managedTeamIds.has(viewing.id) : false)}
        onClose={() => setViewing(null)}
      />

      <FormDialog
        open={!!managerFor}
        onOpenChange={(o) => {
          if (!o) {
            setManagerFor(null);
            setManagerId('');
          }
        }}
        title={`Manager of ${managerFor?.name ?? 'team'}`}
        description="The manager can assign work to anybody on this team, or on a team beneath it."
        submitLabel="Save manager"
        disabledReason={!managerId ? 'Choose somebody.' : undefined}
        onSubmit={async () => {
          await orgApi.updateTeam(managerFor.id, { managerId });
          queryClient.invalidateQueries({ queryKey: ['teams'] });
          setManagerFor(null);
          setManagerId('');
          toast.success('Manager set.');
        }}
      >
        <div className="space-y-2">
          <Label htmlFor="teamManager">Manager</Label>
          <SearchSelect
            id="teamManager"
            value={managerId}
            onChange={setManagerId}
            options={managerOptions}
            placeholder="Choose somebody"
            searchPlaceholder="Search people"
          />
        </div>
      </FormDialog>

      <FormDialog
        open={createOpen}
        onOpenChange={(o) => {
          if (!o) {
            setName('');
            setDescription('');
            setNewParentId(defaultParentChoice);
          }
          setCreateOpen(o);
        }}
        title="New team"
        description="Teams nest: put one under another and whoever runs the parent runs it too."
        submitLabel="Create team"
        disabledReason={
          limitProblem(name, MAX_TEAM_NAME) ||
          (!name.trim()
            ? 'Give the team a name'
            : // A lead's team has to sit under one of theirs; the top level is
              // not one of the options they are offered.
              !newParentId
              ? 'Choose which team it sits under'
              : undefined)
        }
        onSubmit={async () => {
          await orgApi.createTeam({
            name: name.trim(),
            description: description.trim() || undefined,
            parentId: newParentId === TOP_LEVEL ? undefined : newParentId,
          });
          queryClient.invalidateQueries({ queryKey: ['teams'] });
          queryClient.invalidateQueries({ queryKey: ['managed-teams'] });
          setName('');
          setDescription('');
          setNewParentId(defaultParentChoice);
        }}
      >
        <FormField name="name" label="Name" error={limitProblem(name, MAX_TEAM_NAME)}>
          <Input id="teamName" value={name} onChange={(e) => setName(e.target.value)} placeholder="Platform" />
        </FormField>
        <FormField name="description" label="Description (optional)">
          <Input id="teamDescription" value={description} onChange={(e) => setDescription(e.target.value)} />
        </FormField>
        <div className="space-y-2">
          <Label htmlFor="newTeamParent">{isAdmin ? 'Sits under (optional)' : 'Sits under'}</Label>
          {/* Only an administrator starts a new branch of the organization. */}
          <SearchSelect
            id="newTeamParent"
            value={newParentId}
            onChange={setNewParentId}
            options={newParentOptions}
            placeholder="Choose a team you run"
            searchPlaceholder="Search teams"
            nobody="No team"
          />
          {!isAdmin && (
            <p className="text-xs text-muted-foreground">
              You run the new team, through the one it sits under.
            </p>
          )}
        </div>
      </FormDialog>

      <FormDialog
        open={!!addTo}
        onOpenChange={(o) => {
          if (!o) {
            setAddTo(null);
            setMemberIds([]);
          }
        }}
        title={addTo ? `Add people to ${addTo.name}` : 'Add members'}
        submitLabel={addLabel(memberIds.length, 'Add member', (n) => `Add ${n} members`)}
        disabledReason={memberIds.length === 0 ? 'Pick a member' : undefined}
        onSubmit={async () => {
          const team = addTo;
          try {
            await addEach(
              memberIds,
              (id) => orgApi.addTeamMember(team.id, id),
              (id) => users.find((u: any) => u.id === id)?.name ?? 'somebody',
              setMemberIds
            );
            setAddTo(null);
            setMemberIds([]);
          } finally {
            queryClient.invalidateQueries({ queryKey: ['teams'] });
            queryClient.invalidateQueries({ queryKey: ['team-members', team.id] });
          }
        }}
      >
        <PeoplePicker
          people={joinable.map((u: any) => ({ id: u.id, name: u.name, email: u.email, avatarUrl: u.avatarUrl }))}
          selected={memberIds}
          onChange={setMemberIds}
          empty="Everybody is already on this team."
          autoFocus
        />
      </FormDialog>
    </>
  );
}

/** Who is on a team. A manager needs to see their own people, not just a count. */
function TeamMembersDialog({
  team,
  canRemove,
  onClose,
}: {
  team: any | null;
  canRemove: boolean;
  onClose: () => void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isLoading } = useQuery({
    queryKey: ['team-members', team?.id],
    queryFn: () => orgApi.listTeamMembers(team.id),
    enabled: !!team,
  });
  const members = useMemo(() => data?.data ?? [], [data]);
  const { statusOf, personOf } = usePresence(members.map((m: { id: string }) => m.id));
  const directory = usePeopleDirectory();
  const memberFacts = useCallback(
    (m: any) => personFacts({ name: m.name ?? '', email: m.email, jobTitle: m.jobTitle ?? directory.about(m.id)?.jobTitle, teams: directory.about(m.id)?.teams }),
    [directory]
  );
  const memberSearch = useBrowseSearch(members, memberFacts);

  const remove = async (userId: string) => {
    try {
      await orgApi.removeTeamMember(team.id, userId);
      queryClient.invalidateQueries({ queryKey: ['team-members', team.id] });
      queryClient.invalidateQueries({ queryKey: ['teams'] });
      toast.success('Removed from the team.');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove them.'));
    }
  };

  return (
    <Dialog open={!!team} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{team?.name ?? 'Team'}</DialogTitle>
          <DialogDescription>
            Everybody on this team, and whether they are around.
          </DialogDescription>
        </DialogHeader>

        {isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
        {!isLoading && members.length === 0 && (
          <p className="text-sm text-muted-foreground">Nobody is on this team yet.</p>
        )}
        {memberSearch.box(`Search ${team?.name ?? 'the team'}`)}
        {memberSearch.none && <NoMatch query={memberSearch.query} />}
        <ul className="max-h-72 space-y-1 overflow-y-auto">
          {memberSearch.shown.map((m: any) => (
            <li key={m.id} className="flex items-center gap-3 rounded-md p-2 hover:bg-accent">
              <div className="relative shrink-0">
                <UserAvatar name={m.name} src={m.avatarUrl} fallbackClassName="bg-primary/10 font-medium text-primary" />
                <PresenceDot
                  status={statusOf(m.id)}
                  note={personOf(m.id)?.note}
                  className="absolute -bottom-0.5 -right-0.5"
                />
              </div>
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">{m.name}</p>
                <p className="truncate text-xs text-muted-foreground">
                  {personOf(m.id)?.note || m.email}
                </p>
              </div>
              {canRemove && (
                <button
                  onClick={() => remove(m.id)}
                  aria-label={`Remove ${m.name} from the team`}
                  className="shrink-0 text-muted-foreground hover:text-foreground"
                >
                  ×
                </button>
              )}
            </li>
          ))}
        </ul>
      </DialogContent>
    </Dialog>
  );
}

/** A role in a list to choose from: its name, and what it lets somebody do. */
function RoleOption({ role }: { role: any }) {
  const catalog = usePermissionCatalog();
  return (
    <span className="flex min-w-0 flex-col py-0.5 text-left">
      <span>{role.name}</span>
      <span className="max-w-[18rem] truncate text-xs text-muted-foreground">{roleSummary(role, catalog)}</span>
    </span>
  );
}
