// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { readDroppedTree, treeFromInput, type DroppedTree } from './folderDrop';

// Drive stage 3: a dropped folder read as a tree through webkitGetAsEntry, and
// a folder chosen with <input webkitdirectory> read from webkitRelativePath.
// Written before the build, from .scratch/drive/spec.md section 3 ("Folder
// upload") and criterion FS-13; the module's shape is in
// .scratch/drive/stage-3-test-contract.md.

/** A folder or a file, as the system's drag would carry it. */
type Node = { name: string; children?: Node[]; body?: string };

/**
 * A FileSystemEntry for a node. A folder's reader hands its entries out two at
 * a time and then an empty batch, as browsers hand them out in batches (Chrome
 * gives at most 100 at once), so a reader that asks only once misses some.
 */
function entryOf(node: Node, parentPath = ''): unknown {
  const fullPath = `${parentPath}/${node.name}`;
  if (node.children) {
    const children = node.children;
    return {
      isFile: false,
      isDirectory: true,
      name: node.name,
      fullPath,
      createReader() {
        let next = 0;
        return {
          readEntries(ok: (entries: unknown[]) => void) {
            setTimeout(() => {
              const batch = children.slice(next, next + 2).map((c) => entryOf(c, fullPath));
              next += 2;
              ok(batch);
            }, 0);
          },
        };
      },
    };
  }
  return {
    isFile: true,
    isDirectory: false,
    name: node.name,
    fullPath,
    file(ok: (f: File) => void) {
      setTimeout(() => ok(new File([node.body ?? ''], node.name, { type: 'text/plain' })), 0);
    },
  };
}

/**
 * A drop's DataTransfer. Like a real one, its items stop answering once the
 * drop event is over (here: after the first await), so a reader must take
 * every entry before it waits on anything.
 */
function dropOf(nodes: Node[], extra: unknown[] = []): DataTransfer {
  let live = true;
  queueMicrotask(() => (live = false));
  const items = [
    ...nodes.map((n) => ({
      kind: 'file',
      type: n.children ? '' : 'text/plain',
      webkitGetAsEntry: () => (live ? entryOf(n) : null),
      getAsFile: () => (live && !n.children ? new File([n.body ?? ''], n.name, { type: 'text/plain' }) : null),
    })),
    ...extra,
  ];
  return { items, files: [], types: ['Files'] } as unknown as DataTransfer;
}

async function contents(tree: DroppedTree): Promise<Record<string, string>> {
  const out: Record<string, string> = {};
  for (const f of tree.files) out[f.path] = await f.file.text();
  return out;
}

const trip: Node = {
  name: 'Trip',
  children: [
    { name: 'notes.txt', body: 'notes' },
    {
      name: 'day1',
      children: [
        { name: 'a.txt', body: 'aaa' },
        { name: 'b.txt', body: 'bbb' },
        { name: 'c.txt', body: 'ccc' },
      ],
    },
    { name: 'day2', children: [{ name: 'sub', children: [{ name: 'deep.txt', body: 'deep' }] }] },
    { name: 'empty', children: [] },
    { name: 'x1.txt', body: '1' },
  ],
};

describe('readDroppedTree', () => {
  it('FS-13: reads a dropped folder with sub-folders as every folder and every file at its path', async () => {
    const tree = await readDroppedTree(dropOf([trip]));
    expect([...tree.folders].sort()).toEqual(['Trip', 'Trip/day1', 'Trip/day2', 'Trip/day2/sub', 'Trip/empty']);
    expect(await contents(tree)).toEqual({
      'Trip/notes.txt': 'notes',
      'Trip/day1/a.txt': 'aaa',
      'Trip/day1/b.txt': 'bbb',
      'Trip/day1/c.txt': 'ccc',
      'Trip/day2/sub/deep.txt': 'deep',
      'Trip/x1.txt': '1',
    });
  });

  it('lists each folder once, after the folder it is in', async () => {
    const tree = await readDroppedTree(dropOf([trip]));
    expect(new Set(tree.folders).size).toBe(tree.folders.length);
    tree.folders.forEach((path, i) => {
      const parent = path.split('/').slice(0, -1).join('/');
      if (parent) expect(tree.folders.indexOf(parent), `${parent} comes before ${path}`).toBeLessThan(i);
    });
  });

  it('takes loose files dropped beside a folder at the top, and leaves out what is not a file', async () => {
    const link = { kind: 'string', type: 'text/uri-list', webkitGetAsEntry: () => null, getAsFile: () => null };
    const tree = await readDroppedTree(dropOf([{ name: 'loose.txt', body: 'L' }, { name: 'Box', children: [{ name: 'in.txt', body: 'I' }] }], [link]));
    expect(tree.folders).toEqual(['Box']);
    expect(await contents(tree)).toEqual({ 'loose.txt': 'L', 'Box/in.txt': 'I' });
  });

  it('reads plain files where the browser gives no entries', async () => {
    const plain = [
      { kind: 'file', type: 'text/plain', getAsFile: () => new File(['p'], 'plain.txt') },
      { kind: 'file', type: 'text/plain', webkitGetAsEntry: () => null, getAsFile: () => new File(['q'], 'other.txt') },
    ];
    const tree = await readDroppedTree({ items: plain, files: [], types: ['Files'] } as unknown as DataTransfer);
    expect(tree.folders).toEqual([]);
    expect(await contents(tree)).toEqual({ 'plain.txt': 'p', 'other.txt': 'q' });
  });

  it('reads a folder of more entries than one batch holds', async () => {
    const many: Node = { name: 'Many', children: Array.from({ length: 7 }, (_, i) => ({ name: `f${i}.txt`, body: String(i) })) };
    const tree = await readDroppedTree(dropOf([many]));
    expect(tree.files.map((f) => f.path).sort()).toEqual(Array.from({ length: 7 }, (_, i) => `Many/f${i}.txt`));
  });
});

describe('treeFromInput', () => {
  const chosen = (relative: string, body: string) => {
    const f = new File([body], relative.split('/').pop()!, { type: 'text/plain' });
    Object.defineProperty(f, 'webkitRelativePath', { value: relative });
    return f;
  };

  it('reads a folder chosen with Upload folder from each file’s webkitRelativePath', async () => {
    const tree = treeFromInput([chosen('Trip/day1/a.txt', 'aaa'), chosen('Trip/notes.txt', 'notes'), chosen('Trip/day2/sub/deep.txt', 'deep')]);
    expect([...tree.folders].sort()).toEqual(['Trip', 'Trip/day1', 'Trip/day2', 'Trip/day2/sub']);
    expect(await contents(tree)).toEqual({ 'Trip/day1/a.txt': 'aaa', 'Trip/notes.txt': 'notes', 'Trip/day2/sub/deep.txt': 'deep' });
    tree.folders.forEach((path, i) => {
      const parent = path.split('/').slice(0, -1).join('/');
      if (parent) expect(tree.folders.indexOf(parent)).toBeLessThan(i);
    });
  });

  it('takes a file with no relative path at its name', () => {
    const tree = treeFromInput([new File(['x'], 'single.txt')]);
    expect(tree.folders).toEqual([]);
    expect(tree.files.map((f) => f.path)).toEqual(['single.txt']);
  });
});
