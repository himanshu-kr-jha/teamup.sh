import { Fragment, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { cn } from '@/shared/utils/cn';
import { TaskNewsMark } from '@/features/notifications/TaskNewsMark';
import { useTaskNews } from '@/features/notifications/unreadTasks';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { MINE_WORDS, ownKinds } from './boardFilters';
import type { BoardDisplay } from './boardState';
import { UpdatedCount, type BoardGroup } from './BoardColumns';
import { OWN_CARD, PriorityMark, TaskActions, cardLabels, type BoardTask, type CardMarks } from './TaskCard';
import { DANGER_TEXT, dueLabel } from './dueDate';
import { LabelBadge } from './LabelBadge';

/**
 * The list layout: one row per task, like a table, in sections by the board's
 * grouping. The same tall card stretched across the screen showed three and a
 * half tasks; a row shows one in 40 pixels.
 */
export function TaskList({
  groups,
  display,
  marks,
  onUpdate,
  itemProps,
  footer,
  separator,
}: {
  groups: BoardGroup<BoardTask>[];
  display: Pick<BoardDisplay, 'fields' | 'size'>;
  marks: CardMarks;
  onUpdate: (data: { id: string; data: { status: string } }) => void;
  /** What makes a row a stop for the board's keys. */
  itemProps: (task: BoardTask, group: string) => Record<string, unknown>;
  footer?: (group: BoardGroup<BoardTask>) => ReactNode;
  separator: ReactNode;
}) {
  const has = (f: string) => display.fields.includes(f as never);
  const news = useTaskNews();
  const shownGroups = groups.filter((g) => g.total > 0 || g.items.length > 0);
  if (shownGroups.length === 0) return <p className="py-12 text-center text-sm text-muted-foreground">No tasks to show.</p>;

  return (
    <div className="space-y-5" data-testid="task-list">
      {shownGroups.map((group) => (
        <section key={group.id} aria-label={group.title}>
          <h2 className="mb-1 flex items-center gap-2 px-1 text-sm font-medium">
            {group.priority && <PriorityMark priority={group.priority} word={false} />}
            {group.person && <PersonAvatar userId={group.person.id} name={group.person.name} className="h-5 w-5" fallbackClassName="text-tiny" decorative />}
            {group.title}
            <span className="text-xs font-normal tabular-nums text-muted-foreground">{group.total}</span>
            {!!group.updated && <UpdatedCount n={group.updated} />}
          </h2>
          <div role="list" className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card" data-board-group={group.id}>
            {group.items.map(({ task, after }) => {
              const due = has('due') ? dueLabel(task) : null;
              const own = marks === 'own' && ownKinds(task.mine).length > 0;
              const how = marks === 'own' ? ownKinds(task.mine) : marks === 'how' ? (task.mine ?? []).filter((m) => m !== 'assigned') : [];
              const { shown, more } = cardLabels(task, 2);
              return (
                <Fragment key={task.id}>
                  {after && <div className="bg-muted/30 px-3 py-1">{separator}</div>}
                  <div
                    role="listitem"
                    data-testid="task-row"
                    data-task-id={task.id}
                    {...itemProps(task, group.id)}
                    className={cn(
                      'group flex items-center gap-3 px-3 outline-none hover:bg-muted/40 focus-visible:bg-muted/50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                      display.size === 'compact' ? 'h-9' : 'h-11',
                      own && OWN_CARD,
                      // A faint wash of the news colour: the left edge is already the stripe of your own.
                      news.has(task.id) && 'bg-amber-50/70 dark:bg-amber-400/[0.06]'
                    )}
                  >
                    {has('priority') && <PriorityMark priority={task.priority} word={false} />}
                    <span className="w-20 shrink-0 truncate font-mono text-xs text-muted-foreground">{task.key}</span>
                    <span className="flex min-w-0 flex-1 items-center gap-2">
                      <Link to={`/tasks/${task.id}`} tabIndex={-1} className="min-w-0 truncate text-sm font-medium hover:underline" title={task.title}>
                        {task.title}
                      </Link>
                      <TaskNewsMark taskId={task.id} className="max-w-[13rem] shrink-0" />
                    </span>
                    {task.status === 'blocked' && (
                      <span className={cn('max-w-[14rem] shrink-0 truncate text-xs', DANGER_TEXT)}>Blocked</span>
                    )}
                    {how.length > 0 && (
                      <span className="shrink-0 text-xs text-muted-foreground" data-testid="task-mine">
                        {how.map((m) => MINE_WORDS[m]).join(', ')}
                      </span>
                    )}
                    {has('labels') && (
                      <span className="hidden min-w-0 max-w-[16rem] shrink items-center gap-1 lg:flex">
                        {shown.map((l) => (
                          <LabelBadge key={l.name} name={l.name} color={l.color} className="min-w-0 px-1.5 text-caption" />
                        ))}
                        {more > 0 && <span className="shrink-0 text-caption text-muted-foreground">+{more}</span>}
                      </span>
                    )}
                    {has('project') && (
                      <span className="hidden w-28 shrink-0 truncate text-xs text-muted-foreground xl:block" title={task.projectName}>
                        {task.projectName}
                      </span>
                    )}
                    {has('due') && (
                      <span className={cn('w-24 shrink-0 whitespace-nowrap text-right text-xs tabular-nums text-muted-foreground', due?.overdue && DANGER_TEXT)}>
                        {due?.text}
                      </span>
                    )}
                    {has('assignee') && (
                      <span className="flex w-36 shrink-0 items-center gap-1.5 text-xs text-muted-foreground" title={task.assigneeName}>
                        {task.assigneeName ? (
                          <>
                            <PersonAvatar userId={task.assigneeId} name={task.assigneeName} className="h-5 w-5 shrink-0" fallbackClassName="text-tiny" decorative />
                            <span className="truncate">{task.assigneeName}</span>
                          </>
                        ) : (
                          <span className="italic">Nobody</span>
                        )}
                      </span>
                    )}
                    <TaskActions task={task} onUpdate={onUpdate} className="opacity-0 focus-visible:opacity-100 group-focus-within:opacity-100 group-hover:opacity-100 data-[state=open]:opacity-100" />
                  </div>
                </Fragment>
              );
            })}
          </div>
          {footer?.(group)}
        </section>
      ))}
    </div>
  );
}
