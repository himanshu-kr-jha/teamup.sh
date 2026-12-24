import { useQuery } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Button } from '@/shared/components/ui/button';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { feedsApi } from './api';
import type { Feed, FeedEvent, FeedEventState } from './types';

const STATE: Record<FeedEventState, { label: string; className: string }> = {
  delivered: { label: 'Delivered', className: 'bg-emerald-500/10 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300' },
  pending: { label: 'Waiting', className: 'bg-blue-500/10 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300' },
  skipped: { label: 'Not posted (skipped)', className: 'bg-slate-500/10 text-slate-700 dark:bg-slate-400/20 dark:text-slate-300' },
  failed: { label: 'Failed', className: 'bg-red-500/10 text-red-700 dark:bg-red-500/20 dark:text-red-300' },
};

/** How often the list is asked for again while it is open. */
const REFRESH_MS = 5000;

const timeOf = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });

function EventRow({ event }: { event: FeedEvent }) {
  const state = STATE[event.state] ?? STATE.pending;
  return (
    <li className="space-y-0.5 py-2" data-testid="feed-event" data-state={event.state}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="text-xs text-muted-foreground">{timeOf(event.receivedAt)}</span>
        <span className={cn('rounded-full px-2 py-0.5 text-xs font-semibold', state.className)}>{state.label}</span>
        {event.test && <span className="rounded-full border border-border px-2 py-0.5 text-xs">Test</span>}
        <span className="font-mono text-xs text-muted-foreground">{event.card.event}</span>
      </div>
      <p className="break-anywhere text-sm">
        {event.card.project && <span className="font-semibold">{event.card.project}: </span>}
        {event.card.title}
      </p>
      {event.lastError && (
        <p className="break-anywhere text-xs text-destructive" data-testid="feed-event-error">
          {event.lastError}
        </p>
      )}
    </li>
  );
}

/** The last events a feed received, newest first, and what became of each. */
export function FeedEvents({ feed, onClose }: { feed: Feed | null; onClose: () => void }) {
  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['feed-events', feed?.id],
    queryFn: () => feedsApi.events(feed!.id),
    enabled: !!feed,
    refetchInterval: REFRESH_MS,
  });
  const events = data?.data.events ?? [];

  return (
    <Dialog open={!!feed} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>Last events of {feed?.name}</DialogTitle>
          <DialogDescription>Newest first. This updates every few seconds while it is open.</DialogDescription>
        </DialogHeader>
        {isLoading ? (
          <p className="flex items-center gap-2 text-sm text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
            Loading events
          </p>
        ) : error && events.length === 0 ? (
          <div role="alert" className="space-y-2 text-sm">
            <p className="text-destructive">{apiErrorMessage(error, 'Could not load the events.')}</p>
            <Button size="sm" variant="outline" onClick={() => void refetch()}>Retry</Button>
          </div>
        ) : events.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nothing has been received yet. Send a test event to see it here.</p>
        ) : (
          <ul className="max-h-[60vh] divide-y divide-border overflow-y-auto">
            {events.map((e) => (
              <EventRow key={e.id} event={e} />
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}
