import * as React from 'react';
import { Slot } from '@radix-ui/react-slot';
import { cn } from './cn';

/**
 * One row of a list: a conversation, a notification, a task, a file. A
 * picture or icon on the left, a title with a line under it, something small
 * on the right (a time, a count), and the whole row is what you press.
 *
 * `asChild` makes the row the link or button given to it, so it keeps one
 * keyboard stop and opens the way a link does.
 */
export interface ListRowProps extends Omit<React.HTMLAttributes<HTMLElement>, 'title'> {
  leading?: React.ReactNode;
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  /** A small line under the subtitle, such as the place it came from. */
  meta?: React.ReactNode;
  /** Right-hand side: a time, a count, a menu. */
  trailing?: React.ReactNode;
  selected?: boolean;
  /** Bold title and a dot, until it is read. */
  unread?: boolean;
  asChild?: boolean;
  children?: React.ReactElement;
}

export const ListRow = React.forwardRef<HTMLElement, ListRowProps>(
  ({ leading, title, subtitle, meta, trailing, selected, unread, asChild, children, className, ...props }, ref) => {
    const body = (
      <>
        {unread !== undefined && (
          <span
            className={cn('mt-2 size-1.5 shrink-0 self-start rounded-full', unread ? 'bg-primary' : 'bg-transparent')}
            aria-hidden="true"
          />
        )}
        {leading && <span className="shrink-0">{leading}</span>}
        <span className="min-w-0 flex-1">
          <span className={cn('block truncate text-small', unread ? 'font-semibold text-foreground' : 'font-medium')}>
            {title}
          </span>
          {subtitle && <span className="block truncate text-small text-muted-foreground">{subtitle}</span>}
          {meta && <span className="mt-0.5 block truncate text-caption text-muted-foreground">{meta}</span>}
        </span>
        {trailing && <span className="flex shrink-0 flex-col items-end gap-1 self-start text-caption text-muted-foreground">{trailing}</span>}
      </>
    );
    const classes = cn(
      'flex w-full items-center gap-3 px-4 py-3 text-left transition-colors duration-fast',
      'hover:bg-accent/60 focus-visible:bg-accent focus-visible:outline-none',
      selected && 'bg-primary-subtle/60 hover:bg-primary-subtle/80',
      className
    );
    if (asChild && children) {
      return (
        <Slot ref={ref as React.Ref<HTMLElement>} className={classes} aria-current={selected || undefined} {...props}>
          {React.cloneElement(children, undefined, body)}
        </Slot>
      );
    }
    return (
      <div ref={ref as React.Ref<HTMLDivElement>} className={classes} {...props}>
        {body}
      </div>
    );
  }
);
ListRow.displayName = 'ListRow';
