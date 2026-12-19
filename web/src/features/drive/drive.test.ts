import { describe, expect, it } from 'vitest';
import {
  PANEL_CLOSE_MS,
  TRASH_DAYS,
  UNDO_MS,
  UPLOAD_CONCURRENCY,
  closesBySelf,
  deletesOnLabel,
  dropLabel,
  emptyText,
  nameProblem,
  picturesOf,
  rangeSelect,
  toStart,
  viewerFor,
  type UploadStatus,
} from './drive';
import { galleryPosition } from '@/features/files/gallery';

// Drive stage 2: the pure rules behind My files, the upload panel, the trash
// and the viewers. Written before the build, from .scratch/drive/spec.md
// section 2 (UI) and criteria MF-6, MF-7, MF-28 to MF-32; the module's shape is
// in .scratch/drive/stage-2-test-contract.md.

describe('the numbers the spec fixes', () => {
  it('uploads three at a time, closes the panel after 5 seconds, offers Undo for 10, keeps the trash 30 days', () => {
    expect(UPLOAD_CONCURRENCY).toBe(3);
    expect(PANEL_CLOSE_MS).toBe(5000);
    expect(UNDO_MS).toBe(10_000);
    expect(TRASH_DAYS).toBe(30);
  });
});

describe('nameProblem (MF-7)', () => {
  it('accepts a name of 1 to 255 characters after trimming', () => {
    for (const ok of ['Plans', '  Q4 plan.pdf ', 'a', '...', '.env', 'Résumé (final).docx', 'x'.repeat(255), 'é'.repeat(255)]) {
      expect(nameProblem(ok), ok).toBeNull();
    }
  });

  it('says what is wrong with a name, in the server’s words', () => {
    expect(nameProblem('')).toBe('Enter a name.');
    expect(nameProblem('   ')).toBe('Enter a name.');
    expect(nameProblem('a/b')).toBe('A name cannot contain /.');
    expect(nameProblem('tab\there')).toBe('A name cannot contain control characters.');
    expect(nameProblem('line\nbreak')).toBe('A name cannot contain control characters.');
    expect(nameProblem('.')).toBe('"." and ".." cannot be used as names.');
    expect(nameProblem(' .. ')).toBe('"." and ".." cannot be used as names.');
    expect(nameProblem('x'.repeat(256))).toBe('A name can be at most 255 characters.');
    // Counted in characters, not UTF-16 units: 255 emoji are 255 characters.
    expect(nameProblem('😀'.repeat(255))).toBeNull();
    expect(nameProblem('😀'.repeat(256))).toBe('A name can be at most 255 characters.');
  });
});

describe('viewerFor (MF-30)', () => {
  it('opens pictures in the lightbox, PDFs in the PDF viewer, audio and video in the players', () => {
    for (const name of ['a.png', 'b.JPG', 'c.jpeg', 'd.gif', 'e.webp', 'f.avif', 'g.bmp']) expect(viewerFor(name), name).toBe('image');
    expect(viewerFor('Q4 plan.pdf')).toBe('pdf');
    expect(viewerFor('PLAN.PDF')).toBe('pdf');
    for (const name of ['a.mp4', 'b.m4v', 'c.webm', 'd.mov', 'e.ogv']) expect(viewerFor(name), name).toBe('video');
    for (const name of ['a.mp3', 'b.m4a', 'c.ogg', 'd.oga', 'e.wav', 'f.opus', 'g.aac', 'h.flac']) expect(viewerFor(name), name).toBe('audio');
  });

  it('shows everything else, and anything that could run script, in the panel with Download', () => {
    for (const name of ['bundle.zip', 'drawing.svg', 'page.html', 'notes.txt', 'sheet.xlsx', 'no-extension', '.env', 'png']) {
      expect(viewerFor(name), name).toBe('panel');
    }
  });
});

describe('dropLabel (MF-29)', () => {
  it('names the folder the files are going to', () => {
    expect(dropLabel('Plans')).toBe('Drop to upload to Plans');
    expect(dropLabel('My files')).toBe('Drop to upload to My files');
  });
});

describe('emptyText (MF-27)', () => {
  it('has the spec’s words for each empty place', () => {
    expect(emptyText('myFiles', true)).toBe('Nothing here yet. Upload files or drop them here.');
    expect(emptyText('folder', true)).toBe('This folder is empty. Drop files here or press Upload.');
    expect(emptyText('folder', false)).toBe('This folder is empty.');
    expect(emptyText('trash', true)).toBe('The trash is empty. Things in the trash are deleted forever after 30 days.');
  });
});

describe('deletesOnLabel (MF-32)', () => {
  it('says the day the trash deletes an item, in words', () => {
    // Noon UTC is the same calendar day in every time zone the tests run in.
    expect(deletesOnLabel('2027-01-16T12:00:00Z')).toBe('Deleted forever on 16 January 2027');
    expect(deletesOnLabel('2026-12-05T12:00:00Z')).toBe('Deleted forever on 5 December 2026');
  });
});

describe('the upload panel (MF-28)', () => {
  const s = (...list: UploadStatus[]) => list;

  it('starts waiting files until three are going, in the order they were chosen', () => {
    expect(toStart(s('waiting', 'waiting', 'waiting', 'waiting', 'waiting'))).toEqual([0, 1, 2]);
    expect(toStart(s('uploading', 'waiting', 'waiting', 'waiting'))).toEqual([1, 2]);
    expect(toStart(s('done', 'uploading', 'failed', 'waiting', 'waiting', 'waiting'))).toEqual([3, 4]);
    expect(toStart(s('uploading', 'uploading', 'uploading', 'waiting'))).toEqual([]);
    expect(toStart(s('done', 'cancelled', 'waiting'))).toEqual([2]);
    expect(toStart(s('waiting', 'waiting'), 1)).toEqual([0]);
    expect(toStart([])).toEqual([]);
  });

  it('closes by itself only once every file is finished and none failed', () => {
    expect(closesBySelf(s('done', 'done', 'done'))).toBe(true);
    expect(closesBySelf(s('done', 'cancelled'))).toBe(true);
    expect(closesBySelf(s('done', 'uploading'))).toBe(false);
    expect(closesBySelf(s('done', 'waiting'))).toBe(false);
    // A refusal stays on screen until the person has read it.
    expect(closesBySelf(s('done', 'failed'))).toBe(false);
    expect(closesBySelf(s('cancelled'))).toBe(false);
    expect(closesBySelf([])).toBe(false);
  });
});

describe('rangeSelect: shift-click selects a range', () => {
  const order = ['a', 'b', 'c', 'd', 'e'];
  it('selects from the anchor to the clicked row, whichever way', () => {
    expect(rangeSelect(order, 'b', 'd')).toEqual(['b', 'c', 'd']);
    expect(rangeSelect(order, 'd', 'b')).toEqual(['b', 'c', 'd']);
    expect(rangeSelect(order, 'c', 'c')).toEqual(['c']);
  });
  it('selects just the clicked row with no anchor, or one no longer listed', () => {
    expect(rangeSelect(order, null, 'c')).toEqual(['c']);
    expect(rangeSelect(order, 'gone', 'c')).toEqual(['c']);
  });
});

describe('picturesOf: left and right go through the folder’s pictures', () => {
  const pictureNeighbours = (list: typeof items, id: string) => {
    const { previous, next } = galleryPosition(picturesOf(list).map((p) => p.id), id);
    return { previous, next };
  };
  const items = [
    { id: '1', name: 'Archive', kind: 'folder' as const },
    { id: '2', name: 'a.png', kind: 'file' as const },
    { id: '3', name: 'notes.txt', kind: 'file' as const },
    { id: '4', name: 'b.jpg', kind: 'file' as const },
    { id: '5', name: 'c.webp', kind: 'file' as const },
  ];
  it('skips folders and files that are not pictures, and does not wrap', () => {
    expect(pictureNeighbours(items, '2')).toEqual({ previous: null, next: '4' });
    expect(pictureNeighbours(items, '4')).toEqual({ previous: '2', next: '5' });
    expect(pictureNeighbours(items, '5')).toEqual({ previous: '4', next: null });
  });
  it('has no neighbours for something that is not a listed picture', () => {
    expect(pictureNeighbours(items, '3')).toEqual({ previous: null, next: null });
    expect(pictureNeighbours(items, 'missing')).toEqual({ previous: null, next: null });
  });
});
