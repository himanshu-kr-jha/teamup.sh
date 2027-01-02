import { useEffect, useRef, useState, FormEvent, ReactNode } from 'react';
import { TriangleExclamationPoint, LoaderCircle } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@teamup/ui/dialog';
import { Button } from '@teamup/ui/button';
import { FieldErrorsProvider, useFieldErrors } from './FieldErrors';

/** Thrown from onSubmit to keep the dialog open without an error: nothing was attempted. */
export class KeepOpen extends Error {
  constructor() {
    super('kept open');
  }
}

interface FormDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  submitLabel: string;
  /** Resolve to close the dialog; throw to keep it open and show the error. */
  onSubmit: () => Promise<void>;
  /** Blocks submission and explains why, before the request is attempted. */
  disabledReason?: string;
  /** For a confirmation of something that cannot be taken back: the button is red. */
  destructive?: boolean;
  /** Absent for a plain confirmation, where the title and description say it all. */
  children?: ReactNode;
  /** Extra classes for the dialog, such as a call's own dark for one opened from a call. */
  className?: string;
}

/**
 * The shape every "create something" dialog in the app shares: submit once,
 * show progress, and keep the dialog open with a readable message when the
 * request fails rather than closing as though it worked.
 */
export function FormDialog({
  open,
  onOpenChange,
  title,
  description,
  submitLabel,
  onSubmit,
  disabledReason,
  destructive,
  children,
  className,
}: FormDialogProps) {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const fields = useFieldErrors();
  const form = useRef<HTMLFormElement>(null);
  const [failures, setFailures] = useState(0);

  // After a failed submit, the first field with something to fix takes focus.
  useEffect(() => {
    if (failures === 0) return;
    const invalid = form.current?.querySelector<HTMLElement>('[aria-invalid="true"]');
    invalid?.focus({ preventScroll: true });
    // In the middle of the dialog, with its label above and its message below,
    // rather than against the top edge of a dialog taller than the screen.
    invalid?.scrollIntoView({ block: 'center' });
  }, [failures]);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting) return; // guards the double-submit
    setSubmitting(true);
    setError('');
    fields.reset();
    try {
      await onSubmit();
      onOpenChange(false);
    } catch (err) {
      // Stopped on purpose, as when a question it asked was answered Cancel.
      if (err instanceof KeepOpen) return;
      // What the server tied to a field shows under it; the banner holds only
      // what no field on this form claimed.
      setError(fields.apply(err, `Could not ${submitLabel.toLowerCase()}.`));
      setFailures((n) => n + 1);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        // Cancelling discards the attempt, including any error from last time.
        if (!next) {
          setError('');
          fields.reset();
        }
        onOpenChange(next);
      }}
    >
      <DialogContent className={className}>
        <form ref={form} onSubmit={handleSubmit} className="space-y-4">
          <FieldErrorsProvider api={fields.api}>
            <DialogHeader>
              <DialogTitle>{title}</DialogTitle>
              {description && <DialogDescription>{description}</DialogDescription>}
            </DialogHeader>

            {error && (
              <div
                role="alert"
                className="flex items-start gap-3 rounded-lg border border-destructive/20 bg-destructive/10 p-3 text-sm text-destructive"
              >
                <TriangleExclamationPoint className="mt-0.5 h-4 w-4 flex-shrink-0" />
                <span>{error}</span>
              </div>
            )}

            {children && <div className="space-y-4">{children}</div>}

            {/* Stays at the bottom of a dialog taller than a phone's screen, so the
              button is there to press without scrolling past the whole form. Its
              negative bottom margin is marked important because the form's
              space-y sets every later child's bottom margin to 0, which left
              twice the padding under the buttons. */}
            <DialogFooter className="sticky -bottom-6 z-10 -mx-6 !-mb-6 bg-background px-6 pb-6 pt-3">
              <Button
                type="button"
                variant="outline"
                onClick={() => onOpenChange(false)}
                disabled={submitting}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant={destructive ? 'destructive' : 'default'}
                disabled={submitting || !!disabledReason}
                title={disabledReason}
              >
                {submitting && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" />}
                {submitLabel}
              </Button>
            </DialogFooter>
          </FieldErrorsProvider>
        </form>
      </DialogContent>
    </Dialog>
  );
}
