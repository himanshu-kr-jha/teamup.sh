import { describe, expect, it } from 'vitest';
import {
  sortShort,
  DEFAULT_SORT,
  SORTS,
  SORT_STORAGE_KEY,
  loadSort,
  naturalCompare,
  noMatchText,
  pathLabel,
  saveSort,
  searchHref,
  sortItems,
  type DriveSort,
  type SortableItem, loadLayout, saveLayout } from './find';

// Drive stage 3: finding and sorting, as pure rules. Written before the build,
// from .scratch/drive/spec.md section 3 ("Search", "Sort") and criteria FS-10
// to FS-12; the module's shape is in .scratch/drive/stage-3-test-contract.md.

const names = (items: SortableItem[]) => items.map((i) => i.name);

const item = (name: string, kind: 'file' | 'folder', sizeBytes = 0, updatedAt = '2026-12-01T10:00:00Z'): SortableItem => ({
  name,
  kind,
  sizeBytes,
  updatedAt,
});

describe('naturalCompare', () => {
  it('FS-12: puts "2" before "10", and numbers before letters', () => {
    expect(['10.pdf', 'a.pdf', '2.pdf'].sort(naturalCompare)).toEqual(['2.pdf', '10.pdf', 'a.pdf']);
  });

  it('reads numbers inside names in order', () => {
    expect(['file10.txt', 'file2.txt', 'file1.txt'].sort(naturalCompare)).toEqual(['file1.txt', 'file2.txt', 'file10.txt']);
    expect(['Week 12', 'Week 3', 'Week 1'].sort(naturalCompare)).toEqual(['Week 1', 'Week 3', 'Week 12']);
  });

  it('ignores case', () => {
    expect(['banana', 'Apple', 'cherry', 'apricot'].sort(naturalCompare)).toEqual(['Apple', 'apricot', 'banana', 'cherry']);
    expect(naturalCompare('Plans', 'plans')).toBe(0);
  });
});

describe('sortItems', () => {
  const list: SortableItem[] = [
    item('small.txt', 'file', 10, '2026-12-03T10:00:00Z'),
    item('Zeta', 'folder', 0, '2026-12-01T10:00:00Z'),
    item('10.pdf', 'file', 5000, '2026-12-02T10:00:00Z'),
    item('alpha', 'folder', 0, '2026-12-04T10:00:00Z'),
    item('2.pdf', 'file', 500, '2026-12-05T10:00:00Z'),
    item('a.pdf', 'file', 500, '2026-12-01T09:00:00Z'),
  ];

  it('by Name, A to Z: folders first, then files, numbers in order', () => {
    expect(names(sortItems(list, 'name-asc'))).toEqual(['alpha', 'Zeta', '2.pdf', '10.pdf', 'a.pdf', 'small.txt']);
  });

  it('by Name, Z to A: folders still first', () => {
    expect(names(sortItems(list, 'name-desc'))).toEqual(['Zeta', 'alpha', 'small.txt', 'a.pdf', '10.pdf', '2.pdf']);
  });

  it('FS-11: by Size, largest first: folders still on top, in name order, and equal sizes by name', () => {
    expect(names(sortItems(list, 'size-desc'))).toEqual(['alpha', 'Zeta', '10.pdf', '2.pdf', 'a.pdf', 'small.txt']);
  });

  it('by Size, smallest first', () => {
    expect(names(sortItems(list, 'size-asc'))).toEqual(['alpha', 'Zeta', 'small.txt', '2.pdf', 'a.pdf', '10.pdf']);
  });

  it('by Modified, newest first, folders first and also newest first', () => {
    expect(names(sortItems(list, 'modified-desc'))).toEqual(['alpha', 'Zeta', '2.pdf', 'small.txt', '10.pdf', 'a.pdf']);
  });

  it('by Modified, oldest first', () => {
    expect(names(sortItems(list, 'modified-asc'))).toEqual(['Zeta', 'alpha', 'a.pdf', '10.pdf', 'small.txt', '2.pdf']);
  });

  it('leaves the list it was given as it was', () => {
    const copy = [...list];
    sortItems(list, 'size-desc');
    expect(list).toEqual(copy);
  });
});

describe('the sort choices', () => {
  it('offers Name, Modified and Size, either way, starting at Name A to Z', () => {
    expect(SORTS).toEqual([
      { value: 'name-asc', label: 'Name (A to Z)' },
      { value: 'name-desc', label: 'Name (Z to A)' },
      { value: 'modified-desc', label: 'Modified (newest first)' },
      { value: 'modified-asc', label: 'Modified (oldest first)' },
      { value: 'size-desc', label: 'Size (largest first)' },
      { value: 'size-asc', label: 'Size (smallest first)' },
    ]);
    expect(DEFAULT_SORT).toBe('name-asc');
  });
});

describe('remembering the sort in this browser', () => {
  const memory = () => {
    const store = new Map<string, string>();
    return {
      store,
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
    };
  };

  it('saves the choice under its key and reads it back', () => {
    const m = memory();
    saveSort(m, 'size-desc');
    expect(m.store.get(SORT_STORAGE_KEY)).toBe('size-desc');
    expect(loadSort(m)).toBe('size-desc');
    expect(SORT_STORAGE_KEY).toBe('teamup.drive.sort');
  });

  it('falls back to Name A to Z for nothing saved, a value it does not know, or storage that fails', () => {
    const m = memory();
    expect(loadSort(m)).toBe(DEFAULT_SORT);
    m.store.set(SORT_STORAGE_KEY, 'colour-asc');
    expect(loadSort(m)).toBe(DEFAULT_SORT);
    expect(loadSort(null)).toBe(DEFAULT_SORT);
    const broken = {
      getItem: () => {
        throw new Error('blocked');
      },
      setItem: () => {
        throw new Error('blocked');
      },
    };
    expect(loadSort(broken)).toBe(DEFAULT_SORT);
    expect(() => saveSort(broken, 'name-desc' as DriveSort)).not.toThrow();
  });
});

describe('search words', () => {
  it('FS-10: says there is no match in the spec’s words, with the search as typed', () => {
    expect(noMatchText('budget')).toBe('No files or folders called "budget".');
    expect(noMatchText('  budget  ')).toBe('No files or folders called "budget".');
  });

  it('shows a result’s folders as one line, from the space down', () => {
    expect(pathLabel([{ name: 'My files' }, { name: 'Plans' }, { name: 'Finance' }])).toBe('My files / Plans / Finance');
    expect(pathLabel([{ name: 'My files' }])).toBe('My files');
  });

  it('opens the results at /drive/search?q=', () => {
    expect(searchHref('budget')).toBe('/drive/search?q=budget');
    expect(searchHref('budget 2026 & more')).toBe('/drive/search?q=budget%202026%20%26%20more');
  });
});

describe('the list or grid view (Drive board)', () => {
  it('is the list until the grid is chosen, and keeps the choice', () => {
    const kept = new Map<string, string>();
    const storage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
    expect(loadLayout(storage)).toBe('list');
    saveLayout(storage, 'grid');
    expect(loadLayout(storage)).toBe('grid');
    expect(loadLayout({ getItem: () => 'nonsense' })).toBe('list');
  });
});

describe('the short sort words on a phone (PhoneDrive board)', () => {
  it('says the column and an arrow, as the board does: Name ↑ for A to Z', () => {
    expect(sortShort('name-asc')).toBe('Name ↑');
    expect(sortShort('name-desc')).toBe('Name ↓');
    expect(sortShort('modified-desc')).toBe('Modified ↓');
    expect(sortShort('modified-asc')).toBe('Modified ↑');
    expect(sortShort('size-desc')).toBe('Size ↓');
    expect(sortShort('size-asc')).toBe('Size ↑');
  });
});
