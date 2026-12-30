import { useEffect, useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleAlert, CircleCheck, Download, LoaderCircle, Trash2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Label } from '@/shared/components/ui/label';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { exportApi, exportBusy, exportProblem, exportStateLine, exportStateTitle, foldersToSend, MAIL_EXPORT_KEYS, type MailExport } from './exportMail';

/**
 * Settings, Mail, "Download my mail": the person's own mail as a .zip with one
 * .mbox file for each folder, built in the background and kept for 7 days
 * (.scratch/mail/spec.md, section 10, "Export").
 */
export function DownloadMailSection() {
  const qc = useQueryClient();
  const toast = useToast();
  const { on } = useWebSocket();
  const [onlySome, setOnlySome] = useState(false);
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [error, setError] = useState('');
  const choiceId = useId();

  const list = useQuery({
    queryKey: MAIL_EXPORT_KEYS.list,
    queryFn: exportApi.list,
    // The live update below is the quick way; this catches one that was missed.
    refetchInterval: (q) => (q.state.data?.some((e) => exportBusy(e)) ? 3000 : false),
  });
  const folders = useQuery({ queryKey: MAIL_EXPORT_KEYS.folders, queryFn: exportApi.folders, enabled: onlySome });
  const current: MailExport | undefined = list.data?.[0];
  const busy = exportBusy(current);

  useEffect(() => on('mail.export', () => void qc.invalidateQueries({ queryKey: MAIL_EXPORT_KEYS.list })), [on, qc]);

  const start = useMutation({
    mutationFn: () => exportApi.start(foldersToSend(folders.data ?? [], chosen, onlySome)),
    onSuccess: (made) => {
      setError('');
      // The new one replaces the last at once, before the list is asked for again.
      qc.setQueryData<MailExport[]>(MAIL_EXPORT_KEYS.list, [made]);
      void qc.invalidateQueries({ queryKey: MAIL_EXPORT_KEYS.list });
    },
    onError: (err) => setError(apiErrorMessage(err, 'Could not start putting your mail together.')),
  });
  const remove = useMutation({
    mutationFn: (id: string) => exportApi.remove(id),
    onSuccess: () => {
      toast.success('The download was deleted.');
      void qc.invalidateQueries({ queryKey: MAIL_EXPORT_KEYS.list });
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not delete the download.')),
  });
  const download = useMutation({
    mutationFn: async (id: string) => {
      const url = await exportApi.link(id);
      // The link saves the file by itself (it says "attachment"), so the page stays where it is.
      const a = document.createElement('a');
      a.href = url;
      a.rel = 'noopener';
      document.body.appendChild(a);
      a.click();
      a.remove();
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not make a link to the download.')),
  });

  const problem = exportProblem(onlySome, chosen.size);
  const toggle = (path: string) =>
    setChosen((was) => {
      const next = new Set(was);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });

  return (
    <section aria-label="Download my mail" className="space-y-3" data-testid="mail-export-section">
      <h4 className="text-sm font-medium">Download my mail</h4>
      <p className="text-sm text-muted-foreground">
        Get a copy of your mail as one .zip file with a .mbox file for each folder, which Thunderbird, Apple Mail and most mail apps can open. Spam is left
        out. The file is kept for 7 days.
      </p>

      <div className="space-y-2">
        <div className="flex items-start gap-2">
          <input
            id={choiceId}
            type="checkbox"
            checked={onlySome}
            onChange={(e) => setOnlySome(e.target.checked)}
            className="mt-0.5 h-4 w-4 shrink-0 accent-[hsl(var(--primary))]"
          />
          <Label htmlFor={choiceId} className="font-normal leading-snug">
            Only some folders
          </Label>
        </div>
        {onlySome && (
          <ul aria-label="Folders to download" className="grid gap-1.5 sm:grid-cols-2" data-testid="mail-export-folders">
            {(folders.data ?? []).map((f) => (
              <li key={f.path} className="min-w-0">
                <label className="flex min-w-0 cursor-pointer items-start gap-2 rounded-lg border border-border px-3 py-2 text-sm has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring">
                  <input
                    type="checkbox"
                    checked={chosen.has(f.path)}
                    onChange={() => toggle(f.path)}
                    className="mt-0.5 h-4 w-4 shrink-0 accent-[hsl(var(--primary))]"
                  />
                  <span className="min-w-0 flex-1 break-words">{f.path}</span>
                  <span className="shrink-0 tabular-nums text-xs text-muted-foreground">{f.messages}</span>
                </label>
              </li>
            ))}
            {folders.isLoading && <li className="text-sm text-muted-foreground">Loading your folders</li>}
          </ul>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-3">
        <Button size="sm" variant={current?.state === 'ready' ? 'outline' : 'default'} onClick={() => start.mutate()} disabled={busy || start.isPending || !!problem}>
          {(busy || start.isPending) && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
          Prepare download
        </Button>
        {current?.state === 'ready' && <p className="text-xs text-muted-foreground">A new download replaces this one.</p>}
        {problem && <p className="text-xs text-muted-foreground">{problem}</p>}
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      {current && (
        <div
          data-testid="mail-export"
          data-state={current.state}
          aria-live="polite"
          className="flex min-w-0 flex-col gap-3 rounded-lg border border-border p-3 sm:flex-row sm:items-center"
        >
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <StateIcon state={current.state} />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium">{exportStateTitle(current)}</p>
              <p className={cn('break-words text-sm', current.state === 'failed' ? 'text-destructive' : 'text-muted-foreground')}>
                {exportStateLine(current)}
              </p>
            </div>
          </div>
          {current.state === 'ready' && (
            <div className="flex shrink-0 gap-2">
              <Button size="sm" onClick={() => download.mutate(current.id)} disabled={download.isPending}>
                {download.isPending ? (
                  <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
                ) : (
                  <Download className="mr-2 h-4 w-4" aria-hidden="true" />
                )}
                Download
              </Button>
              <Button size="sm" variant="outline" onClick={() => remove.mutate(current.id)} disabled={remove.isPending}>
                <Trash2 className="mr-2 h-4 w-4" aria-hidden="true" />
                Delete
              </Button>
            </div>
          )}
          {current.state === 'failed' && (
            <Button size="sm" variant="outline" className="shrink-0" onClick={() => remove.mutate(current.id)} disabled={remove.isPending}>
              Dismiss
            </Button>
          )}
        </div>
      )}
    </section>
  );
}

function StateIcon({ state }: { state: MailExport['state'] }) {
  if (state === 'ready') return <CircleCheck className="mt-0.5 h-5 w-5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />;
  if (state === 'failed') return <CircleAlert className="mt-0.5 h-5 w-5 shrink-0 text-destructive" aria-hidden="true" />;
  return <LoaderCircle className="mt-0.5 h-5 w-5 shrink-0 animate-spin text-muted-foreground" aria-hidden="true" />;
}
