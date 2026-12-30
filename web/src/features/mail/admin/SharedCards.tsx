import { useId, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AtSign, LoaderCircle, Pencil, Plus, Trash, UsersRound, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { apiErrorMessage, apiFieldErrors } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { GRANT_LABEL, aliasPeopleProblem, cleanLocalPart, type GrantInput, type GrantRole } from '../shared';
import {
  ALIASES_KEY,
  MAIL_DOMAINS_KEY,
  SHARED_KEY,
  TEAM_ADDRESSES_KEY,
  mailAdminApi,
  type MailAlias,
  type SharedInbox,
  type TeamAddress,
} from './api';
import { AddressField } from './MailboxesCard';
import { PeoplePicker, TeamBadge, useDirectory, type Choice } from './PeoplePicker';

/**
 * An address on a line of its own that, when it must wrap, wraps after the "@" rather than inside a
 * word; only a part too long for the line on its own is broken.
 */
function AddressLine({ address }: { address: string }) {
  return <span className="my-1 block font-mono text-foreground [overflow-wrap:anywhere]">{breakAfterAt(address)}</span>;
}

/** An address with a place to wrap right after its "@". */
function breakAfterAt(address: string): ReactNode {
  const at = address.lastIndexOf('@');
  if (at < 0) return address;
  return (
    <>
      {address.slice(0, at + 1)}
      <wbr />
      {address.slice(at + 1)}
    </>
  );
}

const selectClass =
  'h-9 shrink-0 rounded-md border border-input bg-background px-2 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-60';

/** The organization's verified domains, the primary first, to put after the local part of a new address. */
function useDomains() {
  const q = useQuery({ queryKey: MAIL_DOMAINS_KEY, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  const verified = useMemo(() => [...(q.data ?? [])].filter((d) => d.verified).sort((a, b) => Number(b.primary) - Number(a.primary)), [q.data]);
  return verified;
}

/** A card of one kind of address: a heading, its words, an Add button and the list. */
function ListCard({
  title,
  icon,
  words,
  onAdd,
  loading,
  error,
  empty,
  children,
}: {
  title: string;
  icon: ReactNode;
  words: string;
  onAdd: () => void;
  loading: boolean;
  error: string;
  empty: string | null;
  children: ReactNode;
}) {
  const titleId = useId();
  return (
    <Card role="region" aria-labelledby={titleId}>
      <CardHeader className="space-y-2 p-4 sm:p-6">
        <div className="flex items-start gap-3">
          <CardTitle id={titleId} className="flex min-w-0 flex-1 items-center gap-2 text-xl">
            {icon}
            {title}
          </CardTitle>
          <Button size="sm" className="shrink-0" onClick={onAdd}>
            <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
            Add
          </Button>
        </div>
        <p className="text-sm text-muted-foreground">{words}</p>
      </CardHeader>
      <CardContent className="space-y-3 p-4 pt-0 sm:p-6 sm:pt-0">
        {loading && <LoaderCircle role="img" className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {error && <p className="text-sm text-destructive">{error}</p>}
        {empty && <p className="text-sm text-muted-foreground">{empty}</p>}
        {children}
      </CardContent>
    </Card>
  );
}

function Row({ testid, children, actions }: { testid: string; children: ReactNode; actions: ReactNode }) {
  return (
    <li data-testid={testid} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-border p-3 sm:flex-nowrap">
      <div className="min-w-0 basis-full space-y-0.5 sm:basis-0 sm:flex-1">{children}</div>
      <div className="flex shrink-0 items-center gap-2">{actions}</div>
    </li>
  );
}

function IconButton({ label, onClick, children, text }: { label: string; onClick: () => void; children: ReactNode; text: string }) {
  return (
    <Button size="sm" variant="outline" className="shrink-0" aria-label={label} title={label} onClick={onClick}>
      {children}
      <span className="hidden sm:ml-2 sm:inline">{text}</span>
    </Button>
  );
}

/** The word under a name: who and how many may use a shared inbox. */
function grantsSentence(s: SharedInbox): string {
  const n = s.grants.length;
  if (n === 0) return 'Nobody can use it yet.';
  const reply = s.grants.filter((g) => g.role === 'reply').length;
  const who = n === 1 ? '1 person or team' : `${n} people and teams`;
  return reply === 0 ? `${who} can read it.` : `${who} can use it, ${reply} can reply.`;
}

// ── Shared inboxes ──────────────────────────────────────────────────────────

export function SharedInboxesCard() {
  const q = useQuery({ queryKey: SHARED_KEY, queryFn: mailAdminApi.shared });
  const [dialog, setDialog] = useState<null | { kind: 'edit'; row: SharedInbox | null } | { kind: 'grants'; row: SharedInbox } | { kind: 'delete'; row: SharedInbox }>(null);
  return (
    <>
      <ListCard
        title="Shared inboxes"
        icon={<UsersRound className="h-5 w-5" aria-hidden="true" />}
        words="An address like orders@ that a group reads together. Choose who can read it and who can also reply as it. Nobody is told about new mail until they switch it on for themselves."
        onAdd={() => setDialog({ kind: 'edit', row: null })}
        loading={q.isPending}
        error={q.isError ? apiErrorMessage(q.error, 'Could not load the shared inboxes.') : ''}
        empty={q.data?.length === 0 ? 'No shared inboxes yet.' : null}
      >
        {q.data && q.data.length > 0 && (
          <ul className="space-y-2" aria-label="Shared inboxes">
            {q.data.map((s) => (
              <Row
                key={s.id}
                testid="shared-row"
                actions={
                  <>
                    <IconButton label={`Who can use ${s.name}`} text="Access" onClick={() => setDialog({ kind: 'grants', row: s })}>
                      <UsersRound className="h-4 w-4" aria-hidden="true" />
                    </IconButton>
                    <IconButton label={`Edit ${s.name}`} text="Edit" onClick={() => setDialog({ kind: 'edit', row: s })}>
                      <Pencil className="h-4 w-4" aria-hidden="true" />
                    </IconButton>
                    <Button size="sm" variant="ghost" className="shrink-0 px-2 text-muted-foreground" aria-label={`Delete ${s.name}`} title={`Delete ${s.name}`} onClick={() => setDialog({ kind: 'delete', row: s })}>
                      <Trash className="h-4 w-4" aria-hidden="true" />
                    </Button>
                  </>
                }
              >
                <p className="truncate font-medium">{s.name}</p>
                <p className="font-mono text-xs [overflow-wrap:anywhere]">{breakAfterAt(s.address)}</p>
                <p className="text-xs text-muted-foreground">{grantsSentence(s)}</p>
                {s.inEngine === false && (
                  <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                    Waiting for the mail server
                  </p>
                )}
              </Row>
            ))}
          </ul>
        )}
      </ListCard>
      {dialog?.kind === 'edit' && <SharedDialog row={dialog.row} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'grants' && <GrantsDialog row={dialog.row} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'delete' && <DeleteDialog title={`Delete ${dialog.row.name}?`} words={`${dialog.row.address} stops delivering, and the people who used it lose it. Its mail is kept for 30 days.`} run={() => mailAdminApi.removeShared(dialog.row.id)} keys={[SHARED_KEY]} done={`${dialog.row.name} is deleted.`} onClose={() => setDialog(null)} />}
    </>
  );
}

/** The address of a new shared inbox, alias or team address: a local part and the domain after it. */
function useAddressInput() {
  const domains = useDomains();
  const [local, setLocal] = useState('');
  const [domainId, setDomainId] = useState('');
  const chosen = domainId || domains[0]?.id || '';
  const name = domains.find((d) => d.id === chosen)?.name ?? '';
  const part = cleanLocalPart(local);
  const field = (id: string, label: string, error: string, errorId: string, onChange: () => void, placeholder?: string) => (
    <AddressField
      id={id}
      label={label}
      placeholder={placeholder}
      value={local}
      onChange={(v) => {
        setLocal(v);
        onChange();
      }}
      domain={
        domains.length > 1 ? (
          <select
            aria-label="Domain"
            value={chosen}
            onChange={(e) => {
              setDomainId(e.target.value);
              onChange();
            }}
            className="-mx-1 max-w-full bg-transparent py-1 text-sm text-foreground outline-none"
          >
            {domains.map((d) => (
              <option key={d.id} value={d.id}>
                @{d.name}
              </option>
            ))}
          </select>
        ) : (
          `@${name || '...'}`
        )
      }
      error={error}
      errorId={errorId}
      autoFocus
    />
  );
  return { part, chosen, address: part && name ? `${part}@${name}` : '', ready: !!part && !!chosen, field };
}

function SharedDialog({ row, onClose }: { row: SharedInbox | null; onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const input = useAddressInput();
  const [name, setName] = useState(row?.name ?? '');
  const [error, setError] = useState('');
  const [nameError, setNameError] = useState('');
  const [busy, setBusy] = useState(false);
  const ids = { name: useId(), address: useId() };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    setNameError('');
    try {
      if (row) {
        await mailAdminApi.renameShared(row.id, name.trim());
        toast.success(`${name.trim()} is saved.`);
      } else {
        await mailAdminApi.makeShared({ address: input.address, localPart: input.part, domainId: input.chosen, name: name.trim() });
        toast.success(`${input.address} is made. Choose who can use it.`);
      }
      await qc.invalidateQueries({ queryKey: ['mail'] });
      onClose();
    } catch (err) {
      const fields = apiFieldErrors(err);
      setNameError(fields.name ?? '');
      setError(fields.localPart || fields.address || (fields.name ? '' : apiErrorMessage(err, 'Could not save the shared inbox.')));
    } finally {
      setBusy(false);
    }
  };

  const ok = name.trim() !== '' && (row ? name.trim() !== row.name : input.ready);
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{row ? `Edit ${row.name}` : 'Add a shared inbox'}</DialogTitle>
          <DialogDescription>
            {row ? (
              <>
                Its address is
                <AddressLine address={row.address} />
                and does not change.
              </>
            ) : (
              'Pick the address people write to and the name it shows in Mail.'
            )}
          </DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(e) => void (ok && save(e))}>
          {!row && (
            <div className="space-y-1.5">
              <Label htmlFor={ids.address}>Address</Label>
              {input.field(ids.address, 'Address', error, `${ids.address}-error`, () => setError(''), 'orders')}
            </div>
          )}
          <div className="space-y-1.5">
            <Label htmlFor={ids.name}>Name</Label>
            <Input id={ids.name} value={name} onChange={(e) => setName(e.target.value)} placeholder="Orders" maxLength={80} autoFocus={!!row} aria-invalid={nameError ? true : undefined} />
            {nameError && <p className="text-sm text-destructive">{nameError}</p>}
          </div>
          {row && error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter className="pt-2">
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !ok}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              {row ? 'Save' : 'Add'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

interface GrantRow {
  key: string;
  kind: 'user' | 'team';
  id: string;
  name: string;
  avatarUrl?: string | null;
  role: GrantRole;
}

/** "Who can use Orders": the people and teams with the inbox, each Read or Read and reply. */
function GrantsDialog({ row, onClose }: { row: SharedInbox; onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const dir = useDirectory();
  const [rows, setRows] = useState<GrantRow[]>(() =>
    row.grants.map((g) => ({
      key: g.userId ? `user:${g.userId}` : `team:${g.teamId}`,
      kind: g.userId ? 'user' : 'team',
      id: (g.userId ?? g.teamId) as string,
      name: g.name ?? '',
      role: g.role,
    }))
  );
  const [problem, setProblem] = useState('');
  const [busy, setBusy] = useState(false);
  const taken = useMemo(() => new Set(rows.map((r) => r.id)), [rows]);
  const nameOf = (r: GrantRow) => r.name || (r.kind === 'user' ? dir.people.find((p) => p.id === r.id)?.name : dir.teams.find((t) => t.id === r.id)?.name) || 'Unknown';
  const pictureOf = (id: string) => dir.people.find((p) => p.id === id)?.avatarUrl;

  const add = (c: Choice) => {
    setRows((now) => [...now, { key: `${c.kind}:${c.id}`, kind: c.kind, id: c.id, name: c.name, role: 'read' }]);
    setProblem('');
  };

  const save = async () => {
    setBusy(true);
    setProblem('');
    const grants: GrantInput[] = rows.map((r) => (r.kind === 'user' ? { userId: r.id, role: r.role } : { teamId: r.id, role: r.role }));
    try {
      await mailAdminApi.setGrants(row.id, grants);
      toast.success(`Who can use ${row.name} is saved.`);
      await qc.invalidateQueries({ queryKey: ['mail'] });
      onClose();
    } catch (err) {
      setProblem(apiErrorMessage(err, 'Could not save who can use it.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        className={cn(
          'flex max-h-[90vh] max-w-lg flex-col gap-0 overflow-hidden p-0',
          'max-sm:inset-0 max-sm:left-0 max-sm:top-0 max-sm:w-full max-sm:h-[100dvh] max-sm:max-h-none max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none max-sm:border-0'
        )}
      >
        <DialogHeader className="shrink-0 border-b border-border px-5 pb-4 pt-5 sm:px-6">
          <DialogTitle className="break-anywhere pr-8 text-lg leading-snug">Who can use {row.name}</DialogTitle>
          <DialogDescription>
            Everybody here sees <AddressLine address={row.address} /> in Mail. A team follows its members as they come and go.
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto overflow-x-hidden px-5 py-5 sm:px-6">
          <PeoplePicker label="Add people or teams" taken={taken} onPick={add} />
          <section aria-label="People and teams with access">
            {rows.length === 0 ? (
              <p className="text-sm text-muted-foreground">Nobody can use {row.name} yet.</p>
            ) : (
              <ul className="divide-y divide-border">
                {rows.map((r) => (
                  <li key={r.key} data-testid="grant-row" data-name={nameOf(r)} className="flex min-h-14 items-center gap-3 py-2">
                    {r.kind === 'user' ? <UserAvatar name={nameOf(r)} src={pictureOf(r.id)} className="h-9 w-9 shrink-0" decorative /> : <TeamBadge className="h-9 w-9" />}
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-medium leading-snug" title={nameOf(r)}>
                        {nameOf(r)}
                      </span>
                      {r.kind === 'team' && <span className="block truncate text-xs text-muted-foreground">Team</span>}
                    </span>
                    <select
                      aria-label={`Role for ${nameOf(r)}`}
                      value={r.role}
                      onChange={(e) => setRows((now) => now.map((x) => (x.key === r.key ? { ...x, role: e.target.value as GrantRole } : x)))}
                      className={cn(selectClass, 'max-sm:w-[8.5rem]')}
                    >
                      <option value="read">{GRANT_LABEL.read}</option>
                      <option value="reply">{GRANT_LABEL.reply}</option>
                    </select>
                    <button
                      type="button"
                      aria-label={`Remove ${nameOf(r)}`}
                      title="Remove"
                      onClick={() => setRows((now) => now.filter((x) => x.key !== r.key))}
                      className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <X className="h-4 w-4" aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
        <div className="shrink-0 space-y-3 border-t border-border px-5 py-4 sm:px-6">
          {problem && (
            <p role="alert" className="text-sm text-destructive">
              {problem}
            </p>
          )}
          <DialogFooter className="flex-row justify-end gap-2">
            <Button variant="outline" className="max-sm:flex-1" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button className="max-sm:flex-1" onClick={() => void save()} disabled={busy}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Save
            </Button>
          </DialogFooter>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function DeleteDialog({
  title,
  words,
  run,
  keys,
  done,
  onClose,
}: {
  title: string;
  words: string;
  run: () => Promise<unknown>;
  keys: ReadonlyArray<readonly string[]>;
  done: string;
  onClose: () => void;
}) {
  const toast = useToast();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const go = async () => {
    setBusy(true);
    setError('');
    try {
      await run();
      toast.success(done);
      await Promise.all(keys.map((k) => qc.invalidateQueries({ queryKey: [...k] })));
      onClose();
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not delete it.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent role="alertdialog" className="max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{words}</DialogDescription>
        </DialogHeader>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={() => void go()} disabled={busy}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// ── Aliases ─────────────────────────────────────────────────────────────────

export function AliasesCard() {
  const q = useQuery({ queryKey: ALIASES_KEY, queryFn: mailAdminApi.aliases });
  const [dialog, setDialog] = useState<null | { kind: 'edit'; row: MailAlias | null } | { kind: 'delete'; row: MailAlias }>(null);
  return (
    <>
      <ListCard
        title="Aliases"
        icon={<AtSign className="h-5 w-5" aria-hidden="true" />}
        words="An extra address that delivers a copy to one or more people, such as info@ to two people. Each gets it in their own Inbox."
        onAdd={() => setDialog({ kind: 'edit', row: null })}
        loading={q.isPending}
        error={q.isError ? apiErrorMessage(q.error, 'Could not load the aliases.') : ''}
        empty={q.data?.length === 0 ? 'No aliases yet.' : null}
      >
        {q.data && q.data.length > 0 && (
          <ul className="space-y-2" aria-label="Aliases">
            {q.data.map((a) => (
              <Row
                key={a.id}
                testid="alias-row"
                actions={
                  <>
                    <IconButton label={`Edit ${a.address}`} text="Edit" onClick={() => setDialog({ kind: 'edit', row: a })}>
                      <Pencil className="h-4 w-4" aria-hidden="true" />
                    </IconButton>
                    <Button size="sm" variant="ghost" className="shrink-0 px-2 text-muted-foreground" aria-label={`Delete ${a.address}`} title={`Delete ${a.address}`} onClick={() => setDialog({ kind: 'delete', row: a })}>
                      <Trash className="h-4 w-4" aria-hidden="true" />
                    </Button>
                  </>
                }
              >
                <p className="font-mono text-sm font-medium [overflow-wrap:anywhere]">{breakAfterAt(a.address)}</p>
                <p className="truncate text-xs text-muted-foreground">{a.people.map((p) => p.name || 'Unknown').join(', ') || 'Nobody'}</p>
              </Row>
            ))}
          </ul>
        )}
      </ListCard>
      {dialog?.kind === 'edit' && <AliasDialog row={dialog.row} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'delete' && <DeleteDialog title={`Delete ${dialog.row.address}?`} words="The address stops delivering. Mail already delivered stays where it is." run={() => mailAdminApi.removeAlias(dialog.row.id)} keys={[ALIASES_KEY]} done={`${dialog.row.address} is deleted.`} onClose={() => setDialog(null)} />}
    </>
  );
}

function AliasDialog({ row, onClose }: { row: MailAlias | null; onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const dir = useDirectory();
  const input = useAddressInput();
  const [people, setPeople] = useState<Array<{ id: string; name: string }>>(() => (row?.people ?? []).map((p) => ({ id: p.userId, name: p.name ?? '' })));
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const ids = { address: useId() };
  const taken = useMemo(() => new Set(people.map((p) => p.id)), [people]);
  const nameOf = (p: { id: string; name: string }) => p.name || dir.people.find((x) => x.id === p.id)?.name || 'Unknown';
  const problem = aliasPeopleProblem(people.map((p) => p.id));

  const save = async () => {
    setBusy(true);
    setError('');
    const userIds = people.map((p) => p.id);
    try {
      if (row) await mailAdminApi.setAlias(row.id, userIds);
      else await mailAdminApi.makeAlias({ address: input.address, localPart: input.part, domainId: input.chosen, userIds });
      toast.success(row ? `${row.address} is saved.` : `${input.address} is made.`);
      await qc.invalidateQueries({ queryKey: ['mail'] });
      onClose();
    } catch (err) {
      const fields = apiFieldErrors(err);
      setError(fields.localPart || fields.address || apiErrorMessage(err, 'Could not save the alias.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{row ? `Edit ${row.address}` : 'Add an alias'}</DialogTitle>
          <DialogDescription>
            {row ? (
              <>
                Everything sent to
                <AddressLine address={row.address} />
                is delivered to each person below.
              </>
            ) : (
              'Everything sent to this address is delivered to each person you add.'
            )}
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!problem && (row || input.ready)) void save();
          }}
        >
          {!row && (
            <div className="space-y-1.5">
              <Label htmlFor={ids.address}>Address</Label>
              {input.field(ids.address, 'Address', error, `${ids.address}-error`, () => setError(''), 'help')}
            </div>
          )}
          <div className="space-y-2">
            <Label>People</Label>
            <PeoplePicker label="Add people" teams={false} taken={taken} onPick={(c) => setPeople((now) => [...now, { id: c.id, name: c.name }])} autoFocus={!!row} />
            {people.length > 0 && (
              <ul className="flex flex-wrap gap-2" aria-label="People on this alias">
                {people.map((p) => (
                  <li key={p.id} data-testid="alias-person" className="flex max-w-full items-center gap-1.5 rounded-full border border-border bg-muted/50 py-1 pl-1 pr-1.5 text-sm">
                    <UserAvatar name={nameOf(p)} src={dir.people.find((x) => x.id === p.id)?.avatarUrl} className="h-6 w-6 shrink-0" fallbackClassName="text-[10px]" decorative />
                    <span className="min-w-0 truncate">{nameOf(p)}</span>
                    <button type="button" aria-label={`Remove ${nameOf(p)}`} onClick={() => setPeople((now) => now.filter((x) => x.id !== p.id))} className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground">
                      <X className="h-3.5 w-3.5" aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
          {row && error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter className="pt-2">
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !!problem || (!row && !input.ready)}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              {row ? 'Save' : 'Add'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ── Team addresses ──────────────────────────────────────────────────────────

export function TeamAddressesCard() {
  const q = useQuery({ queryKey: TEAM_ADDRESSES_KEY, queryFn: mailAdminApi.teamAddresses });
  const [dialog, setDialog] = useState<null | { kind: 'add' } | { kind: 'delete'; row: TeamAddress }>(null);
  return (
    <>
      <ListCard
        title="Team addresses"
        icon={<UsersRound className="h-5 w-5" aria-hidden="true" />}
        words="An address for a whole team, such as sales@. It reaches the team's members and its manager, and follows them as the team changes."
        onAdd={() => setDialog({ kind: 'add' })}
        loading={q.isPending}
        error={q.isError ? apiErrorMessage(q.error, 'Could not load the team addresses.') : ''}
        empty={q.data?.length === 0 ? 'No team addresses yet.' : null}
      >
        {q.data && q.data.length > 0 && (
          <ul className="space-y-2" aria-label="Team addresses">
            {q.data.map((t) => (
              <Row
                key={t.id}
                testid="team-address-row"
                actions={
                  <Button size="sm" variant="ghost" className="shrink-0 px-2 text-muted-foreground" aria-label={`Delete ${t.address}`} title={`Delete ${t.address}`} onClick={() => setDialog({ kind: 'delete', row: t })}>
                    <Trash className="h-4 w-4" aria-hidden="true" />
                  </Button>
                }
              >
                <p className="font-mono text-sm font-medium [overflow-wrap:anywhere]">{breakAfterAt(t.address)}</p>
                <p className="truncate text-xs text-muted-foreground">{t.teamActive !== false && t.teamName ? `Reaches the ${t.teamName} team` : `${t.teamName ? `The ${t.teamName} team is gone. ` : ''}No longer delivering`}</p>
              </Row>
            ))}
          </ul>
        )}
      </ListCard>
      {dialog?.kind === 'add' && <TeamAddressDialog onClose={() => setDialog(null)} />}
      {dialog?.kind === 'delete' && <DeleteDialog title={`Delete ${dialog.row.address}?`} words="The address stops delivering and stays reserved, so nobody else can take it. Senders are told it is no longer in use." run={() => mailAdminApi.removeTeamAddress(dialog.row.id)} keys={[TEAM_ADDRESSES_KEY]} done={`${dialog.row.address} is deleted.`} onClose={() => setDialog(null)} />}
    </>
  );
}

function TeamAddressDialog({ onClose }: { onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const dir = useDirectory();
  const input = useAddressInput();
  const [teamId, setTeamId] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const ids = { team: useId(), address: useId() };

  const save = async () => {
    setBusy(true);
    setError('');
    try {
      await mailAdminApi.makeTeamAddress({ address: input.address, localPart: input.part, domainId: input.chosen, teamId });
      toast.success(`${input.address} is made.`);
      await qc.invalidateQueries({ queryKey: ['mail'] });
      onClose();
    } catch (err) {
      const fields = apiFieldErrors(err);
      setError(fields.localPart || fields.address || apiErrorMessage(err, 'Could not make the team address.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add a team address</DialogTitle>
          <DialogDescription>Mail to this address reaches everybody in the team, and its manager.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (teamId && input.ready) void save();
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor={ids.team}>Team</Label>
            <select
              id={ids.team}
              value={teamId}
              onChange={(e) => setTeamId(e.target.value)}
              className="flex h-10 w-full rounded-md border border-input bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
            >
              <option value="">Choose a team</option>
              {dir.teams.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={ids.address}>Address</Label>
            {input.field(ids.address, 'Address', error, `${ids.address}-error`, () => setError(''), 'sales')}
          </div>
          <DialogFooter className="pt-2">
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !teamId || !input.ready}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Add
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
