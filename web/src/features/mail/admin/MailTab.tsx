import { useEffect, useId, useState, type ChangeEvent, type InputHTMLAttributes } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { AxiosError } from 'axios';
import { TriangleExclamationPoint, CircleCheck, CircleDashed, Copy, Globe, LoaderCircle, Plus, Send, SlidersHorizontal, Trash, CircleX } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Switch } from '@/shared/components/ui/switch';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { MAIL_DOMAINS_KEY, MAIL_SETTINGS_KEY, mailAdminApi, type MailDomain, type MailSettings, type RelayKind } from './api';
import { PERMS, can } from '@/shared/permissions';
import { useAuth } from '@/features/auth/AuthProvider';
import { AccessCard } from './AccessCard';
import { MailboxesCard } from './MailboxesCard';
import { AliasesCard, SharedInboxesCard, TeamAddressesCard } from './SharedCards';
import {
  ADDRESS_PATTERNS,
  bytesToMB,
  checkedAtKnown,
  dnsValues,
  isLongValue,
  mbToBytes,
  needsText,
  parseDailyCap,
  recordLabel,
  stateWords,
  toneOf,
  type DnsCheck,
  type Tone,
} from './checks';

export const NOT_INSTALLED = 'TeamUp Mail is not installed on this server.';
const PORT25_BLOCKED =
  'This server cannot send mail directly: its provider blocks port 25 (AWS does until asked). Ask your provider to lift it, or send through a relay below.';
const WARM_UP =
  "A new mail server's mail can land in spam for its first weeks, until receivers learn to trust it. Send a little at first, and keep every check above green.";

const SETTINGS = MAIL_SETTINGS_KEY;
const DOMAINS = MAIL_DOMAINS_KEY;

function notInstalled(err: unknown): boolean {
  return (err as AxiosError | undefined)?.response?.status === 404;
}

/**
 * Organization, Mail, for whoever holds mail.manage: the organization's mail
 * domains and their DNS checks, how mail leaves this server, and the limits
 * (.scratch/mail/spec.md, section 1). On a server without the mail engine it
 * says so and shows nothing else.
 */
export function MailTab() {
  const { user } = useAuth();
  // Somebody who may read mailboxes but not manage mail sees only that card, which needs no settings.
  if (!can(user, PERMS.mail)) {
    return (
      <div className="mx-auto w-full max-w-3xl space-y-6">
        <AccessCard />
      </div>
    );
  }
  return <ManageMail mayRead={can(user, PERMS.mailAccess)} />;
}

function ManageMail({ mayRead }: { mayRead: boolean }) {
  const settings = useQuery({
    queryKey: SETTINGS,
    queryFn: async () => (await mailAdminApi.settings()).data,
    retry: (count, err) => !notInstalled(err) && count < 2,
  });

  if (settings.isPending) {
    return <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />;
  }
  if (settings.isError) {
    if (notInstalled(settings.error)) {
      return (
        <Card className="mx-auto w-full max-w-3xl" data-testid="mail-not-installed">
          <CardContent className="space-y-2 p-4 sm:p-6">
            <p className="font-medium">{NOT_INSTALLED}</p>
            <p className="text-sm text-muted-foreground">
              Whoever runs this server can install it, as the{' '}
              <a
                className="text-primary underline underline-offset-2"
                href="https://github.com/himanshu-kr-jha/teamup.sh/blob/main/docs/DEPLOYMENT.md#installing-teamup-mail"
                target="_blank"
                rel="noopener noreferrer"
              >
                setup guide
              </a>{' '}
              says.
            </p>
          </CardContent>
        </Card>
      );
    }
    return <p className="text-sm text-destructive">{apiErrorMessage(settings.error, 'Could not load the mail settings.')}</p>;
  }
  const s = settings.data;
  return (
    <div className="mx-auto w-full max-w-3xl space-y-6">
      {s.engine.state === 'down' && (
        <div role="status" className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">
          <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" aria-hidden="true" />
          <span>
            The mail server is not answering.{' '}
            {s.engine.pendingChanges === 1
              ? 'One change is waiting for it and goes through when it is back.'
              : `${s.engine.pendingChanges} changes are waiting for it and go through when it is back.`}
          </span>
        </div>
      )}
      <DomainsCard />
      <MailboxesCard settings={s} />
      {s.mailboxesOn && (
        <>
          <SharedInboxesCard />
          <AliasesCard />
          <TeamAddressesCard />
        </>
      )}
      {s.mailboxesOn && mayRead && <AccessCard />}
      <SendingCard settings={s} />
      <LimitsCard settings={s} />
    </div>
  );
}

function useRefresh() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ['mail'] });
  };
}

// ── Domains ────────────────────────────────────────────────────────────────

function DomainsCard() {
  const domains = useQuery({ queryKey: DOMAINS, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  const [adding, setAdding] = useState(false);
  return (
    <Card>
      <CardHeader className="space-y-3 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2 text-xl">
            <Globe className="h-5 w-5" aria-hidden="true" />
            Domains
          </CardTitle>
          <Button size="sm" onClick={() => setAdding(true)}>
            <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
            Add domain
          </Button>
        </div>
        <p className="text-sm text-muted-foreground">
          Prove each domain your addresses are on with a TXT record. Nothing here changes where anybody&apos;s mail goes.
        </p>
      </CardHeader>
      <CardContent className="space-y-4 p-4 pt-0 sm:p-6 sm:pt-0">
        {domains.isPending && <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {domains.isError && <p className="text-sm text-destructive">{apiErrorMessage(domains.error, 'Could not load the mail domains.')}</p>}
        {domains.data?.length === 0 && <p className="text-sm text-muted-foreground">No domains yet.</p>}
        {domains.data?.map((d) => <DomainCard key={d.id} domain={d} />)}
      </CardContent>
      {adding && <AddDomainDialog onClose={() => setAdding(false)} />}
    </Card>
  );
}

function AddDomainDialog({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const refresh = useRefresh();
  const id = useId();
  const add = async () => {
    setBusy(true);
    setError('');
    try {
      await mailAdminApi.addDomain(name);
      refresh();
      onClose();
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not add the domain.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add a mail domain</DialogTitle>
          <DialogDescription>The domain your organization&apos;s addresses are on, such as example.com.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (name.trim()) void add();
          }}
        >
          <Label htmlFor={id}>Domain</Label>
          <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder="example.com" autoComplete="off" autoFocus />
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter className="pt-2">
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !name.trim()}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Add
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DomainCard({ domain }: { domain: MailDomain }) {
  const toast = useToast();
  const refresh = useRefresh();
  const [busy, setBusy] = useState<null | 'verify' | 'check' | 'primary' | 'remove'>(null);
  const [message, setMessage] = useState('');

  const act = async (what: 'verify' | 'check' | 'primary' | 'remove') => {
    setBusy(what);
    setMessage('');
    try {
      if (what === 'verify') {
        const res = await mailAdminApi.verify(domain.id);
        if (!res.data.verified) setMessage('Not found yet. DNS changes can take a few minutes to show; check again soon.');
      } else if (what === 'check') {
        await mailAdminApi.check(domain.id);
      } else if (what === 'primary') {
        await mailAdminApi.makePrimary(domain.id);
        toast.success(`${domain.name} is the primary domain.`);
      } else {
        await mailAdminApi.remove(domain.id);
        toast.success(`${domain.name} was removed.`);
      }
      refresh();
    } catch (err) {
      setMessage(apiErrorMessage(err, 'That did not work. Try again.'));
    } finally {
      setBusy(null);
    }
  };

  const ownership = domain.checks.find((c) => c.record === 'verify');
  return (
    <section
      data-testid="mail-domain"
      data-domain={domain.name}
      aria-label={domain.name}
      className="min-w-0 space-y-3 rounded-lg border border-border p-3 sm:p-4"
    >
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="min-w-0 flex-1 break-all text-base font-semibold">{domain.name}</h4>
        {domain.primary ? (
          <span className="rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary">Primary</span>
        ) : (
          domain.verified && (
            <Button size="sm" variant="outline" disabled={busy !== null} onClick={() => void act('primary')}>
              Make primary
            </Button>
          )
        )}
      </div>
      {domain.verified && !domain.inEngine && (
        <p className="flex items-center gap-2 text-sm text-muted-foreground">
          <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
          Waiting for the mail server
        </p>
      )}
      {!domain.verified ? (
        <div className="space-y-3">
          <p className="text-sm">Add this TXT record at your DNS provider, then press Check now.</p>
          <DnsValueBox label="Ownership" kind="name" value={domain.verifyName} />
          <DnsValueBox label="Ownership" kind="value" value={domain.verifyValue} />
          {ownership && ownership.found && <FoundLine check={ownership} />}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" disabled={busy !== null} onClick={() => void act('verify')}>
              {busy === 'verify' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Check now
            </Button>
            <Button size="sm" variant="ghost" disabled={busy !== null} onClick={() => void act('remove')}>
              <Trash className="mr-2 h-4 w-4" aria-hidden="true" />
              Remove
            </Button>
          </div>
        </div>
      ) : (
        <div className="space-y-2">
          {domain.checks.map((c) => (
            <CheckRow key={c.record} check={c} />
          ))}
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <Button size="sm" variant="outline" disabled={busy !== null} onClick={() => void act('check')}>
              {busy === 'check' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Check again
            </Button>
            {!domain.primary && (
              <Button size="sm" variant="ghost" disabled={busy !== null} onClick={() => void act('remove')}>
                <Trash className="mr-2 h-4 w-4" aria-hidden="true" />
                Remove
              </Button>
            )}
          </div>
        </div>
      )}
      {message && (
        <p role="alert" className="text-sm text-destructive">
          {message}
        </p>
      )}
    </section>
  );
}

const TONE_ICON: Record<Tone, typeof CircleCheck> = {
  green: CircleCheck,
  red: CircleX,
  amber: TriangleExclamationPoint,
  grey: CircleDashed,
};

const TONE_CLASS: Record<Tone, string> = {
  green: 'text-emerald-600 dark:text-emerald-400',
  red: 'text-destructive',
  amber: 'text-amber-600 dark:text-amber-400',
  grey: 'text-muted-foreground',
};

/**
 * One record's check: its name and state, then what TeamUp expected, what it
 * found and how to fix it, stacked (never a table, so it fits a phone).
 */
function CheckRow({ check }: { check: DnsCheck }) {
  const tone = toneOf(check);
  const Icon = TONE_ICON[tone];
  const label = recordLabel(check.record);
  const values = dnsValues(check.expected);
  const showDetail = check.state !== 'ok' || check.record === 'dkim' || check.record === 'spf' || check.record === 'dmarc';
  return (
    <div
      data-testid="mail-check"
      data-record={check.record}
      data-state={check.state}
      className={cn('min-w-0 space-y-2 rounded-md border p-3', tone === 'grey' ? 'border-dashed bg-muted/40' : 'border-border')}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <Icon className={cn('h-4 w-4 shrink-0', TONE_CLASS[tone])} aria-hidden="true" />
        <span className="font-medium">{label}</span>
        {tone !== 'grey' && <span className={cn('text-sm', TONE_CLASS[tone])}>{stateWords(check)}</span>}
        {checkedAtKnown(check.checkedAt) && check.state !== 'not-yet' && (
          <span className="ml-auto text-xs text-muted-foreground">Checked {formatRelativeTime(check.checkedAt)}</span>
        )}
      </div>
      {check.state === 'not-yet' ? (
        <p className="text-sm text-muted-foreground">{check.fix}</p>
      ) : (
        showDetail && (
          <div className="space-y-2">
            {values.map((v, i) =>
              v.type ? (
                <div key={i} className="space-y-1">
                  <p className="text-xs text-muted-foreground">
                    Expected {v.type} record <span className="break-all font-mono">{v.name}</span>
                  </p>
                  <DnsValueBox label={label} kind="value" index={values.length > 1 ? i + 1 : undefined} value={v.value} />
                </div>
              ) : (
                <p key={i} className="text-sm text-muted-foreground">
                  {v.value}
                </p>
              )
            )}
            {check.state !== 'ok' && <FoundLine check={check} />}
            {check.state !== 'ok' && check.fix && (
              <p className="text-sm">
                <span className="font-medium">How to fix: </span>
                {check.fix}
              </p>
            )}
            {check.note && <p className="text-sm text-amber-700 dark:text-amber-300">{check.note}</p>}
          </div>
        )
      )}
    </div>
  );
}

function FoundLine({ check }: { check: DnsCheck }) {
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">Found</p>
      <p className="whitespace-pre-wrap break-all rounded bg-muted px-2 py-1 font-mono text-xs">{check.found || 'Nothing'}</p>
    </div>
  );
}

/**
 * A DNS name or value with its Copy button. A long value (a DKIM key) wraps
 * inside its monospace box and is never cut off.
 */
function DnsValueBox({ label, kind, value, index }: { label: string; kind: 'name' | 'value'; value: string; index?: number }) {
  const toast = useToast();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success('Copied.');
    } catch {
      toast.error('Could not copy. Select the text and copy it yourself.');
    }
  };
  const name = `Copy ${label} ${kind}${index ? ` ${index}` : ''}`;
  return (
    <div className="flex min-w-0 items-start gap-2">
      <code
        data-testid={kind === 'value' ? 'dns-value' : 'dns-name'}
        className={cn(
          'min-w-0 flex-1 rounded-md border border-border bg-muted px-2 py-[5px] font-mono text-xs leading-5',
          isLongValue(value) ? 'whitespace-pre-wrap break-all' : 'break-all'
        )}
      >
        {value}
      </code>
      <Button type="button" size="icon" variant="outline" className="h-8 w-8 shrink-0" aria-label={name} title={name} onClick={() => void copy()}>
        <Copy className="h-4 w-4" aria-hidden="true" />
      </Button>
    </div>
  );
}

// ── Sending ────────────────────────────────────────────────────────────────

const RELAY_KINDS: Array<{ value: RelayKind; label: string }> = [
  { value: 'none', label: 'None' },
  { value: 'ses', label: 'Amazon SES' },
  { value: 'postmark', label: 'Postmark' },
  { value: 'other', label: 'Other' },
];

interface RelayForm {
  kind: RelayKind;
  region: string;
  host: string;
  port: string;
  username: string;
  secret: string;
}

function relayFormOf(s: MailSettings): RelayForm {
  return {
    kind: s.relay.kind,
    region: s.relay.region ?? '',
    host: s.relay.kind === 'other' ? s.relay.host : '',
    port: s.relay.kind === 'other' && s.relay.port ? String(s.relay.port) : '587',
    username: s.relay.username,
    secret: '',
  };
}

function SendingCard({ settings }: { settings: MailSettings }) {
  const toast = useToast();
  const qc = useQueryClient();
  const [testing, setTesting] = useState(false);
  const [form, setForm] = useState<RelayForm>(() => relayFormOf(settings));
  const [saving, setSaving] = useState(false);
  const [relayMessage, setRelayMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const [sendingTest, setSendingTest] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [noreplyError, setNoreplyError] = useState('');
  const ids = { region: useId(), host: useId(), port: useId(), user: useId(), secret: useId(), noreply: useId() };

  useEffect(() => setForm(relayFormOf(settings)), [settings]);

  const put = (s: MailSettings) => qc.setQueryData(SETTINGS, s);

  const testPort25 = async () => {
    setTesting(true);
    try {
      await mailAdminApi.port25();
      await qc.invalidateQueries({ queryKey: SETTINGS });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not test sending.'));
    } finally {
      setTesting(false);
    }
  };

  const saveRelay = async () => {
    setSaving(true);
    setRelayMessage(null);
    try {
      const res = await mailAdminApi.setRelay({
        kind: form.kind,
        region: form.region || undefined,
        host: form.host || undefined,
        port: form.kind === 'other' ? Number(form.port) : undefined,
        username: form.username || undefined,
        secret: form.secret || undefined,
      });
      put(res.data);
      setRelayMessage({ ok: true, text: form.kind === 'none' ? 'Mail goes out directly again.' : 'Relay saved.' });
    } catch (err) {
      setRelayMessage({ ok: false, text: apiErrorMessage(err, 'Could not save the relay.') });
    } finally {
      setSaving(false);
    }
  };

  const sendTest = async () => {
    setSendingTest(true);
    setRelayMessage(null);
    try {
      const res = await mailAdminApi.testRelay();
      setRelayMessage({ ok: true, text: res.data.message });
    } catch (err) {
      setRelayMessage({ ok: false, text: apiErrorMessage(err, 'The test message could not be sent.') });
    } finally {
      setSendingTest(false);
    }
  };

  const setNoreply = async (on: boolean) => {
    setSwitching(true);
    setNoreplyError('');
    try {
      const res = await mailAdminApi.setNoreply(on);
      put(res.data);
    } catch (err) {
      setNoreplyError(apiErrorMessage(err, 'Could not change it.'));
    } finally {
      setSwitching(false);
    }
  };

  const set = (key: keyof RelayForm) => (e: ChangeEvent<HTMLInputElement>) => setForm((f) => ({ ...f, [key]: e.target.value }));
  const port25 = settings.port25;
  const needs = needsText(settings.noreplyNeeds);
  const address = settings.noreplyAddress || 'noreply@';
  const switchLabel = `Send TeamUp's own messages from ${address}`;
  const savedRelay = settings.relay.kind !== 'none';

  return (
    <Card>
      <CardHeader className="space-y-2 p-4 sm:p-6">
        <CardTitle className="flex items-center gap-2 text-xl">
          <Send className="h-5 w-5" aria-hidden="true" />
          Sending
        </CardTitle>
        <p className="text-sm text-muted-foreground">{WARM_UP}</p>
      </CardHeader>
      <CardContent className="space-y-6 p-4 pt-0 sm:p-6 sm:pt-0">
        <section aria-label="Port 25" className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <h4 className="flex-1 font-medium">Sending directly</h4>
            <Button size="sm" variant="outline" disabled={testing} onClick={() => void testPort25()}>
              {testing && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Test sending
            </Button>
          </div>
          <p data-testid="port25-result" data-state={port25.state} className="text-sm">
            {port25.state === 'open' && (
              <span className="text-emerald-700 dark:text-emerald-400">This server can send mail directly.</span>
            )}
            {port25.state === 'blocked' && <span className="text-destructive">{PORT25_BLOCKED}</span>}
            {port25.state === 'unknown' && <span className="text-muted-foreground">Not tested yet.</span>}
            {port25.checkedAt && <span className="text-muted-foreground"> Tested {formatRelativeTime(port25.checkedAt)}.</span>}
          </p>
        </section>

        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            void saveRelay();
          }}
        >
          <fieldset className="space-y-2">
            <legend className="font-medium">Relay</legend>
            <div role="radiogroup" aria-label="Relay" className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {RELAY_KINDS.map((k) => (
                <label
                  key={k.value}
                  className={cn(
                    'flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm',
                    form.kind === k.value ? 'border-primary bg-primary/5' : 'border-border'
                  )}
                >
                  <input
                    type="radio"
                    name="relay-kind"
                    value={k.value}
                    checked={form.kind === k.value}
                    onChange={() => setForm((f) => ({ ...f, kind: k.value, secret: '' }))}
                    className="h-4 w-4 accent-[hsl(var(--primary))]"
                  />
                  {k.label}
                </label>
              ))}
            </div>
          </fieldset>
          {form.kind === 'ses' && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field id={ids.region} label="Region" value={form.region} onChange={set('region')} placeholder="ap-south-1" />
              <Field id={ids.user} label="SMTP user name" value={form.username} onChange={set('username')} />
              <Field
                id={ids.secret}
                label="SMTP password"
                type="password"
                value={form.secret}
                onChange={set('secret')}
                placeholder={settings.relay.kind === 'ses' && settings.relay.hasSecret ? 'Saved; type to replace' : ''}
              />
            </div>
          )}
          {form.kind === 'postmark' && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field
                id={ids.secret}
                label="Server token"
                type="password"
                value={form.secret}
                onChange={set('secret')}
                placeholder={settings.relay.kind === 'postmark' && settings.relay.hasSecret ? 'Saved; type to replace' : ''}
              />
            </div>
          )}
          {form.kind === 'other' && (
            <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
              <Field id={ids.host} label="Host" value={form.host} onChange={set('host')} placeholder="smtp.example.com" />
              <Field id={ids.port} label="Port" value={form.port} onChange={set('port')} inputMode="numeric" />
              <Field id={ids.user} label="User name" value={form.username} onChange={set('username')} />
              <Field
                id={ids.secret}
                label="Password"
                type="password"
                value={form.secret}
                onChange={set('secret')}
                placeholder={settings.relay.kind === 'other' && settings.relay.hasSecret ? 'Saved; type to replace' : ''}
              />
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" disabled={saving}>
              {saving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Save relay
            </Button>
            {savedRelay && (
              <Button type="button" size="sm" variant="outline" disabled={sendingTest} onClick={() => void sendTest()}>
                {sendingTest && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                Send a test message
              </Button>
            )}
          </div>
          {relayMessage && (
            <p role={relayMessage.ok ? 'status' : 'alert'} className={cn('text-sm', relayMessage.ok ? 'text-emerald-700 dark:text-emerald-400' : 'text-destructive')}>
              {relayMessage.text}
            </p>
          )}
        </form>

        <section aria-label="TeamUp's own messages" className="space-y-2 rounded-lg border border-border p-3">
          <div className="flex items-start gap-3">
            <Switch
              id={ids.noreply}
              checked={settings.noreplyOn}
              disabled={switching || (!settings.noreplyOn && settings.noreplyNeeds.length > 0)}
              onCheckedChange={(on) => void setNoreply(on)}
              aria-label={switchLabel}
              className="mt-0.5"
            />
            <div className="min-w-0 flex-1 space-y-1">
              <Label htmlFor={ids.noreply} className="break-words leading-snug">
                {switchLabel}
              </Label>
              <p className="text-sm text-muted-foreground">
                Invitations, reminders and password resets come from your own domain, signed with its DKIM key. Off, they go
                through the mail server under Organization, Email, as before.
              </p>
              {!settings.noreplyOn && needs && (
                <p data-testid="noreply-needs" className="text-sm text-amber-700 dark:text-amber-300">
                  {needs}
                </p>
              )}
              {noreplyError && (
                <p role="alert" className="text-sm text-destructive">
                  {noreplyError}
                </p>
              )}
            </div>
          </div>
        </section>
      </CardContent>
    </Card>
  );
}

function Field({
  id,
  label,
  ...props
}: { id: string; label: string } & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <div className="min-w-0 space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} autoComplete="off" {...props} />
    </div>
  );
}

// ── Limits ─────────────────────────────────────────────────────────────────

function LimitsCard({ settings }: { settings: MailSettings }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [mb, setMB] = useState(String(bytesToMB(settings.maxAttachmentBytes)));
  const [cap, setCap] = useState(String(settings.dailySendLimit));
  const [pattern, setPattern] = useState(settings.addressPattern);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const ids = { mb: useId(), cap: useId(), pattern: useId() };

  const save = async () => {
    const bytes = mbToBytes(mb);
    const daily = parseDailyCap(cap);
    if (bytes === null) return setError('Attachments in one mail can be from 1 MB to 50 MB.');
    if (daily === null) return setError('The daily sending cap is a number from 1 to 10,000.');
    setSaving(true);
    setError('');
    try {
      const res = await mailAdminApi.setLimits({ addressPattern: pattern, dailySendLimit: daily, maxAttachmentBytes: bytes });
      qc.setQueryData(SETTINGS, res.data);
      toast.success('Mail limits saved.');
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not save the mail limits.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card>
      <CardHeader className="p-4 sm:p-6">
        <CardTitle className="flex items-center gap-2 text-xl">
          <SlidersHorizontal className="h-5 w-5" aria-hidden="true" />
          Limits
        </CardTitle>
      </CardHeader>
      <CardContent className="p-4 pt-0 sm:p-6 sm:pt-0">
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <div className="grid gap-4 sm:grid-cols-2">
            <Field id={ids.mb} label="Attachments in one mail (MB)" inputMode="numeric" value={mb} onChange={(e) => setMB(e.target.value)} />
            <Field id={ids.cap} label="Mail one person sends in a day" inputMode="numeric" value={cap} onChange={(e) => setCap(e.target.value)} />
          </div>
          <div className="min-w-0 space-y-1.5">
            <Label htmlFor={ids.pattern}>Address pattern</Label>
            <select
              id={ids.pattern}
              value={pattern}
              onChange={(e) => setPattern(e.target.value)}
              className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 sm:max-w-sm"
            >
              {ADDRESS_PATTERNS.map((p) => (
                <option key={p.value} value={p.value}>
                  {p.label}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">Used for new people&apos;s addresses once mailboxes are on.</p>
          </div>
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <Button type="submit" size="sm" disabled={saving}>
            {saving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Save limits
          </Button>
        </form>
      </CardContent>
    </Card>
  );
}
