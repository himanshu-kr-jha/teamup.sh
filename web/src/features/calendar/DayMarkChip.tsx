import { TreePalm, PartyPopper } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { markLabel, type DayMark } from './dayMarks';

/** Leave or a holiday, on the day it covers. It has a date and no time, so it sits with the day. */
export function DayMarkChip({ mark, whose, compact }: { mark: DayMark; whose?: string; compact?: boolean }) {
  const label = markLabel(mark, whose);
  const Icon = mark.kind === 'holiday' ? PartyPopper : TreePalm;
  return (
    <span
      className={cn(
        'flex w-full min-w-0 items-center gap-1 rounded border px-1.5 py-0.5 text-left text-caption font-medium',
        mark.kind === 'holiday'
          ? 'border-destructive/20 bg-destructive-subtle text-destructive-subtle-foreground'
          : mark.asked
            ? // Asked, not yet approved: the same colour, drawn with a dashed edge.
              'border-dashed border-muted-foreground/60 bg-transparent text-foreground'
            : 'border-border bg-muted text-foreground',
        // A phone's week has no room for words: the icon, and the words for a screen reader.
        compact && 'justify-center sm:justify-start'
      )}
      data-testid="day-mark"
      title={label}
    >
      <Icon className="size-3 shrink-0" aria-hidden="true" />
      {compact ? (
        <>
          <span className="sr-only">{label}</span>
          <span className="hidden min-w-0 truncate sm:inline" aria-hidden="true">
            {label}
          </span>
        </>
      ) : (
        <span className="min-w-0 truncate">{label}</span>
      )}
    </span>
  );
}
