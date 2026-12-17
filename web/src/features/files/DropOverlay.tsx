import { Upload } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import type { DropMessage } from './fileDrop';

/**
 * Where to let go: drawn over a drop zone while files are dragged over it. The
 * zone needs `relative` (or another positioned box) for it to sit on.
 *
 * Hidden from screen readers: dragging is done with a pointer, and the picker
 * button beside every zone does the same for a keyboard. What a drop did is
 * said by DropNotice and the place's own list of files.
 */
export function DropOverlay({
  show,
  label,
  compact = false,
  className,
  testId = 'drop-overlay',
}: {
  show: boolean;
  label: string;
  /** For a small zone: the icon beside the words rather than above them. */
  compact?: boolean;
  className?: string;
  testId?: string;
}) {
  if (!show) return null;
  return (
    <div
      aria-hidden="true"
      data-testid={testId}
      className={cn(
        // No margin, even inside a space-y list, which would push it off the zone.
        'pointer-events-none absolute z-20 !m-0 flex flex-col justify-center rounded-lg border-2 border-dashed border-primary bg-background/90 text-center text-sm font-medium text-primary',
        compact ? 'inset-0 px-3' : 'inset-2 px-6',
        className
      )}
    >
      {/* Kept in sight over a zone taller than the screen, such as a long list of comments. */}
      <div className={cn('sticky bottom-1/3 top-1/3 flex items-center justify-center gap-2', !compact && 'flex-col')}>
        <Upload className={cn('shrink-0', compact ? 'h-4 w-4' : 'h-6 w-6')} aria-hidden="true" />
        <span className="min-w-0 text-balance">{label}</span>
      </div>
    </div>
  );
}

/** What the last drop left out, and why, or what it used, under the place it was dropped on. */
export function DropNotice({
  message,
  className,
  testId = 'drop-message',
}: {
  message: DropMessage | null;
  className?: string;
  testId?: string;
}) {
  if (!message) return null;
  const error = message.tone === 'error';
  return (
    <p
      role={error ? 'alert' : 'status'}
      data-testid={testId}
      className={cn('text-sm', error ? 'text-destructive' : 'text-muted-foreground', className)}
    >
      {message.text}
    </p>
  );
}
