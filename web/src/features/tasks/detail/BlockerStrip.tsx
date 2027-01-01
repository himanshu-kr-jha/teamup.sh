import { Link } from 'react-router-dom';
import { OctagonAlert } from 'lucide-react';
import { RichText } from '@/shared/richText/RichText';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import type { BlockedOn } from '@/shared/types/dashboard';
import { cn } from '@/shared/utils/cn';
import { DANGER_TEXT } from '../dueDate';

/**
 * What a blocked task is waiting for, as the first thing on the page, never
 * further down: it is the one fact that changes what anybody does next.
 */
export function BlockerStrip({
  blockedOn,
  mayChange,
  onChange,
  linkTo,
}: {
  blockedOn?: BlockedOn;
  mayChange: boolean;
  onChange: () => void;
  /** Where a task it waits for opens: its page, or its quick look on the board. */
  linkTo: (task: { id: string; key?: string }) => string;
}) {
  const note = blockedOn?.note?.trim();
  return (
    <section
      aria-label="Blocked on"
      data-testid="task-blocked-on"
      className="flex items-start gap-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2.5 dark:border-red-900/60 dark:bg-red-950/30"
    >
      <OctagonAlert className={cn('mt-0.5 h-4 w-4 shrink-0', DANGER_TEXT)} aria-hidden="true" />
      <div className="min-w-0 flex-1 space-y-1 text-sm">
        <div className="flex flex-wrap items-baseline gap-x-2">
          <h2 className={cn('shrink-0 font-semibold', DANGER_TEXT)}>Blocked on</h2>
          {note ? (
            <RichText text={note} flavor="markdown" className="min-w-0 text-foreground" />
          ) : (
            <span className="text-muted-foreground">No reason given</span>
          )}
        </div>
        {(blockedOn?.user || blockedOn?.task) && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-muted-foreground">
            {blockedOn?.user && (
              <span className="inline-flex min-w-0 items-center gap-1.5">
                <PersonAvatar userId={blockedOn.user.id} name={blockedOn.user.name} className="h-4 w-4" fallbackClassName="text-[8px]" decorative />
                <span className="truncate">Waiting on {blockedOn.user.name}</span>
              </span>
            )}
            {blockedOn?.task && (
              <span className="min-w-0 break-anywhere">
                Waiting for{' '}
                <Link to={linkTo(blockedOn.task)} className="font-medium text-foreground hover:underline">
                  {blockedOn.task.key ? `${blockedOn.task.key} ` : ''}
                  {blockedOn.task.title}
                </Link>
              </span>
            )}
          </div>
        )}
      </div>
      {mayChange && (
        <button
          type="button"
          onClick={onChange}
          className="h-7 shrink-0 rounded-md border border-red-200 bg-background/70 px-2.5 text-xs font-medium hover:bg-background dark:border-red-900/60"
        >
          {note ? 'Change' : 'Say why'}
        </button>
      )}
    </section>
  );
}
