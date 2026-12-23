import { useId, useMemo, useState, type KeyboardEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import { UsersRound } from 'lucide-react';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { orgApi } from '@/shared/api/client';
import { indexBy, personFacts, search, teamFacts } from '@/shared/utils/peopleSearch';
import { cn } from '@/shared/utils/cn';

interface Person {
  id: string;
  name: string;
  email?: string;
  avatarUrl?: string | null;
  jobTitle?: string;
  isActive?: boolean;
}

interface Team {
  id: string;
  name: string;
}

/** Whoever the picker offered and the person chose. */
export type Choice = { kind: 'user'; id: string; name: string; avatarUrl?: string | null } | { kind: 'team'; id: string; name: string };

type Offer = { kind: 'user'; person: Person } | { kind: 'team'; team: Team };

/** How many matches the picker offers at once; typing more narrows it. */
const MAX_MATCHES = 8;

/** The organization's active people and its teams, the way Drive's share dialog reads them. */
export function useDirectory() {
  const users = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const teams = useQuery({ queryKey: ['teams'], queryFn: () => orgApi.listTeams() });
  const people = useMemo(() => ((users.data?.data ?? []) as Person[]).filter((p) => p.isActive !== false), [users.data]);
  const groups = useMemo(() => (teams.data?.data ?? []) as Team[], [teams.data]);
  return { people, teams: groups };
}

export function TeamBadge({ className }: { className?: string }) {
  return (
    <span className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary', className)} aria-hidden="true">
      <UsersRound className="h-4 w-4" />
    </span>
  );
}

/**
 * The people-and-teams picker of Drive's share dialog: type a name, pick from
 * the matches with the mouse or the arrow keys and Enter. `teams` false offers
 * people only. What is in `taken` is not offered again.
 */
export function PeoplePicker({
  label,
  teams = true,
  taken,
  onPick,
  autoFocus,
}: {
  label: string;
  teams?: boolean;
  taken: Set<string>;
  onPick: (c: Choice) => void;
  autoFocus?: boolean;
}) {
  const dir = useDirectory();
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const listId = useId();
  const index = useMemo(
    () =>
      indexBy<Offer>(
        [...dir.people.map((person) => ({ kind: 'user', person }) as Offer), ...(teams ? dir.teams.map((team) => ({ kind: 'team', team }) as Offer) : [])],
        (c) => (c.kind === 'user' ? personFacts(c.person) : teamFacts(c.team))
      ),
    [dir.people, dir.teams, teams]
  );
  const matches = useMemo(() => {
    if (query.trim() === '') return [];
    return search(index, query)
      .filter((c) => !taken.has(c.kind === 'user' ? c.person.id : c.team.id))
      .slice(0, MAX_MATCHES);
  }, [index, query, taken]);
  const open = query.trim() !== '';

  const pick = (c: Offer) => {
    onPick(c.kind === 'user' ? { kind: 'user', id: c.person.id, name: c.person.name, avatarUrl: c.person.avatarUrl } : { kind: 'team', id: c.team.id, name: c.team.name });
    setQuery('');
    setActive(0);
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' && matches.length > 0) {
      e.preventDefault();
      setActive((a) => (a + 1) % matches.length);
    } else if (e.key === 'ArrowUp' && matches.length > 0) {
      e.preventDefault();
      setActive((a) => (a - 1 + matches.length) % matches.length);
    } else if (e.key === 'Enter') {
      // Enter inside a form must not submit it while a match is waiting.
      e.preventDefault();
      if (matches[active]) pick(matches[active]);
    } else if (e.key === 'Escape' && query !== '') {
      setQuery('');
    }
  };

  return (
    <div className="space-y-2">
      <input
        role="combobox"
        aria-label={label}
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open && matches[active] ? `${listId}-${active}` : undefined}
        data-escape-clears=""
        autoComplete="off"
        autoFocus={autoFocus}
        placeholder={label}
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
        }}
        onKeyDown={onKey}
        className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
      />
      {open && (
        <ul id={listId} role="listbox" aria-label="Matching people and teams" className="max-h-60 overflow-y-auto rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-sm">
          {matches.length === 0 ? (
            <li className="px-3 py-2.5 text-sm text-muted-foreground">Nobody by that name.</li>
          ) : (
            matches.map((c, i) => {
              const name = c.kind === 'user' ? c.person.name : c.team.name;
              const detail = c.kind === 'user' ? c.person.email || c.person.jobTitle || '' : 'Team';
              return (
                <li
                  key={c.kind === 'user' ? `u${c.person.id}` : `t${c.team.id}`}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={i === active}
                  onMouseDown={(e) => e.preventDefault()}
                  onMouseEnter={() => setActive(i)}
                  onClick={() => pick(c)}
                  className={cn('flex min-h-11 cursor-pointer items-center gap-3 rounded-sm px-2 py-1.5 text-sm', i === active && 'bg-accent text-accent-foreground')}
                >
                  {c.kind === 'user' ? <UserAvatar name={name} src={c.person.avatarUrl} className="h-8 w-8 shrink-0" decorative /> : <TeamBadge />}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">{name}</span>
                    {detail && <span className="block truncate text-xs text-muted-foreground">{detail}</span>}
                  </span>
                </li>
              );
            })
          )}
        </ul>
      )}
    </div>
  );
}
