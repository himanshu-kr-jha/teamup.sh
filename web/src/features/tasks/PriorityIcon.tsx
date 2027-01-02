import { cn } from '@/shared/utils/cn';
import type { Priority } from './boardState';

/**
 * A priority as a shape: one, two or three bars for low, medium and high, and
 * a filled square with a mark for urgent, so it reads without its colour.
 */
export function PriorityIcon({ priority, className }: { priority: Priority; className?: string }) {
  if (priority === 'urgent') {
    return (
      <svg viewBox="0 0 16 16" className={cn('size-4 shrink-0 text-destructive', className)} aria-hidden="true" data-urgent="">
        <rect x="1.5" y="1.5" width="13" height="13" rx="3" fill="currentColor" />
        <path d="M8 4.5v4.25" className="stroke-destructive-foreground" strokeWidth="1.75" strokeLinecap="round" />
        <circle cx="8" cy="11.25" r="1" className="fill-destructive-foreground" />
      </svg>
    );
  }
  const bars = priority === 'high' ? 3 : priority === 'medium' ? 2 : 1;
  return (
    <svg viewBox="0 0 16 16" className={cn('size-4 shrink-0 text-foreground', className)} aria-hidden="true" data-bars={bars}>
      {[5, 8, 11].map((h, i) => (
        <rect key={h} x={2 + i * 4.5} y={14 - h} width="3" height={h} rx="0.75" fill="currentColor" opacity={i < bars ? 1 : 0.22} />
      ))}
    </svg>
  );
}

/** A priority as a coloured word, where the word stands alone: a phone's rows and its task page. */
export const PRIORITY_TEXT: Record<'urgent' | 'high' | 'medium' | 'low', string> = {
  urgent: 'text-destructive',
  high: 'text-warning',
  medium: 'text-muted-foreground',
  low: 'text-muted-foreground',
};
