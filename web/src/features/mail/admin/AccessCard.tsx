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
  actionsSummary,
  confirmSentence,
  newestFirst,
  reasonHelp,
  untilWords,
  whenWords,
  type AccessEntry,
} from '../access';
import { mailHref } from '../list';
import { MAIL_KEYS } from '../readApi';
import { ACCESS_LOG_KEY, mailAdminApi } from './api';
import { useDirectory } from './PeoplePicker';

const SELECT =
  'block h-10 w-full min-w-0 cursor-pointer truncate rounded-md border border-input bg-background px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring';

/** One opening in the audit list: who opened whose mailbox and why, until when, and what was read. */
function Entry({ e }: { e: AccessEntry }) {
  const ended = untilWords(e.until) === 'ended';
  return (
    <li data-testid="mail-access-entry" className="space-y-1.5 px-3 py-3 text-sm sm:px-4">
      <p className="break-anywhere">
        <span className="font-semibold">{e.actorName}</span> opened <span className="font-semibold">{e.mailboxName}</span>&apos;s mailbox
      </p>
      <p className="break-anywhere text-muted-foreground">&ldquo;{e.reason}&rdquo;</p>
      <p className="text-xs text-muted-foreground">
        {whenWords(e.startedAt)}, {ended ? `ended ${whenWords(e.until)}` : untilWords(e.until)} &middot; {actionsSummary(e.actions)}
      </p>
      {e.actions.length > 0 && (
        <ul className="space-y-0.5 border-l-2 border-border pl-3 text-xs">
          {e.actions.map((a, i) => (
            <li key={`${a.at}-${i}`} className="break-anywhere">
              <span className="text-muted-foreground">{a.kind === 'read' ? 'Read' : a.kind === 'searched' ? 'Searched for' : 'Downloaded'}</span> {a.what || 'Untitled'}
            </li>
          ))}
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
  const dir = useDirectory();
  const people = useMemo(
    () => dir.people.filter((p) => p.id !== user?.id).sort((a, b) => a.name.localeCompare(b.name)),
    [dir.people, user?.id]
  );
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
                <option value="">{dir.people.length === 0 ? 'Loading people' : 'Choose a person'}</option>
                {people.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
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
          <p className="text-sm text-muted-foreground">Every opening, newest first, with what was read and downloaded. Nothing here can be changed or deleted.</p>
        </CardHeader>
        <CardContent className="p-0">
          {log.isPending ? (
            <p className="p-4 text-sm text-muted-foreground sm:p-6" role="status">
              <LoaderCircle className="mr-2 inline h-4 w-4 animate-spin" aria-hidden="true" />
              Loading
            </p>
          ) : log.isError ? (
            <p className="p-4 text-sm text-destructive sm:p-6" role="alert">
              {apiErrorMessage(log.error, 'Could not load the list.')}
            </p>
          ) : entries.length === 0 ? (
            <p className="p-4 text-sm text-muted-foreground sm:p-6" data-testid="mail-access-empty">
              Nobody has opened a mailbox.
            </p>
          ) : (
            <ul data-testid="mail-access-log" aria-label="Mailbox openings" className="divide-y divide-border border-t border-border">
              {entries.map((e) => (
                <Entry key={e.id} e={e} />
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
