// The round-one look of Drive (ticket 11): the rules behind the table, its
// sortable columns, the phone cards and the details panel. Pure: no React, no
// requests.

import { format, parseISO } from 'date-fns';
import { formatBytes } from '@/features/storage/storage';
import type { Crumb, DriveEvent, DriveItem, DriveSharing } from './api';
import { viewerFor } from './drive';
import type { DriveSort } from './find';

/** What a row is drawn as: its icon and its colour. */
export type FileKind = 'folder' | 'pdf' | 'image' | 'video' | 'audio' | 'sheet' | 'doc' | 'archive' | 'other';

const BY_EXTENSION: Record<string, FileKind> = {
  xls: 'sheet',
  xlsx: 'sheet',
  xlsm: 'sheet',
  ods: 'sheet',
  csv: 'sheet',
  tsv: 'sheet',
  doc: 'doc',
  docx: 'doc',
  docm: 'doc',
  odt: 'doc',
  rtf: 'doc',
  txt: 'doc',
  md: 'doc',
  ppt: 'doc',
  pptx: 'doc',
  odp: 'doc',
  zip: 'archive',
  rar: 'archive',
  '7z': 'archive',
  tar: 'archive',
  gz: 'archive',
  tgz: 'archive',
};

/** The kind a file or folder is drawn as, by what it is and its name's extension. */
export function fileKind(item: Pick<DriveItem, 'kind' | 'name'>): FileKind {
  if (item.kind === 'folder') return 'folder';
  const viewer = viewerFor(item.name);
  if (viewer !== 'panel') return viewer;
  const dot = item.name.lastIndexOf('.');
  if (dot <= 0) return 'other';
  return BY_EXTENSION[item.name.slice(dot + 1).toLowerCase()] ?? 'other';
}

/** Each kind's tile: a tint with its icon in the matching strong colour, from the tokens only. */
export const KIND_TONE: Record<FileKind, string> = {
  folder: 'bg-primary-subtle text-primary-subtle-foreground',
  pdf: 'bg-destructive-subtle text-destructive-subtle-foreground',
  image: 'bg-info-subtle text-info-subtle-foreground',
  video: 'bg-warning-subtle text-warning-subtle-foreground',
  audio: 'bg-success-subtle text-success-subtle-foreground',
  sheet: 'bg-success-subtle text-success-subtle-foreground',
  doc: 'bg-info-subtle text-info-subtle-foreground',
  archive: 'bg-muted text-muted-foreground',
  other: 'bg-muted text-muted-foreground',
};

/** A column of the table the list can be sorted by. */
export type SortColumn = 'name' | 'modified' | 'size';

/** How the list stands by one column, in the words aria-sort takes. */
export function columnSort(sort: DriveSort, column: SortColumn): 'ascending' | 'descending' | 'none' {
  const [col, dir] = sort.split('-') as [SortColumn, 'asc' | 'desc'];
  if (col !== column) return 'none';
  return dir === 'asc' ? 'ascending' : 'descending';
}

/** Pressing a column: the sorted one turns round; another starts A to Z, newest or largest first. */
export function nextSort(sort: DriveSort, column: SortColumn): DriveSort {
  const now = columnSort(sort, column);
  if (now === 'ascending') return `${column}-desc` as DriveSort;
  if (now === 'descending') return `${column}-asc` as DriveSort;
  return column === 'name' ? 'name-asc' : (`${column}-desc` as DriveSort);
}

/** "1 item", "12 items". */
export function countLabel(n: number): string {
  if (n === 0) return 'No items';
  return n === 1 ? '1 item' : `${n.toLocaleString('en')} items`;
}

/** When something changed, in full: "Today, 09:12", "2 Dec, 08:00", "2 Dec 2025, 08:00". */
export function whenLong(iso: string, now: Date = new Date()): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  const time = format(d, 'HH:mm');
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (d.toDateString() === now.toDateString()) return `Today, ${time}`;
  if (d.toDateString() === yesterday.toDateString()) return `Yesterday, ${time}`;
  return `${format(d, d.getFullYear() === now.getFullYear() ? 'd MMM' : 'd MMM yyyy')}, ${time}`;
}

/** One line of the details panel. */
export interface Fact {
  label: string;
  value: string;
}

/**
 * What the details panel says of an item, from what the app already has:
 * its owner, when it changed and by whom, its size, and the folders it is in.
 */
export function detailFacts(item: DriveItem, path: Crumb[], now: Date = new Date()): Fact[] {
  // A team's or the organization's folder has no owner: no line, rather than a blank one.
  const facts: Fact[] = item.ownerName ? [{ label: 'Owner', value: item.ownerName }] : [];
  const when = whenLong(item.updatedAt, now);
  if (when) {
    const by = item.updatedByName && item.updatedByName !== item.ownerName ? ` by ${item.updatedByName}` : '';
    facts.push({ label: 'Modified', value: `${when}${by}` });
  }
  if (item.kind === 'file') facts.push({ label: 'Size', value: formatBytes(item.sizeBytes) });
  if (path.length > 0) facts.push({ label: 'Location', value: path.map((c) => c.name).join(' / ') });
  return facts;
}

/** "A", "A and B", "A, B and C". */
function listed(names: string[]): string {
  if (names.length <= 1) return names.join('');
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/**
 * Who has access to an item, for the details panel: the names, and a line
 * saying it. `everyone` is said first when the item is in a team's or the
 * organization's folder, whose members all have it; an owner with no name, as
 * such a folder's top has, is left out.
 */
export function accessSummary(sharing: DriveSharing, everyone?: string): { names: string[]; line: string } {
  const names: string[] = [];
  const seen = new Set<string>();
  if (sharing.owner.name) {
    names.push(sharing.owner.name);
    seen.add(`user:${sharing.owner.id}`);
  }
  for (const g of sharing.grants) {
    const who = g.user ?? g.team;
    if (!who) continue;
    const key = `${g.user ? 'user' : 'team'}:${who.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    names.push(who.name);
  }
  const link = sharing.linkAccess === 'viewer';
  if (!everyone && names.length === 1 && !link) return { names, line: `Only ${names[0]}` };
  const line = [everyone ?? '', listed(names), link ? 'Anyone with the link can view' : ''].filter(Boolean).join(' · ');
  return { names, line };
}

/**
 * What an empty place says, as its heading and the rest: split after the
 * first sentence, never inside quotes.
 */
export function firstSentence(words: string): [string, string] {
  let quoted = false;
  for (let i = 0; i < words.length - 1; i++) {
    const ch = words[i];
    if (ch === '"' || ch === '“' || ch === '”') quoted = !quoted;
    if (!quoted && ch === '.' && words[i + 1] === ' ') return [words.slice(0, i + 1), words.slice(i + 2).trim()];
  }
  return [words, ''];
}

/** A folder's file count as the table shows it: "14 files". */
export function fileCountLabel(n: number): string {
  if (n === 0) return 'No files';
  return n === 1 ? '1 file' : `${n} files`;
}

/**
 * One line of a file's activity, by the person's first name as the board
 * writes it: "Mia sent it to # release", "Alice opened it". The caller's own
 * lines say You.
 */
export function activityWords(e: DriveEvent, myName?: string): string {
  const who = !e.actorName ? 'Somebody' : myName && e.actorName === myName ? 'You' : e.actorName.trim().split(/\s+/)[0];
  switch (e.action) {
    case 'sent':
      return `${who} sent it to ${e.detail || 'a conversation'}`;
    case 'renamed':
      return e.detail ? `${who} renamed it from ${e.detail}` : `${who} renamed it`;
    case 'moved':
      return e.detail ? `${who} moved it to ${e.detail}` : `${who} moved it`;
    case 'created':
      return `${who} made it`;
    case 'trashed':
      return `${who} moved it to the trash`;
    case 'restored':
      return `${who} took it out of the trash`;
    default:
      return `${who} ${e.action} it`;
  }
}
