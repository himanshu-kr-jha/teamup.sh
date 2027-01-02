import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from './cn';

/*
 * A short label on a subtle tint: a role, a state, a count of something. The
 * words say what it is; the tint only helps, so it reads without colour too.
 */
const badgeVariants = cva(
  'inline-flex items-center gap-1 whitespace-nowrap rounded-full border border-transparent px-2 py-0.5 text-caption font-medium [&_svg]:size-3 [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        default: 'bg-primary-subtle text-primary-subtle-foreground',
        secondary: 'bg-secondary text-muted-foreground',
        outline: 'border-border text-foreground',
        destructive: 'bg-destructive-subtle text-destructive-subtle-foreground',
        success: 'bg-success-subtle text-success-subtle-foreground',
        warning: 'bg-warning-subtle text-warning-subtle-foreground',
        info: 'bg-info-subtle text-info-subtle-foreground',
      },
    },
    defaultVariants: { variant: 'default' },
  }
);

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {}

function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />;
}

/**
 * How many things wait for you, in red. Only Activity shows one: everywhere
 * else something new is a dot (UnreadDot), so the same message is never
 * counted twice. Past 99 it says 99+.
 */
function UnreadCount({ count, label, className }: { count: number; label: string; className?: string }) {
  if (count <= 0) return null;
  return (
    <span
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-1.5 text-caption font-semibold tabular-nums text-destructive-foreground',
        className
      )}
      aria-label={label}
    >
      {count > 99 ? '99+' : count}
    </span>
  );
}

/** Something new here, without a number. */
function UnreadDot({ label, className }: { label: string; className?: string }) {
  return <span className={cn('inline-block size-2 shrink-0 rounded-full bg-foreground', className)} role="img" aria-label={label} />;
}

export { Badge, UnreadCount, UnreadDot, badgeVariants };
