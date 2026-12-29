import { useEffect, useId, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { AxiosError } from 'axios';
import { Copy, KeyRound, LoaderCircle, Plus } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Textarea } from '@/shared/components/ui/textarea';
import { FormDialog } from '@/shared/components/FormDialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { useStorageMe } from '@/features/storage/api';
import { MAIL_ME_KEY, mailApi, type AppPassword, type MailMeOn } from './api';
import { DownloadMailSection } from './DownloadMailSection';
import { OutOfOfficeSection } from './OutOfOfficeSection';
import { MAIL_KEYS, mailReadApi } from './readApi';
import { SIGNATURE_MAX, signatureProblem } from './settings';
import { addressKindNote, connectionSettings, groupSecret, LABEL_MAX, labelProblem, mailUsageLine } from './settings';

const NOT_ANSWERING = 'The mail server is not answering. Try again in a few minutes.';

/** The server's own words for a refusal, including a 503 that says the mail server is down. */
function refusal(err: unknown, fallback: string): string {
  const e = err as AxiosError<{ error?: string }>;
  if (e?.response?.status === 503) return e.response.data?.error || NOT_ANSWERING;
  return apiErrorMessage(err, fallback);
}

function CopyButton({ value, name, className, withText }: { value: string; name: string; className?: string; withText?: boolean }) {
  const toast = useToast();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success('Copied.');
    } catch {
      toast.error('Could not copy. Select the text and copy it yourself.');
    }
  };
  return (
    <Button
      type="button"
      size={withText ? 'sm' : 'icon'}
      variant="outline"
      className={cn(withText ? 'shrink-0' : 'h-8 w-8 shrink-0', className)}
      aria-label={name}
      title={name}
      onClick={() => void copy()}
    >
      <Copy className={cn('h-4 w-4', withText && 'mr-2')} aria-hidden="true" />
      {withText && 'Copy'}
    </Button>
  );
}

const dateFormat = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

function madeOn(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : `Made ${dateFormat.format(d)}`;
}

/**
 * Settings, Mail: the person's addresses, how much their mail uses, what a
 * mail app needs to reach it, and their app passwords
 * (.scratch/mail/spec.md, section 2). Shown only to somebody with a mailbox.
 */
export function MailSettingsCard({ me }: { me: MailMeOn }) {
  const storage = useStorageMe();
  const [making, setMaking] = useState(false);
  const [revoking, setRevoking] = useState<AppPassword | null>(null);
  const qc = useQueryClient();
  const toast = useToast();

  return (
    <Card data-testid="mail-card">
      <CardHeader>
        <CardTitle>Mail</CardTitle>
      </CardHeader>
      <CardContent className="space-y-6">
        <section aria-label="Your addresses" className="space-y-2">
          <h4 className="text-sm font-medium">{me.addresses.length === 1 ? 'Your address' : 'Your addresses'}</h4>
          <ul className="space-y-1.5">
            {me.addresses.map((a) => (
              <li key={a.address} data-testid="mail-address" data-kind={a.kind} className="min-w-0">
                <span className="break-all font-mono text-sm">{a.address}</span>
                {addressKindNote(a.kind) && (
                  <span className="ml-2 inline-block rounded-full bg-muted px-2 py-0.5 text-xs text-muted-foreground">
                    {addressKindNote(a.kind)}
                  </span>
                )}
              </li>
            ))}
          </ul>
          <p className="text-xs text-muted-foreground">Your organization&apos;s mail administrators can change these.</p>
          <p data-testid="mail-usage" className="text-sm">
            {mailUsageLine(me.mailbox.usedBytes, storage.data?.quotaBytes ?? null)}
          </p>
        </section>

        <section aria-label="Mail app settings" className="space-y-3">
          <div className="space-y-1">
            <h4 className="text-sm font-medium">Reading mail in a mail app</h4>
            <p className="text-sm text-muted-foreground">
              Thunderbird, Outlook or your phone&apos;s own mail app asks for these. Sign in with an app password, never your
              TeamUp password.
            </p>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            {connectionSettings(me.connect).map((group) => (
              <div
                key={group.title}
                data-testid="mail-connect"
                className={cn('min-w-0 space-y-2 rounded-lg border border-border p-3', group.title === 'Signing in' && 'sm:col-span-2')}
              >
                <p className="text-sm font-medium">{group.title}</p>
                <dl className="space-y-2 text-sm sm:space-y-1">
                  {group.rows.map((row) => (
                    // On a phone the label sits above its value, so the value has the whole width;
                    // wider, they share a line. Every row is as tall as a Copy button.
                    <div
                      key={row.label}
                      className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 sm:grid-cols-[4.5rem_minmax(0,1fr)_auto]"
                    >
                      <dt className="col-span-2 text-xs text-muted-foreground sm:col-span-1 sm:text-sm">{row.label}</dt>
                      <dd className={cn('flex min-h-8 min-w-0 items-center', row.copy ? 'break-all font-mono text-xs' : 'break-words')}>
                        {row.value}
                      </dd>
                      {row.copy ? <CopyButton value={row.value} name={row.copy} /> : <span aria-hidden="true" className="w-8" />}
                    </div>
                  ))}
                </dl>
              </div>
            ))}
          </div>
        </section>

        <SignatureSection />

        <OutOfOfficeSection />

        <section aria-label="App passwords" className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-sm font-medium">App passwords</h4>
            <Button size="sm" onClick={() => setMaking(true)}>
              <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
              Make an app password
            </Button>
          </div>
          <p className="text-sm text-muted-foreground">
            One for each mail app, so you can stop one without changing the others. You can have up to 10.
          </p>
          {me.appPasswords.length === 0 ? (
            <p className="text-sm text-muted-foreground">No app passwords yet.</p>
          ) : (
            <ul className="space-y-2">
              {me.appPasswords.map((p) => (
                <li key={p.id} data-testid="app-password" className="flex min-w-0 items-center gap-3 rounded-lg border border-border p-3">
                  <KeyRound className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <p className="break-words text-sm font-medium">{p.label}</p>
                    <p className="text-xs text-muted-foreground">{madeOn(p.createdAt)}</p>
                  </div>
                  <Button size="sm" variant="outline" className="shrink-0" aria-label={`Revoke ${p.label}`} onClick={() => setRevoking(p)}>
                    Revoke
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </section>

        <DownloadMailSection />
      </CardContent>

      {making && <MakeAppPasswordDialog onClose={() => setMaking(false)} />}
      <FormDialog
        open={revoking !== null}
        onOpenChange={(open) => !open && setRevoking(null)}
        title={revoking ? `Revoke ${revoking.label}?` : 'Revoke'}
        description="The mail app using it stops reaching your mail at once. You can make a new one any time."
        submitLabel="Revoke"
        destructive
        onSubmit={async () => {
          if (!revoking) return;
          // A refusal shows in the dialog, in the server's words.
          await mailApi.revokeAppPassword(revoking.id);
          await qc.invalidateQueries({ queryKey: MAIL_ME_KEY });
          toast.success(`${revoking.label} was revoked.`);
        }}
      />
    </Card>
  );
}

/** The person's signature: plain text, added below what they write and above what they quote. */
function SignatureSection() {
  const id = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useQuery({ queryKey: MAIL_KEYS.signature, queryFn: mailReadApi.signature });
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const saved = data ?? '';
  // The saved text fills the box once it is known, and again when it changes elsewhere.
  useEffect(() => {
    setText(saved);
  }, [saved]);
  const problem = signatureProblem(text);
  const save = async () => {
    setBusy(true);
    setError('');
    try {
      await mailReadApi.setSignature(text.trim());
      await qc.invalidateQueries({ queryKey: MAIL_KEYS.signature });
      toast.success('Signature saved.');
    } catch (err) {
      setError(refusal(err, 'Could not save the signature.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-label="Signature" className="space-y-2" data-testid="mail-signature">
      <Label htmlFor={id} className="text-sm font-medium">
        Signature
      </Label>
      <Textarea
        id={id}
        value={text}
        rows={4}
        maxLength={SIGNATURE_MAX}
        placeholder="Your name, your role"
        onChange={(e) => {
          setText(e.target.value);
          setError('');
        }}
        className="max-w-xl"
      />
      <p className="text-sm text-muted-foreground">Plain text. It is added below what you write in a new message, and above the quoted message in a reply.</p>
      {(problem || error) && (
        <p role="alert" className="text-sm text-destructive">
          {problem || error}
        </p>
      )}
      <Button size="sm" onClick={() => void save()} disabled={busy || !!problem || text.trim() === saved.trim()}>
        {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
        Save signature
      </Button>
    </section>
  );
}

function MakeAppPasswordDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [label, setLabel] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [secret, setSecret] = useState('');
  const id = useId();
  const problem = labelProblem(label);

  const make = async () => {
    setBusy(true);
    setError('');
    try {
      const res = await mailApi.makeAppPassword(label.trim());
      setSecret(res.data.secret);
      void qc.invalidateQueries({ queryKey: MAIL_ME_KEY });
    } catch (err) {
      setError(refusal(err, 'Could not make the app password.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        // Closing by a stray tap outside would lose the secret before it is copied.
        onInteractOutside={(e) => {
          if (secret) e.preventDefault();
        }}
      >
        <DialogHeader>
          <DialogTitle>Make an app password</DialogTitle>
          <DialogDescription>
            {secret
              ? `Type this into ${label.trim()} as the password, with your address as the user name.`
              : 'Name it after the mail app that will use it, so you know which to revoke later.'}
          </DialogDescription>
        </DialogHeader>
        {secret ? (
          <div className="space-y-3">
            <div className="flex min-w-0 items-center gap-2">
              <code
                data-testid="app-password-secret"
                className="min-w-0 flex-1 break-words rounded-md border border-border bg-muted px-3 py-2 font-mono text-base leading-7 tracking-wide"
              >
                {groupSecret(secret)}
              </code>
              <CopyButton value={secret} name="Copy" withText />
            </div>
            <p className="text-sm font-medium text-amber-700 dark:text-amber-300">You will not see this again.</p>
            <DialogFooter>
              <Button type="button" onClick={onClose}>
                Done
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form
            className="space-y-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (!problem) void make();
            }}
          >
            <Label htmlFor={id}>Label</Label>
            <Input
              id={id}
              value={label}
              onChange={(e) => {
                setLabel(e.target.value);
                setError('');
              }}
              placeholder="Phone, Thunderbird"
              maxLength={LABEL_MAX}
              autoComplete="off"
              autoFocus
            />
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            <DialogFooter className="pt-2">
              <Button type="button" variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button type="submit" disabled={busy || !!problem} title={label ? problem || undefined : undefined}>
                {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                Make
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
