import { Link } from 'react-router-dom';
import { HardDrive, LoaderCircle } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { cn } from '@/shared/utils/cn';
import { useMailMe } from '@/features/mail/api';
import { useStorageMe } from './api';
import { formatBytes, usageLine, usedAllText, usedPercent, type StorageState } from './storage';

/** The bar under a usage line, coloured by how full it is. */
export function UsageBar({ used, quota, state, label, className }: { used: number; quota: number | null; state: StorageState; label: string; className?: string }) {
  const percent = usedPercent(used, quota);
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={percent}
      className={cn('h-2 w-full overflow-hidden rounded-full bg-muted', className)}
    >
      <div
        className={cn(
          'h-full rounded-full transition-[width] duration-300',
          state === 'full' ? 'bg-red-500' : state === 'warning' ? 'bg-amber-500' : 'bg-primary'
        )}
        // A sliver shows for anything stored at all, so the bar is never wrong by looking empty.
        style={{ width: `${percent === 0 && used > 0 && quota !== null ? 0.5 : percent}%` }}
      />
    </div>
  );
}

/** Settings, Storage: how much the person stores, of how much, and where it is. */
export function StorageCard() {
  const { data: me, isLoading, isError } = useStorageMe();
  // Mail is listed for somebody with a mailbox, or whose mail still takes space.
  const mailMe = useMailMe();
  const withMail = !!mailMe.data?.on || (me?.breakdown.mail ?? 0) > 0;

  return (
    <Card data-testid="storage-card">
      <CardHeader>
        <CardTitle>Storage</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        {isLoading && (
          <p className="flex items-center gap-2 text-sm text-muted-foreground">
            <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
            Loading…
          </p>
        )}
        {isError && <p className="text-sm text-muted-foreground">Could not load how much you store. Try again in a moment.</p>}
        {me && (
          <>
            <div className="space-y-2">
              <p className="text-sm font-medium" data-testid="storage-usage">
                {usageLine(me.usedBytes, me.quotaBytes)}
              </p>
              <UsageBar used={me.usedBytes} quota={me.quotaBytes} state={me.state} label="Storage used" />
            </div>
            {me.state === 'warning' && (
              <p
                data-testid="storage-note"
                data-tone="amber"
                className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-950 dark:text-amber-50"
              >
                You have used 90% of your storage.
              </p>
            )}
            {me.state === 'full' && me.quotaBytes !== null && (
              <p
                data-testid="storage-note"
                data-tone="red"
                className="rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-sm text-red-900 dark:text-red-100"
              >
                {usedAllText(me.quotaBytes)}
              </p>
            )}
            <dl data-testid="storage-breakdown" className="divide-y divide-border rounded-md border border-border text-sm">
              {(
                [
                  ['My files', me.breakdown.myFiles],
                  ['Trash', me.breakdown.trash],
                  ['Chat', me.breakdown.chat],
                  ['Task comments', me.breakdown.tasks],
                  ['Meetings', me.breakdown.meetings],
                  ...(withMail ? ([['Mail', me.breakdown.mail ?? 0]] as const) : []),
                ] as const
              ).map(([label, bytes]) => (
                <div key={label} className="flex items-center justify-between gap-3 px-3 py-2">
                  <dt>{label}</dt>
                  <dd className="tabular-nums text-muted-foreground">{formatBytes(bytes)}</dd>
                </div>
              ))}
            </dl>
            <p className="text-xs text-muted-foreground">
              {withMail
                ? "Your files in Drive, its trash, files you send in chat, on task comments and in a meeting's chat, and your mail count here. Emptying the trash, removing a file you sent or deleting mail frees its space."
                : "Your files in Drive, its trash, and files you send in chat, on task comments and in a meeting's chat count here. Emptying the trash or removing a file you sent frees its space."}
            </p>
            <Link
              to="/drive"
              className="inline-flex items-center gap-2 text-sm font-medium text-primary underline-offset-4 hover:underline"
            >
              <HardDrive className="h-4 w-4" aria-hidden="true" />
              Open Drive
            </Link>
          </>
        )}
      </CardContent>
    </Card>
  );
}
