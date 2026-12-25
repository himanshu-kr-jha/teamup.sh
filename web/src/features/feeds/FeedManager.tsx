import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, History, Pencil, Plus, Radio, RefreshCw, Send, Trash2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { FormDialog } from '@/shared/components/FormDialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { formatRelativeTime } from '@/shared/utils/cn';
import { feedsApi } from './api';
import { eventCountLabel } from './eventChoice';
import { filterSummary } from './filters';
import { FeedEvents } from './FeedEvents';
import { FeedForm, SOURCE_NAME, destinationLabel, isConnectedSource, type FeedFormResult } from './FeedForm';
import { FeedSecretDialog, type Reveal } from './FeedSecretDialog';
import type { Feed, FeedDestination } from './types';

/** "GitHub · acme/billing-api · Private", "Bitbucket · every repository", or "Webhook". */
function sourceLabel(feed: Feed): string {
  const name = SOURCE_NAME[feed.source] ?? feed.source;
  if (!isConnectedSource(feed.source)) return name;
  if (!feed.repository) return `${name} · every repository`;
  return [name, feed.repository.name, feed.repository.private && 'Private'].filter(Boolean).join(' · ');
}

type Dialogs =
  | { kind: 'form'; feed?: Feed }
  | { kind: 'events'; feed: Feed }
  | { kind: 'replace'; feed: Feed }
  | { kind: 'delete'; feed: Feed }
  | null;

/**
 * Feeds, listed with what can be done to each. In a channel's settings it is
 * that channel's feeds and new ones post there; in Admin it is every feed of
 * the organization and a new one asks where it posts.
 */
export function FeedManager({
  channel,
  mine,
}: {
  channel?: { id: string; name?: string };
  /** The signed-in person: their personal feeds, posting to their own conversation. */
  mine?: { id: string; name: string };
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const scope = mine ? 'mine' : (channel?.id ?? 'all');
  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['feeds', scope],
    queryFn: () => (mine ? feedsApi.mine() : feedsApi.list(channel?.id)),
  });
  const feeds = data?.data.feeds ?? [];
  const [dialog, setDialog] = useState<Dialogs>(null);
  const [reveal, setReveal] = useState<Reveal | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  const fixedDestination: FeedDestination | undefined = mine
    ? { type: 'person', id: mine.id, name: mine.name }
    : channel
      ? { type: 'channel', id: channel.id, name: channel.name ?? 'this channel' }
      : undefined;

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['feeds'] });
    // A feed to a person or a team makes or archives their conversations.
    void queryClient.invalidateQueries({ queryKey: ['channels'] });
  };

  const done = (result: FeedFormResult) => {
    refresh();
    if (result.url || result.secret) {
      setReveal({
        feedName: result.feed.name,
        url: result.url,
        secret: result.secret,
        verify: result.feed.verify,
        source: result.feed.source,
      });
    } else {
      toast.success('Feed saved.');
    }
  };

  const sendTest = async (feed: Feed) => {
    setBusy(feed.id);
    try {
      await feedsApi.sendTest(feed.id);
      toast.success('Test event sent');
      // The row's "Last event" moves too, or it would still say "No events yet".
      void queryClient.invalidateQueries({ queryKey: ['feeds'] });
      void queryClient.invalidateQueries({ queryKey: ['feed-events', feed.id] });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not send a test event.'));
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="space-y-3" data-testid="feeds-manager">
      {isLoading ? (
        <ul className="space-y-2" aria-label="Loading feeds" data-testid="feeds-loading">
          {[0, 1].map((i) => (
            <li key={i} className="h-24 animate-pulse rounded-lg border border-border bg-muted/50" />
          ))}
        </ul>
      ) : error ? (
        <div role="alert" className="flex flex-col items-start gap-2 rounded-lg border border-destructive/20 bg-destructive/10 p-3 text-sm text-destructive">
          <p className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            {apiErrorMessage(error, 'Could not load the feeds.')}
          </p>
          <Button size="sm" variant="outline" onClick={() => void refetch()}>
            Retry
          </Button>
        </div>
      ) : feeds.length === 0 ? (
        <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-border p-6 text-center" data-testid="feeds-empty">
          <Radio className="h-8 w-8 text-muted-foreground" aria-hidden="true" />
          <p className="max-w-sm text-sm text-muted-foreground">
            {mine
              ? 'Get events from Tekton, Harbor, your own scripts, or anything that can send a web request in a private conversation only you can read.'
              : 'Post events from Tekton, Harbor, your servers\u2019 deploy scripts, or anything that can send a web request.'}
          </p>
          <Button onClick={() => setDialog({ kind: 'form' })}>
            <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
            New feed
          </Button>
        </div>
      ) : (
        <>
          <div className="flex justify-end">
            <Button size="sm" onClick={() => setDialog({ kind: 'form' })}>
              <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
              New feed
            </Button>
          </div>
          <ul className="space-y-2">
            {feeds.map((feed) => (
              <li key={feed.id} className="space-y-2 rounded-lg border border-border p-3" data-testid="feed-row">
                <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
                  <p className="min-w-0 break-anywhere font-medium">{feed.name}</p>
                  {!channel && !mine && (
                    <p className="text-xs text-muted-foreground" data-testid="feed-destination">
                      Posts to {destinationLabel(feed.destination)}
                    </p>
                  )}
                </div>
                <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
                  <span className="break-anywhere" data-testid="feed-source">
                    {sourceLabel(feed)}
                  </span>
                  {feed.repository && !feed.repository.present && (
                    <span className="font-semibold text-amber-700 dark:text-amber-400">
                      no longer connected, so nothing arrives
                    </span>
                  )}
                </p>
                {feed.noAccess && (
                  <p
                    role="status"
                    className="text-xs font-semibold text-amber-700 dark:text-amber-400"
                    data-testid="feed-no-access"
                  >
                    You no longer have access to this repository; nothing is posted.
                  </p>
                )}
                {feed.project && <p className="break-anywhere text-xs text-muted-foreground">Project {feed.project}</p>}
                {filterSummary(feed.filters) && (
                  <p className="break-anywhere text-xs text-muted-foreground" data-testid="feed-filters">
                    {filterSummary(feed.filters)}
                  </p>
                )}
                {!isConnectedSource(feed.source) && (
                  <p className="break-all font-mono text-xs text-muted-foreground" data-testid="feed-url-hint">{feed.urlHint}</p>
                )}
                <p className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
                  <span>{eventCountLabel(feed.events)}</span>
                  <span>{feed.lastEventAt ? `Last event ${formatRelativeTime(feed.lastEventAt)}` : 'No events yet'}</span>
                  {feed.failedCount > 0 && (
                    <span className="font-semibold text-red-600 dark:text-red-400" data-testid="feed-failed-count">
                      {feed.failedCount} failed this week
                    </span>
                  )}
                </p>
                <div className="flex flex-wrap gap-1.5">
                  <Button size="sm" variant="outline" onClick={() => setDialog({ kind: 'form', feed })}>
                    <Pencil className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    Edit
                  </Button>
                  <Button size="sm" variant="outline" disabled={busy === feed.id} onClick={() => void sendTest(feed)}>
                    <Send className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    Send test
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => setDialog({ kind: 'events', feed })}>
                    <History className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    Last events
                  </Button>
                  {!isConnectedSource(feed.source) && (
                    <Button size="sm" variant="outline" onClick={() => setDialog({ kind: 'replace', feed })}>
                      <RefreshCw className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                      Replace URL
                    </Button>
                  )}
                  <Button size="sm" variant="outline" className="text-destructive" onClick={() => setDialog({ kind: 'delete', feed })}>
                    <Trash2 className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    Delete
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}

      <FeedForm
        open={dialog?.kind === 'form'}
        onOpenChange={(open) => !open && setDialog(null)}
        feed={dialog?.kind === 'form' ? dialog.feed : undefined}
        destination={fixedDestination}
        personal={!!mine}
        onDone={done}
      />

      <FeedEvents
        feed={dialog?.kind === 'events' ? dialog.feed : null}
        onClose={() => {
          setDialog(null);
          // What arrived while the events were open shows in the row as well.
          void queryClient.invalidateQueries({ queryKey: ['feeds'] });
        }}
      />

      <FormDialog
        open={dialog?.kind === 'replace'}
        onOpenChange={(open) => !open && setDialog(null)}
        title={`Replace the URL of ${dialog?.kind === 'replace' ? dialog.feed.name : 'this feed'}?`}
        description="The old address stops working at once, so whatever sends to it must be given the new one. You will see the new address once."
        submitLabel="Replace URL"
        onSubmit={async () => {
          if (dialog?.kind !== 'replace') return;
          const { data: replaced } = await feedsApi.replaceToken(dialog.feed.id);
          refresh();
          setReveal({ feedName: replaced.feed.name, url: replaced.url, verify: replaced.feed.verify, source: replaced.feed.source });
        }}
      />

      <FormDialog
        open={dialog?.kind === 'delete'}
        onOpenChange={(open) => !open && setDialog(null)}
        title={`Delete ${dialog?.kind === 'delete' ? dialog.feed.name : 'this feed'}?`}
        description="It stops receiving events and its address stops working. Messages it already posted stay where they are."
        submitLabel="Delete feed"
        destructive
        onSubmit={async () => {
          if (dialog?.kind !== 'delete') return;
          await feedsApi.remove(dialog.feed.id);
          refresh();
          toast.success('Feed deleted.');
        }}
      />

      <FeedSecretDialog reveal={reveal} onClose={() => setReveal(null)} />
    </div>
  );
}
