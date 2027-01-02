import { useQuery } from '@tanstack/react-query';
import { Files, UsersRound, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { Skeleton } from '@teamup/ui/skeleton';
import { cn } from '@/shared/utils/cn';
import { activityKey, driveApi, sharingKey, type Crumb, type DriveItem } from './api';
import { useAuthStore } from '@/shared/store/authStore';
import { KindTile, whenLabel } from './ItemRow';
import { accessSummary, activityWords, countLabel, detailFacts } from './look';
import { canChange } from './sharing';

/** Two letters for a name with no photo: "Mia Kapoor" is MK. */
function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '?';
  return (words[0][0] + (words.length > 1 ? words[words.length - 1][0] : '')).toUpperCase();
}

/** Who has access to an item, read from the sharing the dialog already uses. */
function WhoHasAccess({ item, everyone, onManage }: { item: DriveItem; everyone?: string; onManage?: () => void }) {
  const query = useQuery({
    queryKey: sharingKey(item.id),
    queryFn: async () => (await driveApi.sharing(item.id)).data,
    retry: false,
  });
  const summary = query.data ? accessSummary(query.data, everyone) : null;
  return (
    <section aria-labelledby="details-access-heading" className="space-y-3">
      <h4 id="details-access-heading" className="text-caption font-semibold text-muted-foreground">
        Who has access
      </h4>
      {query.isError ? (
        <div className="space-y-2 text-small">
          <p className="text-muted-foreground">Could not load who has access.</p>
          <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
            Retry
          </Button>
        </div>
      ) : !summary ? (
        // Kept at the height of the answer, so nothing below it jumps.
        <div className="flex items-center gap-3" aria-label="Loading who has access" role="status">
          <Skeleton className="size-8 rounded-full" />
          <Skeleton className="h-3 w-40" />
        </div>
      ) : (
        <div data-testid="details-access" className="flex min-w-0 items-start gap-3">
          <div className="flex shrink-0 -space-x-2" aria-hidden="true">
            {summary.names.length === 0 && (
              <span className="flex size-8 items-center justify-center rounded-full border-2 border-background bg-primary-subtle text-primary-subtle-foreground">
                <UsersRound className="size-4" />
              </span>
            )}
            {summary.names.slice(0, 3).map((n, i) => (
              <span
                key={`${n}-${i}`}
                className={cn(
                  'flex size-8 items-center justify-center rounded-full border-2 border-background text-caption font-semibold',
                  i === 0 ? 'bg-primary-subtle text-primary-subtle-foreground' : 'bg-muted text-muted-foreground'
                )}
              >
                {initials(n)}
              </span>
            ))}
          </div>
          <p className="break-anywhere min-w-0 text-small">{summary.line}</p>
        </div>
      )}
      {onManage && canChange(item.role) && (
        <Button variant="outline" className="w-full" onClick={onManage}>
          <UsersRound aria-hidden="true" />
          Manage access
        </Button>
      )}
    </section>
  );
}

/** What was done to the item and by whom, newest first (the board's Activity). */
function Activity({ item }: { item: DriveItem }) {
  const query = useQuery({
    queryKey: activityKey(item.id),
    queryFn: async () => (await driveApi.activity(item.id)).data.events,
    retry: false,
  });
  const myName = useAuthStore((s) => s.user?.name);
  const events = query.data ?? [];
  if (query.isError || (query.data && events.length === 0)) return null;
  return (
    <section aria-labelledby="details-activity-heading" className="space-y-2">
      <h4 id="details-activity-heading" className="text-caption font-semibold text-muted-foreground">
        Activity
      </h4>
      {!query.data ? (
        <div className="space-y-2" aria-label="Loading activity" role="status">
          <Skeleton className="h-3 w-48" />
          <Skeleton className="h-3 w-36" />
        </div>
      ) : (
        <ul data-testid="details-activity" className="space-y-1 text-small text-muted-foreground">
          {events.slice(0, 8).map((e, i) => (
            <li key={`${e.at}-${i}`} className="break-anywhere">
              {activityWords(e, myName)}
              <span className="text-muted-foreground"> · {whenLabel(e.at).replace(/^Today, /, '')}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * The details panel beside Drive's table: the chosen file or folder, with what
 * the app already knows of it. With several chosen it counts them; with none
 * the caller shows the open folder.
 */
export function DetailsPanel({
  item,
  path,
  count = 1,
  everyone,
  onClose,
  onManage,
  className,
}: {
  item: DriveItem | null;
  /** The folders the item is in, from its space down. */
  path: Crumb[];
  /** How many are chosen, when it is more than one. */
  count?: number;
  /** Said first under Who has access when the item is in a team's or the organization's folder: "Everyone in Platform". */
  everyone?: string;
  onClose: () => void;
  onManage?: () => void;
  className?: string;
}) {
  return (
    <aside aria-labelledby="details-heading" data-testid="drive-details" className={cn('flex min-h-0 flex-col bg-background', className)}>
      <div className="flex shrink-0 items-center justify-between px-5 pb-2 pt-4">
        <h2 id="details-heading" className="text-body font-semibold">
          Details
        </h2>
        <IconButton label="Close details" size="sm" onClick={onClose}>
          <X aria-hidden="true" />
        </IconButton>
      </div>
      <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 pb-6">
        {!item ? (
          <div className="flex flex-col items-center gap-3 rounded-xl bg-muted/60 px-4 py-10 text-center">
            <span className="flex size-12 items-center justify-center rounded-xl bg-primary-subtle text-primary-subtle-foreground" aria-hidden="true">
              <Files className="size-6" />
            </span>
            <p className="text-small font-medium">{count > 1 ? `${countLabel(count)} selected` : 'Nothing selected'}</p>
          </div>
        ) : (
          <>
            <div className="flex h-36 items-center justify-center rounded-xl bg-muted/60" aria-hidden="true">
              <KindTile item={item} size="lg" />
            </div>
            <h3 className="break-anywhere text-body font-semibold">{item.name}</h3>
            <dl className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-3 gap-y-2 text-small">
              {detailFacts(item, path).map((f) => (
                <div key={f.label} className="contents">
                  <dt className="text-muted-foreground">{f.label}</dt>
                  <dd className="break-anywhere">{f.value}</dd>
                </div>
              ))}
            </dl>
            <WhoHasAccess key={item.id} item={item} everyone={everyone} onManage={onManage} />
            <Activity key={`activity-${item.id}`} item={item} />
          </>
        )}
      </div>
    </aside>
  );
}
