import {
  cloneElement,
  isValidElement,
  useEffect,
  useId,
  type ChangeEvent,
  type FormEvent,
  type ReactElement,
  type ReactNode,
} from "react";
import { Label } from "@/shared/components/ui/label";
import { useFieldErrorsContext } from "./FieldErrors";

export interface FormFieldProps {
  /** The request's JSON field name this field answers for, as the server names it in `fields`. */
  name: string;
  label: string;
  hint?: string;
  /** A message from a check the form made itself, shown the same way as the server's. */
  error?: string;
  /** The control: an input, a textarea, a select. */
  children: ReactNode;
}

/**
 * A labelled control with a hint and an error line under it.
 *
 * What the server said about this field (through the form's field errors) or
 * what the form checked itself shows under the control in the destructive
 * colour, and the control is marked `aria-invalid` and described by it. Editing
 * the control clears the server's message.
 */
export function FormField({
  name,
  label,
  hint,
  error,
  children,
}: FormFieldProps) {
  const fieldErrors = useFieldErrorsContext();
  const fallbackId = useId();
  const register = fieldErrors?.register;
  useEffect(() => (register ? register(name) : undefined), [register, name]);

  const control = isValidElement(children)
    ? (children as ReactElement<Record<string, unknown>>)
    : null;
  const id = (control?.props.id as string | undefined) ?? fallbackId;
  const message = error || fieldErrors?.errors[name] || "";
  const hintId = hint ? `${id}-hint` : undefined;
  const errorId = message ? `${id}-error` : undefined;
  const describedBy = [
    control?.props["aria-describedby"] as string | undefined,
    hintId,
    errorId,
  ]
    .filter(Boolean)
    .join(" ");

  const forget = () => fieldErrors?.clear(name);
  const shown = control
    ? cloneElement(control, {
        id,
        "aria-invalid": message ? true : control.props["aria-invalid"],
        "aria-describedby": describedBy || undefined,
        onChange: (e: ChangeEvent) => {
          forget();
          (control.props.onChange as ((e: ChangeEvent) => void) | undefined)?.(
            e,
          );
        },
        onInput: (e: FormEvent) => {
          forget();
          (control.props.onInput as ((e: FormEvent) => void) | undefined)?.(e);
        },
      })
    : children;

  return (
    <div className="space-y-2">
      <Label htmlFor={id}>{label}</Label>
      {shown}
      {hint && (
        <p id={hintId} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
      {message && (
        <p id={errorId} className="break-words text-sm text-destructive">
          {message}
        </p>
      )}
    </div>
  );
}
