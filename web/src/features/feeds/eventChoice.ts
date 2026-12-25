import type { CatalogueGroup, FeedSource } from './types';

export type EventMode = 'all' | 'choose';

/** The groups a source sends: a GitHub feed has no deploys to choose. */
export function groupsFor(groups: CatalogueGroup[], source: FeedSource): CatalogueGroup[] {
  return groups.filter((g) => !g.sources || g.sources.includes(source));
}

const allNames = (groups: CatalogueGroup[]) => groups.flatMap((g) => g.events.map((e) => e.name));

/** The names a new feed chooses when none are given. */
export function defaultEvents(groups: CatalogueGroup[]): string[] {
  return groups.flatMap((g) => g.events.filter((e) => e.default).map((e) => e.name));
}

/** A feed's `events` as the form shows it: Everything, or Choose with some checked. */
export function choiceOf(events: string[], groups: CatalogueGroup[]): { mode: EventMode; selected: Set<string> } {
  const known = allNames(groups);
  if (events.includes('*')) return { mode: 'all', selected: new Set(known) };
  return { mode: 'choose', selected: new Set(events.filter((n) => known.includes(n))) };
}

/**
 * What to send: ["*"] for Everything, else the checked events in the
 * catalogue's order. Null when nothing is checked: the server refuses an
 * empty list, so the form says so instead.
 */
export function toEvents(mode: EventMode, selected: Set<string>, groups: CatalogueGroup[]): string[] | null {
  if (mode === 'all') return ['*'];
  const chosen = allNames(groups).filter((n) => selected.has(n));
  return chosen.length > 0 ? chosen : null;
}

export function toggleEvent(selected: Set<string>, name: string): Set<string> {
  const next = new Set(selected);
  if (next.has(name)) next.delete(name);
  else next.add(name);
  return next;
}

/** Checks a whole group, or clears it when every event of it is already checked. */
export function selectGroup(selected: Set<string>, group: CatalogueGroup): Set<string> {
  const next = new Set(selected);
  const all = group.events.every((e) => next.has(e.name));
  for (const e of group.events) {
    if (all) next.delete(e.name);
    else next.add(e.name);
  }
  return next;
}

/** "Everything" or "9 events". */
export function eventCountLabel(events: string[]): string {
  if (events.includes('*')) return 'Everything';
  return `${events.length} ${events.length === 1 ? 'event' : 'events'}`;
}
