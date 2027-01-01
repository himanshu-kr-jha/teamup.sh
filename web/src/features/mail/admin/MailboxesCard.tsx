import { useEffect, useId, useState, type ReactNode } from 'react';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import type { AxiosError } from 'axios';
import { Inbox, LoaderCircle, Pencil, Search } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { apiErrorMessage, apiFieldErrors } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { formatBytes } from '@/features/storage/storage';
import { domainOf, localPartOf, mxSentence, turnOnLabel } from '../settings';
import { isRecoveryNeed, needsText } from './checks';
import { RecoveryNeeds } from './RecoveryNeeds';
import {
  MAIL_DOMAINS_KEY,
  MAILBOXES_KEY,
  mailAdminApi,
  type MailboxPreview,
  type MailboxRow,
  type MailSettings,
} from './api';

const RELEASE_WORDS = 'Give this address to somebody else. Mail sent to it will go to them from now on.';

/** A local part's field with the domain beside it, as one box: "asha.patel" "@example.com". */
export function AddressField({
  id,
  label,
  value,
  onChange,
  domain,
  error,
  errorId,
  autoFocus,
  placeholder,
}: {
  id: string;
  label: string;
  placeholder?: string;
  value: string;
  onChange: (v: string) => void;
  domain: ReactNode;
  error?: string;
  errorId: string;
  autoFocus?: boolean;
}) {
  return (
    <div className="min-w-0 space-y-1">
      <div
        className={cn(
          // On a phone the domain goes under the box, so the box keeps its width.
          'flex min-w-0 flex-col items-stretch overflow-hidden rounded-md border bg-background ring-offset-background focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2 sm:flex-row',
          error ? 'border-destructive' : 'border-input'
        )}
      >
        <input
          id={id}
          aria-label={label}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errorId : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus={autoFocus}
          placeholder={placeholder}
          className="h-10 min-w-0 flex-1 bg-transparent px-3 text-sm outline-none placeholder:text-muted-foreground"
        />
        <span className="flex items-center border-t border-input bg-muted px-3 py-1 text-sm text-muted-foreground [overflow-wrap:anywhere] sm:max-w-[60%] sm:shrink-0 sm:border-l sm:border-t-0">
          {domain}
        </span>
      </div>
      {error && (
        <p id={errorId} className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}

/**
 * Organization, Mail, Mailboxes: before mailboxes are on, the preview of every
 * person's address, editable in place, and the button that turns them on;
 * after, everybody's mailbox, searchable, with their address and usage.
 * Cards, never a table, so it fits a phone (.scratch/mail/spec.md, section 2).
 */
export function MailboxesCard({ settings }: { settings: MailSettings }) {
  return (
    <Card>
      <CardHeader className="space-y-2 p-4 sm:p-6">
        <CardTitle className="flex items-center gap-2 text-xl">
          <Inbox className="h-5 w-5" aria-hidden="true" />
          Mailboxes
        </CardTitle>
        {!settings.mailboxesOn && (
          <p className="text-sm text-muted-foreground">
            Give everybody an address on your primary domain and a mailbox they read in any mail app. You see every
            address before anything is made, and can change any of them.
          </p>
        )}
      </CardHeader>
      <CardContent className="space-y-4 p-4 pt-0 sm:p-6 sm:pt-0">
        {settings.mailboxesOn ? <PeopleList settings={settings} /> : <TurnOn settings={settings} />}
      </CardContent>
    </Card>
  );
}

// ── Before: preview and turn on ─────────────────────────────────────────────

function TurnOn({ settings }: { settings: MailSettings }) {
  const toast = useToast();
  const qc = useQueryClient();
  const [preview, setPreview] = useState<MailboxPreview | null>(null);
  const [edits, setEdits] = useState<Record<string, string>>({});
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<null | 'preview' | 'turn-on'>(null);
  const baseId = useId();
  const needsId = `${baseId}-needs`;
  const allNeeds = (preview ? preview.needs : settings.mailboxesNeeds) ?? [];
  const needs = needsText(allNeeds);
  // People who need an outside recovery email (stage 9) are listed with how
  // to fix it; the preview may still be opened to see whose rows they are.
  const recoveryNeeds = allNeeds.filter(isRecoveryNeed);
  const otherNeeds = allNeeds.filter((n) => !isRecoveryNeed(n));

  const load = async () => {
    setBusy('preview');
    setError('');
    try {
      const res = await mailAdminApi.previewMailboxes();
      setPreview(res.data);
      setEdits({});
      setFields({});
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not work out the addresses.'));
    } finally {
      setBusy(null);
    }
  };

  const turnOn = async () => {
    if (!preview) return;
    setBusy('turn-on');
    setError('');
    setFields({});
    const overrides = preview.people
      .filter((p) => edits[p.userId] !== undefined && edits[p.userId].trim() !== p.localPart)
      .map((p) => ({ userId: p.userId, localPart: edits[p.userId].trim() }));
    try {
      const res = await mailAdminApi.turnOnMailboxes(overrides);
      const n = res.data.mailboxes;
      toast.success(n === 1 ? 'Mailboxes are on: 1 mailbox made.' : `Mailboxes are on: ${n} mailboxes made.`);
      await qc.invalidateQueries({ queryKey: ['mail'] });
    } catch (err) {
      const byPerson = apiFieldErrors(err);
      setFields(byPerson);
      const named = Object.keys(byPerson).length;
      setError(
        named > 0
          ? named === 1
            ? 'One address needs changing first.'
            : `${named} addresses need changing first.`
          : apiErrorMessage(err, 'Could not turn mailboxes on.')
      );
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="space-y-4">
      {needs && (
        <p id={needsId} data-testid="mailboxes-needs" className="text-sm text-amber-700 dark:text-amber-300">
          {needs}
        </p>
      )}
      {recoveryNeeds.length > 0 && <RecoveryNeeds needs={recoveryNeeds} />}
      {!preview ? (
        // The server refuses to turn mailboxes on while anything is missing, so
        // the button says so by being disabled, with what it needs as its
        // description (found on the first real install, 27 December 2026).
        <Button
          size="sm"
          disabled={busy !== null || otherNeeds.length > 0}
          aria-describedby={needs ? needsId : undefined}
          onClick={() => void load()}
        >
          {busy === 'preview' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
          Turn on mailboxes
        </Button>
      ) : (
        <div className="space-y-3">
          <p className="text-sm">
            These are the addresses everybody gets on <span className="break-all font-medium">{preview.domain.name}</span>. Change
            any before turning on.
          </p>
          <ul className="space-y-2" aria-label="Addresses to make">
            {preview.people.map((p) => {
              const fieldId = `${baseId}-${p.userId}`;
              return (
                <li
                  key={p.userId}
                  data-testid="mailbox-preview-row"
                  data-user-id={p.userId}
                  className="grid min-w-0 gap-2 rounded-lg border border-border p-3 sm:grid-cols-[minmax(0,13rem)_minmax(0,1fr)] sm:gap-4"
                >
                  <div className="min-w-0 sm:pt-1">
                    <p className="truncate font-medium">{p.name}</p>
                    <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{p.email}</p>
                    {p.needsRecovery && (
                      <p data-testid="needs-recovery" className="text-xs font-medium text-amber-700 dark:text-amber-300">
                        Needs a recovery email outside TeamUp Mail
                      </p>
                    )}
                  </div>
                  <AddressField
                    id={fieldId}
                    label={`Address for ${p.name}`}
                    value={edits[p.userId] ?? p.localPart}
                    onChange={(v) => {
                      setEdits((e) => ({ ...e, [p.userId]: v }));
                      if (fields[p.userId]) setFields(({ [p.userId]: _gone, ...rest }) => rest);
                    }}
                    domain={`@${preview.domain.name}`}
                    error={fields[p.userId]}
                    errorId={`${fieldId}-error`}
                  />
                </li>
              );
            })}
          </ul>
          {preview.people.length === 0 && <p className="text-sm text-muted-foreground">Nobody to make a mailbox for.</p>}
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              disabled={busy !== null || preview.needs.length > 0 || preview.people.length === 0}
              aria-describedby={needs ? needsId : undefined}
              onClick={() => void turnOn()}
            >
              {busy === 'turn-on' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              {turnOnLabel(preview.people.length)}
            </Button>
            <Button size="sm" variant="outline" disabled={busy !== null} onClick={() => setPreview(null)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}

// ── After: everybody's mailbox ──────────────────────────────────────────────

function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setSettled(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return settled;
}

function PeopleList({ settings }: { settings: MailSettings }) {
  const [search, setSearch] = useState('');
  const q = useDebounced(search.trim(), 250);
  const [editing, setEditing] = useState<MailboxRow | null>(null);
  const searchId = useId();
  const domains = useQuery({ queryKey: MAIL_DOMAINS_KEY, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  const list = useQuery({
    queryKey: [...MAILBOXES_KEY, q],
    queryFn: async () => (await mailAdminApi.mailboxes(q)).data,
    placeholderData: keepPreviousData,
  });
  const primary = domains.data?.find((d) => d.primary);
  const mx = primary?.checks.find((c) => c.record === 'mx');

  return (
    <div className="space-y-4">
      {primary && mx?.state !== 'ok' && (
        <p data-testid="mx-sentence" className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-950 dark:text-amber-50">
          {mxSentence(primary.name, settings.mailHostname)}
        </p>
      )}
      <div className="relative">
        <Label htmlFor={searchId} className="sr-only">
          Search mailboxes
        </Label>
        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input
          id={searchId}
          type="search"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search by name or address"
          className="pl-9"
          autoComplete="off"
        />
      </div>
      {list.isPending && <LoaderCircle role="img" className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
      {list.isError && <p className="text-sm text-destructive">{apiErrorMessage(list.error, 'Could not load the mailboxes.')}</p>}
      {(list.data?.notTold?.length ?? 0) > 0 && (
        <div data-testid="not-told" role="status" className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-950 dark:text-amber-50">
          <p>These people could not be emailed where they sign in now. Tell them yourself:</p>
          <ul className="mt-1 list-disc pl-5">
            {list.data!.notTold!.map((n) => (
              <li key={n.userId} className="[overflow-wrap:anywhere]">
                {n.name}: sign in with <span className="font-medium">{n.address}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {list.data?.mailboxes.length === 0 && (
        <p className="text-sm text-muted-foreground">{q ? `Nobody matches "${q}".` : 'No mailboxes yet.'}</p>
      )}
      {list.data && list.data.mailboxes.length > 0 && (
        <ul className="space-y-2" aria-label="Mailboxes">
          {list.data.mailboxes.map((m) => (
            <li
              key={m.id}
              data-testid="mailbox-row"
              data-user-id={m.userId}
              className="flex min-w-0 items-center gap-3 rounded-lg border border-border p-3"
            >
              <div className="min-w-0 flex-1 space-y-0.5">
                <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                  <span className="min-w-0 truncate font-medium">{m.name}</span>
                  {m.state === 'leaver' && (
                    <span className="rounded-full bg-muted px-2 py-0.5 text-xs text-muted-foreground">Left</span>
                  )}
                </p>
                <p data-testid="mailbox-address" className="break-all font-mono text-xs">
                  {m.address}
                </p>
                <p className="text-xs text-muted-foreground">
                  <span data-testid="mailbox-usage" className="tabular-nums">
                    {formatBytes(m.usedBytes)}
                  </span>{' '}
                  of mail
                </p>
                {!m.inEngine && (
                  <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                    Waiting for the mail server
                  </p>
                )}
              </div>
              {m.state === 'active' && (
                <Button
                  size="sm"
                  variant="outline"
                  className="shrink-0"
                  aria-label={`Edit address for ${m.name}`}
                  title={`Edit address for ${m.name}`}
                  onClick={() => setEditing(m)}
                >
                  <Pencil className="h-4 w-4 sm:mr-2" aria-hidden="true" />
                  <span className="hidden sm:inline">Edit</span>
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {editing && <EditAddressDialog row={editing} onClose={() => setEditing(null)} />}
    </div>
  );
}

function EditAddressDialog({ row, onClose }: { row: MailboxRow; onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const domains = useQuery({ queryKey: MAIL_DOMAINS_KEY, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  const verified = (domains.data ?? []).filter((d) => d.verified);
  const current = domainOf(row.address);
  const [localPart, setLocalPart] = useState(localPartOf(row.address));
  const [domainId, setDomainId] = useState('');
  const [error, setError] = useState('');
  const [reserved, setReserved] = useState(false);
  const [release, setRelease] = useState(false);
  const [busy, setBusy] = useState(false);
  const ids = { field: useId(), domain: useId(), release: useId() };

  // The address's own domain unless another is picked.
  const chosen = domainId || row.domainId;
  const chosenName = verified.find((d) => d.id === chosen)?.name ?? current;

  const save = async () => {
    setBusy(true);
    setError('');
    try {
      const res = await mailAdminApi.setAddress(row.userId, {
        localPart: localPart.trim(),
        domainId: chosen,
        ...(reserved && release ? { confirm: true } : {}),
      });
      toast.success(
        res.data.old && res.data.old !== res.data.address
          ? `${row.name}'s address is ${res.data.address} now. ${res.data.old} keeps delivering to them.`
          : `${row.name}'s address is ${res.data.address}.`
      );
      await qc.invalidateQueries({ queryKey: ['mail'] });
      onClose();
    } catch (err) {
      const e = err as AxiosError<{ reserved?: boolean }>;
      const isReserved = e?.response?.status === 409 && e.response.data?.reserved === true;
      setReserved(isReserved);
      if (!isReserved) setRelease(false);
      setError(apiFieldErrors(err).localPart || apiErrorMessage(err, 'Could not change the address.'));
    } finally {
      setBusy(false);
    }
  };

  const changed = localPart.trim() !== localPartOf(row.address) || chosen !== row.domainId;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Edit address</DialogTitle>
          <DialogDescription>
            {row.name}&apos;s address is
            <span className="my-1 block break-all font-mono text-foreground">{row.address}</span>
            After a change it keeps delivering to them as an old address.
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (changed && localPart.trim()) void save();
          }}
        >
          <AddressField
            id={ids.field}
            label={`Address for ${row.name}`}
            value={localPart}
            onChange={(v) => {
              setLocalPart(v);
              setError('');
              setReserved(false);
              setRelease(false);
            }}
            domain={
              verified.length > 1 ? (
                <select
                  id={ids.domain}
                  aria-label="Domain"
                  value={chosen}
                  onChange={(e) => {
                    setDomainId(e.target.value);
                    setError('');
                    setReserved(false);
                    setRelease(false);
                  }}
                  className="-mx-1 max-w-full bg-transparent py-1 text-sm text-foreground outline-none"
                >
                  {verified.map((d) => (
                    <option key={d.id} value={d.id}>
                      @{d.name}
                    </option>
                  ))}
                </select>
              ) : (
                `@${chosenName}`
              )
            }
            error={error}
            errorId={`${ids.field}-error`}
            autoFocus
          />
          {reserved && (
            <div className="flex items-start gap-2">
              <input
                id={ids.release}
                type="checkbox"
                checked={release}
                onChange={(e) => setRelease(e.target.checked)}
                className="mt-0.5 h-4 w-4 shrink-0 accent-[hsl(var(--primary))]"
              />
              <Label htmlFor={ids.release} className="font-normal leading-snug">
                {RELEASE_WORDS}
              </Label>
            </div>
          )}
          <DialogFooter className="pt-2">
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !changed || !localPart.trim() || !chosen || (reserved && !release)}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
