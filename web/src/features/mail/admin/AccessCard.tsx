import { useId, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Eye, LoaderCircle, ScrollText } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Label } from '@/shared/components/ui/label';
import { Textarea } from '@/shared/components/ui/textarea';
import { apiErrorMessage } from '@/shared/api/errors';
import { useAuth } from '@/features/auth/AuthProvider';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import {
  ACCESS_CHOICES,
  REASON_MAX,
  accessProblem,
  actionWords,
  actionsSummary,
  confirmSentence,
  entryTitle,
  newestFirst,
  reasonHelp,
  untilWords,
  whenWords,
  type AccessAction,
  type AccessEntry,
} from '../access';
import { mailHref } from '../list';
import { MAIL_KEYS } from '../readApi';
import { ACCESS_LOG_KEY, ACCESS_PEOPLE_KEY, mailAdminApi } from './api';

const SELECT =
  'block h-10 w-full min-w-0 cursor-pointer truncate rounded-md border border-input bg-background px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring';

/** One thing done, with the conversations a listed or searched page showed, which open on demand. */
function Action({ a }: { a: AccessAction }) {
  const words = actionWords(a);
  return (
    <li data-testid="mail-access-action" data-kind={a.kind} className="break-anywhere">
      {a.subjects && a.subjects.length > 0 ? (
        <details>
          <summary className="cursor-pointer">
            {words} <span className="text-muted-foreground">&middot; {whenWords(a.at)}</span>
          </summary>
          <ul className="mt-1 space-y-0.5 pl-4 text-muted-foreground">
            {a.subjects.map((subject, i) => (
              <li key={`${i}-${subject}`} className="break-anywhere">
                {subject || 'Untitled'}
              </li>
            ))}
          </ul>
        </details>
      ) : (
        <>
          {words} <span className="text-muted-foreground">&middot; {whenWords(a.at)}</span>
        </>
      )}
    </li>
  );
}

/**
 * One entry in the audit list: who opened whose mailbox and why, until when, and what was done; or a receiver's
 * reading of a leaver's mailbox. A running opening can be ended here by anybody who sees the list (the owner and
 * whoever may read somebody else's mail).
 */
function Entry({ e, onEnd, ending }: { e: AccessEntry; onEnd: (sessionId: string) => void; ending: boolean }) {
  const ended = untilWords(e.until) === 'ended';
  const title = entryTitle(e);
  const running = e.kind !== 'left' && !!e.sessionId && (e.active ?? !ended);
  return (
    <li data-testid="mail-access-entry" className="space-y-1.5 px-4 py-3 text-sm sm:px-6">
      <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
        <p className="min-w-0 flex-1 break-anywhere">
          <span className="font-semibold">{title.actor}</span> {title.verb} <span className="font-semibold">{title.mailbox}</span>
          {title.tail}
        </p>
        {running && (
          <Button size="sm" variant="outline" onClick={() => onEnd(e.sessionId!)} disabled={ending}>
            End now
          </Button>
        )}
      </div>
      {e.kind !== 'left' && <p className="break-anywhere text-muted-foreground">&ldquo;{e.reason}&rdquo;</p>}
      <p className="text-xs text-muted-foreground">
        {e.kind === 'left'
          ? `${whenWords(e.startedAt)} to ${whenWords(e.until)}`
          : `${whenWords(e.startedAt)}, ${running ? untilWords(e.until) : `ended ${whenWords(e.until)}`}`}{' '}
        &middot; {actionsSummary(e.actions)}
      </p>
      {e.actions.length > 0 && (
        <ul className="space-y-0.5 border-l-2 border-border pl-3 text-xs">
          {e.actions.map((a, i) => (
            <Action key={`${a.at}-${i}`} a={a} />
          ))}
          {(e.moreActions ?? 0) > 0 && <li className="text-muted-foreground">and {e.moreActions} more</li>}
        </ul>
      )}
    </li>
  );
}

/**
 * Organization, Mail, "Read a mailbox" (spec section 8), for whoever holds
 * mail.access (the owner holds every permission): open one person's mailbox
 * read-only with a reason, and the audit list of every opening below it.
 */
export function AccessCard() {
  const { user } = useAuth();
  const toast = useToast();
  const client = useQueryClient();
  const ids = { person: useId(), reason: useId(), hours: useId(), help: useId() };
  // Everybody whose mailbox may be opened: the server leaves out the caller, the owner and anybody without a mailbox.
  const peopleQuery = useQuery({ queryKey: ACCESS_PEOPLE_KEY, queryFn: () => mailAdminApi.accessPeople() });
  const people = useMemo(
    () => (peopleQuery.data ?? []).filter((p) => p.userId !== user?.id).map((p) => ({ id: p.userId, name: p.name, left: p.left })),
    [peopleQuery.data, user?.id]
  );
  const [ending, setEnding] = useState(false);
  const end = async (sessionId: string) => {
    setEnding(true);
    try {
      await mailAdminApi.endAccess(sessionId);
      toast.success('The opening has ended.');
      void client.invalidateQueries({ queryKey: ACCESS_LOG_KEY });
      void client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not end it.'));
    } finally {
      setEnding(false);
    }
  };
  const [userId, setUserId] = useState('');
  const [reason, setReason] = useState('');
  const [hours, setHours] = useState<number>(ACCESS_CHOICES[0].hours);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [opened, setOpened] = useState<{ mailboxId: string; name: string } | null>(null);
  const chosen = people.find((p) => p.id === userId);
  const problem = accessProblem({ userId, reason });

  const log = useQuery({ queryKey: ACCESS_LOG_KEY, queryFn: () => mailAdminApi.accessLog(), refetchOnWindowFocus: true });
  const entries = useMemo(() => newestFirst(log.data ?? []), [log.data]);

  const open = async () => {
    if (!chosen) return;
    setBusy(true);
    setError('');
    try {
      const { data } = await mailAdminApi.openAccess({ userId, reason: reason.trim(), hours });
      setAsking(false);
      setOpened({ mailboxId: data.mailboxId, name: chosen.name });
      setReason('');
      toast.success(`${chosen.name}'s mailbox is open for reading.`);
      void client.invalidateQueries({ queryKey: ACCESS_LOG_KEY });
      void client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
    } catch (err) {
      setAsking(false);
      setError(apiErrorMessage(err, 'Could not open that mailbox.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section aria-labelledby={`${ids.person}-title`} className="space-y-6">
      <Card>
        <CardHeader className="space-y-2 p-4 sm:p-6">
          <CardTitle id={`${ids.person}-title`} className="flex items-center gap-2 text-xl">
            <Eye className="h-5 w-5" aria-hidden="true" />
            Read a mailbox
          </CardTitle>
          <p className="text-sm text-muted-foreground">
            For a legal hold or an investigation. The mailbox opens read-only in your Mail, nothing in it is marked read, and Spam is not shown.
            Every opening is recorded for good with your reason, and the person is not told.
          </p>
        </CardHeader>
        <CardContent className="p-4 pt-0 sm:p-6 sm:pt-0">
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (!problem) setAsking(true);
            }}
          >
            <div className="space-y-1.5">
              <Label htmlFor={ids.person}>Person</Label>
              <select id={ids.person} value={userId} onChange={(e) => setUserId(e.target.value)} className={SELECT}>
                <option value="">{peopleQuery.isPending ? 'Loading people' : people.length === 0 ? 'Nobody has a mailbox to open' : 'Choose a person'}</option>
                {people.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.left ? `${p.name} (left)` : p.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor={ids.reason}>Reason</Label>
              <Textarea
                id={ids.reason}
                value={reason}
                maxLength={REASON_MAX + 200}
                rows={3}
                aria-describedby={ids.help}
                onChange={(e) => setReason(e.target.value)}
                placeholder="For example: legal hold for the supplier dispute, ticket LEG-214"
              />
              <p id={ids.help} className="text-xs text-muted-foreground">
                {reasonHelp(reason)}
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor={ids.hours}>For how long</Label>
              <select id={ids.hours} value={hours} onChange={(e) => setHours(Number(e.target.value))} className={cn(SELECT, 'block sm:max-w-xs')}>
                {ACCESS_CHOICES.map((c) => (
                  <option key={c.hours} value={c.hours}>
                    {c.label}
                  </option>
                ))}
              </select>
            </div>
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            {opened && (
              <p role="status" className="text-sm">
                {opened.name}&apos;s mailbox is open.{' '}
                <Link to={mailHref(opened.mailboxId, 'inbox')} className="font-medium text-primary underline underline-offset-2">
                  Go to Mail
                </Link>
              </p>
            )}
            <Button type="submit" disabled={!!problem} title={problem || undefined}>
              Open
            </Button>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="space-y-1 p-4 sm:p-6">
          <CardTitle className="flex items-center gap-2 text-xl">
            <ScrollText className="h-5 w-5" aria-hidden="true" />
            Who has read mail
          </CardTitle>
          <p className="text-sm text-muted-foreground">
            Every opening, and what receivers read in the mailboxes of people who left, newest first, with what was listed, read, downloaded
            and changed. Nothing here can be changed or deleted.
          </p>
        </CardHeader>
        <CardContent className="p-0">
          {log.isPending ? (
            <p className="px-4 pb-4 pt-0 text-sm text-muted-foreground sm:px-6 sm:pb-6" role="status">
              <LoaderCircle className="mr-2 inline h-4 w-4 animate-spin" aria-hidden="true" />
              Loading
            </p>
          ) : log.isError ? (
            <p className="px-4 pb-4 pt-0 text-sm text-destructive sm:px-6 sm:pb-6" role="alert">
              {apiErrorMessage(log.error, 'Could not load the list.')}
            </p>
          ) : entries.length === 0 ? (
            <p className="px-4 pb-4 pt-0 text-sm text-muted-foreground sm:px-6 sm:pb-6" data-testid="mail-access-empty">
              Nobody has opened a mailbox.
            </p>
          ) : (
            <ul data-testid="mail-access-log" aria-label="Mailbox openings" className="divide-y divide-border border-t border-border">
              {entries.map((e) => (
                <Entry key={e.id} e={e} onEnd={(id) => void end(id)} ending={ending} />
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Dialog open={asking} onOpenChange={(next) => !busy && setAsking(next)}>
        <DialogContent role="dialog" className="max-w-md">
          <DialogHeader>
            <DialogTitle>Read {chosen?.name ?? 'this mailbox'}?</DialogTitle>
            <DialogDescription>{confirmSentence(chosen?.name ?? 'this person')}</DialogDescription>
          </DialogHeader>
          <p className="break-anywhere rounded-md bg-muted/50 px-3 py-2 text-sm">{reason.trim()}</p>
          <DialogFooter>
            <Button variant="outline" onClick={() => setAsking(false)} disabled={busy}>
              Cancel
            </Button>
            <Button onClick={() => void open()} disabled={busy}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Open
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}
