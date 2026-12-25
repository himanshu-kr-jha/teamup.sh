import { useState } from 'react';
import { ExternalLink } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { happenedAt, viewOf, type CardTone } from './cardView';
import type { FeedCardData } from './types';

/** The coloured left edge and the status badge, for each tone, in both themes. */
const TONE: Record<CardTone, { edge: string; badge: string }> = {
  success: {
    edge: 'border-l-emerald-500',
    badge: 'bg-emerald-500/10 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300',
  },
  failure: {
    edge: 'border-l-red-500',
    badge: 'bg-red-500/10 text-red-700 dark:bg-red-500/20 dark:text-red-300',
  },
  running: {
    edge: 'border-l-blue-500',
    badge: 'bg-blue-500/10 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300',
  },
  pending: {
    edge: 'border-l-blue-400',
    badge: 'bg-blue-500/10 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300',
  },
  cancelled: {
    edge: 'border-l-slate-400',
    badge: 'bg-slate-500/10 text-slate-700 dark:bg-slate-400/20 dark:text-slate-300',
  },
  info: {
    edge: 'border-l-slate-400',
    badge: 'bg-slate-500/10 text-slate-700 dark:bg-slate-400/20 dark:text-slate-300',
  },
  warning: {
    edge: 'border-l-amber-500',
    badge: 'bg-amber-500/10 text-amber-800 dark:bg-amber-500/20 dark:text-amber-300',
  },
  rollback: {
    edge: 'border-l-violet-500',
    badge: 'bg-violet-500/10 text-violet-700 dark:bg-violet-500/20 dark:text-violet-300',
  },
};

/** Past this, the details are cut to six lines with "Show more". */
const LONG_TEXT_LINES = 6;
const LONG_TEXT_CHARS = 320;

/**
 * An event from a feed: a build, an image, a deploy, or anything else as plain
 * text. Every value is drawn as text, never through the Markdown or rich-text
 * renderer, because it came from outside TeamUp.
 */
export function FeedCard({ card, messageAt }: { card: FeedCardData; messageAt?: string }) {
  const view = viewOf(card);
  const tone = TONE[view.tone];
  const [expanded, setExpanded] = useState(false);
  const longText = !!view.text && (view.text.split('\n').length > LONG_TEXT_LINES || view.text.length > LONG_TEXT_CHARS);
  const happened = messageAt ? happenedAt(card, messageAt) : null;
  // When it was posted: shown here, in the card, because a card fills its row
  // and leaves no room for a time beside it as a person's message has.
  const posted = messageAt ? postedTime(messageAt) : null;

  return (
    <div
      data-testid="feed-card"
      data-kind={card.kind}
      data-status={card.status}
      data-event={card.event}
      data-change={card.change?.stage}
      className={cn(
        'w-full min-w-0 rounded-lg border border-l-4 border-border bg-card px-3 py-2.5 text-sm text-card-foreground shadow-sm',
        tone.edge
      )}
    >
      {/* The badge floats, so a long title on a phone runs under it and keeps the
          card's width, rather than being squeezed into a column beside it. */}
      <div className="flow-root">
        <span
          data-testid="feed-card-status"
          className={cn('float-right ml-2 rounded-full px-2 py-0.5 text-xs font-semibold', tone.badge)}
        >
          {view.statusLabel}
        </span>
        <p className="break-anywhere font-medium leading-snug">
          {view.project && <span className="font-bold">{view.project}: </span>}
          {view.title}
        </p>
        {view.latest && (
          <p data-testid="feed-card-latest" className="break-anywhere mt-0.5 text-xs text-muted-foreground">
            Latest: {view.latest}
          </p>
        )}
      </div>

      {view.rows.length > 0 && (
        <dl className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-xs">
          {view.rows.map((row) => (
            <div key={row.label} className="contents">
              <dt className="text-muted-foreground">{row.label}</dt>
              <dd className="break-anywhere font-mono text-foreground/90">{row.value}</dd>
            </div>
          ))}
        </dl>
      )}

      {view.text && (
        <div className="mt-1.5">
          <p
            data-testid="feed-card-text"
            className={cn('whitespace-pre-wrap break-anywhere text-xs text-foreground/80', !expanded && 'line-clamp-6')}
          >
            {view.text}
          </p>
          {longText && (
            <button
              type="button"
              onClick={() => setExpanded((e) => !e)}
              aria-expanded={expanded}
              className="mt-0.5 text-xs font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {expanded ? 'Show less' : 'Show more'}
            </button>
          )}
        </div>
      )}

      {(view.url || happened || posted) && (
        <div className="mt-1.5 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <span>
            {posted && (
              <time data-testid="feed-card-time" dateTime={messageAt}>
                {posted}
              </time>
            )}
            {posted && happened && ' · '}
            {happened && <>Happened at {happened}</>}
          </span>
          {view.url && (
            <a
              href={view.url}
              target="_blank"
              rel="noopener noreferrer"
              // ml-auto: it stays on the right when a phone wraps it under the time.
              className="ml-auto inline-flex items-center gap-1 font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              Open
              <ExternalLink className="h-3 w-3" aria-hidden="true" />
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
          )}
        </div>
      )}
    </div>
  );
}

/** The time of day a message was posted, as a message's own time is shown. */
function postedTime(at: string): string | null {
  const d = new Date(at);
  return Number.isNaN(d.getTime()) ? null : d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}
