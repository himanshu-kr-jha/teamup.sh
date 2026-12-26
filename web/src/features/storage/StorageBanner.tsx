import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { TriangleExclamationPoint, HardDrive, X } from 'lucide-react';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { cn } from '@/shared/utils/cn';
import { storageApi, useStorageMe } from './api';
import { BANNER_DISMISS_KEY, bannerFor } from './storage';

function readDismissed(): number | null {
  try {
    const raw = localStorage.getItem(BANNER_DISMISS_KEY);
    const at = raw ? Number(raw) : NaN;
    return Number.isFinite(at) ? at : null;
  } catch {
    return null;
  }
}

function writeDismissed(at: number) {
  try {
    localStorage.setItem(BANNER_DISMISS_KEY, String(at));
  } catch {
    // Private browsing: it stays closed until the page is loaded again.
  }
}

/**
 * A line below the header when somebody is close to their storage limit
 * (amber, closable for a day in this browser) or at it (red, not closable),
 * or when the organization's total is. Read from GET /storage/me, again after
 * every upload and removal, on focus, and every five minutes.
 */
export function StorageBanner() {
  const { user } = useAuth();
  const signedIn = !!user && !user.mustChangePassword;
  const canManage = can(user, PERMS.storage);
  const { data: me } = useStorageMe(signedIn);
  // Only an administrator is told the organization is filling up, with its figure.
  const { data: settings } = useQuery({
    queryKey: ['storage', 'settings'],
    queryFn: async () => (await storageApi.settings()).data,
    enabled: signedIn && canManage && me?.orgState === 'warning',
  });
  const [dismissedAt, setDismissedAt] = useState(readDismissed);

  if (!me) return null;
  const banner = bannerFor(me, { canManage, orgUsedBytes: settings?.orgUsedBytes, dismissedAt, now: Date.now() });
  if (!banner) return null;
  const red = banner.tone === 'red';

  return (
    <div
      role={red ? 'alert' : 'status'}
      data-testid="storage-banner"
      data-tone={banner.tone}
      className={cn(
        'flex shrink-0 items-start gap-2 border-b px-4 py-2 text-sm sm:items-center',
        red
          ? 'border-red-500/40 bg-red-500/15 text-red-900 dark:text-red-100'
          : 'border-amber-500/40 bg-amber-500/15 text-amber-950 dark:text-amber-50'
      )}
    >
      {red ? (
        <HardDrive className="mt-0.5 h-4 w-4 shrink-0 text-red-600 dark:text-red-400 sm:mt-0" aria-hidden="true" />
      ) : (
        <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400 sm:mt-0" aria-hidden="true" />
      )}
      <span className="min-w-0 flex-1 break-anywhere">{banner.text}</span>
      <Link to="/settings?tab=storage" className="shrink-0 font-medium underline underline-offset-2">
        See storage
      </Link>
      {banner.closable && (
        <button
          type="button"
          aria-label="Close storage warning"
          className="-my-1 shrink-0 rounded p-1 opacity-70 hover:bg-black/5 hover:opacity-100 dark:hover:bg-white/10"
          onClick={() => {
            const now = Date.now();
            writeDismissed(now);
            setDismissedAt(now);
          }}
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      )}
    </div>
  );
}
