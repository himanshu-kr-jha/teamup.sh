import { Fragment, useCallback, useEffect, useState, type ReactNode } from 'react';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { hiddenSides } from '@teamup/ui/hidden-sides';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { DropColumn } from './boardDrag';
import { IconButton } from '@teamup/ui/button';
import { TaskStatusIcon } from '@teamup/ui/status-icon';
import { PriorityIcon } from './TaskCard';
import type { Priority } from './boardState';

/** One column of the board: a status, a person, a priority or a project. */
export interface BoardGroup<T extends { id: string }> {
  id: string;
  title: string;
  /** Each item with whether the "Everyone else" divider goes above it. */
  items: { task: T; after: boolean }[];
  /** How many tasks it has in all, loaded or not. */
  total: number;
  /** How many of them you have unread news about. */
  updated?: number;
  /** The status a card dropped here takes; none when dropping here means nothing. */
  dropStatus?: string;
  /** The status it holds, drawn as its shape beside the title. */
  status?: string;
  /** A person's avatar or a priority's dot beside the title. */
  person?: { id?: string; name: string };
  priority?: Priority;
}

/** Whether a scrolling row hides columns at either end, kept up to date as it scrolls or resizes. */
function useOverflow(el: HTMLElement | null) {
  const [sides, setSides] = useState({ left: false, right: false });
  useEffect(() => {
    if (!el) return;
    const update = () => {
      const next = hiddenSides(el.scrollLeft, el.clientWidth, el.scrollWidth);
      setSides((now) => (now.left === next.left && now.right === next.right ? now : next));
    };
    update();
    el.addEventListener('scroll', update, { passive: true });
    const observer = new ResizeObserver(update);
    observer.observe(el);
    Array.from(el.children).forEach((c) => observer.observe(c));
    const mutations = new MutationObserver(update);
    mutations.observe(el, { childList: true });
    return () => {
      el.removeEventListener('scroll', update);
      observer.disconnect();
      mutations.disconnect();
    };
  }, [el]);
  return sides;
}

/** What stands beside a group's title: a person's picture, a priority's bars or a status's shape. */
export function GroupMark<T extends { id: string }>({ group }: { group: BoardGroup<T> }) {
  if (group.person) {
    return <PersonAvatar userId={group.person.id} name={group.person.name} className="h-5 w-5 shrink-0" fallbackClassName="text-tiny" decorative />;
  }
  if (group.priority) return <PriorityIcon priority={group.priority} />;
  // The title says the status in words beside it.
  if (group.status) return <TaskStatusIcon status={group.status} decorative />;
  return null;
}

/**
 * The board's columns side by side. They share the width, so all five status
 * columns fit a laptop with the sidebar open; more than fit (a column per
 * person) scroll sideways, and the row says so with a fade and arrows at the
 * edge that hides them. An empty column folds to a thin strip, still a place
 * to drop a card.
 */
export function BoardColumns<T extends { id: string }>({
  groups,
  surface = 'wide',
  dragging,
  renderItem,
  footer,
  separator,
}: {
  groups: BoardGroup<T>[];
  surface?: 'wide';
  /** A card is being carried. */
  dragging: boolean;
  renderItem: (task: T, group: BoardGroup<T>) => ReactNode;
  /** Under a column's cards: Show more. */
  footer?: (group: BoardGroup<T>) => ReactNode;
  separator: ReactNode;
}) {
  const [row, setRow] = useState<HTMLDivElement | null>(null);
  const hidden = useOverflow(row);
  const scrollBy = useCallback(
    (dir: 1 | -1) => {
      if (!row) return;
      const column = row.querySelector<HTMLElement>('[data-board-column]');
      row.scrollBy({ left: dir * ((column?.offsetWidth ?? 240) + 12), behavior: 'smooth' });
    },
    [row]
  );

  return (
    <div className="relative h-full min-h-0">
      {/* One grid of two rows, the headers and the cards, with each column a
          subgrid of them: every header is as tall as the tallest, so one whose
          news count wraps under its title does not stand above the rest. */}
      <div
        ref={setRow}
        className="grid h-full min-h-0 grid-rows-[auto_minmax(0,1fr)] gap-x-3 overflow-x-auto pb-2"
        style={{
          gridTemplateColumns: groups
            .map((g) => (g.total === 0 && g.items.length === 0 ? (dragging && g.dropStatus ? '4rem' : '2.5rem') : 'minmax(13.5rem,1fr)'))
            .join(' '),
        }}
        data-testid="board-columns"
      >
        {groups.map((group) => {
          const empty = group.total === 0 && group.items.length === 0;
          const Tag = group.dropStatus ? DropColumn : PlainColumn;
          const label = `${group.title}, ${group.total}${group.updated ? `, ${group.updated} updated` : ''}`;
          if (empty) {
            return (
              <Tag
                key={group.id}
                surface={surface}
                status={group.dropStatus ?? group.id}
                role="region"
                aria-label={group.title}
                data-board-column={group.id}
                data-collapsed=""
                title={`${group.title}: nothing here`}
                // Quiet, whatever the column's colour: an empty column is the
                // least important thing on the board, and a full-height band of
                // saturated colour shouted the loudest in dark mode.
                className={cn(
                  'row-span-2 flex min-h-0 flex-col items-center gap-2 rounded-lg bg-muted/50 py-3 text-muted-foreground transition-[box-shadow]',
                  dragging && group.dropStatus && 'border border-dashed border-primary/50 bg-primary/5'
                )}
              >
                <GroupMark group={group} />
                <span className="text-xs tabular-nums">0</span>
                <span className="text-xs font-medium [writing-mode:vertical-rl]">{group.title}</span>
              </Tag>
            );
          }
          return (
            <Tag
              key={group.id}
              surface={surface}
              status={group.dropStatus ?? group.id}
              role="region"
              aria-label={group.title}
              data-board-column={group.id}
              className="row-span-2 grid min-h-0 grid-rows-subgrid rounded-lg bg-muted/50 transition-shadow"
            >
              {/* The news count moves under the title when both do not fit, so the status is never cut short. */}
              <div className="flex flex-wrap content-start items-center gap-x-2 gap-y-1 px-3 pb-1 pt-2.5 text-sm font-semibold" aria-label={label}>
                <GroupMark group={group} />
                <span className="min-w-0 truncate">{group.title}</span>
                <span className="text-xs font-medium tabular-nums text-muted-foreground">{group.total}</span>
                {!!group.updated && <UpdatedCount n={group.updated} className="ml-auto" />}
              </div>
              <div className="min-h-0 space-y-2 overflow-y-auto rounded-b-lg p-2" data-board-group={group.id}>
                {group.items.map(({ task, after }) => (
                  <Fragment key={task.id}>
                    {after && separator}
                    {renderItem(task, group)}
                  </Fragment>
                ))}
                {group.items.length === 0 && <p className="py-6 text-center text-xs text-muted-foreground">{dragging ? 'Drop here' : 'Nothing loaded'}</p>}
                {footer?.(group)}
              </div>
            </Tag>
          );
        })}
      </div>
      {hidden.left && (
        <EdgeButton side="left" onClick={() => scrollBy(-1)} />
      )}
      {hidden.right && (
        <EdgeButton side="right" onClick={() => scrollBy(1)} />
      )}
    </div>
  );
}

/** "2 updated" in a column's header: how much of its news is in it. */
export function UpdatedCount({ n, className }: { n: number; className?: string }) {
  return (
    <span
      className={cn('inline-flex shrink-0 items-center gap-1 rounded-full bg-warning-subtle px-1.5 text-caption font-medium leading-5 tabular-nums text-warning-subtle-foreground', className)}
      data-testid="column-updated"
    >
      <span className="h-1.5 w-1.5 rounded-full bg-warning" aria-hidden="true" />
      {n} updated
    </span>
  );
}

function PlainColumn({ children, surface: _surface, status: _status, ...rest }: { children: ReactNode; surface: string; status: string } & Record<string, unknown>) {
  return <div {...rest}>{children}</div>;
}

/** The edge of a row that hides columns: a fade, and an arrow that scrolls one column that way. */
function EdgeButton({ side, onClick }: { side: 'left' | 'right'; onClick: () => void }) {
  return (
    <>
      <div
        aria-hidden
        className={cn(
          'pointer-events-none absolute inset-y-0 w-12 from-background to-transparent',
          side === 'left' ? 'left-0 bg-gradient-to-r' : 'right-0 bg-gradient-to-l'
        )}
      />
      <IconButton
        variant="outline"
        onClick={onClick}
        label={side === 'left' ? 'Scroll to earlier columns' : 'Scroll to more columns'}
        data-testid={`board-scroll-${side}`}
        className={cn('absolute top-1/2 -translate-y-1/2 rounded-full shadow-menu', side === 'left' ? 'left-1' : 'right-1')}
      >
        {side === 'left' ? <ChevronLeft aria-hidden /> : <ChevronRight aria-hidden />}
      </IconButton>
    </>
  );
}
