import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { SearchSelect, type SelectOption } from '@/shared/components/SearchSelect';
import { Input } from '@teamup/ui/input';
import { cn } from '@/shared/utils/cn';
import { feedsApi } from './api';
import { choiceOf, defaultEvents, groupsFor, selectGroup, toEvents, toggleEvent, type EventMode } from './eventChoice';
import { emptyFilters, isFiltered, sameFilters } from './filters';
import {
  ChosenList,
  DestinationChooser,
  FilterFields,
  destinationLabel,
  filterText,
  filtersOf,
  useDestinationChoices,
  type Chosen,
  type FilterText,
} from './destinations';
import type {
  CatalogueGroup,
  CreateFeedRequest,
  Feed,
  FeedSource,
  FeedTarget,
  FeedVerifyMode,
  UpdateFeedRequest,
} from './types';
import { Button } from '@teamup/ui/button';

const DEFAULT_HEADER = 'Authorization';

export interface FeedFormResult {
  feed: Feed;
  /** Present when the feed was just made. */
  url?: string;
  /** Present when verification was set or changed. */
  secret?: string;
}

export { destinationLabel };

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
 * Making a feed, or changing one. A new feed posts to one place or several:
 * the channel whose settings are open and any others chosen here, or only
 * the person's own conversation for a personal feed. Where an existing feed
 * posts is changed on its row, not here.
 */
export function FeedForm(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Absent when making a new one. */
  feed?: Feed;
  /** Where a new feed posts first, when the caller knows; others may be chosen too, unless personal. */
  destination?: FeedTarget;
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
  destination?: FeedTarget;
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
  const [filterValues, setFilterValues] = useState<FilterText>(filterText(startFilters));
  const [places, setChosenPlaces] = useState<Chosen[]>(destination ? [destination] : []);

  // A personal feed posts only to its maker; any other new feed may post to
  // several places, chosen from those the asker may send a feed to.
  const picking = !editing && !personal;
  const { choices, failed: choicesFailed } = useDestinationChoices(picking);
  // A channel's admins see the repositories for that channel. Without one, an
  // organization admin sees every one, and anybody else those their own feed
  // may follow (codeSource.every is false then).
  const repoChannel = places.find((d) => d.type === 'channel')?.id;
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

  const filters = filtersOf(filterValues);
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
      : !editing && places.length === 0
        ? choicesFailed
          ? 'The places it may post to did not load. Close this and try again.'
          : 'Choose where this feed posts.'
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
    const targets = places.map((d) => ({ type: d.type, id: d.id }));
    const body: CreateFeedRequest = { name: name.trim(), events: events!, source };
    if (targets.length === 1) body.destination = targets[0];
    else body.destinations = targets;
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
          ? "Where it posts is changed on the feed's row: Add destination, or Remove."
          : personal
            ? 'Events it receives are posted in your own feed conversation. Only you can read it.'
            : destination
              ? `Events it receives are posted in ${destinationLabel(destination)}, and anywhere else you add.`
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
        <FormField
          name="destination"
          label={destination ? 'Also posts to' : 'Posts to'}
          hint={destination ? 'Optional. Each place can have filters of its own later, on the feed\u2019s row.' : 'One place or several. Each can have filters of its own later, on the feed\u2019s row.'}
        >
          <div className="space-y-2" id="feed-destination">
            <ChosenList
              chosen={places}
              fixed={destination?.type === 'channel' ? destination.id : undefined}
              onRemove={(d) => setChosenPlaces((all) => all.filter((x) => !(x.type === d.type && x.id === d.id)))}
            />
            {places.length < 20 && (
              <DestinationChooser
                choices={choices}
                taken={places}
                onChoose={(d) => setChosenPlaces((all) => [...all, d])}
                label={destination ? 'Also posts to' : 'Where it posts'}
              />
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
                      <Button
                        type="button"
                        variant="link"
                        className="text-xs normal-case tracking-normal"
                        onClick={() => setChosen({ mode: 'choose', selected: selectGroup(choice.selected, group) })}
                      >
                        {group.events.every((e) => choice.selected.has(e.name)) ? 'Clear' : 'Select all'}
                      </Button>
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
        <FilterFields id="feed-filters" value={filterValues} onChange={setFilterValues} />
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
