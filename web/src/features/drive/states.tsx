import type { ReactNode } from 'react';
import { CloudOff, FolderOpen } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { Skeleton, useDelayedFlag } from '@teamup/ui/skeleton';
import { cn } from '@/shared/utils/cn';
import { ROW_GRID } from './ItemRow';
import { firstSentence } from './look';

/**
 * Rows shaped like Drive's table while a list loads: nothing for the first
 * 300 ms, so a quick answer does not flash; a card's tile and two lines on a
 * phone, the columns on a laptop.
 */
export function ListSkeleton({ rows = 6, label = 'Loading' }: { rows?: number; label?: string }) {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label={label} aria-busy="true" className="lg:px-4">
      {shown &&
        Array.from({ length: rows }, (_, i) => (
          <div key={i} data-testid="skeleton-row" className={cn(ROW_GRID, 'min-h-16 border-b border-border px-2 py-2 lg:min-h-12')}>
            <div className="flex justify-center">
              <Skeleton className="size-10 rounded-lg lg:size-4 lg:rounded-sm" />
            </div>
            <div className="flex min-w-0 items-center gap-3">
              <Skeleton className="hidden size-7 rounded-md lg:block" />
              <div className="min-w-0 flex-1 space-y-2 lg:space-y-0">
                <Skeleton className={cn('h-3', i % 2 ? 'w-2/5' : 'w-1/2')} />
                <Skeleton className="h-2.5 w-1/4 lg:hidden" />
              </div>
            </div>
            <Skeleton className="hidden h-3 w-24 lg:block" />
            <Skeleton className="hidden h-3 w-16 lg:block" />
            <Skeleton className="ml-auto hidden h-3 w-12 lg:block" />
            <span />
          </div>
        ))}
    </div>
  );
}

/** What a page says when its list could not be read: what happened, and Try again. */
export function LoadError({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <div role="alert">
      <EmptyState
        icon={<CloudOff />}
        title={message}
        actions={
          <Button variant="outline" onClick={onRetry}>
            Try again
          </Button>
        }
      >
        Check your connection, then try again.
      </EmptyState>
    </div>
  );
}

/**
 * An empty place: what belongs here and what to do about it. Its first
 * sentence is the heading and the rest the line under it, with a space kept
 * between them so the words read whole.
 */
export function DriveEmpty({ words, actions, icon }: { words: string; actions?: ReactNode; icon?: ReactNode }) {
  const [title, rest] = firstSentence(words);
  return (
    <div data-testid="drive-empty">
      <EmptyState icon={icon ?? <FolderOpen />} title={title} actions={actions}>
        {rest ? ` ${rest}` : undefined}
      </EmptyState>
    </div>
  );
}

/** The title row of a Drive page that is not a folder: its name, and its tools on the right. */
export function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <header className="flex min-h-14 shrink-0 flex-wrap items-center gap-2 border-b border-border px-4 py-2 lg:min-h-16 lg:px-6">
      <h1 className="min-w-0 truncate text-section font-semibold lg:text-page">{title}</h1>
      {children && <div className="ml-auto flex shrink-0 items-center gap-2">{children}</div>}
    </header>
  );
}
