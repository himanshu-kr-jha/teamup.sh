import { useEffect, useId, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { AxiosError } from 'axios';
import { Copy, KeyRound, LoaderCircle, Plus, TriangleAlert } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { SettingsSection as Section } from './SettingsSection';
import { ImportCard } from './ImportCard';
import { Button } from '@teamup/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { Textarea } from '@teamup/ui/textarea';
import { FormDialog } from '@/shared/components/FormDialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { useStorageMe } from '@/features/storage/api';
import { MAIL_ME_KEY, mailApi, type AppPassword, type MailMeOn } from './api';
import { DownloadMailSection } from './DownloadMailSection';
import { OOO_KEY, OutOfOfficeFields } from './OutOfOfficeSection';
import { emptyOutOfOffice, outOfOfficeChanged, outOfOfficeProblem, todayAsDay, type OutOfOffice } from './outOfOffice';
import { MAIL_KEYS, mailError, mailReadApi } from './readApi';
import { SIGNATURE_MAX, signatureProblem } from './settings';
import { addressKindNote, connectionSettings, groupSecret, LABEL_MAX, labelProblem, mailUsageLine, unsavedLine } from './settings';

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
      <Copy aria-hidden="true" />
      {withText && 'Copy'}
    </Button>
  );
}

const dateFormat = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

function madeOn(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : `Made ${dateFormat.format(d)}`;
}

/** The automatic reply as the form starts it: what the server holds, or an empty one for today. */
function replyForm(data: OutOfOffice | undefined): OutOfOffice {
  if (!data) return emptyOutOfOffice(todayAsDay());
  return { ...data, startsOn: data.startsOn || todayAsDay(), endsOn: data.endsOn || data.startsOn || todayAsDay() };
}

/**
 * The signature and the automatic reply, written on the page and saved
 * together with one Save. What the server holds fills them once it is known,
 * and again when it changes elsewhere.
 */
function useMailDrafts() {
  const qc = useQueryClient();
  const toast = useToast();
  const signature = useQuery({ queryKey: MAIL_KEYS.signature, queryFn: mailReadApi.signature });
  const reply = useQuery({ queryKey: OOO_KEY, queryFn: mailApi.outOfOffice });
  const savedSignature = signature.data ?? '';
  const savedReply = useMemo(() => replyForm(reply.data), [reply.data]);
  const [text, setText] = useState('');
  const [form, setForm] = useState<OutOfOffice>(savedReply);
  const [asked, setAsked] = useState(false);
  const [signatureError, setSignatureError] = useState('');
  const [replyError, setReplyError] = useState('');
  useEffect(() => setText(savedSignature), [savedSignature]);
  useEffect(() => setForm(savedReply), [savedReply]);

  const signatureChanged = text.trim() !== savedSignature.trim();
  const replyChanged = outOfOfficeChanged(form, savedReply);
  const signatureTrouble = signatureProblem(text);
  const replyTrouble = asked ? outOfOfficeProblem(form) : '';

  const discard = () => {
    setText(savedSignature);
    setForm(savedReply);
    setAsked(false);
    setSignatureError('');
    setReplyError('');
  };

  const save = async () => {
    setAsked(true);
    if ((replyChanged && outOfOfficeProblem(form)) || (signatureChanged && signatureTrouble)) return;
    const jobs: Promise<boolean>[] = [];
    if (signatureChanged) {
      jobs.push(
        mailReadApi.setSignature(text.trim()).then(
          () => {
            setSignatureError('');
            qc.setQueryData(MAIL_KEYS.signature, text.trim());
            return true;
          },
          (err) => {
            setSignatureError(refusal(err, 'Could not save the signature.'));
            return false;
          }
        )
      );
    }
    if (replyChanged) {
      const { source: _source, ...body } = form;
      jobs.push(
        mailApi.setOutOfOffice({ ...body, subject: body.subject.trim(), body: body.body.trim() }).then(
          (kept) => {
            setReplyError('');
            qc.setQueryData(OOO_KEY, kept);
            return true;
          },
          (err) => {
            setReplyError(mailError(err, 'Could not save the automatic reply.'));
            return false;
          }
        )
      );
    }
    const done = await Promise.all(jobs);
    if (done.every(Boolean)) {
      setAsked(false);
      toast.success('Mail settings saved.');
    }
  };

  return {
    signature: {
      text,
      change: (next: string) => {
        setText(next);
        setSignatureError('');
      },
      changed: signatureChanged,
      problem: signatureTrouble || signatureError,
    },
    reply: {
      form,
      change: (patch: Partial<OutOfOffice>) => {
        setForm((f) => ({ ...f, ...patch }));
        setReplyError('');
      },
      changed: replyChanged,
      problem: replyTrouble,
      error: replyError,
      loadFailed: reply.isError && !reply.data,
    },
    save,
    discard,
  };
}

/** Across the foot of the page while something is not saved: what, and the one Save. */
function SaveBar({ parts, onSave, onDiscard }: { parts: string[]; onSave: () => Promise<void>; onDiscard: () => void }) {
  if (parts.length === 0) return null;
  return (
    <div
      role="region"
      aria-label="Changes not saved"
      data-testid="mail-save-bar"
      className="sticky bottom-3 z-10 mt-2 flex flex-wrap items-center gap-3 rounded-lg bg-foreground px-4 py-3 text-small text-background shadow-dialog"
    >
      <TriangleAlert className="h-4 w-4 shrink-0" aria-hidden="true" />
      <p aria-live="polite" className="min-w-0 flex-1 basis-48">
        {unsavedLine(parts)}
      </p>
      <div className="flex shrink-0 gap-2">
        <Button size="sm" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" onClick={onDiscard}>
          Discard
        </Button>
        <Button size="sm" onClick={onSave}>
          Save changes
        </Button>
      </div>
    </div>
  );
}

/**
 * Settings, Mail: the person's addresses, their signature and automatic
 * reply (saved together with one Save), what a mail app needs to reach their
 * mail with their app passwords, and a download of it all
 * (.scratch/mail/spec.md, section 2). Shown only to somebody with a mailbox.
 */
export function MailSettingsCard({ me }: { me: MailMeOn }) {
  const storage = useStorageMe();
  const [making, setMaking] = useState(false);
  const [revoking, setRevoking] = useState<AppPassword | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const drafts = useMailDrafts();
  const signatureId = useId();
  const unsaved = [drafts.signature.changed && 'Signature', drafts.reply.changed && 'Automatic reply'].filter(Boolean) as string[];

  return (
    <div data-testid="mail-card" className="min-w-0">
      <header className="pb-4">
        <h2 className="text-page font-semibold">Mail</h2>
        <p className="mt-1 text-small text-muted-foreground">
          Your signature and automatic reply save together with one button. Mail apps and downloads act at once.
        </p>
      </header>

      <Section title={me.addresses.length === 1 ? 'Your address' : 'Your addresses'} description="Your organization's mail administrators can change these.">
        <ul className="space-y-2">
          {me.addresses.map((a) => (
            <li
              key={a.address}
              data-testid="mail-address"
              data-kind={a.kind}
              className="flex min-w-0 items-center gap-3 rounded-lg border border-border py-2 pl-3 pr-2"
            >
              <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
                <span className="min-w-0 truncate text-body font-medium" title={a.address}>
                  {a.address}
                </span>
                {a.kind === 'main' ? <Badge>Main</Badge> : addressKindNote(a.kind) && <span className="text-small text-muted-foreground">{addressKindNote(a.kind)}</span>}
              </span>
              <CopyButton value={a.address} name={`Copy ${a.address}`} />
            </li>
          ))}
        </ul>
        <p data-testid="mail-usage" className="text-small text-muted-foreground">
          {mailUsageLine(me.mailbox.usedBytes, storage.data?.quotaBytes ?? null)}
        </p>
      </Section>

      <Section title="Signature" description="Added under every email you write." unsaved={drafts.signature.changed} testId="mail-signature">
        <Label htmlFor={signatureId}>Signature</Label>
        <Textarea
          id={signatureId}
          value={drafts.signature.text}
          rows={4}
          maxLength={SIGNATURE_MAX}
          placeholder="Your name, your role"
          aria-invalid={drafts.signature.problem ? true : undefined}
          onChange={(e) => drafts.signature.change(e.target.value)}
        />
        <p className="text-caption text-muted-foreground">Plain text, below what you write and above the quoted message in a reply.</p>
        {drafts.signature.problem && (
          <p role="alert" className="text-small text-destructive">
            {drafts.signature.problem}
          </p>
        )}
      </Section>

      <Section
        title="Automatic reply"
        description="Sent once to each person who writes while you are away."
        unsaved={drafts.reply.changed}
        testId="mail-ooo"
      >
        <OutOfOfficeFields
          form={drafts.reply.form}
          onChange={drafts.reply.change}
          problem={drafts.reply.problem}
          error={drafts.reply.error}
          loadFailed={drafts.reply.loadFailed}
        />
      </Section>

      <Section
        title="Mail apps"
        description="Read this mailbox in Apple Mail, Outlook, Thunderbird or your phone's own mail app. Changes here happen at once."
      >
        <div aria-label="Mail app settings" role="group" className="space-y-3">
          {connectionSettings(me.connect).map((group) => (
            <div key={group.title} data-testid="mail-connect" className="min-w-0 rounded-lg bg-muted px-3 py-2">
              <p className="text-small font-medium">{group.title}</p>
              <dl className="mt-1 space-y-1 text-small">
                {group.rows.map((row) => (
                  // On a phone the label sits above its value, so the value has the whole width; wider, they share a line.
                  <div key={row.label} className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 sm:grid-cols-[5.5rem_minmax(0,1fr)_auto]">
                    <dt className="col-span-2 text-caption text-muted-foreground sm:col-span-1 sm:text-small">{row.label}</dt>
                    <dd className={cn('flex min-h-8 min-w-0 items-center', row.copy ? 'break-all font-mono text-caption' : 'break-words')}>{row.value}</dd>
                    {row.copy ? <CopyButton value={row.value} name={row.copy} /> : <span aria-hidden="true" className="w-8" />}
                  </div>
                ))}
              </dl>
            </div>
          ))}
        </div>

        <div aria-label="App passwords" role="group" className="space-y-2 pt-2">
          <h4 className="text-small font-medium">App passwords</h4>
          <p className="text-small text-muted-foreground">
            Sign in to a mail app with one of these, never your TeamUp password. One for each app, so you can stop one without changing the others; up to 10.
          </p>
          {me.appPasswords.length === 0 ? (
            <p className="text-small text-muted-foreground">No app passwords yet.</p>
          ) : (
            <ul className="divide-y divide-border rounded-lg border border-border">
              {me.appPasswords.map((p) => (
                <li key={p.id} data-testid="app-password" className="flex min-w-0 items-center gap-3 px-3 py-2">
                  <KeyRound className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <p className="break-words text-small font-medium">{p.label}</p>
                    <p className="text-caption text-muted-foreground">{madeOn(p.createdAt)}</p>
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    className="shrink-0 text-destructive hover:text-destructive"
                    aria-label={`Revoke ${p.label}`}
                    onClick={() => setRevoking(p)}
                  >
                    Revoke
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <Button size="sm" variant="outline" onClick={() => setMaking(true)}>
            <Plus aria-hidden="true" />
            Make an app password
          </Button>
        </div>
      </Section>

      <ImportCard me={me} />

      <Section
        title="Download my mail"
        description="Every folder, or the ones you choose, as one .zip with a .mbox file for each folder. Spam is left out; the file is kept for 7 days."
      >
        <DownloadMailSection />
      </Section>

      <SaveBar parts={unsaved} onSave={drafts.save} onDiscard={drafts.discard} />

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
    </div>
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
            <p className="text-small font-medium text-warning-subtle-foreground">You will not see this again.</p>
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
