import { useState } from 'react';
import { Button } from '@teamup/ui/button';
import { useAuth } from '@/features/auth/AuthProvider';
import { dismissMovedNotice, movedNotice, shouldShowMovedNotice } from './movedNoticeRules';
import { cn } from '@/shared/utils/cn';

/**
 * Where the old sidebar's places went, said once to somebody who knew it. It
 * sits in the sidebar (and in More on a phone) rather than over the page, so it
 * covers nothing while it waits to be read.
 */
export function MovedNotice({ className, frame = 'computer' }: { className?: string; frame?: 'computer' | 'phone' }) {
  const { user } = useAuth();
  const [shown, setShown] = useState(() => shouldShowMovedNotice(user));
  if (!shown) return null;
  return (
    <section aria-label="Some places moved" className={cn('rounded-lg border border-primary/25 bg-primary-subtle p-3 text-small text-primary-subtle-foreground', className)}>
      <p className="font-semibold">Some places moved</p>
      <ul className="mt-1 space-y-0.5 text-caption">
        {movedNotice(frame).map((line) => (
          <li key={line}>{line}</li>
        ))}
      </ul>
      <Button
        size="sm"
        variant="link"
        className="mt-2 font-semibold text-primary-subtle-foreground"
        onClick={() => {
          dismissMovedNotice();
          setShown(false);
        }}
      >
        Got it
      </Button>
    </section>
  );
}
