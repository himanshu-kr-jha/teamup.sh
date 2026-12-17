// Files dragged in from a folder and let go over a place that takes them: the
// rules every such place shares, so each one says the same thing the same way.
//
// A place that takes files is a drop zone (useFileDrop); everywhere else a file
// let go is refused (guardFileDrops), rather than the browser leaving the app to
// open it.

import { humanSize } from './size';

/** What a place takes, as its file picker does. */
export interface DropRules {
  /** As an <input accept>: "image/*", ".csv,text/csv", "image/png,image/jpeg". Empty takes anything. */
  accept?: string;
  /** The largest file the place takes. */
  maxBytes?: number;
  /** Whether it takes several files at once; when not, the first one dropped is used. Several by default. */
  multiple?: boolean;
  /** What it takes, in words, for when something else is dropped: "a PNG, JPEG or WebP picture". */
  what?: string;
}

/** A line to show beside the place after a drop: why a file was left out, or what was used. */
export interface DropMessage {
  tone: 'error' | 'info';
  text: string;
}

/** Whether a drag carries files from outside the page, rather than text or a link. */
export function carriesFiles(data: DataTransfer | null | undefined): boolean {
  return Array.from(data?.types ?? []).includes('Files');
}

/** Whether a file is one an <input accept="..."> would offer. */
export function accepts(file: File, accept?: string): boolean {
  const tokens = (accept ?? '')
    .split(',')
    .map((t) => t.trim().toLowerCase())
    .filter(Boolean);
  if (tokens.length === 0) return true;
  const name = file.name.toLowerCase();
  const type = (file.type || '').toLowerCase();
  return tokens.some((token) => {
    if (token.startsWith('.')) return name.endsWith(token);
    if (token.endsWith('/*')) return type.startsWith(token.slice(0, -1));
    return type === token;
  });
}

const quoted = (file: File) => `"${file.name}"`;

/**
 * The files of a drop a place keeps, and what to say about the rest. A file of
 * the wrong kind or too large is never dropped silently: it is named.
 */
export function checkDropped(dropped: File[], rules: DropRules = {}): { files: File[]; message: DropMessage | null } {
  if (dropped.length === 0) return { files: [], message: null };
  const single = rules.multiple === false;
  const tried = single ? dropped.slice(0, 1) : dropped;
  const left = dropped.length - tried.length;

  const files: File[] = [];
  const problems: string[] = [];
  for (const file of tried) {
    if (!accepts(file, rules.accept)) {
      problems.push(`${quoted(file)} cannot be used here: drop ${rules.what ?? 'another kind of file'}.`);
    } else if (rules.maxBytes !== undefined && file.size > rules.maxBytes) {
      problems.push(`${quoted(file)} is ${humanSize(file.size)}, and the most this takes is ${humanSize(rules.maxBytes)}.`);
    } else {
      files.push(file);
    }
  }

  const onlyOne =
    left > 0 ? `Only one file goes here, so ${left === 1 ? 'the other one was' : `the other ${left} were`} left out.` : '';
  if (problems.length > 0) return { files, message: { tone: 'error', text: [...problems, onlyOne].filter(Boolean).join(' ') } };
  if (onlyOne) return { files, message: { tone: 'info', text: `${quoted(tried[0])} was used. ${onlyOne}` } };
  return { files, message: null };
}

/**
 * Keeps a file let go anywhere that is not a drop zone from taking the browser
 * away from the app to open it. A drop zone has already said it takes the drag
 * (its dragover was handled), and text or a link being dragged is left alone, so
 * dragging words into a box still works. Returns the undo.
 */
export function guardFileDrops(target: Window = window): () => void {
  // A file picker of the browser's own takes a drop by itself.
  const intoPicker = (e: DragEvent) => e.target instanceof HTMLInputElement && e.target.type === 'file';
  const over = (e: DragEvent) => {
    if (e.defaultPrevented || !carriesFiles(e.dataTransfer) || intoPicker(e)) return;
    e.preventDefault();
    // The pointer says nothing can be dropped here.
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
  };
  const drop = (e: DragEvent) => {
    if (!carriesFiles(e.dataTransfer) || intoPicker(e)) return;
    e.preventDefault();
  };
  target.addEventListener('dragover', over);
  target.addEventListener('drop', drop);
  return () => {
    target.removeEventListener('dragover', over);
    target.removeEventListener('drop', drop);
  };
}
