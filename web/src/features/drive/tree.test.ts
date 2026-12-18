import { describe, expect, it } from 'vitest';
import { MAX_TREE_FILES, MAX_TREE_FOLDERS, treeBytes, treeProblem } from './tree';

// Drive stage 3: the limits of a folder upload, said before anything is sent.
// The server (POST /api/drive/folders/tree) refuses the same, in the same
// words. Written before the build, from .scratch/drive/spec.md section 3
// ("Folder upload") and criteria FS-4 and FS-5; the module's shape is in
// .scratch/drive/stage-3-test-contract.md.

const file = (path: string, size = 1) => ({ path, file: { size } as File });

describe('folder upload limits', () => {
  it('are 1,000 folders and 5,000 files', () => {
    expect(MAX_TREE_FOLDERS).toBe(1000);
    expect(MAX_TREE_FILES).toBe(5000);
  });

  it('let a tree within them through', () => {
    const folders = ['Photos', 'Photos/2024', 'Photos/2024/May'];
    expect(treeProblem({ folders, files: [file('Photos/2024/May/a.png')] }, 0)).toBeNull();
  });

  it('FS-4: refuse 1,001 folders, and allow exactly 1,000', () => {
    const folders = ['Big', ...Array.from({ length: 999 }, (_, i) => `Big/${i + 1}`)];
    expect(treeProblem({ folders, files: [] }, 0)).toBeNull();
    expect(treeProblem({ folders: [...folders, 'Big/1000'], files: [] }, 0)).toBe('A folder upload can have at most 1,000 folders.');
  });

  it('refuse 5,001 files, and allow exactly 5,000', () => {
    const files = Array.from({ length: 5000 }, (_, i) => file(`Scans/${i}.pdf`));
    expect(treeProblem({ folders: ['Scans'], files }, 0)).toBeNull();
    expect(treeProblem({ folders: ['Scans'], files: [...files, file('Scans/one-more.pdf')] }, 0)).toBe(
      'A folder upload can have at most 5,000 files.'
    );
  });

  it('FS-4: refuse a tree that would pass 20 deep, counting from the space, where the drop lands', () => {
    const chain = (n: number) => Array.from({ length: n }, (_, i) => Array.from({ length: i + 1 }, (_, j) => `L${j + 1}`).join('/'));
    expect(treeProblem({ folders: chain(20), files: [] }, 0)).toBeNull();
    expect(treeProblem({ folders: chain(21), files: [] }, 0)).toBe('Folders can be at most 20 deep.');
    // Dropped into a folder five deep, 15 more is the most.
    expect(treeProblem({ folders: chain(15), files: [] }, 5)).toBeNull();
    expect(treeProblem({ folders: chain(16), files: [] }, 5)).toBe('Folders can be at most 20 deep.');
  });
});

describe('treeBytes', () => {
  it('FS-5: adds up every file, for the quota check before anything is made', () => {
    expect(treeBytes({ folders: ['A'], files: [file('A/x', 600), file('A/y', 1)] })).toBe(601);
    expect(treeBytes({ folders: ['Empty'], files: [] })).toBe(0);
  });
});
