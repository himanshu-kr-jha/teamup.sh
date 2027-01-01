import { Ban, Circle, CircleCheck, CircleDot, Contrast, type LucideIcon } from 'lucide-react';
import { cn } from './cn';

/**
 * A task's status as a shape as well as a colour, so it reads in grey, to
 * someone who does not see the colour, and at a glance down a long list:
 * empty for to do, half full in progress, a dot in review, a bar across when
 * blocked, a tick when done.
 */
export const TASK_STATUS_LOOK: Record<string, { icon: LucideIcon; className: string; label: string }> = {
  todo: { icon: Circle, className: 'text-muted-foreground', label: 'To do' },
  in_progress: { icon: Contrast, className: 'text-warning', label: 'In progress' },
  in_review: { icon: CircleDot, className: 'text-info', label: 'In review' },
  blocked: { icon: Ban, className: 'text-destructive', label: 'Blocked' },
  done: { icon: CircleCheck, className: 'text-success', label: 'Done' },
};

export function TaskStatusIcon({
  status,
  className,
  decorative = false,
}: {
  status: string;
  className?: string;
  /** True when the status is also written next to it, so a screen reader does not say it twice. */
  decorative?: boolean;
}) {
  const look = TASK_STATUS_LOOK[status] ?? TASK_STATUS_LOOK.todo;
  const Icon = look.icon;
  return (
    <Icon
      className={cn('size-4 shrink-0', look.className, className)}
      role={decorative ? undefined : 'img'}
      aria-label={decorative ? undefined : look.label}
      aria-hidden={decorative || undefined}
    />
  );
}
