import type { FeedFilters } from './types';

export const emptyFilters: FeedFilters = { failuresOnly: false, environments: [], branches: [], projects: [] };

/** True when the filters pass everything. */
export function isFiltered(f: FeedFilters): boolean {
  return f.failuresOnly || f.environments.length > 0 || f.branches.length > 0 || f.projects.length > 0;
}

/** "production, staging" or one per line, to a trimmed list without empties or repeats. */
export function parseList(text: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of text.split(/[,\n]/)) {
    const entry = part.trim();
    const key = entry.toLowerCase();
    if (entry && !seen.has(key)) {
      seen.add(key);
      out.push(entry);
    }
  }
  return out;
}

export const listText = (list: string[]) => list.join(', ');

const joined = (list: string[]) =>
  list.length <= 2 ? list.join(' and ') : `${list.slice(0, -1).join(', ')} and ${list[list.length - 1]}`;

/**
 * The filters in plain words: "Only failures, only production, branches main
 * and release/*". Empty when nothing is filtered.
 */
export function filterSummary(f: FeedFilters): string {
  const parts: string[] = [];
  if (f.failuresOnly) parts.push('only failures');
  if (f.environments.length > 0) parts.push(`only ${joined(f.environments)}`);
  if (f.projects.length > 0) parts.push(`projects ${joined(f.projects)}`);
  if (f.branches.length > 0) parts.push(`branches ${joined(f.branches)}`);
  if (parts.length === 0) return '';
  const text = parts.join(', ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** Whether two filter sets are the same, ignoring order of entries. */
export function sameFilters(a: FeedFilters, b: FeedFilters): boolean {
  const norm = (l: string[]) => [...l].sort().join('\n');
  return (
    a.failuresOnly === b.failuresOnly &&
    norm(a.environments) === norm(b.environments) &&
    norm(a.branches) === norm(b.branches) &&
    norm(a.projects) === norm(b.projects)
  );
}
