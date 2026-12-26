import { useEffect, useState } from 'react';
import { LoaderCircle } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { cn } from '@/shared/utils/cn';
import { SCOPE_LABEL, type SeriesScope } from './recurrence';

const SCOPES: SeriesScope[] = ['one', 'following', 'all'];

/**
 * Which meetings of a recurring meeting a change is for, asked as Google
 * Calendar asks it: this one, this and the following ones, or all of them.
 */
export function ScopeDialog({
  open,
  title,
  description,
  confirmLabel,
  destructive,
  allowOne = true,
  busy,
  onChoose,
  onCancel,
}: {
  open: boolean;
  title: string;
  description?: string;
  confirmLabel: string;
  destructive?: boolean;
  /** False when the change cannot be for one meeting alone, such as a new rule. */
  allowOne?: boolean;
  busy?: boolean;
  onChoose: (scope: SeriesScope) => void;
  onCancel: () => void;
}) {
  const [scope, setScope] = useState<SeriesScope>(allowOne ? 'one' : 'following');
  useEffect(() => {
    if (open) setScope(allowOne ? 'one' : 'following');
  }, [open, allowOne]);

  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onCancel()}>
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        <div role="radiogroup" aria-label={title} className="space-y-1">
          {SCOPES.map((s) => {
            const disabled = s === 'one' && !allowOne;
            return (
              <label
                key={s}
                className={cn(
                  'flex min-w-0 cursor-pointer items-center gap-3 rounded-md border px-3 py-2.5 text-sm transition-colors',
                  scope === s ? 'border-primary bg-primary/5' : 'border-transparent hover:bg-accent',
                  disabled && 'cursor-not-allowed opacity-50 hover:bg-transparent'
                )}
              >
                <input
                  type="radio"
                  name="series-scope"
                  value={s}
                  checked={scope === s}
                  disabled={disabled}
                  onChange={() => setScope(s)}
                  className="h-4 w-4 shrink-0 cursor-pointer appearance-none rounded-full border border-muted-foreground/60 bg-background transition-[border-width,border-color] checked:border-[5px] checked:border-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:cursor-not-allowed"
                />
                <span className="min-w-0">{SCOPE_LABEL[s]}</span>
              </label>
            );
          })}
        </div>
        {!allowOne && <p className="text-xs text-muted-foreground">A new way of repeating applies to more than one meeting.</p>}
        <DialogFooter className="gap-2">
          <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
          <Button type="button" variant={destructive ? 'destructive' : 'default'} disabled={busy} onClick={() => onChoose(scope)}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
