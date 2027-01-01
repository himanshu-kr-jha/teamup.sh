import { useId, type ReactNode } from 'react';

/**
 * One part of a settings section: its title and what it is for on the left,
 * its controls on the right; stacked on narrow screens. Parts are divided by
 * a line.
 */
export function SettingsBlock({
  title,
  description,
  children,
}: {
  title: string;
  description?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className="grid gap-4 border-t border-border py-6 first:border-t-0 first:pt-0 lg:grid-cols-[15rem_minmax(0,1fr)] lg:gap-10"
    >
      <div>
        <h2 id={id} className="text-large font-semibold">
          {title}
        </h2>
        {description && <p className="mt-1 max-w-prose text-small text-muted-foreground">{description}</p>}
      </div>
      <div className="min-w-0 space-y-4">{children}</div>
    </section>
  );
}
