import * as React from 'react';
import { cn } from './cn';

/**
 * What an empty screen says: what would be here, why it is empty, and the one
 * thing to do about it. Never a blank page.
 */
export function EmptyState({
  icon,
  title,
  children,
  actions,
  className,
}: {
  /** A lucide icon element. */
  icon?: React.ReactNode;
  title: React.ReactNode;
  /** Why it is empty, in a sentence. */
  children?: React.ReactNode;
  /** Usually one Button, at most a primary and a secondary. */
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn('mx-auto flex max-w-sm flex-col items-center gap-3 px-6 py-12 text-center', className)}>
      {icon && (
        <div className="flex size-12 items-center justify-center rounded-xl bg-primary-subtle text-primary-subtle-foreground [&_svg]:size-6" aria-hidden="true">
          {icon}
        </div>
      )}
      <h2 className="text-large font-semibold">{title}</h2>
      {children && <div className="text-small text-muted-foreground">{children}</div>}
      {actions && <div className="mt-1 flex flex-wrap items-center justify-center gap-2">{actions}</div>}
    </div>
  );
}
