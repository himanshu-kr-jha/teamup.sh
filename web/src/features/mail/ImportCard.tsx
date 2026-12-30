import { useEffect, useId, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ExternalLink, FileArchive, LoaderCircle, Upload } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { useToast } from '@/shared/hooks/useToast';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { formatBytes } from '@/features/storage/storage';
import { sendMissingParts } from '@/features/files/useUpload';
import { filesApi } from '@/shared/api/client';
import { cn } from '@/shared/utils/cn';
import { Link } from 'react-router-dom';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import type { MailMeOn } from './api';
import { IMPORT_KEYS, importApi, useImports, type StagedFile, type StartImport } from './importApi';
import {
  estimateLine,
  FILE_ACCEPT,
  fileLine,
  fileProblem,
  roomLine,
  gmailFormProblem,
  imapFormProblem,
  importIsLive,
  importProgress,
  importStateTone,
  notCopiedLabel,
  PRESETS,
  uploadLine,
  type ImportProblem,
  type MailImport,
} from './importForm';
import { mailError } from './readApi';

type Way = 'gmail' | 'imap' | 'file';

const APP_PASSWORDS_URL = 'https://myaccount.google.com/apppasswords';

/**
 * Settings, Mail, "Bring my old mail": copy old mail into this mailbox from
 * Gmail (an app password), any other IMAP server (its password) or a file
 * (a Takeout .zip, an .mbox, .eml files). The copy runs on the server, so
 * this screen can be closed; it shows each import's progress and what needs
 * the person.
 */
export function ImportCard({ me }: { me: MailMeOn }) {
  const client = useQueryClient();
  const { on } = useWebSocket();
  const imports = useImports(true);

  useEffect(() => on('mail.import', () => void client.invalidateQueries({ queryKey: IMPORT_KEYS.all })), [on, client]);

  const [way, setWay] = useState<Way | null>(null);
  const list = imports.data ?? [];

  return (
    <Card data-testid="mail-import-card">
      <CardHeader>
        <CardTitle>Bring my old mail</CardTitle>
        <p className="text-sm text-muted-foreground">
          Copy the mail you already have into this mailbox. It keeps running on the server, so you can close this page.
        </p>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-2 sm:grid-cols-3" role="group" aria-label="Where your old mail is">
          <Tile active={way === 'gmail'} onClick={() => setWay(way === 'gmail' ? null : 'gmail')}>
            Gmail or Google Workspace
          </Tile>
          <Tile active={way === 'imap'} onClick={() => setWay(way === 'imap' ? null : 'imap')}>
            Another mail service (IMAP)
          </Tile>
          <Tile active={way === 'file'} onClick={() => setWay(way === 'file' ? null : 'file')}>
            Upload a file
          </Tile>
        </div>
        {way === 'file' && <FileForm mailboxId={me.mailbox.id} onStarted={() => setWay(null)} />}
        {(way === 'gmail' || way === 'imap') && <StartForm key={way} way={way} mailboxId={me.mailbox.id} onStarted={() => setWay(null)} />}
        {list.length > 0 && (
          <ul className="space-y-3" aria-label="Imports">
            {list.map((im) => (
              <ImportRow key={im.id} im={im} />
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

function Tile({ active, onClick, children }: { active: boolean; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        'rounded-md border px-4 py-3 text-left text-sm font-medium transition-colors hover:bg-accent',
        active ? 'border-primary bg-accent' : 'border-input',
      )}
    >
      {children}
    </button>
  );
}

function StartForm({ way, mailboxId, onStarted }: { way: 'gmail' | 'imap'; mailboxId: string; onStarted: () => void }) {
  const toast = useToast();
  const client = useQueryClient();
  const ids = { address: useId(), password: useId(), host: useId(), port: useId() };
  const [address, setAddress] = useState('');
  const [password, setPassword] = useState('');
  const [host, setHost] = useState('');
  const [port, setPort] = useState('993');
  const [preset, setPreset] = useState('other');
  const [trash, setTrash] = useState(false);
  const [markRead, setMarkRead] = useState(false);
  const [estimate, setEstimate] = useState<MailImport | null>(null);
  const [error, setError] = useState<string | null>(null);

  const problem = way === 'gmail' ? gmailFormProblem({ address, password }) : imapFormProblem({ address, host, port, password });
  const body = (dryRun: boolean): StartImport => ({
    mailboxId,
    source: way === 'gmail' ? 'gmail_password' : 'imap',
    address: address.trim(),
    ...(way === 'imap' ? { host: host.trim(), port: Number(port) } : {}),
    password,
    options: { trash, markRead },
    dryRun,
  });

  // A changed answer is a different estimate.
  const touch = <T,>(set: (v: T) => void) => (v: T) => {
    set(v);
    setEstimate(null);
    setError(null);
  };

  const count = useMutation({
    mutationFn: () => importApi.start(body(true)),
    onSuccess: (im) => {
      setEstimate(im);
      setError(null);
    },
    onError: (err) => setError(mailError(err, 'Could not reach the old mail server.')),
  });
  const start = useMutation({
    mutationFn: () => importApi.start(body(false)),
    onSuccess: () => {
      toast.success('Copying has started.');
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
      onStarted();
    },
    onError: (err) => setError(mailError(err, 'Could not start copying.')),
  });

  const chosen = PRESETS.find((p) => p.id === preset);

  return (
    <form
      className="space-y-3 rounded-md border p-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!problem) count.mutate();
      }}
    >
      {way === 'gmail' ? (
        <p className="text-sm text-muted-foreground">
          Google asks for an app password, not your usual one: turn on 2-Step Verification, then make one for &quot;TeamUp&quot;.{' '}
          <a className="inline-flex items-center gap-1 text-primary underline" href={APP_PASSWORDS_URL} target="_blank" rel="noreferrer">
            Make an app password <ExternalLink className="h-3 w-3" aria-hidden />
          </a>
        </p>
      ) : (
        <div className="space-y-2">
          <Label htmlFor={`${ids.host}-preset`}>Service</Label>
          <div className="flex flex-wrap gap-2" role="group" aria-label="Service">
            {PRESETS.map((p) => (
              <Button
                key={p.id}
                type="button"
                size="sm"
                variant={preset === p.id ? 'default' : 'outline'}
                onClick={() => {
                  setPreset(p.id);
                  if (p.host) setHost(p.host);
                  setEstimate(null);
                }}
              >
                {p.label}
              </Button>
            ))}
          </div>
          {chosen?.note && <p className="text-sm text-amber-700 dark:text-amber-300">{chosen.note}</p>}
        </div>
      )}
      <Field id={ids.address} label="Old address">
        <Input id={ids.address} type="email" autoComplete="off" value={address} onChange={(e) => touch(setAddress)(e.target.value)} />
      </Field>
      {way === 'imap' && (
        <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
          <Field id={ids.host} label="Server">
            <Input id={ids.host} autoComplete="off" value={host} onChange={(e) => touch(setHost)(e.target.value)} placeholder="imap.example.com" />
          </Field>
          <Field id={ids.port} label="Port">
            <Input id={ids.port} inputMode="numeric" value={port} onChange={(e) => touch(setPort)(e.target.value)} />
          </Field>
        </div>
      )}
      <Field id={ids.password} label={way === 'gmail' ? 'App password' : 'Password'}>
        <Input
          id={ids.password}
          type="password"
          autoComplete="new-password"
          value={password}
          onChange={(e) => touch(setPassword)(e.target.value)}
        />
      </Field>
      <div className="space-y-2">
        <Check label="Also bring Trash" checked={trash} onChange={touch(setTrash)} />
        <Check label="Mark everything as read" checked={markRead} onChange={touch(setMarkRead)} />
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {estimate && <EstimateLine estimate={estimate} />}
      <div className="flex flex-wrap gap-2">
        {estimate ? (
          <Button type="button" disabled={start.isPending || estimate.estimateCount === 0} onClick={() => start.mutate()}>
            {start.isPending && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden />}Start
          </Button>
        ) : (
          <Button type="submit" disabled={!!problem || count.isPending}>
            {count.isPending && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden />}Count my mail
          </Button>
        )}
      </div>
      {problem && (address || password) && <p className="text-xs text-muted-foreground">{problem}</p>}
    </form>
  );
}

type Upload =
  | { phase: 'choose' }
  | { phase: 'uploading'; name: string; pct: number }
  | { phase: 'uploaded'; staged: StagedFile; estimate: MailImport };

/**
 * The file tile: a Takeout .zip, an .mbox or .eml files go up with the resumable upload of large files, then the
 * estimate (the file's own size beside the room left) and Start.
 */
function FileForm({ mailboxId, onStarted }: { mailboxId: string; onStarted: () => void }) {
  const toast = useToast();
  const client = useQueryClient();
  const inputId = useId();
  const [upload, setUpload] = useState<Upload>({ phase: 'choose' });
  const [trash, setTrash] = useState(false);
  const [markRead, setMarkRead] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  // The upload going on, to stop when the person cancels or leaves.
  const going = useRef<{ ctrl: AbortController; id?: string } | null>(null);

  const stop = () => {
    const g = going.current;
    going.current = null;
    if (!g) return;
    g.ctrl.abort();
    // The parts already in the bucket are let go at once rather than waiting for the sweep.
    if (g.id) void filesApi.abortMultipart(g.id).catch(() => undefined);
  };
  useEffect(() => stop, []);

  const send = async (file: File) => {
    const problem = fileProblem(file);
    if (problem) {
      setError(problem);
      return;
    }
    stop();
    const g = { ctrl: new AbortController(), id: undefined as string | undefined };
    going.current = g;
    setError(null);
    setUpload({ phase: 'uploading', name: file.name, pct: 0 });
    try {
      const up = await importApi.startUpload(file.name, file.size);
      g.id = up.id;
      await sendMissingParts(file, up, (pct) => setUpload({ phase: 'uploading', name: file.name, pct }), g.ctrl.signal);
      if (g.ctrl.signal.aborted) return;
      const staged = await importApi.finishUpload(up.id);
      g.id = undefined;
      const estimate = await importApi.start({ mailboxId, source: 'file', uploadId: staged.id, options: { trash, markRead }, dryRun: true });
      if (going.current === g) going.current = null;
      setUpload({ phase: 'uploaded', staged, estimate });
    } catch (err) {
      if (g.ctrl.signal.aborted) return;
      if (going.current === g) going.current = null;
      setUpload({ phase: 'choose' });
      setError(mailError(err, 'Could not upload the file. Choose it again to carry on.'));
    }
  };

  const start = useMutation({
    mutationFn: (staged: StagedFile) => importApi.start({ mailboxId, source: 'file', uploadId: staged.id, options: { trash, markRead } }),
    onSuccess: () => {
      toast.success('Copying has started.');
      void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
      onStarted();
    },
    onError: (err) => setError(mailError(err, 'Could not start copying.')),
  });

  return (
    <div className="space-y-3 rounded-md border p-4" data-testid="mail-import-file">
      <p className="text-sm text-muted-foreground">
        From Gmail? Google Takeout gives a .zip; upload it as it is. Thunderbird and Apple Mail save folders as .mbox
        files, and a folder of .eml files goes up as a .zip.
      </p>
      {upload.phase === 'choose' && (
        <label
          htmlFor={inputId}
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragging(false);
            const file = e.dataTransfer.files[0];
            if (file) void send(file);
          }}
          className={cn(
            'flex cursor-pointer flex-col items-center gap-2 rounded-md border-2 border-dashed px-4 py-6 text-center transition-colors focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2 focus-within:ring-offset-background hover:bg-accent',
            dragging ? 'border-primary bg-accent' : 'border-input',
          )}
        >
          <Upload className="h-6 w-6 text-muted-foreground" aria-hidden />
          <span className="text-sm font-medium">Drop a .mbox, .zip or .eml file here, or choose one</span>
          <span className="text-xs text-muted-foreground">Up to 50 GB. It is kept only until the copy ends.</span>
          <input
            id={inputId}
            type="file"
            accept={FILE_ACCEPT}
            aria-label="Mail file"
            className="sr-only"
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = '';
              if (file) void send(file);
            }}
          />
        </label>
      )}
      {upload.phase === 'uploading' && (
        <div className="space-y-2">
          <div className="flex min-w-0 items-center gap-2 text-sm">
            <FileArchive className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
            <span className="min-w-0 flex-1 truncate font-medium" title={upload.name}>
              {upload.name}
            </span>
            <span className="shrink-0 tabular-nums text-muted-foreground">{uploadLine(upload.pct)}</span>
          </div>
          <div
            className="h-1.5 overflow-hidden rounded bg-muted"
            role="progressbar"
            aria-label="Upload"
            aria-valuenow={Math.round(upload.pct)}
            aria-valuemin={0}
            aria-valuemax={100}
          >
            <div className="h-full bg-primary transition-all" style={{ width: `${upload.pct}%` }} />
          </div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              stop();
              setUpload({ phase: 'choose' });
            }}
          >
            Cancel upload
          </Button>
        </div>
      )}
      {upload.phase === 'uploaded' && (
        <div className="flex min-w-0 items-start gap-2">
          <FileArchive className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
          <div className="min-w-0 flex-1">
            <EstimateLine estimate={upload.estimate} line={fileLine(upload.staged.filename, upload.estimate.estimateBytes)} />
          </div>
        </div>
      )}
      <div className="space-y-2">
        <Check label="Also bring Trash" checked={trash} onChange={setTrash} />
        <Check label="Mark everything as read" checked={markRead} onChange={setMarkRead} />
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {upload.phase === 'uploaded' && (
        <div className="flex flex-wrap gap-2">
          <Button type="button" disabled={start.isPending} onClick={() => start.mutate(upload.staged)}>
            {start.isPending && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden />}Start
          </Button>
          <Button type="button" variant="outline" disabled={start.isPending} onClick={() => setUpload({ phase: 'choose' })}>
            Choose another file
          </Button>
        </div>
      )}
    </div>
  );
}

/** The estimate, the room left, and a warning when the old mail will not fit. */
function EstimateLine({ estimate, line }: { estimate: MailImport; line?: string }) {
  const { user } = useAuth();
  const room = roomLine(estimate.freeBytes, estimate.estimateBytes, estimate.mine);
  return (
    <div className="space-y-1" data-testid="mail-import-estimate">
      <p className="break-words text-sm font-medium">
        {line ?? estimateLine(estimate.estimateCount, estimate.estimateBytes)}
        {room && ` ${room.line}`}
      </p>
      {room?.over && (
        <p role="status" className="text-sm text-amber-700 dark:text-amber-300">
          That is more than the room left, so the copy stops when the mailbox is full; Resume carries on once there is
          room.
          {can(user, PERMS.storage) && (
            <>
              {' '}
              <Link to="/organization?tab=storage" className="font-medium underline underline-offset-2">
                Raise the quota
              </Link>
            </>
          )}
        </p>
      )}
    </div>
  );
}

function Field({ id, label, children }: { id: string; label: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
    </div>
  );
}

function Check({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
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

const TONE = {
  good: 'text-green-700 dark:text-green-400',
  warn: 'text-amber-700 dark:text-amber-400',
  bad: 'text-destructive',
  busy: 'text-foreground',
  idle: 'text-muted-foreground',
} as const;

function ImportRow({ im }: { im: MailImport }) {
  const client = useQueryClient();
  const toast = useToast();
  const [password, setPassword] = useState('');
  const [showing, setShowing] = useState(false);
  const refresh = () => void client.invalidateQueries({ queryKey: IMPORT_KEYS.all });
  const fail = (err: unknown) => toast.error(mailError(err, 'That did not work.'));
  const cancel = useMutation({ mutationFn: () => importApi.cancel(im.id), onSuccess: refresh, onError: fail });
  const resume = useMutation({
    mutationFn: () => importApi.resume(im.id, password || undefined),
    onSuccess: () => {
      setPassword('');
      refresh();
    },
    onError: fail,
  });
  const catchUp = useMutation({ mutationFn: () => importApi.catchUp(im.id), onSuccess: refresh, onError: fail });

  const pct = importProgress(im);
  const open = im.state === 'queued' || im.state === 'running' || im.state === 'paused' || im.state === 'needs_you';
  const canCatchUp = im.state === 'done' && !!im.catchUpUntil && new Date(im.catchUpUntil).getTime() > Date.now();
  const label = notCopiedLabel(im);
  const passwordId = useId();
  // A copy through the organization's connection reads with its key, never a password.
  const connected = im.source === 'google_workspace' || im.source === 'microsoft_365';

  return (
    <li className="space-y-2 rounded-md border p-3" data-testid="mail-import" data-state={im.state}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <span className="break-all text-sm font-medium">{im.sourceAddress}</span>
        <span className={cn('text-sm', TONE[importStateTone(im.state)])}>{im.sentence}</span>
      </div>
      {importIsLive(im.state) && pct !== null && (
        <div
          className="h-1.5 overflow-hidden rounded bg-muted"
          role="progressbar"
          aria-label="Copying"
          aria-valuenow={pct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <div className="h-full bg-primary transition-all" style={{ width: `${pct}%` }} />
        </div>
      )}
      {im.state === 'queued' && im.estimateCount > 0 && (
        <p className="text-xs text-muted-foreground">{estimateLine(im.estimateCount, im.estimateBytes)}</p>
      )}
      {im.state === 'done' && (
        <p className="text-xs text-muted-foreground">
          {im.written.toLocaleString('en-US')} copied ({formatBytes(im.bytesWritten)}), {im.duplicates.toLocaleString('en-US')} already here.
        </p>
      )}
      {im.state === 'needs_you' && !connected && (
        <div className="flex flex-wrap items-end gap-2">
          <div className="space-y-1.5">
            <Label htmlFor={passwordId}>{im.source === 'gmail_password' ? 'New app password' : 'New password'}</Label>
            <Input id={passwordId} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </div>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        {(im.state === 'needs_you' || im.state === 'paused' || im.state === 'failed') && (
          <Button
            size="sm"
            disabled={resume.isPending || (im.state === 'needs_you' && !connected && password === '')}
            onClick={() => resume.mutate()}
          >
            Resume
          </Button>
        )}
        {canCatchUp && (
          <Button size="sm" variant="outline" disabled={catchUp.isPending} onClick={() => catchUp.mutate()}>
            Catch up
          </Button>
        )}
        {open && (
          <Button size="sm" variant="outline" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel
          </Button>
        )}
        {label && im.mine && (
          <Button size="sm" variant="outline" aria-expanded={showing} onClick={() => setShowing((s) => !s)}>
            {label}
          </Button>
        )}
      </div>
      {showing && <Problems id={im.id} />}
    </li>
  );
}

function Problems({ id }: { id: string }) {
  const { data, isPending } = useQuery({ queryKey: IMPORT_KEYS.problems(id), queryFn: () => importApi.problems(id), retry: false });
  if (isPending) return <LoaderCircle className="h-4 w-4 animate-spin" aria-label="Loading" />;
  const list: ImportProblem[] = data ?? [];
  return (
    <ul className="space-y-1 text-sm" aria-label="Messages not copied">
      {list.map((p, i) => (
        <li key={i} className="break-words">
          <span className="font-medium">{p.subject || '(no subject)'}</span>
          <span className="text-muted-foreground">
            {' '}
            - {p.folder}, {p.receivedAt ? new Date(p.receivedAt).toLocaleDateString() : 'no date'}, {formatBytes(p.size)},{' '}
            {p.reason === 'too_large' ? 'too large to copy' : 'could not be read'}
          </span>
        </li>
      ))}
    </ul>
  );
}
