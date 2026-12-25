import type { ApiKey } from './api';

/** How long a new key may live, in days; 0 is never. 90 is the default. */
export const LIFETIMES = [
  { days: 30, label: '30 days' },
  { days: 90, label: '90 days' },
  { days: 365, label: '1 year' },
  { days: 0, label: 'Never' },
] as const;
export const DEFAULT_LIFETIME = 90;

export type KeyTone = 'ok' | 'warn' | 'off';

const DAY = 24 * 60 * 60 * 1000;

function longDate(iso: string): string {
  return new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
}

/** One line on a key's state: revoked, expired, expiring soon or fine, and how it reads. */
export function keyStatus(key: Pick<ApiKey, 'revokedAt' | 'expiresAt' | 'expired' | 'expiringSoon'>, now = Date.now()): {
  label: string;
  tone: KeyTone;
} {
  if (key.revokedAt) return { label: `Revoked ${longDate(key.revokedAt)}`, tone: 'off' };
  if (!key.expiresAt) return { label: 'Never expires', tone: 'ok' };
  const at = new Date(key.expiresAt).getTime();
  if (key.expired || at <= now) return { label: `Expired ${longDate(key.expiresAt)}`, tone: 'off' };
  if (key.expiringSoon) {
    const days = Math.ceil((at - now) / DAY);
    return { label: days <= 1 ? 'Expires within a day' : `Expires in ${days} days`, tone: 'warn' };
  }
  return { label: `Expires ${longDate(key.expiresAt)}`, tone: 'ok' };
}

export function scopeLabel(scope: ApiKey['scope']): string {
  return scope === 'write' ? 'Read and write' : 'Read only';
}

/** The keys that still work, for the count against the limit. */
export function liveKeys(keys: ApiKey[], now = Date.now()): ApiKey[] {
  return keys.filter((k) => !k.revokedAt && !(k.expiresAt && new Date(k.expiresAt).getTime() <= now));
}

export interface SnippetInput {
  /** This TeamUp's address, such as https://teamup.example.com. */
  origin: string;
  secret: string;
}

export const mcpUrl = (origin: string) => `${origin.replace(/\/+$/, '')}/api/mcp`;

/** Claude Code's own command; `--scope user` makes it available in every project. */
export function claudeCodeSnippet({ origin, secret }: SnippetInput): string {
  return `claude mcp add --transport http teamup ${mcpUrl(origin)} --header "Authorization: Bearer ${secret}"`;
}

/** Cursor reads remote servers from ~/.cursor/mcp.json (or .cursor/mcp.json in a project). */
export function cursorSnippet({ origin, secret }: SnippetInput): string {
  return JSON.stringify(
    { mcpServers: { teamup: { url: mcpUrl(origin), headers: { Authorization: `Bearer ${secret}` } } } },
    null,
    2,
  );
}

/** Most other MCP clients take this shape, the same as a project's .mcp.json. */
export function genericSnippet({ origin, secret }: SnippetInput): string {
  return JSON.stringify(
    { mcpServers: { teamup: { type: 'http', url: mcpUrl(origin), headers: { Authorization: `Bearer ${secret}` } } } },
    null,
    2,
  );
}

/** The REST routes with curl: find tasks, then make one. */
export function curlSnippet({ origin, secret }: SnippetInput): string {
  const base = origin.replace(/\/+$/, '');
  return [
    `curl -H "Authorization: Bearer ${secret}" "${base}/api/tasks?search=login"`,
    '',
    `curl -X POST -H "Authorization: Bearer ${secret}" -H "Content-Type: application/json" \\`,
    `  -d '{"title": "Fix the sign-in loop", "priority": "high"}' "${base}/api/tasks"`,
  ].join('\n');
}
