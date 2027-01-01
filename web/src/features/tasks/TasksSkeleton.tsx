import { Skeleton, useDelayedFlag } from '@teamup/ui/skeleton';
import type { BoardDisplay } from './boardState';

/**
 * The board or the list while its tasks load, in their shape: after 300 ms,
 * so a quick answer never flashes a grey page, and named for screen readers.
 */
export function BoardSkeleton({ layout }: { layout: BoardDisplay['layout'] }) {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label="Loading tasks" aria-busy="true" data-testid="view-loading" className="h-full">
      {shown &&
        (layout === 'board' ? (
          <div className="flex h-full gap-3">
            {[3, 2, 1, 2].map((cards, c) => (
              <div key={c} className="min-w-[13.5rem] flex-1 space-y-2 rounded-lg bg-muted/50 p-2">
                <Skeleton className="m-1 h-4 w-24" />
                {Array.from({ length: cards }, (_, i) => (
                  <Skeleton key={i} className="h-20 bg-card" />
                ))}
              </div>
            ))}
          </div>
        ) : (
          <div className="space-y-2">
            <Skeleton className="h-9" />
            {Array.from({ length: 6 }, (_, i) => (
              <div key={i} className="flex h-11 items-center gap-3 px-3">
                <Skeleton className="size-4" />
                <Skeleton className="h-3 w-16" />
                <Skeleton className="size-4 rounded-full" />
                <Skeleton className={i % 2 ? 'h-3 w-1/3' : 'h-3 w-1/2'} />
                <Skeleton className="ml-auto size-6 rounded-full" />
              </div>
            ))}
          </div>
        ))}
    </div>
  );
}

/** A task's page while it loads: its title, a few facts and the description. */
export function TaskPageSkeleton() {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label="Loading the task" aria-busy="true" data-testid="view-loading" className="mx-auto w-full max-w-3xl space-y-5 px-4 py-6">
      {shown && (
        <>
          <Skeleton className="h-7 w-2/3" />
          <div className="space-y-3">
            {[0, 1, 2].map((i) => (
              <div key={i} className="flex items-center gap-3">
                <Skeleton className="h-3 w-20" />
                <Skeleton className="h-3 w-32" />
              </div>
            ))}
          </div>
          <div className="space-y-2">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-5/6" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        </>
      )}
    </div>
  );
}
