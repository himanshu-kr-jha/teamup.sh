import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, LinkHorizontal, LoaderCircle, UsersRound, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Switch } from '@/shared/components/ui/switch';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { copyText } from '@/features/calls/copyLink';
import { useBranding } from '@/features/branding/useBranding';
import { orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { indexBy, personFacts, search, teamFacts } from '@/shared/utils/peopleSearch';
import { cn } from '@/shared/utils/cn';
import {
  driveApi,
  itemAddress,
  refreshDrive,
  sharingKey,
  type DriveItem,
  type GrantInput,
  type GrantRole,
  type LinkAccess,
} from './api';
import { grantRows, linkSwitchLabel, type ShareRow } from './sharing';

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

type Choice = { kind: 'user'; person: Person } | { kind: 'team'; team: Team };

/** How many matches the picker offers at once; typing more narrows it. */
const MAX_MATCHES = 8;

const selectClass =
  'h-9 shrink-0 rounded-md border border-input bg-background px-2 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-60';

/**
 * Who has access to an item and how, changed in one go: people and teams
 * added with the picker as viewers or editors, removed, the organization's
 * link switched on or off, and the item's address copied. What comes from a
 * folder above is shown greyed, and is changed on that folder. Nothing is
 * saved until Save. On a phone it is a full-screen sheet.
 */
export function ShareDialog({ item, onClose }: { item: DriveItem; onClose: () => void }) {
  const client = useQueryClient();
  const toast = useToast();
  const branding = useBranding();
  const { data, isError, refetch } = useQuery({
    queryKey: sharingKey(item.id),
    queryFn: async () => (await driveApi.sharing(item.id)).data,
    retry: false,
  });
  const { data: usersData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const { data: teamsData } = useQuery({ queryKey: ['teams'], queryFn: () => orgApi.listTeams() });

  // What is shown is a draft of the item's own sharing until Save.
  const [rows, setRows] = useState<ShareRow[] | null>(null);
  const [link, setLink] = useState<LinkAccess>('none');
  useEffect(() => {
    if (data && rows === null) {
      setRows(grantRows(data.grants));
      setLink(data.linkAccess);
    }
  }, [data, rows]);

  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const [copied, setCopied] = useState(false);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();

  const people = useMemo(
    () => ((usersData?.data ?? []) as Person[]).filter((p) => p.isActive !== false),
    [usersData]
  );
  const teams = useMemo(() => (teamsData?.data ?? []) as Team[], [teamsData]);
  const index = useMemo(
    () =>
      indexBy<Choice>(
        [...people.map((person) => ({ kind: 'user', person }) as Choice), ...teams.map((team) => ({ kind: 'team', team }) as Choice)],
        (c) => (c.kind === 'user' ? personFacts(c.person) : teamFacts(c.team))
      ),
    [people, teams]
  );
  const taken = useMemo(() => {
    const ids = new Set((rows ?? []).filter((r) => !r.inherited).map((r) => r.id));
    if (data?.owner.id) ids.add(data.owner.id);
    return ids;
  }, [rows, data]);
  const matches = useMemo(() => {
    if (query.trim() === '') return [];
    return search(index, query)
      .filter((c) => !taken.has(c.kind === 'user' ? c.person.id : c.team.id))
      .slice(0, MAX_MATCHES);
  }, [index, query, taken]);
  const listOpen = query.trim() !== '';

  const add = (c: Choice) => {
    const row: ShareRow =
      c.kind === 'user'
        ? { key: `user:${c.person.id}`, kind: 'user', id: c.person.id, name: c.person.name, role: 'viewer', inherited: false, from: null }
        : { key: `team:${c.team.id}`, kind: 'team', id: c.team.id, name: c.team.name, role: 'viewer', inherited: false, from: null };
    setRows((now) => [...(now ?? []).filter((r) => r.inherited || r.key !== row.key), row]);
    setQuery('');
    setActive(0);
    setProblem(null);
    inputRef.current?.focus();
  };

  const onPickerKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' && matches.length > 0) {
      e.preventDefault();
      setActive((a) => (a + 1) % matches.length);
    } else if (e.key === 'ArrowUp' && matches.length > 0) {
      e.preventDefault();
      setActive((a) => (a - 1 + matches.length) % matches.length);
    } else if (e.key === 'Enter' && matches[active]) {
      e.preventDefault();
      add(matches[active]);
    } else if (e.key === 'Escape' && query !== '') {
      setQuery('');
    }
  };

  const setRole = (key: string, role: GrantRole) =>
    setRows((now) => (now ?? []).map((r) => (r.key === key && !r.inherited ? { ...r, role } : r)));
  const remove = (key: string) => setRows((now) => (now ?? []).filter((r) => r.inherited || r.key !== key));

  const copy = async () => {
    if (await copyText(itemAddress(item))) setCopied(true);
    else toast.error('Could not copy the link. Copy it from the address bar once it is open.');
  };
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 4000);
    return () => clearTimeout(t);
  }, [copied]);

  const save = async () => {
    if (!rows) return;
    setSaving(true);
    setProblem(null);
    const grants: GrantInput[] = rows
      .filter((r) => !r.inherited)
      .map((r) => (r.kind === 'user' ? { userId: r.id, role: r.role } : { teamId: r.id, role: r.role }));
    try {
      const { data: saved } = await driveApi.setSharing(item.id, grants, link);
      client.setQueryData(sharingKey(item.id), saved);
      await refreshDrive(client);
      onClose();
    } catch (err) {
      setProblem(apiErrorMessage(err, 'Could not save who has access.'));
    } finally {
      setSaving(false);
    }
  };

  const org = branding?.name?.trim() || 'your organization';
  const pictureOf = (id: string) => people.find((p) => p.id === id)?.avatarUrl;
  const own = (rows ?? []).filter((r) => !r.inherited);
  const inherited = (rows ?? []).filter((r) => r.inherited);
  const kindWord = item.kind === 'folder' ? 'folder' : 'file';

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        className={cn(
          'flex max-h-[90vh] max-w-lg flex-col gap-0 overflow-hidden p-0',
          // A phone gets the whole screen: a sheet, with its buttons always at the foot.
          'max-sm:inset-0 max-sm:left-0 max-sm:top-0 max-sm:w-full max-sm:h-[100dvh] max-sm:max-h-none max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none max-sm:border-0'
        )}
      >
        <DialogHeader className="shrink-0 border-b border-border px-5 pb-4 pt-5 sm:px-6">
          <DialogTitle className="break-anywhere pr-8 text-lg leading-snug">Share {item.name}</DialogTitle>
          <DialogDescription>
            {item.kind === 'folder'
              ? 'People and teams you add can open the folder and everything in it.'
              : 'People and teams you add can open the file.'}
          </DialogDescription>
        </DialogHeader>

        <div className="min-h-0 flex-1 space-y-6 overflow-y-auto overflow-x-hidden px-5 py-5 sm:px-6">
          {isError ? (
            <div className="flex flex-col items-center gap-3 py-8 text-center">
              <p className="text-sm text-muted-foreground">Could not load who has access.</p>
              <Button variant="outline" onClick={() => void refetch()}>
                Try again
              </Button>
            </div>
          ) : !data || !rows ? (
            <div className="flex justify-center py-10">
              <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
            </div>
          ) : (
            <>
              <div className="space-y-2">
                <input
                  ref={inputRef}
                  role="combobox"
                  aria-label="Add people or teams"
                  aria-expanded={listOpen}
                  aria-controls={listId}
                  aria-autocomplete="list"
                  aria-activedescendant={listOpen && matches[active] ? `${listId}-${active}` : undefined}
                  data-escape-clears=""
                  autoComplete="off"
                  placeholder="Add people or teams"
                  value={query}
                  onChange={(e) => {
                    setQuery(e.target.value);
                    setActive(0);
                  }}
                  onKeyDown={onPickerKey}
                  className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
                />
                {listOpen && (
                  <ul
                    id={listId}
                    role="listbox"
                    aria-label="Matching people and teams"
                    className="max-h-72 overflow-y-auto rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-sm"
                  >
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
                            onClick={() => add(c)}
                            className={cn(
                              'flex min-h-11 cursor-pointer items-center gap-3 rounded-sm px-2 py-1.5 text-sm',
                              i === active && 'bg-accent text-accent-foreground'
                            )}
                          >
                            {c.kind === 'user' ? (
                              <UserAvatar name={name} src={c.person.avatarUrl} className="h-8 w-8 shrink-0" decorative />
                            ) : (
                              <TeamBadge />
                            )}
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

              <section aria-labelledby={`${listId}-who`} className="space-y-1">
                <h3 id={`${listId}-who`} className="text-sm font-medium">
                  People with access
                </h3>
                <ul className="divide-y divide-border">
                  <li data-testid="share-owner" className="flex min-h-14 items-center gap-3 py-2">
                    <UserAvatar name={data.owner.name} src={pictureOf(data.owner.id)} className="h-9 w-9 shrink-0" decorative />
                    <span className="min-w-0 flex-1 truncate text-sm font-medium">{data.owner.name}</span>
                    <span className="shrink-0 px-2 text-sm text-muted-foreground">Owner</span>
                  </li>
                  {own.map((r) => (
                    <GrantLine key={r.key} row={r} picture={r.kind === 'user' ? pictureOf(r.id) : undefined}>
                      <select
                        aria-label={`Role for ${r.name}`}
                        value={r.role}
                        onChange={(e) => setRole(r.key, e.target.value as GrantRole)}
                        className={selectClass}
                      >
                        <option value="viewer">Viewer</option>
                        <option value="editor">Editor</option>
                      </select>
                      <button
                        type="button"
                        aria-label={`Remove ${r.name}`}
                        title="Remove"
                        onClick={() => remove(r.key)}
                        className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <X className="h-4 w-4" aria-hidden="true" />
                      </button>
                    </GrantLine>
                  ))}
                  {inherited.map((r) => (
                    <GrantLine key={r.key} row={r} picture={r.kind === 'user' ? pictureOf(r.id) : undefined}>
                      <select aria-label={`Role for ${r.name}`} value={r.role} disabled className={selectClass}>
                        <option value="viewer">Viewer</option>
                        <option value="editor">Editor</option>
                      </select>
                      {/* Where a Remove button would be, so the roles line up. */}
                      <span className="w-9 shrink-0" aria-hidden="true" />
                    </GrantLine>
                  ))}
                </ul>
                {own.length === 0 && inherited.length === 0 && (
                  <p className="pt-1 text-sm text-muted-foreground">Only the owner has access to this {kindWord} so far.</p>
                )}
              </section>

              <section className="space-y-3 rounded-lg border border-border p-4">
                <div className="flex items-start gap-3">
                  <LinkHorizontal className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <div className="min-w-0 flex-1 space-y-1">
                    <label htmlFor={`${listId}-link`} className="block cursor-pointer text-sm font-medium leading-snug">
                      {linkSwitchLabel(org)}
                    </label>
                    <p className="text-xs text-muted-foreground">
                      {item.kind === 'folder'
                        ? 'They can open it and everything in it, but not change anything. It is not added to their Shared with me.'
                        : 'They can open it, but not change it. It is not added to their Shared with me.'}
                    </p>
                  </div>
                  <Switch
                    id={`${listId}-link`}
                    aria-label={linkSwitchLabel(org)}
                    checked={link === 'viewer'}
                    onCheckedChange={(on) => setLink(on ? 'viewer' : 'none')}
                  />
                </div>
                <div className="flex flex-wrap items-center gap-3 pl-7">
                  <Button variant="outline" size="sm" className="h-9" onClick={() => void copy()}>
                    <LinkHorizontal className="mr-2 h-4 w-4" aria-hidden="true" />
                    Copy link
                  </Button>
                  <span role="status" className="flex items-center gap-1.5 text-sm text-muted-foreground">
                    {copied && (
                      <>
                        <Check className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                        Link copied.
                      </>
                    )}
                  </span>
                </div>
              </section>
            </>
          )}
        </div>

        <div className="shrink-0 space-y-3 border-t border-border px-5 py-4 sm:px-6">
          {problem && (
            <p role="alert" className="text-sm text-destructive">
              {problem}
            </p>
          )}
          <DialogFooter className="flex-row justify-end gap-2">
            <Button variant="outline" className="max-sm:flex-1" onClick={onClose}>
              Cancel
            </Button>
            <Button className="max-sm:flex-1" onClick={() => void save()} disabled={saving || !rows}>
              {saving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Save
            </Button>
          </DialogFooter>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function TeamBadge() {
  return (
    <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary" aria-hidden="true">
      <UsersRound className="h-4 w-4" />
    </span>
  );
}

/** One person or team with access: who, what kind, and the controls beside them. */
function GrantLine({ row, picture, children }: { row: ShareRow; picture?: string | null; children: ReactNode }) {
  const detail = row.inherited && row.from ? `from ${row.from}` : row.kind === 'team' ? 'Team' : '';
  return (
    <li
      data-testid="share-row"
      data-name={row.name}
      data-inherited={row.inherited ? 'true' : undefined}
      className={cn('flex min-h-14 items-center gap-3 py-2', row.inherited && 'text-muted-foreground')}
    >
      {row.kind === 'user' ? (
        <UserAvatar name={row.name} src={picture} className={cn('h-9 w-9 shrink-0', row.inherited && 'opacity-60')} decorative />
      ) : (
        <span className={cn('flex h-9 w-9 shrink-0 items-center justify-center', row.inherited && 'opacity-60')}>
          <TeamBadge />
        </span>
      )}
      <span className="min-w-0 flex-1">
        <span className={cn('block truncate text-sm font-medium', !row.inherited && 'text-foreground')} title={row.name}>
          {row.name}
        </span>
        {detail && <span className="block truncate text-xs text-muted-foreground">{detail}</span>}
      </span>
      {children}
    </li>
  );
}
