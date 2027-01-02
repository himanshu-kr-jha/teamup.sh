import { useEffect, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { TaskStatusIcon } from '@teamup/ui/status-icon';
import { tasksApi } from '@/shared/api/client';
import { cn } from '@/shared/utils/cn';
import { useTaskKeyPrefixes } from './MentionUI';
import { taskCardLine, unfurlKeys } from './taskCards';

interface UnfurledTask {
  id: string;
  key?: string;
  title: string;
  status: string;
  assigneeName?: string;
  dueDate?: string | null;
}

/**
 * The tasks a message names, each as a small card under it: its status as a
 * shape, its key and title, and who holds it and when it is due. A key that
 * names no task you can see shows no card; the key in the text stays a link.
 */
export function TaskUnfurls({ content, className }: { content: string; className?: string }) {
  const prefixes = useTaskKeyPrefixes();
  const keys = unfurlKeys(content, prefixes);
  if (keys.length === 0) return null;
  return (
    <div className={cn('flex flex-col items-start gap-1.5 max-sm:items-stretch', className)} data-testid="task-unfurls">
      {keys.map((key) => (
        <TaskCard key={key} taskKey={key} />
      ))}
    </div>
  );
}

function TaskCard({ taskKey }: { taskKey: string }) {
  const { data } = useQuery({
    queryKey: ['task', taskKey],
    queryFn: () => tasksApi.get(taskKey),
    select: (r) => r.data as UnfurledTask,
    retry: false,
    staleTime: 60_000,
  });
  const ref = useRef<HTMLAnchorElement>(null);
  // A card arriving grows the message after the conversation has been scrolled
  // to its newest; said as a picture finishing would be, so the list keeps the
  // newest in sight.
  const shown = !!data?.title;
  useEffect(() => {
    if (shown) ref.current?.dispatchEvent(new Event('load'));
  }, [shown]);
  if (!data?.title) return null;
  return (
    <Link
      ref={ref}
      to={`/tasks/${data.key ?? taskKey}`}
      data-testid="task-card"
      className={cn(
        // On a phone the card takes the column's width, a little rounder and taller, as the phone board draws it.
        'inline-flex max-w-full items-center gap-2.5 rounded-[10px] border border-border bg-card px-3 py-2 text-card-foreground no-underline max-sm:flex max-sm:rounded-xl max-sm:py-2.5',
        'transition-colors duration-fast hover:border-input hover:bg-accent/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
      )}
    >
      <TaskStatusIcon status={data.status} decorative className="size-[1.125rem]" />
      <span className="min-w-0">
        <span className="block truncate text-small">
          <span className="font-semibold">{data.key ?? taskKey}</span> {data.title}
        </span>
        <span className="block truncate text-caption text-muted-foreground max-sm:hidden">{taskCardLine(data)}</span>
        <span className="block truncate text-caption text-muted-foreground sm:hidden">{taskCardLine(data, undefined, { person: false })}</span>
      </span>
    </Link>
  );
}
