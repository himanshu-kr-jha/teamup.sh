import * as React from 'react';
import { TriangleAlert } from 'lucide-react';
import { Button } from './button';
import { cn } from './cn';

/** "A", "A and B", "A, B and C". */
function listed(items: readonly string[]): string {
  if (items.length <= 1) return items[0] ?? '';
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

export interface SaveBarProps {
  /** Something differs from what is saved. Nothing shows until then. */
  dirty: boolean;
  /** What changed, in the words of its label, to say what is not saved. */
  changed?: readonly string[];
  /** Saving. A promise keeps Save busy until it settles. */
  onSave: () => unknown;
  /** Puts back what is saved. */
  onDiscard: () => void;
  /** Why the change cannot be saved as it is; Save waits until it can. */
  blockedReason?: string;
  /** Saving from outside, when the caller keeps its own busy state. */
  saving?: boolean;
  className?: string;
}

/**
 * The one way a settings section saves: a bar at the foot of the section once
 * something changed, saying what is not saved, with Discard and Save changes.
 * Sections whose changes act at once have no bar.
 */
export function SaveBar({ dirty, changed, onSave, onDiscard, blockedReason, saving, className }: SaveBarProps) {
  if (!dirty) return null;
  const what = changed && changed.length > 0 ? `Changes to ${listed(changed)} are not saved yet.` : 'You have changes that are not saved yet.';
  return (
    <div
      role="region"
      aria-label="Unsaved changes"
      className={cn(
        'sticky bottom-4 z-20 mt-6 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-xl bg-foreground px-4 py-3 text-small text-background shadow-dialog',
        'mb-[env(safe-area-inset-bottom)]',
        className
      )}
    >
      <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden="true" />
      <div className="min-w-0 flex-1 basis-48">
        <p aria-live="polite">{what}</p>
        {blockedReason && <p className="text-background/80">{blockedReason}</p>}
      </div>
      <div className="flex shrink-0 gap-2">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="bg-background/10 text-background hover:bg-background/20 hover:text-background"
          onClick={onDiscard}
          disabled={saving}
        >
          Discard
        </Button>
        <Button
          type="button"
          size="sm"
          onClick={onSave}
          busy={saving}
          disabled={!!blockedReason}
          title={blockedReason || undefined}
          // The bar is dark on light (and light on dark), so held back it is drawn from the bar's own colours.
          className="disabled:bg-background/15 disabled:text-background/80 dark:disabled:bg-background/15 dark:disabled:text-background/80"
        >
          Save changes
        </Button>
      </div>
    </div>
  );
}
