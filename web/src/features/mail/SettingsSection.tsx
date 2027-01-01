import { useId, type ReactNode } from 'react';
import { Badge } from '@teamup/ui/badge';

/** A part of Settings, Mail: its name and what it is for on the left, its controls on the right (one column on a phone). */
export function SettingsSection({
  title,
  description,
  unsaved,
  testId,
  children,
}: {
  title: string;
  description?: ReactNode;
  /** Shows "Not saved" beside the name while the part holds changes. */
  unsaved?: boolean;
  testId?: string;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} data-testid={testId} className="grid gap-4 border-t border-border py-6 md:grid-cols-[13rem_minmax(0,1fr)] md:gap-8">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <h3 id={id} className="text-body font-semibold">
            {title}
          </h3>
          {unsaved && <Badge variant="warning">Not saved</Badge>}
        </div>
        {description && <p className="mt-1 text-small text-muted-foreground">{description}</p>}
      </div>
      <div className="min-w-0 space-y-3">{children}</div>
    </section>
  );
}

