import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { CircleAlert, CircleCheck, Info, TriangleAlert, X, type LucideIcon } from 'lucide-react';
import { cn } from './cn';

/*
 * One look for every notice across the top of a screen or a panel: recording,
 * a weak connection, storage almost full, an outage. Its tone has an icon of
 * its own as well as a colour.
 */
const bannerVariants = cva('flex items-start gap-3 rounded-lg border px-4 py-3 text-small', {
  variants: {
    tone: {
      info: 'border-info/25 bg-info-subtle text-info-subtle-foreground',
      success: 'border-success/25 bg-success-subtle text-success-subtle-foreground',
      warning: 'border-warning/25 bg-warning-subtle text-warning-subtle-foreground',
      danger: 'border-destructive/25 bg-destructive-subtle text-destructive-subtle-foreground',
      neutral: 'border-border bg-muted text-foreground',
    },
  },
  defaultVariants: { tone: 'info' },
});

const TONE_ICON: Record<NonNullable<VariantProps<typeof bannerVariants>['tone']>, LucideIcon> = {
  info: Info,
  success: CircleCheck,
  warning: TriangleAlert,
  danger: CircleAlert,
  neutral: Info,
};

export interface BannerProps extends VariantProps<typeof bannerVariants> {
  title?: React.ReactNode;
  children?: React.ReactNode;
  /** One thing to do about it, such as a Button with variant="link". */
  action?: React.ReactNode;
  /** Shows a close button; leave out for a notice that must stay. */
  onDismiss?: () => void;
  className?: string;
}

export function Banner({ tone = 'info', title, children, action, onDismiss, className }: BannerProps) {
  const Icon = TONE_ICON[tone ?? 'info'];
  // Trouble interrupts a screen reader; good news and information wait their turn.
  const role = tone === 'danger' || tone === 'warning' ? 'alert' : 'status';
  return (
    <div className={cn(bannerVariants({ tone }), className)} role={role}>
      <Icon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="min-w-0 flex-1 space-y-1">
        {title && <p className="font-semibold">{title}</p>}
        {children && <div className="break-words">{children}</div>}
        {/* An action takes the banner's own colour, underlined, so it reads as part of the notice. */}
        {action && <div className="pt-0.5 [&>*]:font-semibold [&>*]:text-current [&>*]:underline">{action}</div>}
      </div>
      {onDismiss && (
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss"
          className="-m-1 shrink-0 rounded-md p-1 opacity-70 transition-opacity duration-fast hover:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X className="size-4" aria-hidden="true" />
        </button>
      )}
    </div>
  );
}
