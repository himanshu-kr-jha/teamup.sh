import { cn } from '@/shared/utils/cn';
import { newsLabel } from './taskNews';
import { useTaskNews } from './unreadTasks';

/**
 * A card or row with news you have not read: its edge in the news colour, so
 * it stands out from the board's blue, without moving anything on the card.
 */
export const NEWS_EDGE = 'border-warning ring-1 ring-warning/60 dark:border-warning/60 dark:ring-warning/40';

/** Whether a task has news you have not read. */
export function useHasNews(taskId: string): boolean {
  return useTaskNews().has(taskId);
}

/**
 * What happened on a task since you last opened it, in a few words ("Pat
 * commented", "2 new · Status: In Review"), where a dot used to say only that
 * something had. The whole sentence is in the tooltip and for screen readers.
 */
export function TaskNewsMark({ taskId, className }: { taskId: string; className?: string }) {
  const news = useTaskNews().get(taskId);
  if (!news) return null;
  const { short, spoken } = newsLabel(news);
  return (
    <span
      className={cn(
        'relative inline-flex min-w-0 max-w-full items-center gap-1 rounded-full bg-warning-subtle px-1.5 text-caption font-medium leading-5 text-warning-subtle-foreground',
        className
      )}
      data-testid="task-news"
      title={spoken}
    >
      <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" aria-hidden="true" />
      <span className="truncate" aria-hidden="true">
        {short}
      </span>
      <span className="sr-only">{spoken}</span>
    </span>
  );
}
