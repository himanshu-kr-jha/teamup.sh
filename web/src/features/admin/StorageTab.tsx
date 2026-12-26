import { useId, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDownWideNarrow, HardDrive, LoaderCircle, Pencil, Search } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn, formatRelativeTime, formatDate } from '@/shared/utils/cn';
import { matches, personFacts } from '@/shared/utils/peopleSearch';
import {
  refreshStorage,
  storageApi,
  type QuotaMode,
  type StorageChange,
  type StoragePerson,
  type StorageSettings,
} from '@/features/storage/api';
import { UsageBar } from '@/features/storage/StorageCard';
import { bytesToGBField, formatBytes, parseQuotaGB, quotaLabel, stateOf } from '@/features/storage/storage';

/**
 * Organization, Storage, for whoever holds storage.manage: the organization's
 * total and limit, the default for each person, everybody's usage with their
 * quota, each team's, and who changed which quota when. Nothing here deletes a
 * file: lowering a quota below what somebody uses only stops their next upload.
 */
export function StorageTab() {
  const settings = useQuery({ queryKey: ['storage', 'settings'], queryFn: async () => (await storageApi.settings()).data });
  const [editing, setEditing] = useState<null | 'org' | 'default'>(null);

  return (
    <div className="mx-auto w-full max-w-5xl space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <HardDrive className="h-5 w-5" aria-hidden="true" />
            Storage
          </CardTitle>
          <p className="text-sm text-muted-foreground">
            Files people send in chat, on task comments and in meetings count against whoever sent them.
            People are warned at 90% and refused new files at 100%; nothing is ever deleted because of a limit.
          </p>
        </CardHeader>
        <CardContent className="space-y-4">
          {settings.isPending && <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
          {settings.isError && (
            <p className="text-sm text-destructive">{apiErrorMessage(settings.error, 'Could not load the storage settings.')}</p>
          )}
          {settings.data && (
            <div className="grid gap-3 sm:grid-cols-2">
              <OrgTotal settings={settings.data} onEdit={() => setEditing('org')} />
              <div
                data-testid="storage-default"
                className="flex min-w-0 flex-col gap-2 rounded-lg border border-border p-3"
              >
                <p className="text-sm text-muted-foreground">Default for each person</p>
                <p className="text-lg font-semibold tabular-nums">{formatBytes(settings.data.defaultQuotaBytes)}</p>
                <Button variant="outline" size="sm" className="mt-auto self-start" onClick={() => setEditing('default')}>
                  <Pencil className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                  Edit default quota
                </Button>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      <PeopleCard />
      <TeamsCard />
      <ChangesCard />

      {settings.data && editing === 'org' && <OrgLimitDialog settings={settings.data} onClose={() => setEditing(null)} />}
      {settings.data && editing === 'default' && <DefaultDialog settings={settings.data} onClose={() => setEditing(null)} />}
    </div>
  );
}

function OrgTotal({ settings, onEdit }: { settings: StorageSettings; onEdit: () => void }) {
  const limit = settings.orgQuotaBytes;
  return (
    <div data-testid="storage-org-total" className="flex min-w-0 flex-col gap-2 rounded-lg border border-border p-3">
      <p className="text-sm text-muted-foreground">The organization</p>
      <p className="text-lg font-semibold tabular-nums">
        {limit === null
          ? `${formatBytes(settings.orgUsedBytes)} used, No limit`
          : `${formatBytes(settings.orgUsedBytes)} of ${formatBytes(limit)} used`}
      </p>
      {limit !== null && (
        <UsageBar used={settings.orgUsedBytes} quota={limit} state={settings.orgState} label="Organization storage used" />
      )}
      <Button variant="outline" size="sm" className="mt-auto self-start" onClick={onEdit}>
        <Pencil className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
        Edit organization limit
      </Button>
    </div>
  );
}

function PeopleCard() {
  const people = useQuery({ queryKey: ['storage', 'people'], queryFn: async () => (await storageApi.people()).data });
  const [query, setQuery] = useState('');
  const [byUsed, setByUsed] = useState(true);
  const [editing, setEditing] = useState<StoragePerson | null>(null);
  const searchId = useId();

  const shown = useMemo(() => {
    const list = (people.data?.people ?? []).filter((p) => matches(personFacts({ name: p.name }), query));
    return [...list].sort((a, b) => (byUsed ? b.usedBytes - a.usedBytes : 0) || a.name.localeCompare(b.name));
  }, [people.data, query, byUsed]);

  return (
    <Card>
      <CardHeader className="space-y-3">
        <CardTitle>People</CardTitle>
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-0 flex-1 basis-48">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Label htmlFor={searchId} className="sr-only">
              Search people
            </Label>
            <Input
              id={searchId}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search people"
              className="pl-8"
            />
          </div>
          <Button variant={byUsed ? 'secondary' : 'outline'} size="sm" aria-pressed={byUsed} onClick={() => setByUsed((v) => !v)}>
            <ArrowDownWideNarrow className="mr-2 h-4 w-4" aria-hidden="true" />
            Sort by used
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {people.isPending && <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {people.isError && <p className="text-sm text-destructive">{apiErrorMessage(people.error, 'Could not load everybody’s usage.')}</p>}
        {people.data && (
          <div data-testid="storage-people" className="space-y-2 md:space-y-0 md:divide-y md:divide-border md:rounded-lg md:border md:border-border">
            <div className="hidden px-3 py-2 text-xs font-medium text-muted-foreground md:grid md:grid-cols-[minmax(0,2fr)_7rem_9rem_minmax(0,1.5fr)_8rem] md:gap-3">
              <span>Name</span>
              <span>Used</span>
              <span>Quota</span>
              <span>
                <span className="sr-only">Share used</span>
              </span>
              <span />
            </div>
            {shown.length === 0 && <p className="px-3 py-4 text-sm text-muted-foreground">Nobody matches “{query.trim()}”.</p>}
            {shown.map((p) => (
              <div
                key={p.userId}
                data-testid="storage-person"
                data-user-id={p.userId}
                className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 rounded-lg border border-border p-3 md:grid-cols-[minmax(0,2fr)_7rem_9rem_minmax(0,1.5fr)_8rem] md:rounded-none md:border-0 md:px-3 md:py-2"
              >
                <span className="min-w-0 truncate font-medium">{p.name}</span>
                <span className="text-right text-sm tabular-nums md:text-left">
                  <span className="md:hidden text-muted-foreground">Used </span>
                  {formatBytes(p.usedBytes)}
                </span>
                <span className="text-sm text-muted-foreground">{quotaLabel(p.quotaBytes, p.quotaIsDefault)}</span>
                <UsageBar
                  used={p.usedBytes}
                  quota={p.quotaBytes}
                  state={p.state}
                  label={`Storage used by ${p.name}`}
                  className="col-span-2 row-start-3 md:col-span-1 md:row-start-auto"
                />
                <Button
                  variant="outline"
                  size="sm"
                  className="col-start-2 row-start-2 justify-self-end md:col-start-auto md:row-start-auto"
                  aria-label={`Edit quota for ${p.name}`}
                  onClick={() => setEditing(p)}
                >
                  <Pencil className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                  Edit
                </Button>
              </div>
            ))}
            <OtherRow testId="storage-former-members" label="Former members" bytes={people.data.formerMembersBytes} />
            <OtherRow testId="storage-guests" label="Guests in meetings" bytes={people.data.guestBytes} />
          </div>
        )}
      </CardContent>
      {editing && <PersonQuotaDialog person={editing} onClose={() => setEditing(null)} />}
    </Card>
  );
}

/** Files that count against nobody, only the organization's total. */
function OtherRow({ testId, label, bytes }: { testId: string; label: string; bytes: number }) {
  return (
    <div
      data-testid={testId}
      className="flex min-w-0 items-center justify-between gap-3 rounded-lg border border-dashed border-border p-3 text-sm md:grid md:grid-cols-[minmax(0,2fr)_7rem_9rem_minmax(0,1.5fr)_8rem] md:rounded-none md:border-0 md:px-3 md:py-2"
    >
      <span className="min-w-0 truncate italic text-muted-foreground">{label}</span>
      <span className="tabular-nums">{formatBytes(bytes)}</span>
    </div>
  );
}

function TeamsCard() {
  const teams = useQuery({ queryKey: ['storage', 'teams'], queryFn: async () => (await storageApi.teams()).data.teams });
  return (
    <Card>
      <CardHeader>
        <CardTitle>Teams</CardTitle>
        <p className="text-sm text-muted-foreground">Members’ usage adds up each member of the team; somebody on two teams counts in both.</p>
      </CardHeader>
      <CardContent>
        {teams.isPending && <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {teams.isError && <p className="text-sm text-destructive">{apiErrorMessage(teams.error, 'Could not load the teams.')}</p>}
        {teams.data && (
          <div data-testid="storage-teams" className="space-y-2 md:space-y-0 md:divide-y md:divide-border md:rounded-lg md:border md:border-border">
            <div className="hidden px-3 py-2 text-xs font-medium text-muted-foreground md:grid md:grid-cols-[minmax(0,2fr)_6rem_9rem_9rem] md:gap-3">
              <span>Team</span>
              <span>Members</span>
              <span>Members’ usage</span>
              <span>Team folder</span>
            </div>
            {teams.data.length === 0 && <p className="px-3 py-4 text-sm text-muted-foreground">No teams yet.</p>}
            {teams.data.map((t) => (
              <div
                key={t.teamId}
                data-testid="storage-team"
                className="grid min-w-0 grid-cols-[repeat(3,auto)] justify-between gap-x-3 gap-y-1 rounded-lg border border-border p-3 text-sm md:grid-cols-[minmax(0,2fr)_6rem_9rem_9rem] md:justify-normal md:rounded-none md:border-0 md:px-3 md:py-2"
              >
                <span className="col-span-3 w-0 min-w-full truncate font-medium md:col-span-1">{t.name}</span>
                {/* On a phone each number has its name above it, three side by side, so a number never breaks from its name. */}
                <span className="min-w-0">
                  <span className="block whitespace-nowrap text-xs text-muted-foreground md:hidden">Members </span>
                  {t.memberCount}
                </span>
                <span className="min-w-0 tabular-nums">
                  <span className="block whitespace-nowrap text-xs text-muted-foreground md:hidden">Members’ usage </span>
                  {formatBytes(t.membersUsedBytes)}
                </span>
                <span className="min-w-0 tabular-nums">
                  <span className="block whitespace-nowrap text-xs text-muted-foreground md:hidden">Team folder </span>
                  {formatBytes(t.teamFolderBytes)}
                </span>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/** A value in a storage audit row, as a person reads it. */
function changeValue(change: StorageChange, value: StorageChange['oldValue']): string {
  if (!value) return 'nothing';
  const bytes = value.quotaBytes ?? null;
  if (change.action === 'storage.person_quota_changed') {
    if (value.mode === 'unlimited') return 'No limit';
    if (value.mode === 'default') return bytes === null ? 'the default' : `${formatBytes(bytes)} (default)`;
  }
  return bytes === null ? 'No limit' : formatBytes(bytes);
}

function changeLine(c: StorageChange): string {
  const who = c.actorName || 'Somebody';
  const from = changeValue(c, c.oldValue);
  const to = changeValue(c, c.newValue);
  switch (c.action) {
    case 'storage.default_quota_changed':
      return `${who} changed the default quota from ${from} to ${to}`;
    case 'storage.org_quota_changed':
      return `${who} changed the organization’s limit from ${from} to ${to}`;
    default:
      return `${who} changed ${c.personName || 'a former member'}’s quota from ${from} to ${to}`;
  }
}

function ChangesCard() {
  const changes = useQuery({ queryKey: ['storage', 'changes'], queryFn: async () => (await storageApi.changes()).data.changes });
  return (
    <Card>
      <CardHeader>
        <CardTitle>Recent changes</CardTitle>
      </CardHeader>
      <CardContent>
        {changes.isPending && <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {changes.isError && <p className="text-sm text-destructive">{apiErrorMessage(changes.error, 'Could not load the changes.')}</p>}
        {changes.data && (
          <ul data-testid="storage-changes" className="space-y-2">
            {changes.data.length === 0 && <li className="text-sm text-muted-foreground">No quota has been changed yet.</li>}
            {changes.data.map((c) => (
              <li key={c.id} data-testid="storage-change" className="flex flex-col gap-0.5 text-sm sm:flex-row sm:items-baseline sm:justify-between sm:gap-3">
                <span className="min-w-0 break-anywhere">{changeLine(c)}</span>
                <time dateTime={c.createdAt} title={formatDate(c.createdAt)} className="shrink-0 text-xs text-muted-foreground">
                  {formatRelativeTime(c.createdAt)}
                </time>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

interface ModeOption {
  value: string;
  label: string;
  hint?: string;
}

/**
 * Choosing a limit: one of a few modes, one of which takes a number of GB with
 * at most one decimal, from 0 to 102,400. A bad number is said next to the
 * field and nothing is sent.
 */
function LimitDialog({
  title,
  description,
  options,
  initialMode,
  numberMode,
  initialBytes,
  fieldLabel,
  onSave,
  onClose,
}: {
  title: string;
  description: string;
  options: ModeOption[];
  initialMode: string;
  /** The mode that takes a number. */
  numberMode: string;
  initialBytes: number | null;
  fieldLabel: string;
  onSave: (mode: string, bytes: number | null) => Promise<void>;
  onClose: () => void;
}) {
  const toast = useToast();
  const [mode, setMode] = useState(initialMode);
  const [gb, setGb] = useState(initialBytes === null ? '' : bytesToGBField(initialBytes));
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const fieldId = useId();
  const errorId = useId();
  const name = useId();

  const save = async () => {
    let bytes: number | null = null;
    if (mode === numberMode) {
      const parsed = parseQuotaGB(gb);
      if ('error' in parsed) {
        setError(parsed.error);
        return;
      }
      bytes = parsed.bytes;
    }
    setError('');
    setSaving(true);
    try {
      await onSave(mode, bytes);
      onClose();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not save that limit.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          {options.length > 1 && (
            <fieldset className="space-y-2">
              <legend className="sr-only">Limit</legend>
              {options.map((o) => (
                <label key={o.value} className="flex cursor-pointer items-start gap-2 text-sm">
                  <input
                    type="radio"
                    name={name}
                    value={o.value}
                    checked={mode === o.value}
                    onChange={() => {
                      setMode(o.value);
                      setError('');
                    }}
                    className="mt-0.5 h-4 w-4 accent-primary"
                  />
                  <span>
                    <span className="font-medium">{o.label}</span>
                    {o.hint && <span className="block text-xs text-muted-foreground">{o.hint}</span>}
                  </span>
                </label>
              ))}
            </fieldset>
          )}
          {mode === numberMode && (
            <div className="space-y-1.5">
              <Label htmlFor={fieldId}>{fieldLabel}</Label>
              <Input
                id={fieldId}
                inputMode="decimal"
                autoComplete="off"
                value={gb}
                onChange={(e) => {
                  setGb(e.target.value);
                  if (error) setError('');
                }}
                aria-invalid={error ? true : undefined}
                aria-describedby={error ? errorId : undefined}
                className={cn(error && 'border-destructive focus-visible:ring-destructive')}
              />
              {error && (
                <p id={errorId} data-testid="quota-error" className="text-sm text-destructive">
                  {error}
                </p>
              )}
            </div>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={saving}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function PersonQuotaDialog({ person, onClose }: { person: StoragePerson; onClose: () => void }) {
  const queryClient = useQueryClient();
  const initialMode: QuotaMode = person.quotaIsDefault ? 'default' : person.quotaBytes === null ? 'unlimited' : 'custom';
  const lowered = person.usedBytes > 0 ? ` They use ${formatBytes(person.usedBytes)} now; a quota below that keeps every file and stops new ones.` : '';
  return (
    <LimitDialog
      title={`Quota for ${person.name}`}
      description={`How much ${person.name} may store.${lowered}`}
      options={[
        { value: 'default', label: 'Default', hint: 'Follows the organization’s default, now and when it changes.' },
        { value: 'custom', label: 'Custom' },
        { value: 'unlimited', label: 'No limit', hint: 'Only the organization’s total, if it has one, still applies.' },
      ]}
      initialMode={initialMode}
      numberMode="custom"
      initialBytes={person.quotaBytes}
      fieldLabel="Quota in GB"
      onSave={async (mode, bytes) => {
        await storageApi.setPersonQuota(person.userId, { mode: mode as QuotaMode, quotaBytes: bytes });
        refreshStorage(queryClient);
      }}
      onClose={onClose}
    />
  );
}

function OrgLimitDialog({ settings, onClose }: { settings: StorageSettings; onClose: () => void }) {
  const queryClient = useQueryClient();
  const state = settings.orgQuotaBytes === null ? null : stateOf(settings.orgUsedBytes, settings.orgQuotaBytes);
  return (
    <LimitDialog
      title="The organization’s limit"
      description={`How much the whole organization may store. It uses ${formatBytes(settings.orgUsedBytes)} now${state === 'full' ? ', which is at its limit' : ''}.`}
      options={[
        { value: 'none', label: 'No limit' },
        { value: 'limit', label: 'Limit' },
      ]}
      initialMode={settings.orgQuotaBytes === null ? 'none' : 'limit'}
      numberMode="limit"
      initialBytes={settings.orgQuotaBytes}
      fieldLabel="Limit in GB"
      onSave={async (_mode, bytes) => {
        await storageApi.setSettings({ defaultQuotaBytes: settings.defaultQuotaBytes, orgQuotaBytes: bytes });
        refreshStorage(queryClient);
      }}
      onClose={onClose}
    />
  );
}

function DefaultDialog({ settings, onClose }: { settings: StorageSettings; onClose: () => void }) {
  const queryClient = useQueryClient();
  return (
    <LimitDialog
      title="Default quota"
      description="How much each person may store unless they have a quota of their own. Changing it changes everybody on the default."
      options={[{ value: 'custom', label: 'Custom' }]}
      initialMode="custom"
      numberMode="custom"
      initialBytes={settings.defaultQuotaBytes}
      fieldLabel="Default quota in GB"
      onSave={async (_mode, bytes) => {
        await storageApi.setSettings({ defaultQuotaBytes: bytes ?? 0, orgQuotaBytes: settings.orgQuotaBytes });
        refreshStorage(queryClient);
      }}
      onClose={onClose}
    />
  );
}
