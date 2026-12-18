// TeamUp Drive, stage 2: the rules behind My files, the upload panel, the
// trash and the viewers. Pure: no React, no requests. The server
// (internal/drive) has the same rules; these say them before anything is sent.

/** Files going up at once from the upload panel. */
export const UPLOAD_CONCURRENCY = 3;
/** How long the upload panel stays after the last upload finished, none failing. */
export const PANEL_CLOSE_MS = 5000;
/** How long "Moved to trash." offers Undo. */
export const UNDO_MS = 10_000;
/** Days an item stays in the trash before it is deleted forever. */
export const TRASH_DAYS = 30;

export type Viewer = 'image' | 'pdf' | 'video' | 'audio' | 'panel';

// The kinds internal/files shows in place (inlineTypes); none of them can run script.
const VIEWERS: Record<string, Viewer> = {
  png: 'image',
  jpg: 'image',
  jpeg: 'image',
  gif: 'image',
  webp: 'image',
  avif: 'image',
  bmp: 'image',
  pdf: 'pdf',
  mp4: 'video',
  m4v: 'video',
  webm: 'video',
  mov: 'video',
  ogv: 'video',
  mp3: 'audio',
  m4a: 'audio',
  ogg: 'audio',
  oga: 'audio',
  wav: 'audio',
  opus: 'audio',
  aac: 'audio',
  flac: 'audio',
};

/** How a file opens, by its name's extension. */
export function viewerFor(name: string): Viewer {
  const dot = name.lastIndexOf('.');
  // No extension, or a name that is all extension (".env"), opens in the panel.
  if (dot <= 0) return 'panel';
  return VIEWERS[name.slice(dot + 1).toLowerCase()] ?? 'panel';
}

/** Whether a name holds a control character (below U+0020, or U+007F). */
function hasControl(name: string): boolean {
  for (const ch of name) {
    const code = ch.codePointAt(0) ?? 0;
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/** What is wrong with a name, in the server's words, or null when it may be used. */
export function nameProblem(name: string): string | null {
  const trimmed = name.trim();
  if (trimmed === '') return 'Enter a name.';
  if (trimmed.includes('/')) return 'A name cannot contain /.';
  if (hasControl(trimmed)) return 'A name cannot contain control characters.';
  if (trimmed === '.' || trimmed === '..') return '"." and ".." cannot be used as names.';
  // Counted in characters, as the server does, not in UTF-16 units.
  if ([...trimmed].length > 255) return 'A name can be at most 255 characters.';
  return null;
}

/** What the drop zone says while files are dragged over it. */
export function dropLabel(folderName: string): string {
  return `Drop to upload to ${folderName}`;
}

/** Where an empty place is: the top of a space, a folder in one, or the trash. */
export type EmptyPlace = 'myFiles' | 'team' | 'organization' | 'folder' | 'trash';

/** The words for an empty place; a team folder's top names its team. */
export function emptyText(where: EmptyPlace, canEdit: boolean, teamName = ''): string {
  if (where === 'myFiles') return 'Nothing here yet. Upload files or drop them here.';
  if (where === 'team') return `Nothing in ${teamName}'s folder yet. Everybody on the team can add files here.`;
  if (where === 'organization') {
    return canEdit
      ? 'Nothing here yet. Everybody in your organization can open what you put here.'
      : 'Nothing here yet. Files your organization shares with everybody appear here.';
  }
  if (where === 'trash') return `The trash is empty. Things in the trash are deleted forever after ${TRASH_DAYS} days.`;
  return canEdit ? 'This folder is empty. Drop files here or press Upload.' : 'This folder is empty.';
}

/** Where a handed-over folder came from, shown on its page. */
export function originText(teamName: string): string {
  return `From the ${teamName} team folder`;
}

/** Where a folder handed over from somebody who left came from. */
export function leaverOriginText(name: string): string {
  return `From ${name}`;
}

/** Where a handed-over folder came from, a team's folder or a person who left, or null. */
export function originOf(item: { handedOverFromTeam: { name: string } | null; handedOverFrom: { name: string } | null }): string | null {
  if (item.handedOverFromTeam) return originText(item.handedOverFromTeam.name);
  if (item.handedOverFrom) return leaverOriginText(item.handedOverFrom.name);
  return null;
}

/** "Deleted forever on 16 January 2027", in this browser's time. */
export function deletesOnLabel(deletesOn: string): string {
  const day = new Date(deletesOn).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' });
  return `Deleted forever on ${day}`;
}

export type UploadStatus = 'waiting' | 'uploading' | 'done' | 'failed' | 'cancelled';

/** Which waiting uploads to start now, in order, so that at most max are going. */
export function toStart(statuses: UploadStatus[], max = UPLOAD_CONCURRENCY): number[] {
  let room = max - statuses.filter((s) => s === 'uploading').length;
  const out: number[] = [];
  statuses.forEach((s, i) => {
    if (s === 'waiting' && room > 0) {
      out.push(i);
      room--;
    }
  });
  return out;
}

/** The panel closes by itself once everything finished, something went up, and nothing failed. */
export function closesBySelf(statuses: UploadStatus[]): boolean {
  if (!statuses.includes('done')) return false;
  return statuses.every((s) => s === 'done' || s === 'cancelled');
}

/** Shift-click: the ids from the anchor to the target, in list order. */
export function rangeSelect(order: string[], anchor: string | null, target: string): string[] {
  const from = anchor === null ? -1 : order.indexOf(anchor);
  const to = order.indexOf(target);
  if (from < 0 || to < 0) return [target];
  const [a, b] = from <= to ? [from, to] : [to, from];
  return order.slice(a, b + 1);
}

/** The pictures before and after id in the folder, for the lightbox's arrows. No wrapping. */
export function pictureNeighbours(
  items: { id: string; name: string; kind: 'file' | 'folder' }[],
  id: string
): { previous: string | null; next: string | null } {
  const pictures = items.filter((i) => i.kind === 'file' && viewerFor(i.name) === 'image');
  const at = pictures.findIndex((p) => p.id === id);
  if (at < 0) return { previous: null, next: null };
  return {
    previous: at > 0 ? pictures[at - 1].id : null,
    next: at < pictures.length - 1 ? pictures[at + 1].id : null,
  };
}
