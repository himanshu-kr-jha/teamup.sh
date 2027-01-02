import { Fragment, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { BarChart3, Search } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { GroupMark, type BoardGroup } from './BoardColumns';

/**
 * A phone's header: the page's title large, and round buttons for search,
 * the filters and the reports; the views as pills under it.
 */
export function PhoneHeader({
  searching,
  onSearch,
  filter,
  views,
  display,
}: {
  /** The search box is open under the header, so its button steps aside. */
  searching: boolean;
  onSearch: () => void;
  filter: ReactNode;
  views: ReactNode;
  /** Display's options, opened from Filter's list, under the header's buttons. */
  display?: ReactNode;
}) {
  return (
    <div className="shrink-0">
      <div className="flex items-center gap-2 px-4 pb-2 pt-3">
        <h1 className="text-page font-bold">Tasks</h1>
        <div className="ml-auto flex items-center gap-2">
          {!searching && (
            <Button variant="secondary" size="icon" className="size-11 rounded-full [&_svg]:!size-5" aria-label="Search tasks" onClick={onSearch}>
              <Search aria-hidden="true" />
            </Button>
          )}
          {filter}
          <Button asChild variant="secondary" size="icon" className="size-11 rounded-full [&_svg]:!size-5">
            <Link to="/tasks/reports" aria-label="Reports" title="Reports">
              <BarChart3 aria-hidden="true" />
            </Link>
          </Button>
        </div>
      </div>
      <div className="px-4">{display}</div>
      <div className="px-4 pb-1">{views}</div>
    </div>
  );
}

/**
 * A phone's tasks: one list of every status, each a section with its shape,
 * name and count, what is moving first. A row swipes right to Done and opens
 * its menu when held, where it changes status or starts picking several; the
 * line at the end says so.
 */
export function PhoneList<T extends { id: string }>({
  groups,
  renderItem,
  separator,
  footer,
}: {
  groups: BoardGroup<T>[];
  renderItem: (task: T, group: string) => ReactNode;
  separator: ReactNode;
  footer?: (group: BoardGroup<T>) => ReactNode;
}) {
  const shown = groups.filter((g) => g.total > 0 || g.items.length > 0);
  return (
    // Edge to edge, as the boards draw it: the lines between rows run across the screen.
    <div className="-mx-4 pb-20" data-testid="phone-list">
      {shown.map((group) => (
        <section key={group.id} aria-label={group.title} data-testid="phone-section" className="mb-1">
          <h2 className="flex items-center gap-2 px-4 pb-1.5 pt-3.5 text-small font-semibold text-muted-foreground">
            <GroupMark group={group} />
            <span className="min-w-0 truncate text-foreground/80">{group.title}</span>
            <span className="tabular-nums">{group.total}</span>
            {!!group.updated && (
              <span className="inline-flex items-center gap-1 text-caption font-medium text-warning-subtle-foreground" data-testid="section-news">
                <span className="size-1.5 rounded-full bg-warning" aria-hidden="true" />
                {group.updated} updated
              </span>
            )}
          </h2>
          <div role="list" data-board-group={group.id}>
            {group.items.map(({ task, after }) => (
              <Fragment key={task.id}>
                {after && <div className="px-4 py-1.5">{separator}</div>}
                <div role="listitem">{renderItem(task, group.id)}</div>
              </Fragment>
            ))}
          </div>
          {footer && <div className="px-4">{footer(group)}</div>}
        </section>
      ))}
      {shown.length > 0 && (
        <p className="mx-4 mt-3 text-center text-caption text-muted-foreground" data-testid="phone-hint">
          Swipe right to mark done · press and hold to change status or select several
        </p>
      )}
    </div>
  );
}
