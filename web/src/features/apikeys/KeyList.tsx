import { KeyRound } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import type { ApiKey } from './api';
import { keyStatus, scopeLabel } from './keys';

const TONE = {
  ok: 'text-muted-foreground',
  warn: 'font-semibold text-amber-700 dark:text-amber-400',
  off: 'text-muted-foreground',
} as const;

/** API keys, one row each, with Revoke on those that still work. */
export function KeyList({
  keys,
  onRevoke,
  showOwner,
}: {
  keys: ApiKey[];
  onRevoke: (key: ApiKey) => void;
  showOwner?: boolean;
}) {
  return (
    <ul className="space-y-2" data-testid="api-key-list">
      {keys.map((key) => {
        const status = keyStatus(key);
        const dead = status.tone === 'off';
        return (
          <li
            key={key.id}
            data-testid="api-key-row"
            className={cn('flex flex-col gap-2 rounded-lg border border-border p-3 sm:flex-row sm:items-start sm:justify-between', dead && 'bg-muted/40')}
          >
            <div className="min-w-0 space-y-0.5">
              <div className={cn('flex items-start gap-2', dead && 'text-muted-foreground')}>
                <KeyRound className="mt-1 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                <p className="min-w-0">
                  <span className="mr-2 break-anywhere font-medium">{key.name}</span>
                  <span className="inline-block whitespace-nowrap rounded border border-border px-1.5 py-px align-[1px] text-[11px] font-medium text-muted-foreground">
                    {scopeLabel(key.scope)}
                  </span>
                </p>
              </div>
              {showOwner && key.owner && (
                <p className="break-anywhere pl-6 text-xs text-muted-foreground" data-testid="api-key-owner">
                  {key.owner.name} <span className="text-muted-foreground/80">{key.owner.email}</span>
                  {!key.owner.active && <span className="ml-1.5 font-semibold">(can no longer sign in)</span>}
                </p>
              )}
              <p className="flex flex-wrap gap-x-3 gap-y-0.5 pl-6 text-xs text-muted-foreground">
                <span className="font-mono">tuk_…{key.hint}</span>
                <span className={TONE[status.tone]} data-testid="api-key-status">{status.label}</span>
                <span>Made {formatRelativeTime(key.createdAt)}</span>
                <span>
                  {key.lastUsedAt
                    ? `Last used ${formatRelativeTime(key.lastUsedAt)}${key.lastUsedIp ? ` from ${key.lastUsedIp}` : ''}`
                    : 'Never used'}
                </span>
              </p>
            </div>
            {!key.revokedAt && (
              <Button size="sm" variant="outline" className="ml-6 shrink-0 self-start sm:ml-0" onClick={() => onRevoke(key)}>
                Revoke
              </Button>
            )}
          </li>
        );
      })}
    </ul>
  );
}
