// TeamUp Drive, stage 3: finding and sorting, as pure rules. No React, no
// requests: the search page, the sort menu and the folder list share them.

export type DriveSort = 'name-asc' | 'name-desc' | 'modified-desc' | 'modified-asc' | 'size-desc' | 'size-asc';

/** The ways a folder can be sorted, in the order the menu offers them. */
export const SORTS: { value: DriveSort; label: string }[] = [
  { value: 'name-asc', label: 'Name (A to Z)' },
  { value: 'name-desc', label: 'Name (Z to A)' },
  { value: 'modified-desc', label: 'Modified (newest first)' },
  { value: 'modified-asc', label: 'Modified (oldest first)' },
  { value: 'size-desc', label: 'Size (largest first)' },
  { value: 'size-asc', label: 'Size (smallest first)' },
];

/** The sort in a few words above a phone's list, as the PhoneDrive board writes it: "Name ↑" for A to Z. */
export function sortShort(sort: DriveSort): string {
  const [column, way] = sort.split('-') as [string, 'asc' | 'desc'];
  return `${column[0].toUpperCase()}${column.slice(1)} ${way === 'asc' ? '\u2191' : '\u2193'}`;
}

export const DEFAULT_SORT: DriveSort = 'name-asc';

/** Where this browser remembers the sort, for every folder. */
export const SORT_STORAGE_KEY = 'teamup.drive.sort';

export interface SortableItem {
  kind: 'file' | 'folder';
  name: string;
  sizeBytes: number;
  updatedAt: string;
}

const isDigit = (ch: string) => ch >= '0' && ch <= '9';

/**
 * Names in the order a person expects: ignoring case, with the digits in a
 * name read as a number, so "2" comes before "10", and numbers before
 * letters. 0 for names that are the same ignoring case.
 */
export function naturalCompare(a: string, b: string): number {
  const x = a.toLowerCase();
  const y = b.toLowerCase();
  let i = 0;
  let j = 0;
  while (i < x.length && j < y.length) {
    const cx = x[i];
    const cy = y[j];
    const dx = isDigit(cx);
    const dy = isDigit(cy);
    if (dx && dy) {
      let ei = i;
      while (ei < x.length && isDigit(x[ei])) ei++;
      let ej = j;
      while (ej < y.length && isDigit(y[ej])) ej++;
      // Compared as numbers of any length: without leading zeros, the longer is larger.
      const nx = x.slice(i, ei).replace(/^0+(?=\d)/, '');
      const ny = y.slice(j, ej).replace(/^0+(?=\d)/, '');
      if (nx.length !== ny.length) return nx.length - ny.length;
      if (nx !== ny) return nx < ny ? -1 : 1;
      i = ei;
      j = ej;
      continue;
    }
    if (dx !== dy) return dx ? -1 : 1;
    if (cx !== cy) {
      // Letters with accents sit beside the ones without.
      const c = cx.localeCompare(cy, 'en', { sensitivity: 'base' });
      if (c !== 0) return c;
    }
    i++;
    j++;
  }
  return x.length - i - (y.length - j);
}

const time = (iso: string) => {
  const t = Date.parse(iso);
  return Number.isNaN(t) ? 0 : t;
};

/**
 * A new list in the chosen order, folders always first. Under the name and
 * modified sorts folders follow the same order as files; folders have no size,
 * so under either size sort they stay A to Z. Equal sizes or times go by name,
 * A to Z.
 */
export function sortItems<T extends SortableItem>(items: T[], sort: DriveSort): T[] {
  const byName = (a: T, b: T) => naturalCompare(a.name, b.name);
  const within = (a: T, b: T): number => {
    switch (sort) {
      case 'name-asc':
        return byName(a, b);
      case 'name-desc':
        return byName(b, a);
      case 'modified-desc':
        return time(b.updatedAt) - time(a.updatedAt) || byName(a, b);
      case 'modified-asc':
        return time(a.updatedAt) - time(b.updatedAt) || byName(a, b);
      case 'size-desc':
        return a.kind === 'folder' ? byName(a, b) : b.sizeBytes - a.sizeBytes || byName(a, b);
      case 'size-asc':
        return a.kind === 'folder' ? byName(a, b) : a.sizeBytes - b.sizeBytes || byName(a, b);
    }
  };
  return [...items].sort((a, b) => {
    if (a.kind !== b.kind) return a.kind === 'folder' ? -1 : 1;
    return within(a, b);
  });
}

const isSort = (value: unknown): value is DriveSort => SORTS.some((s) => s.value === value);

/** The sort this browser remembers, or Name A to Z. Never throws. */
export function loadSort(storage: Pick<Storage, 'getItem'> | null | undefined): DriveSort {
  try {
    const saved = storage?.getItem(SORT_STORAGE_KEY);
    return isSort(saved) ? saved : DEFAULT_SORT;
  } catch {
    return DEFAULT_SORT;
  }
}

/** Remembers the sort in this browser, when it lets us. Never throws. */
export function saveSort(storage: Pick<Storage, 'setItem'> | null | undefined, sort: DriveSort): void {
  try {
    storage?.setItem(SORT_STORAGE_KEY, sort);
  } catch {
    // Private windows and blocked storage: the sort lasts this visit only.
  }
}

/** What a search with no match says. */
export function noMatchText(q: string): string {
  return `No files or folders called "${q.trim()}".`;
}

/** A result's folders as one line, from its space down. */
export function pathLabel(path: { name: string }[]): string {
  return path.map((p) => p.name).join(' / ');
}

/** The address of a search's results. */
export function searchHref(q: string): string {
  return `/drive/search?q=${encodeURIComponent(q)}`;
}

/** The table, or tiles in a grid (the board's two buttons beside Share). */
export type DriveLayout = 'list' | 'grid';
const LAYOUT_STORAGE_KEY = 'drive.layout';

export function loadLayout(storage: Pick<Storage, 'getItem'> | null | undefined): DriveLayout {
  try {
    return storage?.getItem(LAYOUT_STORAGE_KEY) === 'grid' ? 'grid' : 'list';
  } catch {
    return 'list';
  }
}

export function saveLayout(storage: Pick<Storage, 'setItem'> | null | undefined, layout: DriveLayout): void {
  try {
    storage?.setItem(LAYOUT_STORAGE_KEY, layout);
  } catch {
    // Private windows and blocked storage: the choice lasts this visit only.
  }
}
