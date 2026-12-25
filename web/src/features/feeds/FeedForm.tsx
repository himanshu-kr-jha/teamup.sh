import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { SearchSelect, type SelectOption } from '@/shared/components/SearchSelect';
import { Input } from '@/shared/components/ui/input';
import { channelsApi, orgApi } from '@/shared/api/client';
import { cn } from '@/shared/utils/cn';
import { feedsApi } from './api';
import { choiceOf, defaultEvents, groupsFor, selectGroup, toEvents, toggleEvent, type EventMode } from './eventChoice';
import { emptyFilters, filterSummary, isFiltered, listText, parseList, sameFilters } from './filters';
import type {
  CatalogueGroup,
  CreateFeedRequest,
  Feed,
  FeedDestination,
  FeedFilters,
  FeedSource,
  FeedVerifyMode,
  UpdateFeedRequest,
} from './types';

const DEFAULT_HEADER = 'Authorization';

/** Channels a feed can post into: not a direct message, not a feed conversation. */
const POSTABLE = ['public', 'group', 'announcement'];

type DestinationType = FeedDestination['type'];

export interface FeedFormResult {
  feed: Feed;
  /** Present when the feed was just made. */
  url?: string;
  /** Present when verification was set or changed. */
  secret?: string;
}

export function destinationLabel(d: FeedDestination) {
  return d.type === 'channel' ? `#${d.name}` : d.type === 'team' ? `Team ${d.name}` : d.name;
}

export const SOURCE_NAME: Record<FeedSource, string> = {
  webhook: 'Webhook',
  gitlab: 'GitLab',
  github: 'GitHub',
  bitbucket: 'Bitbucket',
};

const SOURCE_HINT: Record<FeedSource, string> = {
  webhook: 'Tekton, Harbor, deploy scripts, or anything that can send a web request.',
  gitlab: 'Merge requests, pipelines and pushes, from a webhook with a secret token.',
  github: 'Pull requests, checks and pushes to the default branch, from the GitHub connection.',
  bitbucket: 'Pull requests, builds and pushes to the main branch, from the Bitbucket connection.',
};

/** GitHub and Bitbucket feeds read the organization's connection and have no address of their own. */
export const isConnectedSource = (source: FeedSource) => source === 'github' || source === 'bitbucket';

/** Every repository of the connection, in the repository picker. */
const EVERY_REPOSITORY = 'every';

/**
 * Making a feed, or changing one. Where it posts is fixed by the caller (the
 * channel whose settings are open) or chosen here, and cannot be changed
 * afterwards: delete the feed and make another.
 */
export function FeedForm(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Absent when making a new one. */
  feed?: Feed;
  /** Where a new feed posts, when the caller knows; otherwise the form asks. */
  destination?: FeedDestination;
  /** A personal feed: it posts to the signed-in person's own conversation. */
  personal?: boolean;
  onDone: (result: FeedFormResult) => void;
}) {
  // Mounted per opening, so a cancelled form does not keep what was typed.
  return props.open ? <OpenFeedForm {...props} /> : null;
}

function OpenFeedForm({
  onOpenChange,
  feed,
  destination,
  personal,
  onDone,
}: {
  onOpenChange: (open: boolean) => void;
  feed?: Feed;
  destination?: FeedDestination;
  personal?: boolean;
  onDone: (result: FeedFormResult) => void;
}) {
  const editing = !!feed;
  const { data: catalogueData, isError: catalogueFailed } = useQuery({
    queryKey: ['feed-catalogue'],
    queryFn: () => feedsApi.catalogue(),
    staleTime: Infinity,
  });
  const allGroups = useMemo<CatalogueGroup[]>(() => catalogueData?.data.groups ?? [], [catalogueData]);
  const [source, setSource] = useState<FeedSource>(feed?.source ?? 'webhook');
  const groups = useMemo(() => groupsFor(allGroups, source), [allGroups, source]);
  const connected = isConnectedSource(source);
  const [repositoryId, setRepositoryId] = useState(EVERY_REPOSITORY);
  const [dashboardUrl, setDashboardUrl] = useState(feed?.dashboardUrl ?? '');

  const [name, setName] = useState(feed?.name ?? '');
  const [project, setProject] = useState(feed?.project ?? '');
  const initialChoice = useMemo(
    () => (feed ? choiceOf(feed.events, groups) : { mode: 'choose' as EventMode, selected: new Set(defaultEvents(groups)) }),
    [feed, groups]
  );
  const [chosen, setChosen] = useState<{ mode: EventMode; selected: Set<string> } | null>(null);
  const choice = chosen ?? initialChoice;
  const [verifyMode, setVerifyMode] = useState<FeedVerifyMode>(feed?.verify.mode ?? 'none');
  const [header, setHeader] = useState(feed?.verify.header || DEFAULT_HEADER);
  const startFilters = feed?.filters ?? emptyFilters;
  const [failuresOnly, setFailuresOnly] = useState(startFilters.failuresOnly);
  const [environments, setEnvironments] = useState(listText(startFilters.environments));
  const [branches, setBranches] = useState(listText(startFilters.branches));
  const [projects, setProjects] = useState(listText(startFilters.projects));
  const [destType, setDestType] = useState<DestinationType>('channel');
  const [destId, setDestId] = useState('');

  const picking = !editing && !destination;
  const options = useDestinationOptions(destType, picking);
  // A channel's admins see the repositories for that channel. Without one, an
  // organization admin sees every one, and anybody else those their own feed
  // may follow (codeSource.every is false then).
  const repoChannel = destination?.type === 'channel' ? destination.id : picking && destType === 'channel' && destId ? destId : undefined;
  const {
    data: repoData,
    isError: reposFailed,
    isLoading: reposLoading,
  } = useQuery({
    queryKey: ['feed-repositories', source, repoChannel ?? ''],
    queryFn: () => feedsApi.repositories(source, repoChannel),
    enabled: connected && !editing,
  });
  const codeSource = repoData?.data;
  const mayChooseEvery = codeSource?.every ?? true;
  const repoOptions = useMemo<SelectOption[]>(
    () => [
      ...(mayChooseEvery
        ? [{ key: EVERY_REPOSITORY, value: EVERY_REPOSITORY, label: 'Every repository', facts: { primary: ['Every repository'] } }]
        : []),
      ...(codeSource?.repositories ?? []).map((r) => ({
        key: r.id,
        value: r.id,
        label: r.private ? `${r.name} (private)` : r.name,
        facts: { primary: [r.name] },
      })),
    ],
    [codeSource, mayChooseEvery]
  );
  const noRepository = !!codeSource?.connected && !mayChooseEvery && codeSource.repositories.length === 0;

  const filters: FeedFilters = {
    failuresOnly,
    environments: parseList(environments),
    branches: parseList(branches),
    projects: parseList(projects),
  };
  const events = toEvents(choice.mode, choice.selected, groups);
  const verifyChanged = !!feed && (verifyMode !== feed.verify.mode || (verifyMode === 'header' && header.trim() !== feed.verify.header));

  const repoProblem =
    !connected || editing
      ? undefined
      : reposFailed
        ? 'The repositories did not load. Close this and try again.'
        : reposLoading || !codeSource
          ? 'Loading the repositories.'
          : !codeSource.connected
            ? `Connect ${SOURCE_NAME[source]} first, in Organization, Integrations.`
            : noRepository
              ? `No ${SOURCE_NAME[source]} repository you have access to is connected.`
              : !mayChooseEvery && repositoryId === EVERY_REPOSITORY
                ? 'Choose the repository to follow.'
                : undefined;
  const problem = catalogueFailed
    ? 'The list of events did not load. Close this and try again.'
    : allGroups.length === 0
      ? 'Loading the events.'
      : picking && !destId
        ? 'Choose where this feed posts.'
        : repoProblem
          ? repoProblem
          : !events
            ? 'Choose at least one event, or Everything.'
            : undefined;
  const showVerify = source === 'webhook';

  const submit = async () => {
    const verify = { mode: verifyMode, header: verifyMode === 'header' ? header.trim() || DEFAULT_HEADER : undefined };
    if (feed) {
      const body: UpdateFeedRequest = { name: name.trim(), project: project.trim(), events: events! };
      if (!sameFilters(filters, startFilters)) body.filters = filters;
      if (verifyChanged && showVerify) body.verify = verify;
      if (source === 'webhook' && dashboardUrl.trim() !== feed.dashboardUrl) body.dashboardUrl = dashboardUrl.trim();
      const { data } = await feedsApi.update(feed.id, body);
      onDone({ feed: data.feed, secret: data.secret });
      return;
    }
    const target = destination ? { type: destination.type, id: destination.id } : { type: destType, id: destId };
    const body: CreateFeedRequest = { name: name.trim(), destination: target, events: events!, source };
    if (showVerify) body.verify = verify;
    if (project.trim()) body.project = project.trim();
    if (connected && repositoryId !== EVERY_REPOSITORY) body.repositoryId = repositoryId;
    if (source === 'webhook' && dashboardUrl.trim()) body.dashboardUrl = dashboardUrl.trim();
    if (isFiltered(filters)) body.filters = filters;
    const { data } = await feedsApi.create(body);
    onDone({ feed: data.feed, url: data.url, secret: data.secret });
  };

  return (
    <FormDialog
      open
      onOpenChange={onOpenChange}
      title={editing ? `Edit ${feed.name}` : 'New feed'}
      description={
        editing
          ? 'Where it posts cannot change. Delete the feed and make another to move it.'
          : personal
            ? 'Events it receives are posted in your own feed conversation. Only you can read it.'
            : destination
            ? `Events it receives are posted in ${destinationLabel(destination)}.`
            : 'Events it receives are posted where you choose.'
      }
      submitLabel={editing ? 'Save feed' : 'Create feed'}
      disabledReason={problem}
      onSubmit={submit}
    >
      <FormField name="name" label="Name" hint="Shown as the sender of its messages, for example Tekton or Production deploys.">
        <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} autoFocus placeholder="Tekton" />
      </FormField>

      {!editing && (
        <FormField name="source" label="Receives from">
          <div className="grid gap-1.5 text-sm sm:grid-cols-2" role="radiogroup" aria-label="Receives from" id="feed-source">
            {(['webhook', 'gitlab', 'github', 'bitbucket'] as const).map((s) => (
              <label
                key={s}
                className={cn(
                  'flex cursor-pointer items-start gap-2 rounded-md border px-2.5 py-2',
                  source === s ? 'border-primary bg-primary/5' : 'border-border hover:bg-muted/50'
                )}
              >
                <input
                  className="mt-1"
                  type="radio"
                  name="feedSource"
                  checked={source === s}
                  onChange={() => {
                    setSource(s);
                    // The events offered change with the source: start from its defaults.
                    setChosen(null);
                    setRepositoryId(EVERY_REPOSITORY);
                  }}
                />
                <span className="min-w-0">
                  {SOURCE_NAME[s]}
                  <span className="block text-xs text-muted-foreground">{SOURCE_HINT[s]}</span>
                </span>
              </label>
            ))}
          </div>
        </FormField>
      )}

      {connected && !editing && (
        <FormField
          name="repositoryId"
          label="Repository"
          hint={
            !codeSource?.connected || noRepository
              ? undefined
              : mayChooseEvery
                ? `From the ${SOURCE_NAME[source]} connection${codeSource.account ? ` to ${codeSource.account}` : ''}. Private repositories show their details too.`
                : 'Public repositories, and those of projects you were given access to.'
          }
        >
          {codeSource && !codeSource.connected ? (
            <p className="rounded-md border border-dashed border-border px-3 py-2 text-sm text-muted-foreground" id="feed-repository">
              Connect {SOURCE_NAME[source]} first, in Organization, Integrations.
            </p>
          ) : noRepository ? (
            <p className="rounded-md border border-dashed border-border px-3 py-2 text-sm text-muted-foreground" id="feed-repository">
              No {SOURCE_NAME[source]} repository you have access to is connected. Ask for access to a project's code in Projects.
            </p>
          ) : (
            <SearchSelect
              id="feed-repository"
              value={repositoryId}
              onChange={setRepositoryId}
              options={repoOptions}
              placeholder={mayChooseEvery ? 'Every repository' : 'Choose a repository'}
              searchPlaceholder="Search repositories"
              aria-label="Repository"
              className="w-full"
              disabled={!codeSource}
            />
          )}
        </FormField>
      )}

      {picking && (
        <FormField name="destination" label="Posts to">
          <div className="space-y-2" id="feed-destination">
            <div className="flex gap-3 text-sm" role="radiogroup" aria-label="Kind of destination">
              {(['channel', 'person', 'team'] as const).map((t) => (
                <label key={t} className="flex items-center gap-1.5">
                  <input
                    type="radio"
                    name="feedDestinationType"
                    checked={destType === t}
                    onChange={() => {
                      setDestType(t);
                      setDestId('');
                    }}
                  />
                  {t === 'channel' ? 'A channel' : t === 'person' ? 'A person' : 'A team'}
                </label>
              ))}
            </div>
            <SearchSelect
              value={destId}
              onChange={setDestId}
              options={options}
              placeholder={destType === 'channel' ? 'Choose a channel' : destType === 'person' ? 'Choose a person' : 'Choose a team'}
              searchPlaceholder={destType === 'channel' ? 'Search channels' : destType === 'person' ? 'Search people' : 'Search teams'}
              aria-label="Where it posts"
              className="w-full"
            />
            {destType !== 'channel' && (
              <p className="text-xs text-muted-foreground">
                {destType === 'person'
                  ? 'They get a read-only conversation named after this feed.'
                  : 'Every member of the team gets a read-only conversation named after this feed.'}
              </p>
            )}
          </div>
        </FormField>
      )}

      <FormField
        name="project"
        label="Project"
        hint={
          connected
            ? "Shown when the repository is in no TeamUp project; otherwise the repository's name is. Optional."
            : 'Shown on events that do not name one. Optional.'
        }
      >
        <Input value={project} onChange={(e) => setProject(e.target.value)} maxLength={120} placeholder="billing-api" />
      </FormField>

      {source === 'webhook' && (
        <FormField
          name="dashboardUrl"
          label="Tekton Dashboard"
          hint="For a link to the run on events that carry none. Optional."
        >
          <Input
            type="url"
            value={dashboardUrl}
            onChange={(e) => setDashboardUrl(e.target.value)}
            maxLength={500}
            placeholder="https://tekton.example.com"
          />
        </FormField>
      )}

      <FormField name="events" label="Events">
        <div className="space-y-2" id="feed-events">
          <div className="flex gap-4 text-sm" role="radiogroup" aria-label="Which events">
            <label className="flex items-center gap-1.5">
              <input
                type="radio"
                name="feedEventMode"
                checked={choice.mode === 'all'}
                onChange={() => setChosen({ mode: 'all', selected: choice.selected })}
              />
              Everything
            </label>
            <label className="flex items-center gap-1.5">
              <input
                type="radio"
                name="feedEventMode"
                checked={choice.mode === 'choose'}
                onChange={() => setChosen({ mode: 'choose', selected: choice.selected })}
              />
              Choose
            </label>
          </div>
          {choice.mode === 'choose' && (
            <div className="max-h-64 space-y-3 overflow-y-auto rounded-md border border-border p-3">
              {groups.map((group) => (
                <fieldset key={group.name} className="space-y-1">
                  <legend className="mb-1 flex w-full items-center justify-between text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                    {group.name === 'Other' ? 'Other events' : group.name}
                    {group.events.length > 1 && (
                      <button
                        type="button"
                        className="text-xs font-medium normal-case tracking-normal text-primary hover:underline"
                        onClick={() => setChosen({ mode: 'choose', selected: selectGroup(choice.selected, group) })}
                      >
                        {group.events.every((e) => choice.selected.has(e.name)) ? 'Clear' : 'Select all'}
                      </button>
                    )}
                  </legend>
                  {group.events.map((e) => (
                    <label key={e.name} className="flex min-h-7 items-center gap-2 text-sm">
                      <input
                        type="checkbox"
                        checked={choice.selected.has(e.name)}
                        onChange={() => setChosen({ mode: 'choose', selected: toggleEvent(choice.selected, e.name) })}
                      />
                      <span className="min-w-0 flex-1 break-anywhere">{e.title}</span>
                      <span className="hidden font-mono text-xs text-muted-foreground sm:inline">{e.name}</span>
                    </label>
                  ))}
                </fieldset>
              ))}
            </div>
          )}
        </div>
      </FormField>

      <FormField
        name="filters"
        label="Only some events"
        hint="Leave empty to post every event chosen above. Branches may use * and ?, as in release/*."
      >
        <div className="space-y-2" id="feed-filters">
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={failuresOnly} onChange={(e) => setFailuresOnly(e.target.checked)} />
            Only failures
          </label>
          {(
            [
              ['Environments', 'Only these environments', environments, setEnvironments, 'production, staging'],
              ['Projects', 'Only these projects', projects, setProjects, 'billing-api, web'],
              ['Branches', 'Only these branches', branches, setBranches, 'main, release/*'],
            ] as const
          ).map(([label, aria, value, set, placeholder]) => (
            <label key={label} className="block space-y-1 text-xs text-muted-foreground">
              {label}
              <Input value={value} onChange={(e) => set(e.target.value)} aria-label={aria} placeholder={placeholder} />
            </label>
          ))}
          {isFiltered(filters) && (
            <p className="text-xs text-muted-foreground" data-testid="feed-filter-summary">
              {filterSummary(filters)}. Events without that detail are not posted.
            </p>
          )}
        </div>
      </FormField>

      {showVerify && (
      <FormField name="verify" label="Who may send to it">
        <div className="space-y-2" id="feed-verify">
          <div className="flex flex-col gap-1.5 text-sm" role="radiogroup" aria-label="Verification">
            {(
              [
                ['none', 'Anyone with the address', 'The address is the secret. Simplest, and fine for a server you control.'],
                ['header', 'A header', 'The sender must send a header with a secret TeamUp makes.'],
                ['hmac', 'A signature', 'The sender signs each request body (HMAC-SHA256) with a key TeamUp makes.'],
              ] as const
            ).map(([mode, title, hint]) => (
              <label key={mode} className="flex items-start gap-2">
                <input
                  className="mt-1"
                  type="radio"
                  name="feedVerify"
                  checked={verifyMode === mode}
                  onChange={() => setVerifyMode(mode)}
                />
                <span>
                  {title}
                  <span className="block text-xs text-muted-foreground">{hint}</span>
                </span>
              </label>
            ))}
          </div>
          {verifyMode === 'header' && (
            <Input
              value={header}
              onChange={(e) => setHeader(e.target.value)}
              maxLength={100}
              aria-label="Header name"
              placeholder={DEFAULT_HEADER}
            />
          )}
          {verifyMode === 'hmac' && (
            <p className="text-xs text-muted-foreground">
              Send the signature as <code className="font-mono">X-TeamUp-Signature: sha256=&lt;hex&gt;</code>.
            </p>
          )}
          {editing && verifyChanged && verifyMode !== 'none' && (
            <p className="text-xs text-muted-foreground">Saving makes a new secret and shows it once.</p>
          )}
        </div>
      </FormField>
      )}
    </FormDialog>
  );
}

/** What the picker lists for the kind of destination, loaded only while it is shown. */
function useDestinationOptions(type: DestinationType, enabled: boolean): SelectOption[] {
  const { data: channels } = useQuery({
    queryKey: ['channels'],
    queryFn: () => channelsApi.list(),
    enabled: enabled && type === 'channel',
  });
  const { data: users } = useQuery({
    queryKey: ['users'],
    queryFn: () => orgApi.listUsers(),
    enabled: enabled && type === 'person',
  });
  const { data: teams } = useQuery({
    queryKey: ['teams'],
    queryFn: () => orgApi.listTeams(),
    enabled: enabled && type === 'team',
  });
  return useMemo(() => {
    const rows: Array<{ id: string; label: string; email?: string }> =
      type === 'channel'
        ? (channels?.data ?? [])
            .filter((c: any) => POSTABLE.includes(c.type) && !c.isArchived)
            .map((c: any) => ({ id: c.id, label: `#${c.name}` }))
        : type === 'person'
          ? (users?.data ?? [])
              .filter((u: any) => u.isActive !== false)
              .map((u: any) => ({ id: u.id, label: u.name, email: u.email }))
          : (teams?.data ?? []).map((t: any) => ({ id: t.id, label: t.name }));
    return rows
      .sort((a, b) => a.label.localeCompare(b.label))
      .map((r) => ({ key: r.id, value: r.id, label: r.label, facts: { primary: [r.label], secondary: [r.email] } }));
  }, [type, channels, users, teams]);
}
