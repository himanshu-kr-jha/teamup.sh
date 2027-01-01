import { useEffect, useId, useMemo, useState, type ChangeEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleCheck, Circle, CircleDashed, LoaderCircle, Plus, TriangleExclamationPoint } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { useToast } from '@/shared/hooks/useToast';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { formatBytes } from '@/features/storage/storage';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { MAIL_DOMAINS_KEY, mailAdminApi } from './api';
import { IMPORT_KEYS, importApi, useImports } from '../importApi';
import { importIsLive, importStateTone, type MailImport } from '../importForm';
import { mailError } from '../readApi';
import {
  PROVIDER_NAMES,
  connectionFormProblem,
  connectionKey,
  emptyConnectionForm,
  movingChecklist,
  startLabel,
  throughConnection,
  type ConnectionCheck,
  type ConnectionForm,
  type ImportConnection,
  type ImportPerson,
  type Provider,
} from './importOrg';

const TONE = {
  good: 'text-green-700 dark:text-green-400',
  warn: 'text-amber-700 dark:text-amber-400',
  bad: 'text-destructive',
  busy: 'text-foreground',
  idle: 'text-muted-foreground',
} as const;

/**
 * Organization, Mail, "Bring mail from Google or Microsoft" (mail.manage):
 * connect the organization's old Google Workspace or Microsoft 365 once with
 * its own key, match people to their old addresses and copy everybody's mail
 * at once. The administrator sees counts only, never subjects; each person is
 * told in TeamUp when copying into their mailbox starts and ends.
 */
export function ImportOrgCard() {
  const client = useQueryClient();
  const { on } = useWebSocket();
  const connections = useQuery({ queryKey: IMPORT_KEYS.connections, queryFn: importApi.connections, retry: false });
  const people = useQuery({ queryKey: IMPORT_KEYS.people, queryFn: importApi.people, retry: false });
  const imports = useImports(true);
  const domains = useQuery({ queryKey: MAIL_DOMAINS_KEY, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  const [adding, setAdding] = useState(false);

  useEffect(() => on('mail.import', () => void client.invalidateQueries({ queryKey: IMPORT_KEYS.all })), [on, client]);

  const conns = connections.data ?? [];
  const copies = useMemo(() => (imports.data ?? []).filter(throughConnection), [imports.data]);
  const steps = movingChecklist({
    domainChecks: (domains.data ?? []).map((d) => d.checks),
    connections: conns.length,
    imports: copies,
  });

  return (
    <Card data-testid="mail-import-org">
      <CardHeader>
        <CardTitle>Bring mail from Google or Microsoft</CardTitle>
        <p className="text-sm text-muted-foreground">
          Connect your old Google Workspace or Microsoft 365 once and copy everybody&apos;s mail at once. You see counts only, never
          what the mail says, and each person is told when copying into their mailbox starts and ends.
        </p>
      </CardHeader>
      <CardContent className="space-y-6">
        <section className="space-y-3" aria-labelledby="import-connections">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 id="import-connections" className="text-sm font-semibold">
              Connections
            </h3>
            {!adding && (
              <Button size="sm" variant="outline" onClick={() => setAdding(true)}>
                <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
                Add connection
              </Button>
            )}
          </div>
          {connections.isPending && <LoaderCircle role="img" aria-label="Loading" className="h-4 w-4 animate-spin text-muted-foreground" />}
          {connections.isError && <p className="text-sm text-destructive">{mailError(connections.error, 'Could not load the connections.')}</p>}
          {connections.isSuccess && conns.length === 0 && !adding && (
            <p className="text-sm text-muted-foreground">No connection yet. People can still bring their own mail in Settings.</p>
          )}
          {adding && <AddConnection onDone={() => setAdding(false)} />}
          {conns.length > 0 && (
            <ul className="space-y-2">
              {conns.map((c) => (
                <ConnectionRow key={c.id} conn={c} />
              ))}
            </ul>
          )}
        </section>

        {conns.length > 0 && <CopyForPeople conns={conns} people={people.data ?? []} copies={copies} />}

        {copies.length > 0 && <BulkProgress copies={copies} people={people.data ?? []} conns={conns} />}

        <section className="space-y-2" aria-labelledby="moving-checklist">
          <h3 id="moving-checklist" className="text-sm font-semibold">
            Moving to TeamUp Mail
          </h3>
          <ol className="space-y-2" data-testid="mail-moving-checklist">
            {steps.map((s, i) => (
              <li key={s.title} className="flex gap-2 text-sm" data-done={s.done === null ? 'unchecked' : String(s.done)}>
                {s.done === true ? (
                  <CircleCheck className="mt-0.5 h-4 w-4 shrink-0 text-green-600 dark:text-green-400" aria-label="Done" />
                ) : s.done === false ? (
                  <Circle className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-label="Not yet" />
                ) : (
                  <CircleDashed className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-label="Yours to check" />
                )}
                <span className="min-w-0">
                  <span className="font-medium">
                    {i + 1}. {s.title}
                  </span>
                  <span className="block text-muted-foreground">{s.detail}</span>
                </span>
              </li>
            ))}
          </ol>
        </section>
      </CardContent>
    </Card>
  );
}

const GUIDE: Record<Provider, string[]> = {
  google_workspace: [
    'In the Google Cloud console, make a project owned by your organization, a service account in it, and a JSON key for it. A newer organization may refuse service account keys by policy; allow them for this one project.',
    "In the Google Admin console, Security, Access and data control, API controls, Manage domain-wide delegation: add the service account's client ID with the scope https://www.googleapis.com/auth/gmail.imap_admin. It can take up to 24 hours to work.",
    'Check that IMAP is allowed for the users (Apps, Google Workspace, Gmail, End user access).',
    'Upload the JSON key here, then press Test with one old address.',
  ],
  microsoft_365: [
    'In the Entra admin center, App registrations, New registration: "Accounts in this organizational directory only", no redirect URI.',
    'API permissions: Microsoft Graph, Application permissions, Mail.Read only; remove User.Read; Grant admin consent.',
    'Certificates and secrets: make a client secret, then copy the tenant ID, the application ID and the secret here.',
    'Recommended: limit the app to the mailboxes being moved with an application access policy, so the secret cannot read anybody else’s mail.',
  ],
};

function AddConnection({ onDone }: { onDone: () => void }) {
  const client = useQueryClient();
  const toast = useToast();
  const [form, setForm] = useState<ConnectionForm>(emptyConnectionForm('google_workspace'));
  const [fileName, setFileName] = useState('');
  const [tried, setTried] = useState(false);
  const ids = { label: useId(), key: useId(), tenant: useId(), client: useId(), secret: useId() };
  const problem = connectionFormProblem(form);
  const add = useMutation({
    mutationFn: () => importApi.addConnection({ provider: form.provider, label: form.label.trim(), key: connectionKey(form) }),
    onSuccess: () => {
      toast.success('Connection added. Press Test with one old address.');
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.connections });
      onDone();
    },
    onError: (err) => toast.error(mailError(err, 'Could not add the connection.')),
  });
  const set = (patch: Partial<ConnectionForm>) => setForm((f) => ({ ...f, ...patch }));
  const pickFile = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setFileName(file.name);
    set({ keyText: file.size > 64 * 1024 ? '' : await file.text() });
  };

  return (
    <form
      className="space-y-4 rounded-md border p-3 sm:p-4"
      onSubmit={(e) => {
        e.preventDefault();
        setTried(true);
        if (!problem) add.mutate();
      }}
    >
      <div role="radiogroup" aria-label="Provider" className="grid gap-2 sm:grid-cols-2">
        {(Object.keys(PROVIDER_NAMES) as Provider[]).map((p) => (
          <button
            key={p}
            type="button"
            role="radio"
            aria-checked={form.provider === p}
            onClick={() => setForm({ ...emptyConnectionForm(p), label: form.label })}
            className={cn(
              'rounded-md border px-3 py-2 text-left text-sm font-medium transition-colors',
              form.provider === p ? 'border-primary bg-primary/10' : 'hover:bg-muted',
            )}
          >
            {PROVIDER_NAMES[p]}
          </button>
        ))}
      </div>
      <ol className="list-decimal space-y-1 pl-5 text-sm text-muted-foreground">
        {GUIDE[form.provider].map((g) => (
          <li key={g} className="break-words">
            {g}
          </li>
        ))}
      </ol>
      <div className="space-y-1.5">
        <Label htmlFor={ids.label}>Name</Label>
        <Input id={ids.label} value={form.label} maxLength={100} placeholder="Old Google Workspace" onChange={(e) => set({ label: e.target.value })} />
      </div>
      {form.provider === 'google_workspace' ? (
        <div className="space-y-1.5">
          <Label htmlFor={ids.key}>Service account key</Label>
          <Input id={ids.key} type="file" accept="application/json,.json" onChange={(e) => void pickFile(e)} />
          {fileName && <p className="break-all text-xs text-muted-foreground">{fileName}</p>}
        </div>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor={ids.tenant}>Tenant ID</Label>
            <Input id={ids.tenant} value={form.tenantId} autoComplete="off" onChange={(e) => set({ tenantId: e.target.value })} />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={ids.client}>Application ID</Label>
            <Input id={ids.client} value={form.clientId} autoComplete="off" onChange={(e) => set({ clientId: e.target.value })} />
          </div>
          <div className="space-y-1.5 sm:col-span-2">
            <Label htmlFor={ids.secret}>Client secret</Label>
            <Input
              id={ids.secret}
              type="password"
              autoComplete="new-password"
              value={form.clientSecret}
              onChange={(e) => set({ clientSecret: e.target.value })}
            />
          </div>
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        The key is kept encrypted, used only to copy mail into TeamUp, and never shown again. It stays until you remove the connection.
      </p>
      {tried && problem && (
        <p role="alert" className="text-sm text-destructive">
          {problem}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" disabled={add.isPending}>
          {add.isPending && <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" />}
          Add
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={onDone}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function ConnectionRow({ conn }: { conn: ImportConnection }) {
  const client = useQueryClient();
  const toast = useToast();
  const addressId = useId();
  const [address, setAddress] = useState('');
  const [result, setResult] = useState<ConnectionCheck | null>(null);
  const [confirming, setConfirming] = useState(false);
  const test = useMutation({
    mutationFn: () => importApi.testConnection(conn.id, address.trim()),
    onSuccess: (r) => {
      setResult(r);
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.connections });
    },
    onError: (err) => toast.error(mailError(err, 'Could not test the connection.')),
  });
  const remove = useMutation({
    mutationFn: () => importApi.removeConnection(conn.id),
    onSuccess: () => {
      toast.success('Connection removed. Delete the service account or app registration on the old side too.');
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.connections });
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
    },
    onError: (err) => toast.error(mailError(err, 'Could not remove the connection.')),
  });

  return (
    <li className="space-y-3 rounded-md border p-3" data-testid="mail-import-connection">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <span className="min-w-0 break-words text-sm font-medium">{conn.label}</span>
        <span className="text-xs text-muted-foreground">
          {PROVIDER_NAMES[conn.provider]} · {conn.checkedAt ? `checked ${formatRelativeTime(conn.checkedAt)}` : 'not tested yet'}
        </span>
      </div>
      {conn.checkError && !result && <p className="text-sm text-amber-700 dark:text-amber-400">{conn.checkError}</p>}
      {conn.remind && (
        <p role="status" className="flex items-start gap-2 text-sm text-amber-700 dark:text-amber-400">
          <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          <span>The copies through this connection ended over 30 days ago. Once the old subscription is cancelled, remove it.</span>
        </p>
      )}
      <form
        className="flex flex-wrap items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (address.includes('@')) test.mutate();
        }}
      >
        <div className="min-w-0 flex-1 space-y-1.5">
          <Label htmlFor={addressId}>Old address to test</Label>
          <Input id={addressId} type="email" value={address} placeholder="name@old-domain.com" onChange={(e) => setAddress(e.target.value)} />
        </div>
        <Button type="submit" size="sm" variant="outline" disabled={test.isPending || !address.includes('@')}>
          {test.isPending && <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" />}
          Test
        </Button>
      </form>
      {result && (
        <div className="space-y-1 text-sm" data-testid="mail-import-test" data-ok={String(result.ok)}>
          {result.ok ? (
            <>
              <p className="font-medium">
                {result.count.toLocaleString('en-US')} {result.count === 1 ? 'message' : 'messages'}
                {result.bytes > 0 ? `, ${formatBytes(result.bytes)}` : ''}.
              </p>
              <ul className="flex flex-wrap gap-1.5">
                {result.folders.map((f) => (
                  <li key={f.name} className="max-w-full break-all rounded bg-muted px-2 py-0.5 text-xs">
                    {f.name}
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <p className="text-destructive">{result.error}</p>
          )}
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        {!confirming ? (
          <Button size="sm" variant="ghost" onClick={() => setConfirming(true)}>
            Remove connection
          </Button>
        ) : (
          <>
            <span className="w-full text-sm">
              {conn.live > 0
                ? `${conn.live} ${conn.live === 1 ? 'copy has' : 'copies have'} not ended and will wait for you. Remove the key?`
                : 'Remove the key from TeamUp?'}
            </span>
            <Button size="sm" variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate()}>
              Remove
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setConfirming(false)}>
              Keep it
            </Button>
          </>
        )}
      </div>
    </li>
  );
}

function CopyForPeople({ conns, people, copies }: { conns: ImportConnection[]; people: ImportPerson[]; copies: MailImport[] }) {
  const client = useQueryClient();
  const toast = useToast();
  const [connId, setConnId] = useState(conns[0].id);
  const [ticked, setTicked] = useState<Record<string, boolean>>({});
  const [addresses, setAddresses] = useState<Record<string, string>>({});
  const [trash, setTrash] = useState(false);
  const [markRead, setMarkRead] = useState(false);
  const connSelect = useId();
  const listId = useId();
  const conn = conns.find((c) => c.id === connId) ?? conns[0];
  const busy = new Set(copies.filter((im) => importIsLive(im.state) || im.state === 'needs_you').map((im) => im.mailboxId));
  const chosen = people.filter((p) => ticked[p.userId] && !busy.has(p.mailboxId));
  const addressOf = (p: ImportPerson) => (addresses[p.userId] ?? p.suggested).trim();
  const missing = chosen.find((p) => !addressOf(p).includes('@'));
  const start = useMutation({
    mutationFn: () =>
      importApi.bulk({
        connectionId: conn.id,
        people: chosen.map((p) => ({ userId: p.userId, sourceAddress: addressOf(p) })),
        options: { trash, markRead },
      }),
    onSuccess: (list) => {
      toast.success(`Copying started for ${list.length} ${list.length === 1 ? 'person' : 'people'}.`);
      setTicked({});
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.connections });
    },
    onError: (err) => toast.error(mailError(err, 'Could not start copying the mail.')),
  });

  return (
    <section className="space-y-3" aria-labelledby="copy-for-people">
      <h3 id="copy-for-people" className="text-sm font-semibold">
        Copy mail for people
      </h3>
      {conns.length > 1 && (
        <div className="space-y-1.5">
          <Label htmlFor={connSelect}>Through</Label>
          <select
            id={connSelect}
            className="h-9 w-full rounded-md border bg-background px-2 text-sm"
            value={conn.id}
            onChange={(e) => setConnId(e.target.value)}
          >
            {conns.map((c) => (
              <option key={c.id} value={c.id}>
                {c.label} ({PROVIDER_NAMES[c.provider]})
              </option>
            ))}
          </select>
        </div>
      )}
      {people.length === 0 ? (
        <p className="text-sm text-muted-foreground">Nobody has a mailbox yet. Make the mailboxes first.</p>
      ) : (
        <ul className="divide-y rounded-md border" data-testid="mail-import-people">
          {people.map((p) => (
            <PersonRow
              key={p.userId}
              person={p}
              listId={`${listId}-${p.userId}`}
              busy={busy.has(p.mailboxId)}
              ticked={!!ticked[p.userId]}
              address={addresses[p.userId] ?? p.suggested}
              onTick={(v) => setTicked((t) => ({ ...t, [p.userId]: v }))}
              onAddress={(v) => setAddresses((a) => ({ ...a, [p.userId]: v }))}
            />
          ))}
        </ul>
      )}
      <div className="flex flex-wrap gap-x-4 gap-y-2">
        <Tick label="Also bring Trash" checked={trash} onChange={setTrash} />
        <Tick label="Mark everything as read" checked={markRead} onChange={setMarkRead} />
      </div>
      {missing && <p className="text-sm text-destructive">Type the old address for {missing.name}.</p>}
      <Button size="sm" disabled={chosen.length === 0 || !!missing || start.isPending} onClick={() => start.mutate()}>
        {start.isPending && <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" />}
        {startLabel(chosen.length)}
      </Button>
    </section>
  );
}

function PersonRow(props: {
  person: ImportPerson;
  listId: string;
  busy: boolean;
  ticked: boolean;
  address: string;
  onTick: (v: boolean) => void;
  onAddress: (v: string) => void;
}) {
  const { person: p } = props;
  const tickId = useId();
  const addressId = useId();
  return (
    <li className="grid gap-2 p-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)] sm:items-center">
      <div className="flex min-w-0 items-center gap-2">
        <input
          id={tickId}
          type="checkbox"
          className="h-4 w-4 shrink-0 accent-primary"
          aria-label={`Copy mail for ${p.name}`}
          checked={props.ticked && !props.busy}
          disabled={props.busy}
          onChange={(e) => props.onTick(e.target.checked)}
        />
        <label htmlFor={tickId} className="min-w-0">
          <span className="block truncate text-sm font-medium">{p.name}</span>
          <span className="block truncate text-xs text-muted-foreground">{props.busy ? 'Copying already' : p.address}</span>
        </label>
      </div>
      <div className="min-w-0">
        <Label htmlFor={addressId} className="sr-only">
          Old address
        </Label>
        <Input
          id={addressId}
          aria-label="Old address"
          type="email"
          list={props.listId}
          value={props.address}
          disabled={props.busy}
          onChange={(e) => props.onAddress(e.target.value)}
        />
        <datalist id={props.listId}>
          {[p.suggested, ...p.others].map((a) => (
            <option key={a} value={a} />
          ))}
        </datalist>
      </div>
    </li>
  );
}

function BulkProgress({ copies, people, conns }: { copies: MailImport[]; people: ImportPerson[]; conns: ImportConnection[] }) {
  const names = new Map(people.map((p) => [p.mailboxId, p.name]));
  const now = Date.now();
  const catchable = copies.filter((im) => im.state === 'done' && !!im.catchUpUntil && new Date(im.catchUpUntil).getTime() > now);
  const open = copies.filter((im) => importIsLive(im.state) || im.state === 'needs_you');
  const catchUp = useEveryImport(importApi.catchUp, catchable, 'Catching up');
  const cancel = useEveryImport(importApi.cancel, open, 'Cancelled');
  // A stopped copy resumes through its own connection, or, once that was
  // removed, through the organization's connection of the same provider.
  const throughFor = (im: MailImport) =>
    im.connectionId && conns.some((c) => c.id === im.connectionId) ? undefined : conns.find((c) => c.provider === im.source)?.id;
  const stopped = copies.filter(
    (im) => (im.state === 'paused' || im.state === 'needs_you' || im.state === 'failed') && (!!im.connectionId || !!throughFor(im)),
  );
  const resume = useEveryImport((id) => {
    const im = copies.find((c) => c.id === id);
    return importApi.resume(id, undefined, im ? throughFor(im) : undefined);
  }, stopped, 'Resumed');

  return (
    <section className="space-y-3" aria-labelledby="bulk-progress">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id="bulk-progress" className="text-sm font-semibold">
          Copies
        </h3>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" disabled={stopped.length === 0 || resume.isPending} onClick={() => resume.mutate()}>
            Resume all
          </Button>
          <Button size="sm" variant="outline" disabled={catchable.length === 0 || catchUp.isPending} onClick={() => catchUp.mutate()}>
            Catch up all
          </Button>
          <Button size="sm" variant="outline" disabled={open.length === 0 || cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel all
          </Button>
        </div>
      </div>
      <ul className="divide-y rounded-md border" data-testid="mail-import-bulk">
        {copies.map((im) => {
          const total = Math.max(im.found, im.estimateCount);
          return (
            <li key={im.id} className="space-y-1 p-3" data-testid="mail-import-bulk-row" data-state={im.state}>
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                <span className="min-w-0 truncate text-sm font-medium">{names.get(im.mailboxId) ?? im.sourceAddress}</span>
                <span className={cn('text-sm', TONE[importStateTone(im.state)])}>{im.sentence}</span>
              </div>
              <p className="break-all text-xs text-muted-foreground">
                From {im.sourceAddress} · {im.written.toLocaleString('en-US')} copied
                {total > 0 ? ` of ${total.toLocaleString('en-US')}` : ''}
                {im.duplicates > 0 ? `, ${im.duplicates.toLocaleString('en-US')} already there` : ''}
                {im.tooLarge + im.unreadable > 0 ? `, ${(im.tooLarge + im.unreadable).toLocaleString('en-US')} not copied` : ''}
              </p>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** One mutation that runs fn over every import of list and refreshes once. */
function useEveryImport(fn: (id: string) => Promise<MailImport>, list: MailImport[], words: string) {
  const client = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: async () => {
      const results = await Promise.allSettled(list.map((im) => fn(im.id)));
      return results.filter((r) => r.status === 'fulfilled').length;
    },
    onSuccess: (n) => {
      toast.success(`${words}: ${n} ${n === 1 ? 'copy' : 'copies'}.`);
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
    },
    onError: (err) => toast.error(mailError(err, 'That did not work.')),
  });
}

function Tick({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  const id = useId();
  return (
    <div className="flex items-center gap-2">
      <input id={id} type="checkbox" className="h-4 w-4 accent-primary" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <Label htmlFor={id} className="font-normal">
        {label}
      </Label>
    </div>
  );
}
