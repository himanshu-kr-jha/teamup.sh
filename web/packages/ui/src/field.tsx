import * as React from 'react';
import { Label } from './label';

export interface FieldProps {
  label: React.ReactNode;
  /** A line of help under the control, always shown. */
  hint?: React.ReactNode;
  /** What is wrong, shown under the control in red and read with it. */
  error?: React.ReactNode;
  /** The control's id; one is made up when it has none. */
  id?: string;
  required?: boolean;
  /** The control: an Input, a Textarea, a Select. It gets the id, aria-invalid and aria-describedby. */
  children: React.ReactElement;
  className?: string;
}

/**
 * A control with its label always in sight (never a placeholder standing in
 * for it), a hint, and an error under it that a screen reader reads with the
 * control.
 */
export function Field({ label, hint, error, id, required, children, className }: FieldProps) {
  const madeUp = React.useId();
  const child = children as React.ReactElement<Record<string, unknown>>;
  const controlId = id ?? (child.props.id as string | undefined) ?? madeUp;
  const hintId = hint ? `${controlId}-hint` : undefined;
  const errorId = error ? `${controlId}-error` : undefined;
  const describedBy = [child.props['aria-describedby'] as string | undefined, hintId, errorId].filter(Boolean).join(' ');
  return (
    <div className={className ?? 'space-y-1.5'}>
      <Label htmlFor={controlId}>
        {label}
        {required && (
          <span className="ml-0.5 text-destructive" aria-hidden="true">
            *
          </span>
        )}
      </Label>
      {React.cloneElement(child, {
        id: controlId,
        required: required || child.props.required,
        'aria-invalid': error ? true : child.props['aria-invalid'],
        'aria-describedby': describedBy || undefined,
      })}
      {hint && (
        <p id={hintId} className="text-caption text-muted-foreground">
          {hint}
        </p>
      )}
      {error && (
        <p id={errorId} className="break-words text-small text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}
