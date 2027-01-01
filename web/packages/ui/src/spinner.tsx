import { LoaderCircle } from 'lucide-react';
import { cn } from './cn';

/** Something is happening. It keeps turning when the system asks for less motion: a still one looks like a hang. */
export function Spinner({ className, label }: { className?: string; label?: string }) {
  return (
    <LoaderCircle
      className={cn('size-4 animate-spin', className)}
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    />
  );
}
