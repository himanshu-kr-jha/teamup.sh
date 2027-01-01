import * as React from 'react';
import { cn } from './cn';

/**
 * Whether a wait has gone on long enough to show that it is a wait. A loading
 * state that flashes for a fast answer is worse than none, so nothing shows
 * for the first 300 ms.
 */
export function useDelayedFlag(on: boolean, delayMs = 300): boolean {
  const [shown, setShown] = React.useState(false);
  React.useEffect(() => {
    if (!on) {
      setShown(false);
      return;
    }
    const timer = setTimeout(() => setShown(true), delayMs);
    return () => clearTimeout(timer);
  }, [on, delayMs]);
  return shown;
}

/** A grey block the shape of what is coming. */
export function Skeleton({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('animate-pulse rounded-md bg-muted', className)} aria-hidden="true" {...props} />;
}

/**
 * Rows shaped like the list that is loading: a round picture and two lines,
 * after 300 ms, with a name for screen readers so the wait is not silent.
 */
export function SkeletonRows({
  rows = 3,
  avatar = true,
  label = 'Loading',
  className,
}: {
  rows?: number;
  avatar?: boolean;
  label?: string;
  className?: string;
}) {
  const shown = useDelayedFlag(true);
  return (
    <div className={cn('space-y-4 p-4', className)} role="status" aria-label={label} aria-busy="true">
      {shown &&
        Array.from({ length: rows }, (_, i) => (
          <div key={i} className="flex items-center gap-3">
            {avatar && <Skeleton className="size-9 shrink-0 rounded-full" />}
            <div className="min-w-0 flex-1 space-y-2">
              <Skeleton className={cn('h-3', i % 2 ? 'w-1/3' : 'w-2/5')} />
              <Skeleton className={cn('h-3', i % 2 ? 'w-3/4' : 'w-2/3')} />
            </div>
          </div>
        ))}
    </div>
  );
}
