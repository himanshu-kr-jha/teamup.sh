import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { X } from 'lucide-react';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { SearchSelect, type SelectOption } from '@/shared/components/SearchSelect';
import { Input } from '@teamup/ui/input';
import { feedsApi } from './api';
import { emptyFilters, filterSummary, isFiltered, listText, parseList } from './filters';
import type { DestinationChoices, DestinationType, Feed, FeedDestination, FeedFilters } from './types';
import { IconButton } from '@teamup/ui/button';

/** "#devteam", "Asha", "Team Platform", or "a private channel" for one the asker is not in. */
export function destinationLabel(d: { type: DestinationType; name: string; hidden?: boolean }) {
  if (d.hidden) return 'a private channel';
  return d.type === 'channel' ? `#${d.name}` : d.type === 'team' ? `Team ${d.name}` : d.name;
}

const KIND_LABEL: Record<DestinationType, string> = { channel: 'A channel', person: 'A person', team: 'A team' };
const CHOOSE: Record<DestinationType, string> = { channel: 'Choose a channel', person: 'Choose a person', team: 'Choose a team' };
const SEARCH: Record<DestinationType, string> = { channel: 'Search channels', person: 'Search people', team: 'Search teams' };
const KIND_HINT: Partial<Record<DestinationType, string>> = {
  person: 'They get a read-only conversation named after this feed.',
  team: 'Every member of the team gets a read-only conversation named after this feed.',
};

/** Where the asker may send a feed, loaded only while a picker is shown. */
export function useDestinationChoices(enabled: boolean) {
  const { data, isError } = useQuery({
    queryKey: ['feed-destinations'],
    queryFn: () => feedsApi.destinationChoices(),
    enabled,
  });
  return { choices: data?.data, failed: isError };
}

const listOf = (choices: DestinationChoices | undefined, type: DestinationType) =>
  !choices ? [] : type === 'channel' ? choices.channels : type === 'person' ? choices.people : choices.teams;

/** The kinds of place the asker may choose from: those with something in them. */
export function kindsOf(choices: DestinationChoices | undefined): DestinationType[] {
  return (['channel', 'person', 'team'] as const).filter((t) => listOf(choices, t).length > 0);
}

/** A place chosen in a picker. */
export interface Chosen {
  type: DestinationType;
  id: string;
  name: string;
}

/**
 * One more place: the kind, then which one. What is already taken is left
 * out of the list.
 */
export function DestinationChooser({
  choices,
  taken,
  onChoose,
  label = 'Where it posts',
}: {
  choices: DestinationChoices | undefined;
  taken: Array<{ type: DestinationType; id: string }>;
  onChoose: (d: Chosen) => void;
  label?: string;
}) {
  const kinds = kindsOf(choices);
  const [picked, setPicked] = useState<DestinationType | null>(null);
  const type = picked && kinds.includes(picked) ? picked : (kinds[0] ?? 'channel');
  const options = useMemo<SelectOption[]>(() => {
    const used = new Set(taken.filter((t) => t.type === type).map((t) => t.id));
    return listOf(choices, type)
      .filter((c) => !used.has(c.id))
      .map((c) => {
        const shown = type === 'channel' ? `#${c.name}` : c.name;
        return { key: c.id, value: c.id, label: shown, facts: { primary: [shown], secondary: [c.email] } };
      });
  }, [choices, taken, type]);

  return (
    <div className="space-y-2">
      {kinds.length > 1 && (
        <div className="flex flex-wrap gap-x-3 gap-y-1 text-sm" role="radiogroup" aria-label="Kind of destination">
          {kinds.map((t) => (
            <label key={t} className="flex items-center gap-1.5">
              <input type="radio" name="feedDestinationType" checked={type === t} onChange={() => setPicked(t)} />
              {KIND_LABEL[t]}
            </label>
          ))}
        </div>
      )}
      <SearchSelect
        value=""
        onChange={(id) => {
          const c = listOf(choices, type).find((x) => x.id === id);
          if (c) onChoose({ type, id: c.id, name: c.name });
        }}
        options={options}
        placeholder={CHOOSE[type]}
        searchPlaceholder={SEARCH[type]}
        nobody="Nothing more to add"
        aria-label={label}
        className="w-full"
        disabled={!choices}
      />
      {KIND_HINT[type] && <p className="text-xs text-muted-foreground">{KIND_HINT[type]}</p>}
    </div>
  );
}

/** The places a new feed posts to, as removable chips. */
export function ChosenList({ chosen, onRemove, fixed }: { chosen: Chosen[]; onRemove: (d: Chosen) => void; fixed?: string }) {
  if (chosen.length === 0) return null;
  return (
    <ul className="flex flex-wrap gap-1.5" aria-label="Chosen destinations" data-testid="feed-chosen-destinations">
      {chosen.map((d) => (
        <li
          key={`${d.type}:${d.id}`}
          className="flex max-w-full items-center gap-1 rounded-full border border-border bg-muted/50 py-0.5 pl-2.5 pr-1 text-sm"
        >
          <span className="min-w-0 break-anywhere">{destinationLabel(d)}</span>
          {d.id === fixed ? (
            <span className="pr-1.5 text-xs text-muted-foreground">this channel</span>
          ) : (
            <IconButton
              type="button"
              size="sm"
              className="size-6 rounded-full text-muted-foreground hover:bg-muted [&_svg]:size-3.5"
              label={`Remove ${destinationLabel(d)}`}
              onClick={() => onRemove(d)}
            >
              <X aria-hidden="true" />
            </IconButton>
          )}
        </li>
      ))}
    </ul>
  );
}

/** Filters as the fields hold them: lists as typed text. */
export interface FilterText {
  failuresOnly: boolean;
  environments: string;
  branches: string;
  projects: string;
}

export const filterText = (f: FeedFilters): FilterText => ({
  failuresOnly: f.failuresOnly,
  environments: listText(f.environments),
  branches: listText(f.branches),
  projects: listText(f.projects),
});

export const filtersOf = (t: FilterText): FeedFilters => ({
  failuresOnly: t.failuresOnly,
  environments: parseList(t.environments),
  branches: parseList(t.branches),
  projects: parseList(t.projects),
});

/** Only failures, and the environments, projects and branches an event must name. */
export function FilterFields({ value, onChange, id }: { value: FilterText; onChange: (v: FilterText) => void; id: string }) {
  const filters = filtersOf(value);
  return (
    <div className="space-y-2" id={id}>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={value.failuresOnly} onChange={(e) => onChange({ ...value, failuresOnly: e.target.checked })} />
        Only failures
      </label>
      {(
        [
          ['Environments', 'Only these environments', 'environments', 'production, staging'],
          ['Projects', 'Only these projects', 'projects', 'billing-api, web'],
          ['Branches', 'Only these branches', 'branches', 'main, release/*'],
        ] as const
      ).map(([label, aria, key, placeholder]) => (
        <label key={key} className="block space-y-1 text-xs text-muted-foreground">
          {label}
          <Input
            value={value[key]}
            onChange={(e) => onChange({ ...value, [key]: e.target.value })}
            aria-label={aria}
            placeholder={placeholder}
          />
        </label>
      ))}
      {isFiltered(filters) && (
        <p className="text-xs text-muted-foreground" data-testid="feed-filter-summary">
          {filterSummary(filters)}. Events without that detail are not posted.
        </p>
      )}
    </div>
  );
}

export type DestinationDialogState =
  | { kind: 'add'; feed: Feed }
  | { kind: 'filters'; feed: Feed; destination: FeedDestination }
  | { kind: 'remove'; feed: Feed; destination: FeedDestination }
  | null;

/** Adding a destination to a feed, changing one's filters, or removing one. */
export function DestinationDialog({
  state,
  onClose,
  onDone,
}: {
  state: DestinationDialogState;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  if (!state) return null;
  if (state.kind === 'remove') return <RemoveDestination state={state} onClose={onClose} onDone={onDone} />;
  return <EditDestination key={state.kind} state={state} onClose={onClose} onDone={onDone} />;
}

function EditDestination({
  state,
  onClose,
  onDone,
}: {
  state: Exclude<DestinationDialogState, null | { kind: 'remove' }>;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const adding = state.kind === 'add';
  const { choices, failed } = useDestinationChoices(adding);
  const [chosen, setChosen] = useState<Chosen | null>(null);
  const [text, setText] = useState<FilterText>(filterText(adding ? emptyFilters : state.destination.filters));
  const taken = state.feed.destinations.map((d) => ({ type: d.type, id: d.targetId }));
  const nothingLeft = adding && !!choices && kindsOf(choices).every((t) => listOf(choices, t).every((c) => taken.some((x) => x.type === t && x.id === c.id)));

  const problem = !adding
    ? undefined
    : failed
      ? 'The places it may post to did not load. Close this and try again.'
      : !choices
        ? 'Loading the places it may post to.'
        : !chosen
          ? 'Choose where it posts too.'
          : undefined;

  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={adding ? `Add a destination to ${state.feed.name}` : `Filters for ${destinationLabel(state.destination)}`}
      description={
        adding
          ? 'Its address stays as it is. The new place gets events from now on.'
          : `Only here: they apply after the feed's own events and filters.`
      }
      submitLabel={adding ? 'Add destination' : 'Save filters'}
      disabledReason={problem}
      onSubmit={async () => {
        const filters = filtersOf(text);
        if (state.kind === 'add') {
          await feedsApi.addDestination(state.feed.id, {
            type: chosen!.type,
            id: chosen!.id,
            ...(isFiltered(filters) ? { filters } : {}),
          });
          onDone(`${state.feed.name} posts to ${destinationLabel(chosen!)} too.`);
        } else {
          await feedsApi.updateDestination(state.feed.id, state.destination.id, filters);
          onDone('Filters saved.');
        }
      }}
    >
      {adding && (
        <FormField name="destination" label="Also posts to">
          <div className="space-y-2" id="feed-add-destination">
            {nothingLeft ? (
              <p className="rounded-md border border-dashed border-border px-3 py-2 text-sm text-muted-foreground">
                It already posts everywhere you may send it.
              </p>
            ) : chosen ? (
              <ChosenList chosen={[chosen]} onRemove={() => setChosen(null)} />
            ) : (
              <DestinationChooser choices={choices} taken={taken} onChoose={setChosen} label="Also posts to" />
            )}
          </div>
        </FormField>
      )}
      <FormField
        name="filters"
        label={adding ? 'Only some events here' : 'Only some events'}
        hint="Leave empty to post here everything the feed posts. Branches may use * and ?, as in release/*."
      >
        <FilterFields id="feed-destination-filters" value={text} onChange={setText} />
      </FormField>
    </FormDialog>
  );
}

function RemoveDestination({
  state,
  onClose,
  onDone,
}: {
  state: { kind: 'remove'; feed: Feed; destination: FeedDestination };
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const where = destinationLabel(state.destination);
  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={`Stop posting ${state.feed.name} to ${where}?`}
      description={
        state.destination.type === 'channel'
          ? 'Messages it already posted there stay. The feed keeps its address and its other destinations.'
          : state.destination.type === 'team'
            ? 'Its members\u2019 conversations with the feed are archived, unless the feed still reaches them another way; one opens again the next time the feed posts to them. The feed keeps its address and its other destinations.'
            : 'Their conversation with the feed is archived, unless the feed still reaches them another way; it opens again the next time the feed posts to them. The feed keeps its address and its other destinations.'
      }
      submitLabel="Remove destination"
      destructive
      onSubmit={async () => {
        await feedsApi.removeDestination(state.feed.id, state.destination.id);
        onDone(`${state.feed.name} no longer posts to ${where}.`);
      }}
    />
  );
}
