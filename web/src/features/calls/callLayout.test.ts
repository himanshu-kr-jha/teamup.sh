import { describe, expect, it } from 'vitest';
import { DEFAULT_LAYOUT, LAYOUTS, clampTiles, layoutSummary, stageChoice, tilePeople } from './callLayout';

// The Change layout dialog (CallGrid board): Auto, Tiled, Spotlight and Sidebar,
// the most tiles on screen from 6 to 49, hiding tiles without video and your own
// tile. Only you see the change, and whoever speaks stays in view.

describe('the layouts', () => {
  it('are the four the board offers, in its words', () => {
    expect(LAYOUTS.map((l) => l.name)).toEqual(['Auto', 'Tiled', 'Spotlight', 'Sidebar']);
    expect(LAYOUTS[0].description).toBe('TeamUp picks: tiles, or the screen share when there is one');
    expect(DEFAULT_LAYOUT).toEqual({ mode: 'auto', maxTiles: 16, hideNoVideo: false, showSelf: true });
  });

  it('keeps the number of tiles between 6 and 49', () => {
    expect(clampTiles(2)).toBe(6);
    expect(clampTiles(80)).toBe(49);
    expect(clampTiles(16.4)).toBe(16);
  });

  it('says the layout in a few words', () => {
    expect(layoutSummary({ ...DEFAULT_LAYOUT, mode: 'tiled' })).toBe('Tiled, 16 tiles');
    expect(layoutSummary(DEFAULT_LAYOUT)).toBe('Auto');
    expect(layoutSummary({ ...DEFAULT_LAYOUT, mode: 'spotlight' })).toBe('Spotlight');
  });
});

describe('who gets a tile', () => {
  const people = [
    { id: 'me', self: true, hasVideo: true, speaking: false },
    { id: 'a', self: false, hasVideo: false, speaking: false },
    { id: 'b', self: false, hasVideo: true, speaking: false },
    { id: 'c', self: false, hasVideo: false, speaking: true },
  ];
  it('is everyone by default', () => {
    expect(tilePeople(people, DEFAULT_LAYOUT).map((p) => p.id)).toEqual(['me', 'a', 'b', 'c']);
  });
  it('leaves out tiles without video, but never whoever is speaking', () => {
    expect(tilePeople(people, { ...DEFAULT_LAYOUT, hideNoVideo: true }).map((p) => p.id)).toEqual(['me', 'b', 'c']);
  });
  it('leaves out your own tile when you ask', () => {
    expect(tilePeople(people, { ...DEFAULT_LAYOUT, showSelf: false }).map((p) => p.id)).toEqual(['a', 'b', 'c']);
  });
  it('never leaves the grid empty', () => {
    const alone = [{ id: 'me', self: true, hasVideo: false, speaking: false }];
    expect(tilePeople(alone, { ...DEFAULT_LAYOUT, showSelf: false, hideNoVideo: true }).map((p) => p.id)).toEqual(['me']);
  });
});

describe('what takes the stage', () => {
  const at = { share: 's', pinned: 'p', speaker: 'k', first: 'f' };
  it('Auto: a share, else a pin, else tiles', () => {
    expect(stageChoice('auto', at)).toBe('s');
    expect(stageChoice('auto', { ...at, share: null })).toBe('p');
    expect(stageChoice('auto', { ...at, share: null, pinned: null })).toBeNull();
  });
  it('Tiled: only a pin; a share is a tile like the rest', () => {
    expect(stageChoice('tiled', at)).toBe('p');
    expect(stageChoice('tiled', { ...at, pinned: null })).toBeNull();
  });
  it('Spotlight and Sidebar: the share or the speaker, always somebody', () => {
    expect(stageChoice('spotlight', { ...at, share: null, pinned: null })).toBe('k');
    expect(stageChoice('sidebar', { share: null, pinned: null, speaker: null, first: 'f' })).toBe('f');
    expect(stageChoice('sidebar', at)).toBe('s');
  });
});
