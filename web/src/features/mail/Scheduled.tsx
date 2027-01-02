import { NavLink, Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronLeft, Clock, LoaderCircle, Pencil, Send, X } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { composeApi, scheduledKey, type ScheduledMail } from './composeApi';
import { openDraft } from './composeOpen';
import { mailHref } from './list';
import { refreshMail } from './moves';
import { mailError } from './readApi';
import { scheduledWords } from './sendLater';

/** The messages waiting to go from a mailbox, soonest first. */
export function useScheduled(box: string | undefined) {
  return useQuery({
    queryKey: scheduledKey(box ?? ''),
    queryFn: () => composeApi.scheduled(box ?? ''),
    enabled: !!box,
    refetchOnWindowFocus: true,
    retry: false,
  });
}

/** Scheduled in the folder column, under the six, with how many wait. */
export function ScheduledLink({ box, roomy }: { box: string; roomy?: boolean }) {
  const { data } = useScheduled(box);
  const n = data?.length ?? 0;
  return (
    <NavLink
      to={`/mail/${box}/scheduled`}
      aria-label="Scheduled"
      className={({ isActive }) =>
        cn(
          'flex w-full min-w-0 items-center gap-3 rounded-lg px-3 py-2 text-small font-medium transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring coarse:min-h-11',
          roomy && 'min-h-12 text-body',
          isActive ? 'bg-primary-subtle font-semibold text-primary-subtle-foreground' : 'text-foreground hover:bg-accent'
        )
      }
    >
      <Clock className={cn('h-4 w-4 shrink-0', roomy && 'h-5 w-5')} aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">Scheduled</span>
      {n > 0 && <span className="text-caption font-semibold tabular-nums text-muted-foreground">{n}</span>}
    </NavLink>
  );
}

function ScheduledRow({ box, item }: { box: string; item: ScheduledMail }) {
  const client = useQueryClient();
  const toast = useToast();
  const refresh = () => {
    void client.invalidateQueries({ queryKey: scheduledKey(box) });
    refreshMail(client);
  };
  const cancel = useMutation({
    mutationFn: () => composeApi.cancelScheduled(box, item.id),
    onSuccess: () => {
      toast.status('Not scheduled. It is in Drafts.');
      refresh();
    },
    onError: (err) => toast.error(mailError(err, 'Could not cancel the scheduled message.')),
  });
  const now = useMutation({
    mutationFn: () => composeApi.sendScheduledNow(box, item.id),
    onSuccess: () => {
      toast.success('Sent');
      refresh();
    },
    onError: (err) => {
      toast.error(mailError(err, 'Could not send the message.'));
      refresh();
    },
  });
  const busy = cancel.isPending || now.isPending;
  return (
    <li data-testid="scheduled-row" data-subject={item.subject} className="flex flex-col gap-2 border-b border-border px-4 py-3 lg:flex-row lg:items-center lg:gap-4 lg:px-6">
      <div className="min-w-0 flex-1">
        <p className="truncate text-small font-semibold">{item.to.join(', ') || 'Nobody'}</p>
        <p className="truncate text-small text-muted-foreground">{item.subject || '(no subject)'}</p>
        {item.failure ? (
          <p role="alert" className="text-caption text-destructive">
            Could not send: {item.failure}
          </p>
        ) : (
          <p className="flex items-center gap-1 text-caption text-primary">
            <Clock className="size-3" aria-hidden="true" />
            Sends {scheduledWords(new Date(item.sendAt))}
          </p>
        )}
      </div>
      <div className="flex shrink-0 gap-2">
        {/* Edited and saved, it keeps its time (the server moves the schedule to the saved draft). */}
        <Button variant="ghost" size="sm" disabled={busy} onClick={() => openDraft(box, item.draftId)}>
          <Pencil aria-hidden="true" />
          Edit
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={() => cancel.mutate()}>
          <X aria-hidden="true" />
          Cancel
        </Button>
        <Button size="sm" disabled={busy} busy={now.isPending} onClick={() => now.mutate()}>
          <Send aria-hidden="true" />
          Send now
        </Button>
      </div>
    </li>
  );
}

/** The Scheduled folder: what waits to go, soonest first, with Cancel and Send now. */
export function ScheduledPane({ box }: { box: string }) {
  const { data, isLoading, error, refetch } = useScheduled(box);
  return (
    <section aria-labelledby="scheduled-heading" data-testid="scheduled-pane" className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex shrink-0 items-center gap-2 border-b border-border px-4 py-3 lg:px-6">
        <Link to={mailHref(box, 'inbox')} className="-ml-2 flex size-11 items-center justify-center rounded-full text-muted-foreground hover:bg-accent lg:hidden" aria-label="Back to Inbox">
          <ChevronLeft aria-hidden="true" />
        </Link>
        <h1 id="scheduled-heading" className="text-title font-bold lg:text-body">
          Scheduled
        </h1>
        {data && data.length > 0 && <span className="text-small text-muted-foreground">{data.length}</span>}
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {isLoading ? (
          <div className="flex items-center justify-center p-6 text-sm text-muted-foreground" role="status">
            <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
            Loading
          </div>
        ) : error ? (
          <div className="flex flex-col items-center gap-3 p-6 text-center" role="alert">
            <p className="text-sm text-muted-foreground">{mailError(error, 'Could not read your scheduled mail.')}</p>
            <Button size="sm" variant="outline" onClick={() => void refetch()}>
              Try again
            </Button>
          </div>
        ) : !data || data.length === 0 ? (
          <EmptyState icon={<Clock />} title="Nothing scheduled">
            Choose Send later beside Send to have a message go at a time you pick.
          </EmptyState>
        ) : (
          <ul aria-label="Scheduled messages">
            {data.map((item) => (
              <ScheduledRow key={item.id} box={box} item={item} />
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
