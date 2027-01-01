// How much a person and the organization store, and what the Settings card,
// the banner and the Organization Storage tab say about it. Pure: no React,
// no requests. The numbers come from GET /storage/me and the admin routes
// (internal/quota); the rule is the server's, repeated so the screen agrees
// with what an upload will be told.

export type StorageState = 'ok' | 'warning' | 'full';

export interface StorageMe {
  usedBytes: number;
  /** Null: no limit. */
  quotaBytes: number | null;
  state: StorageState;
  orgState: StorageState;
  /** The organization's total, for the banner when it is full; null: no limit. */
  orgQuotaBytes: number | null;
  breakdown: { myFiles: number; trash: number; chat: number; tasks: number; meetings: number; mail: number };
}

/** A gigabyte as the rest of TeamUp counts it: 1,073,741,824 bytes. */
export const GB = 1073741824;
/** The largest quota an administrator may set, in GB (100 TB). */
export const MAX_QUOTA_GB = 102400;
/** How long a closed amber banner stays away in this browser. */
export const BANNER_HIDDEN_FOR_MS = 24 * 60 * 60 * 1000;
/** Where this browser remembers when the amber banner was closed. */
export const BANNER_DISMISS_KEY = 'storage-banner-dismissed-at';

const UNITS: ReadonlyArray<readonly [number, string]> = [
  [GB, 'GB'],
  [1024 * 1024, 'MB'],
  [1024, 'KB'],
];

/** A size as the server writes it in a refusal (files.HumanBytes): "1000 bytes", "1.5 KB", "5 GB". */
export function formatBytes(n: number): string {
  for (const [size, name] of UNITS) {
    if (n >= size) {
      const v = n / size;
      if (v >= 10) return `${Math.round(v)} ${name}`;
      return `${v.toFixed(1).replace(/\.0$/, '')} ${name}`;
    }
  }
  return `${n} bytes`;
}

/** How many files and how much they hold: "1 file, 100 bytes", "2 files, 3 KB". */
export function filesAndSize(count: number, bytes: number): string {
  return `${count} ${count === 1 ? 'file' : 'files'}, ${formatBytes(bytes)}`;
}

/**
 * The deactivate dialog's warning when the receiver of a leaver's Drive files
 * would then be full (at or over their quota), or null when they would not.
 */
export function overQuotaWarning(
  receiver: { name: string; usedBytes: number; quotaBytes: number | null },
  bytes: number,
): string | null {
  if (receiver.quotaBytes === null) return null;
  const used = receiver.usedBytes + bytes;
  if (used < receiver.quotaBytes) return null;
  return `${receiver.name} will then use ${formatBytes(used)} of their ${formatBytes(receiver.quotaBytes)}, so they will not be able to upload until they free space or you give them more.`;
}

/** Warning from 90% (10 × U ≥ 9 × Q, in whole numbers), full from 100%, never either with no limit. */
export function stateOf(used: number, quota: number | null): StorageState {
  if (quota === null) return 'ok';
  if (used >= quota) return 'full';
  if (10 * used >= 9 * quota) return 'warning';
  return 'ok';
}

/** "1.2 GB of 5 GB used", or "1.2 GB used, no limit". */
export function usageLine(used: number, quota: number | null): string {
  if (quota === null) return `${formatBytes(used)} used, no limit`;
  return `${formatBytes(used)} of ${formatBytes(quota)} used`;
}

/** How full the bar is, from 0 to 1; empty with no limit, full at a quota of 0. */
export function usedFraction(used: number, quota: number | null): number {
  if (quota === null) return 0;
  // A quota of 0 is full from the start.
  if (quota <= 0) return 1;
  return Math.max(0, Math.min(1, used / quota));
}

/** The bar's whole percent, for aria-valuenow. */
export function usedPercent(used: number, quota: number | null): number {
  return Math.floor(usedFraction(used, quota) * 100);
}

/** A quota as the People list shows it: "5 GB (default)", "20 GB", "No limit". */
export function quotaLabel(quota: number | null, isDefault: boolean): string {
  if (quota === null) return 'No limit';
  return isDefault ? `${formatBytes(quota)} (default)` : formatBytes(quota);
}

export const QUOTA_GB_ERROR = 'Enter a number of GB from 0 to 102,400, with at most one decimal.';

/** A number of GB typed into the quota dialog, as bytes, or why it cannot be one. */
export function parseQuotaGB(input: string): { bytes: number } | { error: string } {
  const text = input.trim();
  if (!/^\d+(\.\d)?$/.test(text)) return { error: QUOTA_GB_ERROR };
  const gb = Number(text);
  if (!Number.isFinite(gb) || gb < 0 || gb > MAX_QUOTA_GB) return { error: QUOTA_GB_ERROR };
  return { bytes: Math.round(gb * GB) };
}

/** A number of bytes as the quota dialog's field starts out: GB with at most one decimal. */
export function bytesToGBField(bytes: number): string {
  return String(Math.round((bytes / GB) * 10) / 10);
}

export interface Banner {
  tone: 'amber' | 'red';
  text: string;
  closable: boolean;
  scope: 'person' | 'organization';
}

/** The person's own words when they have used everything, as the server refuses an upload. */
export function usedAllText(quota: number): string {
  return `You have used all ${formatBytes(quota)} of your storage, so new files cannot be uploaded. Delete files in Drive or empty its trash, or ask an administrator for more space.`;
}

/**
 * The banner below the header, or null for none. Red wins over amber, and the
 * organization being full wins over the person being full; a closed amber
 * banner stays away for a day, a red one cannot be closed.
 */
export function bannerFor(
  me: StorageMe,
  opts: { canManage: boolean; orgUsedBytes?: number; dismissedAt: number | null; now: number }
): Banner | null {
  if (me.orgState === 'full') {
    return {
      tone: 'red',
      scope: 'organization',
      closable: false,
      text: `Your organization has used all of its ${formatBytes(me.orgQuotaBytes ?? 0)} of storage, so new files cannot be uploaded. Ask an administrator.`,
    };
  }
  if (me.state === 'full') {
    return { tone: 'red', scope: 'person', closable: false, text: 'Your storage is full, so new files cannot be uploaded.' };
  }
  const hidden = opts.dismissedAt !== null && opts.now - opts.dismissedAt < BANNER_HIDDEN_FOR_MS;
  if (hidden) return null;
  if (me.state === 'warning' && me.quotaBytes !== null) {
    return {
      tone: 'amber',
      scope: 'person',
      closable: true,
      text: `You have used ${formatBytes(me.usedBytes)} of your ${formatBytes(me.quotaBytes)}. Delete files you no longer need, or ask an administrator for more space.`,
    };
  }
  if (me.orgState === 'warning' && opts.canManage && opts.orgUsedBytes !== undefined && me.orgQuotaBytes !== null) {
    return {
      tone: 'amber',
      scope: 'organization',
      closable: true,
      text: `Your organization has used ${formatBytes(opts.orgUsedBytes)} of its ${formatBytes(me.orgQuotaBytes)}. Delete files you no longer need, or raise its limit.`,
    };
  }
  return null;
}
