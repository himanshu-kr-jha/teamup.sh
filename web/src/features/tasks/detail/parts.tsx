import { forwardRef, useEffect, useState, type ComponentPropsWithoutRef, type ReactNode } from 'react';
import { Plus } from 'lucide-react';
import { cn } from '@/shared/utils/cn';

export const STATUSES = ['todo', 'in_progress', 'in_review', 'done', 'blocked'] as const;
export const PRIORITIES = ['low', 'medium', 'high', 'urgent'] as const;
export const TASK_TYPES = ['task', 'bug', 'story', 'epic', 'subtask'] as const;

export type Status = (typeof STATUSES)[number];
export type Priority = (typeof PRIORITIES)[number];
export type TaskType = (typeof TASK_TYPES)[number];

/** The board's words for each status, so the page and the columns agree. */
export const STATUS_LABEL: Record<Status, string> = {
  todo: 'To Do',
  in_progress: 'In Progress',
  in_review: 'In Review',
  done: 'Done',
  blocked: 'Blocked',
};

export const STATUS_DOT: Record<Status, string> = {
  todo: 'bg-slate-400',
  in_progress: 'bg-blue-500',
  in_review: 'bg-violet-500',
  done: 'bg-emerald-500',
  blocked: 'bg-red-500',
};

export const PRIORITY_LABEL: Record<Priority, string> = {
  low: 'Low',
  medium: 'Medium',
  high: 'High',
  urgent: 'Urgent',
};

/** Bars filled for each priority, as a signal-strength mark. */
export const PRIORITY_BARS: Record<Priority, number> = { low: 1, medium: 2, high: 3, urgent: 4 };

export const TYPE_LABEL: Record<TaskType, string> = {
  task: 'Task',
  bug: 'Bug',
  story: 'Story',
  epic: 'Epic',
  subtask: 'Sub-task',
};

export function StatusDot({ status, className }: { status: Status; className?: string }) {
  return <span className={cn('h-2 w-2 shrink-0 rounded-full', STATUS_DOT[status], className)} aria-hidden="true" />;
}

/** Four bars, as many filled as the priority is high; urgent is red. */
export function PriorityMark({ priority }: { priority: Priority }) {
  const filled = PRIORITY_BARS[priority];
  return (
    <span className="inline-flex h-3 shrink-0 items-end gap-[2px]" aria-hidden="true">
      {[1, 2, 3, 4].map((bar) => (
        <span
          key={bar}
          className={cn(
            'w-[3px] rounded-[1px]',
            bar <= filled ? (priority === 'urgent' ? 'bg-red-500' : 'bg-foreground/70') : 'bg-foreground/15'
          )}
          style={{ height: `${bar * 25}%` }}
        />
      ))}
    </span>
  );
}

/**
 * The look of a value in the properties panel that can be changed: plain text
 * until it is hovered or focused, so the panel reads as facts, not a form.
 * Pulled left by its own padding, so its text lines up with read-only values.
 */
export const GHOST_VALUE =
  '-ml-2 inline-flex h-8 w-auto max-w-[calc(100%+0.5rem)] items-center justify-start gap-2 rounded-md border border-transparent bg-transparent px-2 text-left text-sm font-normal text-foreground shadow-none ring-offset-background transition-colors hover:bg-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-ring focus:ring-offset-0 disabled:cursor-default disabled:opacity-100 disabled:hover:bg-transparent data-[state=open]:bg-accent [&>svg:last-child]:opacity-0 hover:[&>svg:last-child]:opacity-50 focus-visible:[&>svg:last-child]:opacity-50 [&>span]:!flex [&>span]:min-w-0 [&>span]:items-center [&>span]:gap-2';

/** One property: a small muted name and its value. */
export function PropertyRow({
  label,
  children,
  testId,
  className,
  changed = false,
}: {
  label: string;
  children: ReactNode;
  testId?: string;
  className?: string;
  /** Changed by somebody since you last opened the task: lit up for a moment. */
  changed?: boolean;
}) {
  const lit = useFlash(changed);
  return (
    <div
      className={cn(
        // The wash spills into the padding around the row, so nothing in it moves.
        '-mx-1.5 grid grid-cols-[5.5rem_minmax(0,1fr)] items-start gap-x-3 rounded-md px-1.5 py-0.5 transition-colors duration-1000',
        lit && 'bg-amber-100 dark:bg-amber-400/15',
        className
      )}
      data-testid={testId}
      data-changed={changed ? '' : undefined}
    >
      <span className="pt-[0.4375rem] text-xs leading-[1.125rem] text-muted-foreground">
        {label}
        {changed && <span className="sr-only"> (changed since you last looked)</span>}
      </span>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

/** How long a changed field stays lit when the task opens. */
const FLASH_MS = 6_000;

/** True for a few seconds once on becomes true, then false for good. */
function useFlash(on: boolean): boolean {
  const [lit, setLit] = useState(on);
  const [was, setWas] = useState(on);
  if (on !== was) {
    setWas(on);
    if (on) setLit(true);
  }
  useEffect(() => {
    if (!lit) return;
    const timer = window.setTimeout(() => setLit(false), FLASH_MS);
    return () => window.clearTimeout(timer);
  }, [lit]);
  return lit;
}

/** A plain value, aligned with the ghost controls around it. */
export function PlainValue({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn('flex min-h-8 min-w-0 items-center gap-2 text-sm', className)}>{children}</div>;
}

/**
 * "+ Add due date": what an empty property shows in place of an empty block,
 * small enough that a task with little filled in still reads as short.
 */
export const AddLink = forwardRef<HTMLButtonElement, ComponentPropsWithoutRef<'button'> & { children: ReactNode }>(
  function AddLink({ children, className, ...rest }, ref) {
    return (
      <button
        ref={ref}
        type="button"
        className={cn(
          '-ml-2 inline-flex h-8 max-w-full items-center gap-1 rounded-md px-2 text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring',
          className
        )}
        {...rest}
      >
        <Plus className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span className="truncate">{children}</span>
      </button>
    );
  }
);

/** A key as the tooltips and menus show it. */
export function Kbd({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <kbd
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded border border-border bg-muted px-1 font-sans text-caption font-medium text-muted-foreground',
        className
      )}
    >
      {children}
    </kbd>
  );
}
