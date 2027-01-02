import { useEffect, useState } from 'react';
import { cn } from '@/shared/utils/cn';
import { callElapsed } from './controlLook';

/**
 * How long the call has been on, beside its name (the Call boards), counted in
 * this browser from the start the server gave. Nothing until that is known.
 */
export function CallTimer({ startedAt, className }: { startedAt: string | undefined | null; className?: string }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!startedAt) return;
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [startedAt]);
  const text = callElapsed(startedAt, now);
  if (!text) return null;
  return (
    <span className={cn('shrink-0 tabular-nums', className)} data-testid="call-timer" title="How long the call has been on">
      {text}
    </span>
  );
}
