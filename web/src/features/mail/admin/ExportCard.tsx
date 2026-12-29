import { useId, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Download, LoaderCircle, PackageOpen, ScrollText, Trash2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Label } from '@/shared/components/ui/label';
import { Textarea } from '@/shared/components/ui/textarea';
import { apiErrorMessage } from '@/shared/api/errors';
import { useAuth } from '@/features/auth/AuthProvider';
import { useToast } from '@/shared/hooks/useToast';
import { formatBytes } from '@/features/storage/storage';
import { whenWords } from '../access';
import { EXPORTS_KEY, EXPORT_LOG_KEY, EXPORT_MAILBOXES_KEY, mailAdminApi, type MailExport } from './api';
import { exportConfirmSentence, exportProblem, leavingSteps, trailTitle } from './exportWords';

const STATE_WORDS: Record<MailExport['state'], string> = {
  queued: 'Waiting',
  running: 'Being put together',
  ready: 'Ready',
  failed: 'Failed',
  deleted: 'Deleted',
};

function ExportRow({ e, onDownload, onDelete, busy }: { e: MailExport; onDownload: (id: string) => void; onDelete: (id: string) => void; busy: boolean }) {
  const what = e.kind === 'all' ? 'Every mailbox' : (e.people ?? []).join(', ') || 'Mailboxes';
  return (
    <li data-testid="mail-export-entry" data-state={e.state} className="space-y-1 px-4 py-3 text-sm sm:px-6">
      <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
        <p className="min-w-0 flex-1 break-anywhere">
          <span className="font-semibold">{what}</span>{' '}
          <span className="text-muted-foreground">
            &middot; {STATE_WORDS[e.state]}
            {e.state === 'ready' && ` · ${e.messages} messages, ${formatBytes(e.size)}`}
          </span>
        </p>
        <div className="flex gap-2">
          {e.state === 'ready' && (
            <Button size="sm" variant="outline" onClick={() => onDownload(e.id)} disabled={busy}>
              <Download className="mr-1.5 h-4 w-4" aria-hidden="true" />
              Download
            </Button>
          )}
          {(e.state === 'ready' || e.state === 'failed') && (
            <Button size="sm" variant="outline" onClick={() => onDelete(e.id)} disabled={busy} aria-label={`Delete the download of ${what}`}>
              <Trash2 className="h-4 w-4" aria-hidden="true" />
            </Button>
          )}
        </div>
      </div>
      {e.state === 'failed' && e.stateReason && <p className="text-destructive">{e.stateReason}</p>}
      <p className="text-xs text-muted-foreground">
        {e.reason ? `“${e.reason}” · ` : ''}
        asked {whenWords(e.createdAt)}
        {e.state === 'ready' && e.expiresAt ? `, deleted on ${whenWords(e.expiresAt)}` : ''}
      </p>
    </li>
  );
}

/**
 * Organization, Mail, "Export mailboxes" (spec section 10, "Export"), for whoever holds mail.access: pick
 * people, give a reason, confirm, and download the zip when it is ready. Every ask and every download is
 * written to the record that cannot be changed, which is listed below. The owner alone also sees "Export
 * every mailbox" and the checklist for leaving TeamUp Mail.
 */
export function ExportCard() {
  const { user } = useAuth();
  const toast = useToast();
  const client = useQueryClient();
  const ids = { reason: useId(), help: useId(), title: useId() };
  const isOwner = !!user?.roles?.includes('owner');
  const boxes = useQuery({ queryKey: EXPORT_MAILBOXES_KEY, queryFn: () => mailAdminApi.exportMailboxes() });
  const exportsQuery = useQuery({
    queryKey: EXPORTS_KEY,
    queryFn: () => mailAdminApi.exports(),
    // A waiting or running export is checked again until it is ready.
    refetchInterval: (q) => ((q.state.data ?? []).some((e) => e.state === 'queued' || e.state === 'running') ? 3_000 : false),
  });
  const log = useQuery({ queryKey: EXPORT_LOG_KEY, queryFn: () => mailAdminApi.exportLog(), refetchOnWindowFocus: true });
  const mine = useMemo(() => (exportsQuery.data ?? []).filter((e) => e.kind !== 'own'), [exportsQuery.data]);
  const [picked, setPicked] = useState<string[]>([]);
  const [reason, setReason] = useState('');
  const [asking, setAsking] = useState<'admin' | 'all' | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const names = (boxes.data ?? []).filter((b) => picked.includes(b.id)).map((b) => b.name);
  const problem = (every: boolean) => exportProblem(picked.length, reason, every);

  const start = async () => {
    if (!asking) return;
    setBusy(true);
    setError('');
    try {
      await mailAdminApi.startExport({ kind: asking, mailboxIds: asking === 'all' ? [] : picked, reason: reason.trim() });
      setAsking(null);
      setPicked([]);
      setReason('');
      toast.success('Putting the mail together. You will be told when it is ready.');
      void client.invalidateQueries({ queryKey: EXPORTS_KEY });
      void client.invalidateQueries({ queryKey: EXPORT_LOG_KEY });
    } catch (err) {
      setAsking(null);
      setError(apiErrorMessage(err, 'Could not start the export.'));
    } finally {
      setBusy(false);
    }
  };

  const download = async (id: string) => {
    setBusy(true);
    try {
      window.location.assign(await mailAdminApi.exportLink(id));
      void client.invalidateQueries({ queryKey: EXPORT_LOG_KEY });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not make the link.'));
    } finally {
      setBusy(false);
    }
  };

  const remove = async (id: string) => {
    setBusy(true);
    try {
      await mailAdminApi.deleteExport(id);
      toast.success('The file is deleted. The record of the export stays.');
      void client.invalidateQueries({ queryKey: EXPORTS_KEY });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not delete it.'));
    } finally {
      setBusy(false);
    }
  };

  const readyAll = mine.some((e) => e.kind === 'all' && e.state === 'ready');
  return (
    <section aria-labelledby={ids.title} className="space-y-6">
      <Card>
        <CardHeader className="space-y-2 p-4 sm:p-6">
          <CardTitle id={ids.title} className="flex items-center gap-2 text-xl">
            <PackageOpen className="h-5 w-5" aria-hidden="true" />
            Export mailboxes
          </CardTitle>
          <p className="text-sm text-muted-foreground">
            For a legal hold or for leaving TeamUp. Each mailbox becomes one .mbox file per folder, with a manifest of flags and dates; Spam is
            left out and Trash is included. The file is kept for 7 days. Every ask and every download is recorded for good with your reason, and
            the person is not told.
          </p>
        </CardHeader>
        <CardContent className="space-y-4 p-4 pt-0 sm:p-6 sm:pt-0">
          <fieldset className="space-y-1.5">
            <legend className="text-sm font-medium">Mailboxes</legend>
            {boxes.isPending ? (
              <p className="text-sm text-muted-foreground" role="status">
                Loading
              </p>
            ) : (boxes.data ?? []).length === 0 ? (
              <p className="text-sm text-muted-foreground">There is no mailbox to export.</p>
            ) : (
              <ul className="max-h-64 divide-y divide-border overflow-y-auto rounded-md border border-border">
                {(boxes.data ?? []).map((b) => (
                  <li key={b.id}>
                    <label className="flex min-h-11 cursor-pointer items-center gap-3 px-3 py-2 text-sm">
                      <input
                        type="checkbox"
                        className="h-4 w-4 shrink-0"
                        checked={picked.includes(b.id)}
                        onChange={(e) => setPicked((p) => (e.target.checked ? [...p, b.id] : p.filter((x) => x !== b.id)))}
                      />
                      <span className="min-w-0 flex-1 break-anywhere">
                        {b.name}
                        {b.kind === 'left' && ' (left)'}
                        {b.kind === 'shared' && ' (shared inbox)'}
                        <span className="block text-xs text-muted-foreground">{b.address}</span>
                      </span>
                    </label>
                  </li>
                ))}
              </ul>
            )}
          </fieldset>
          <div className="space-y-1.5">
            <Label htmlFor={ids.reason}>Reason</Label>
            <Textarea
              id={ids.reason}
              value={reason}
              rows={3}
              maxLength={1000}
              aria-describedby={ids.help}
              onChange={(e) => setReason(e.target.value)}
              placeholder="For example: legal hold for the supplier dispute, ticket LEG-214"
            />
            <p id={ids.help} className="text-xs text-muted-foreground">
              At least 10 characters. It is shown in the record below.
            </p>
          </div>
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button disabled={!!problem(false)} title={problem(false) || undefined} onClick={() => setAsking('admin')}>
              Prepare export
            </Button>
            {isOwner && (
              <Button variant="outline" disabled={!!problem(true)} title={problem(true) || undefined} onClick={() => setAsking('all')}>
                Export every mailbox
              </Button>
            )}
          </div>
        </CardContent>
        {mine.length > 0 && (
          <CardContent className="p-0">
            <ul data-testid="mail-export-list" aria-label="Your exports" className="divide-y divide-border border-t border-border">
              {mine.map((e) => (
                <ExportRow key={e.id} e={e} onDownload={(id) => void download(id)} onDelete={(id) => void remove(id)} busy={busy} />
              ))}
            </ul>
          </CardContent>
        )}
      </Card>

      <Card>
        <CardHeader className="space-y-1 p-4 sm:p-6">
          <CardTitle className="flex items-center gap-2 text-xl">
            <ScrollText className="h-5 w-5" aria-hidden="true" />
            Who has exported mail
          </CardTitle>
          <p className="text-sm text-muted-foreground">Every export of other people&rsquo;s mail, newest first. Nothing here can be changed or deleted.</p>
        </CardHeader>
        <CardContent className="p-0">
          {(log.data ?? []).length === 0 ? (
            <p className="px-4 pb-4 pt-0 text-sm text-muted-foreground sm:px-6 sm:pb-6">Nobody has exported mail.</p>
          ) : (
            <ul data-testid="mail-export-log" aria-label="Exports of mail" className="divide-y divide-border border-t border-border">
              {(log.data ?? []).map((e) => {
                const t = trailTitle(e);
                return (
                  <li key={e.id} data-testid="mail-export-log-entry" className="space-y-1 px-4 py-3 text-sm sm:px-6">
                    <p className="break-anywhere">
                      <span className="font-semibold">{t.actor}</span> {t.verb} <span className="font-semibold">{t.what}</span>
                    </p>
                    <p className="break-anywhere text-muted-foreground">&ldquo;{e.reason}&rdquo;</p>
                    <p className="text-xs text-muted-foreground">
                      {whenWords(e.at)} &middot; {e.downloads.length === 0 ? 'not downloaded' : `downloaded ${e.downloads.length} time${e.downloads.length === 1 ? '' : 's'}`}
                    </p>
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>

      {isOwner && (
        <Card>
          <CardHeader className="space-y-1 p-4 sm:p-6">
            <CardTitle className="text-xl">Leaving TeamUp Mail</CardTitle>
            <p className="text-sm text-muted-foreground">Nothing is locked in. These are the steps, in order.</p>
          </CardHeader>
          <CardContent className="p-4 pt-0 sm:p-6 sm:pt-0">
            <ol data-testid="mail-leaving-steps" className="space-y-3 text-sm">
              {leavingSteps(readyAll).map((step, i) => (
                <li key={i} className="flex gap-3" data-done={step.done}>
                  <span
                    aria-hidden="true"
                    className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-border text-xs text-muted-foreground"
                  >
                    {step.done ? <Check className="h-3.5 w-3.5 text-primary" /> : i + 1}
                  </span>
                  <span className="min-w-0 break-anywhere">{step.text}</span>
                </li>
              ))}
            </ol>
          </CardContent>
        </Card>
      )}

      <Dialog open={asking !== null} onOpenChange={(next) => !busy && !next && setAsking(null)}>
        <DialogContent role="dialog" className="max-w-md">
          <DialogHeader>
            <DialogTitle>{asking === 'all' ? 'Export every mailbox?' : 'Export this mail?'}</DialogTitle>
            <DialogDescription>{exportConfirmSentence(names, asking === 'all')}</DialogDescription>
          </DialogHeader>
          <p className="break-anywhere rounded-md bg-muted/50 px-3 py-2 text-sm">{reason.trim()}</p>
          <DialogFooter>
            <Button variant="outline" onClick={() => setAsking(null)} disabled={busy}>
              Cancel
            </Button>
            <Button onClick={() => void start()} disabled={busy}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Export
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}
