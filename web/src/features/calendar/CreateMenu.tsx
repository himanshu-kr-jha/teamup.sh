import { CalendarPlus, ChevronDown, NotebookPen, Plus, TimerOff } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { cn } from '@/shared/utils/cn';

/**
 * The calendar's main button: Create meeting, with Block time and Add entry
 * behind the arrow beside it when the calendar is your own. On a phone it is
 * a round + over the day, holding all three.
 */
export function CreateMenu({
  onMeeting,
  onBlock,
  onEntry,
  variant = 'split',
  className,
}: {
  onMeeting: () => void;
  /** Only on your own calendar. */
  onBlock?: () => void;
  onEntry?: () => void;
  variant?: 'split' | 'fab';
  className?: string;
}) {
  const extras = (
    <>
      {onBlock && (
        <DropdownMenuItem onSelect={onBlock}>
          <TimerOff className="mr-2 size-4" aria-hidden="true" />
          Block time
        </DropdownMenuItem>
      )}
      {onEntry && (
        <DropdownMenuItem onSelect={onEntry}>
          <NotebookPen className="mr-2 size-4" aria-hidden="true" />
          Add entry
        </DropdownMenuItem>
      )}
    </>
  );

  if (variant === 'fab') {
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <IconButton
            label="Create"
            variant="default"
            className={cn('size-14 rounded-2xl shadow-dialog [&_svg]:size-6', className)}
          >
            <Plus aria-hidden="true" />
          </IconButton>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" side="top" className="min-w-48">
          <DropdownMenuItem onSelect={onMeeting}>
            <CalendarPlus className="mr-2 size-4" aria-hidden="true" />
            Create meeting
          </DropdownMenuItem>
          {extras}
        </DropdownMenuContent>
      </DropdownMenu>
    );
  }

  const more = !!(onBlock || onEntry);
  return (
    <div className={cn('inline-flex min-w-0', className)}>
      <Button
        variant="outline"
        className={cn('min-w-0 flex-1 justify-start', more && 'rounded-r-none')}
        onClick={onMeeting}
      >
        <Plus aria-hidden="true" />
        Create meeting
      </Button>
      {more && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <IconButton label="More ways to create" variant="outline" className="-ml-px rounded-l-none">
              <ChevronDown aria-hidden="true" />
            </IconButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44">
            {extras}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );
}
