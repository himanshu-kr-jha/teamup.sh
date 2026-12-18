// TeamUp Drive, stage 3: the limits of a folder upload, said before anything
// is sent. The server (POST /api/drive/folders/tree) refuses the same, in the
// same words. Pure: no React, no requests.

/** The most folders one folder upload makes. */
export const MAX_TREE_FOLDERS = 1000;
/** The most files one folder upload carries. */
export const MAX_TREE_FILES = 5000;
/** How deep folders nest below a space's root (level 0). */
const MAX_DEPTH = 20;

/**
 * What stops a folder upload, in the server's words, or null when it fits.
 * parentDepth is the level of the folder it goes into: My files' root is 0.
 */
export function treeProblem(tree: { folders: string[]; files: { path: string }[] }, parentDepth: number): string | null {
  if (tree.folders.length > MAX_TREE_FOLDERS) return 'A folder upload can have at most 1,000 folders.';
  if (tree.files.length > MAX_TREE_FILES) return 'A folder upload can have at most 5,000 files.';
  const deepest = tree.folders.reduce((most, path) => Math.max(most, path.split('/').length), 0);
  if (deepest + parentDepth > MAX_DEPTH) return `Folders can be at most ${MAX_DEPTH} deep.`;
  return null;
}

/** How many bytes a folder upload carries in all. */
export function treeBytes(tree: { folders?: string[]; files: { file: { size: number } }[] }): number {
  return tree.files.reduce((sum, f) => sum + f.file.size, 0);
}

/** The folder a file of a tree goes into: its path without its own name, or "" at the top. */
export function folderOf(path: string): string {
  const at = path.lastIndexOf('/');
  return at < 0 ? '' : path.slice(0, at);
}
