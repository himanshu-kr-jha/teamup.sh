import { Link } from 'react-router-dom';
import { isSameDay } from 'date-fns';
import { SquareCheckBig } from 'lucide-react';
import type { DueTask } from '@/shared/api/client';
import { cn } from '@/shared/utils/cn';

/** The tasks due on a day, by the day they fall due here. */
export function tasksDueOn(tasks: DueTask[], day: Date): DueTask[] {
  return tasks.filter((t) => isSameDay(new Date(t.dueDate), day));
}

/** One task on the day it is due: opens the task. Done is struck through, late is red. */
export function DueChip({ task, now, compact }: { task: DueTask; now: Date; compact?: boolean }) {
  const done = task.status === 'done';
  const late = !done && new Date(task.dueDate) < now;
  return (
    <Link
      to={`/tasks/${task.id}`}
      className={cn(
        'pointer-events-auto flex w-full min-w-0 items-center gap-1 rounded border px-1.5 py-0.5 text-left text-caption',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
        late
          ? 'border-destructive/30 bg-destructive-subtle text-destructive-subtle-foreground hover:border-destructive/60'
          : 'border-success/20 bg-success-subtle text-success-subtle-foreground hover:border-success/50',
        done && 'text-muted-foreground'
      )}
      data-testid="due-task"
      title={`${task.key ? `${task.key} ` : ''}${task.title}, ${done ? 'done' : late ? 'overdue' : 'due'}`}
    >
      <SquareCheckBig className="size-3 shrink-0" aria-hidden="true" />
      {!compact && task.key && <span className="shrink-0 font-mono text-tiny opacity-70">{task.key}</span>}
      <span className={cn('min-w-0 truncate', done && 'line-through')}>{task.title}</span>
      <span className="sr-only">{done ? ', done' : late ? ', overdue' : ', due'}</span>
    </Link>
  );
}
