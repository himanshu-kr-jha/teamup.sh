/**
 * The pictures of one place (a conversation, a task's comments, a meeting's
 * chat, a Drive folder) as the image viewer steps through them.
 *
 * Kept free of React so the order and the stepping can be tested on their own.
 */

import type { ScanMark } from './risky';

/** One picture the viewer can show. */
export interface GalleryImage {
  /** Unique among the place's pictures: the same file sent twice is two pictures. */
  id: string;
  /** What the file is asked for by, through the place's file links. */
  objectKey: string;
  filename: string;
  /** A viewing address already at hand, such as the thumbnail's, saving a fetch. */
  url?: string;
  /** Who sent it, when the place knows. */
  sender?: string;
  /** When it was sent, as an ISO time, when the place knows. */
  sentAt?: string;
  /**
   * Who to name in the warning before a risky file downloads: the sender or
   * owner, `false` for the viewer's own file, or unset to name the sender.
   */
  downloadFrom?: string | false;
  /** What the virus scanner said of it, when the place knows. */
  scan?: ScanMark;
}

/** Where a picture sits among its place's pictures, and the ones either side. */
export interface GalleryPosition {
  /** From 0; -1 when the picture is not among them. */
  index: number;
  total: number;
  previous: string | null;
  next: string | null;
}

/**
 * Where `id` sits in `ids`. Nothing either side of the ends: stepping does not
 * wrap round, so the last picture is plainly the last.
 */
export function galleryPosition(ids: readonly string[], id: string): GalleryPosition {
  const index = ids.indexOf(id);
  if (index < 0) return { index: -1, total: ids.length, previous: null, next: null };
  return {
    index,
    total: ids.length,
    previous: index > 0 ? ids[index - 1] : null,
    next: index < ids.length - 1 ? ids[index + 1] : null,
  };
}

/** "3 of 12": the position as it is read, counted from one. */
export function positionLabel(position: Pick<GalleryPosition, 'index' | 'total'>): string {
  return position.index < 0 ? '' : `${position.index + 1} of ${position.total}`;
}

/**
 * Pictures in the order they are on the screen, top to bottom: a chat's oldest
 * first, so the next one is the newer one below. Each knows its element; one
 * whose element is gone (or never came) goes last, keeping its order among the
 * others like it.
 */
export function inScreenOrder<T extends { element: Element | null }>(entries: readonly T[]): T[] {
  return entries
    .map((entry, at) => ({ entry, at }))
    .sort((a, b) => {
      const x = a.entry.element;
      const y = b.entry.element;
      if (x && y && x !== y && x.isConnected && y.isConnected) {
        const where = x.compareDocumentPosition(y);
        if (where & Node.DOCUMENT_POSITION_FOLLOWING) return -1;
        if (where & Node.DOCUMENT_POSITION_PRECEDING) return 1;
      }
      const placedX = !!x?.isConnected;
      const placedY = !!y?.isConnected;
      if (placedX !== placedY) return placedX ? -1 : 1;
      return a.at - b.at;
    })
    .map(({ entry }) => entry);
}

/** How far a finger has to travel sideways before it counts as a swipe, in CSS pixels. */
export const SWIPE_DISTANCE = 50;

/**
 * Which way a finger's travel steps, if it steps at all. A swipe to the left
 * brings in the picture on the right, the next one, as on any phone; a drag
 * that is more up and down than across is not a swipe.
 */
export function swipeStep(dx: number, dy: number): 'previous' | 'next' | null {
  if (Math.abs(dx) < SWIPE_DISTANCE || Math.abs(dx) <= Math.abs(dy)) return null;
  return dx < 0 ? 'next' : 'previous';
}

/**
 * The pictures to fetch an address for: the one shown first, then the ones
 * either side, so stepping is instant without asking for every picture in a
 * long chat at once.
 */
export function toFetch(ids: readonly string[], id: string): string[] {
  const { index, previous, next } = galleryPosition(ids, id);
  if (index < 0) return [id];
  return [id, ...(next ? [next] : []), ...(previous ? [previous] : [])];
}
