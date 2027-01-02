import { create } from 'zustand';
import { persist } from 'zustand/middleware';

/**
 * How you see a call (the Change layout dialog, CallGrid board). Only you see
 * it, it is kept in this browser, and whoever speaks stays in view whatever it is.
 */
export type LayoutMode = 'auto' | 'tiled' | 'spotlight' | 'sidebar';

export interface CallLayout {
  mode: LayoutMode;
  /** The most tiles on screen at once, 6 to 49. */
  maxTiles: number;
  /** Leave out the tiles of people without a camera on, unless they speak. */
  hideNoVideo: boolean;
  /** Your own tile among the others. */
  showSelf: boolean;
}

export const MIN_TILES = 6;
export const MAX_TILES = 49;

export const DEFAULT_LAYOUT: CallLayout = { mode: 'auto', maxTiles: 16, hideNoVideo: false, showSelf: true };

export const LAYOUTS: ReadonlyArray<{ mode: LayoutMode; name: string; description: string }> = [
  { mode: 'auto', name: 'Auto', description: 'TeamUp picks: tiles, or the screen share when there is one' },
  { mode: 'tiled', name: 'Tiled', description: 'Everyone in equal tiles, up to the number below' },
  { mode: 'spotlight', name: 'Spotlight', description: 'Only the speaker or the screen share, full size' },
  { mode: 'sidebar', name: 'Sidebar', description: 'Speaker or share big, everyone else in a strip' },
];

export function clampTiles(n: number): number {
  return Math.min(MAX_TILES, Math.max(MIN_TILES, Math.round(n)));
}

/** "Tiled, 16 tiles", or the layout's name alone when the number does not apply. */
export function layoutSummary(layout: CallLayout): string {
  const name = LAYOUTS.find((l) => l.mode === layout.mode)?.name ?? 'Auto';
  return layout.mode === 'tiled' ? `${name}, ${layout.maxTiles} tiles` : name;
}

/**
 * Who gets a tile: everybody, less your own tile and the ones without video when
 * you ask for that. Somebody speaking always keeps theirs, and the grid is never
 * left empty.
 */
export function tilePeople<T extends { self: boolean; hasVideo: boolean; speaking: boolean }>(people: T[], layout: CallLayout): T[] {
  const shown = people.filter((p) => (layout.showSelf || !p.self) && (!layout.hideNoVideo || p.hasVideo || p.speaking));
  return shown.length > 0 ? shown : people;
}

/**
 * What is drawn big. Auto: a shared screen, else somebody you pinned, else equal
 * tiles. Tiled: only a pin; a share is one of the tiles. Spotlight and Sidebar:
 * always somebody, the share or the last to speak.
 */
export function stageChoice<K>(
  mode: LayoutMode,
  at: { share: K | null; pinned: K | null; speaker: K | null; first: K | null }
): K | null {
  switch (mode) {
    case 'tiled':
      return at.pinned;
    case 'spotlight':
    case 'sidebar':
      return at.share ?? at.pinned ?? at.speaker ?? at.first;
    default:
      return at.share ?? at.pinned;
  }
}

interface LayoutStore extends CallLayout {
  set: (change: Partial<CallLayout>) => void;
  /** The Change layout dialog, open or not; not kept. */
  dialogOpen: boolean;
  setDialogOpen: (open: boolean) => void;
}

export const useCallLayout = create<LayoutStore>()(
  persist(
    (set) => ({
      ...DEFAULT_LAYOUT,
      dialogOpen: false,
      setDialogOpen: (dialogOpen) => set({ dialogOpen }),
      set: (change) => set((s) => ({ ...s, ...change, maxTiles: clampTiles(change.maxTiles ?? s.maxTiles) })),
    }),
    { name: 'teamup-call-layout', partialize: ({ mode, maxTiles, hideNoVideo, showSelf }) => ({ mode, maxTiles, hideNoVideo, showSelf }) }
  )
);
