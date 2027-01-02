import * as React from 'react';
import { cn } from './cn';

/** A key to press, such as ⌘K in the search box or C beside New. */
export function Kbd({ className, ...props }: React.HTMLAttributes<HTMLElement>) {
  return (
    <kbd
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded border border-border bg-muted px-1 font-sans text-caption font-medium text-muted-foreground',
        className
      )}
      {...props}
    />
  );
}
