// Folders dragged in from the computer, or chosen with a folder picker, read
// as a tree: every folder, empty ones included, and every file at its path.
// Next to fileDrop.ts, which has the rules for loose files.

/** A file of a dropped or chosen folder, at its path from where it was dropped: "Trip/day1/a.txt", or "a.txt". */
export interface DroppedFile {
  path: string;
  file: File;
}

/** What a drop or a folder picker carries: each folder once, after the folder it is in, and every file. */
export interface DroppedTree {
  folders: string[];
  files: DroppedFile[];
}

// The parts of the File and Directory Entries API a drop hands out.
interface Entry {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
}
interface FileEntry extends Entry {
  file: (ok: (file: File) => void, fail?: (err: unknown) => void) => void;
}
interface DirectoryEntry extends Entry {
  createReader: () => { readEntries: (ok: (entries: Entry[]) => void, fail?: (err: unknown) => void) => void };
}
type EntryItem = DataTransferItem & { webkitGetAsEntry?: () => Entry | null };

const fileOf = (entry: FileEntry) => new Promise<File>((ok, fail) => entry.file(ok, fail));

/** Everything in a folder: a browser hands entries out in batches, so it is asked until it gives none. */
async function entriesOf(dir: DirectoryEntry): Promise<Entry[]> {
  const reader = dir.createReader();
  const out: Entry[] = [];
  for (;;) {
    const batch = await new Promise<Entry[]>((ok, fail) => reader.readEntries(ok, fail));
    if (batch.length === 0) return out;
    out.push(...batch);
  }
}

async function walk(entry: Entry, path: string, tree: DroppedTree): Promise<void> {
  if (entry.isDirectory) {
    tree.folders.push(path);
    for (const child of await entriesOf(entry as DirectoryEntry)) {
      await walk(child, `${path}/${child.name}`, tree);
    }
  } else if (entry.isFile) {
    tree.files.push({ path, file: await fileOf(entry as FileEntry) });
  }
}

/**
 * Reads what a drop carries as a tree. Every item is asked for its entry, or
 * its file, before anything is waited on, because a drop's items stop
 * answering once its event is over. An item with no entry is a plain file at
 * its name; text and links are left out.
 */
export function readDroppedTree(data: DataTransfer): Promise<DroppedTree> {
  const taken: (Entry | File)[] = [];
  const items = Array.from((data.items ?? []) as ArrayLike<EntryItem>);
  for (const item of items) {
    if (item.kind !== 'file') continue;
    const entry = typeof item.webkitGetAsEntry === 'function' ? item.webkitGetAsEntry() : null;
    if (entry) {
      taken.push(entry);
      continue;
    }
    const file = item.getAsFile();
    if (file) taken.push(file);
  }
  if (taken.length === 0) taken.push(...Array.from(data.files ?? []));

  return (async () => {
    const tree: DroppedTree = { folders: [], files: [] };
    for (const t of taken) {
      if (t instanceof File) tree.files.push({ path: t.name, file: t });
      else await walk(t, t.name, tree);
    }
    return tree;
  })();
}

/**
 * Reads the files an <input webkitdirectory> chose as a tree, from each
 * file's webkitRelativePath. A file without one is at its name. Such an input
 * gives files only, so an empty folder in it is not seen.
 */
export function treeFromInput(files: ArrayLike<File>): DroppedTree {
  const tree: DroppedTree = { folders: [], files: [] };
  const seen = new Set<string>();
  for (const file of Array.from(files)) {
    const path = file.webkitRelativePath || file.name;
    const parts = path.split('/');
    for (let i = 1; i < parts.length; i++) {
      const folder = parts.slice(0, i).join('/');
      if (!seen.has(folder)) {
        seen.add(folder);
        tree.folders.push(folder);
      }
    }
    tree.files.push({ path, file });
  }
  return tree;
}
