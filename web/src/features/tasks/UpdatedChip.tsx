import { X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';

/**
 * "3 updated": the tasks you have news about, wherever they are, one press
 * away; pressed, the board (or the scrum table) shows only them until it is
 * pressed again. The count on it is the caller's: the board counts all your
 * news, the scrum table the news among the tasks it lists.
 */
export function UpdatedChip({ count, on, onToggle }: { count: number; on: boolean; onToggle: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      aria-pressed={on}
      onClick={onToggle}
      data-testid="updated-chip"
      title={on ? 'Show all tasks again' : 'Show only the tasks with news since you last opened them'}
      className={cn(
        'h-9 shrink-0 gap-1.5 px-2.5 tabular-nums',
        on && 'border-amber-400 bg-amber-100 text-amber-950 hover:bg-amber-200 hover:text-amber-950 dark:border-amber-400/60 dark:bg-amber-400/15 dark:text-amber-100 dark:hover:bg-amber-400/25'
      )}
    >
      <span className="h-2 w-2 shrink-0 rounded-full bg-amber-500 dark:bg-amber-400" aria-hidden="true" />
      {count} updated
      {on && <X className="-mr-0.5 h-3.5 w-3.5" aria-hidden="true" />}
    </Button>
  );
}
