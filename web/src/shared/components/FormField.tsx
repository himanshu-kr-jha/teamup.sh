import type { ReactNode } from 'react';

export interface FormFieldProps {
  /** The request's JSON field name this field answers for, as the server names it in `fields`. */
  name: string;
  label: string;
  hint?: string;
  /** The control: an input, a textarea, a select. */
  children: ReactNode;
}

/**
 * A labelled control with a hint and an error line under it.
 * TODO(impl): product-gaps-dec section 2 - show the error FormDialog hands it, mark the control invalid.
 */
export function FormField({ label, children }: FormFieldProps) {
  return (
    <div>
      <span>{label}</span>
      {children}
    </div>
  );
}
