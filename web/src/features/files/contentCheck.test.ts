import { apiErrorMessage } from '@/shared/api/errors';
import { describe, expect, it } from 'vitest';
import { AxiosError, AxiosHeaders } from 'axios';
import {
  ContentMismatchError,
  assertContentMatches,
  contentKind,
  contentMatches,
  contentRefusal,
  mismatchMessage,
} from './contentCheck';

const bytes = (...parts: Array<string | number[]>) => {
  const out: number[] = [];
  for (const p of parts) {
    if (typeof p === 'string') for (const c of p) out.push(c.charCodeAt(0));
    else out.push(...p);
  }
  return new Uint8Array(out);
};
const u32be = (n: number) => [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255];
const ftyp = (brand: string) => bytes(u32be(20), 'ftyp', brand, [0, 0, 2, 0], brand);

/** The first bytes of a real file of each kind shown in place. */
const REAL: Record<string, Uint8Array> = {
  png: bytes([0x89], 'PNG', [0x0d, 0x0a, 0x1a, 0x0a], [0, 0, 0, 13], 'IHDR'),
  jpg: bytes([0xff, 0xd8, 0xff, 0xe0, 0, 16], 'JFIF'),
  jpeg: bytes([0xff, 0xd8, 0xff, 0xdb]),
  gif: bytes('GIF89a', [1, 0, 1, 0]),
  webp: bytes('RIFF', [26, 0, 0, 0], 'WEBPVP8L'),
  avif: ftyp('avif'),
  bmp: bytes('BM', [58, 0, 0, 0, 0, 0, 0, 0, 54, 0, 0, 0, 40, 0, 0, 0, 1, 0]),
  mp4: ftyp('isom'),
  m4v: ftyp('M4V '),
  mov: ftyp('qt  '),
  webm: bytes([0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x82, 0x84], 'webm'),
  ogv: bytes('OggS', [0, 2], new Array(22).fill(0), '\x80theora'),
  mp3: bytes('ID3', [4, 0, 0, 0, 0, 0, 10]),
  m4a: ftyp('M4A '),
  ogg: bytes('OggS', [0, 2], new Array(22).fill(0), 'OpusHead'),
  oga: bytes('OggS', [0, 2]),
  opus: bytes('OggS', [0, 2]),
  wav: bytes('RIFF', [36, 0, 0, 0], 'WAVEfmt '),
  aac: bytes([0xff, 0xf1, 0x50, 0x80]),
  flac: bytes('fLaC', [0, 0, 0, 0x22]),
  pdf: bytes('%PDF-1.7\n'),
};

describe('contentMatches', () => {
  it('passes a real file of every kind shown in place', () => {
    for (const [ext, head] of Object.entries(REAL)) {
      expect(contentMatches(`real.${ext}`, head), ext).toBe(true);
      expect(contentMatches(`REAL.${ext.toUpperCase()}`, head), ext).toBe(true);
    }
  });

  it('is lenient inside a family, where formats overlap', () => {
    expect(contentMatches('clip.mov', REAL.mp4)).toBe(true);
    expect(contentMatches('clip.mp4', REAL.mov)).toBe(true);
    expect(contentMatches('song.m4a', REAL.mp4)).toBe(true);
    expect(contentMatches('song.ogg', REAL.opus)).toBe(true);
    expect(contentMatches('song.aac', REAL.m4a)).toBe(true);
    expect(contentMatches('song.mp3', bytes([0xff, 0xfb, 0x90, 0x64]))).toBe(true);
    // A PDF may have a few bytes before its header.
    expect(contentMatches('scan.pdf', bytes('\n\n%PDF-1.4'))).toBe(true);
  });

  it('refuses a fake across families', () => {
    expect(contentMatches('holiday.png', bytes('<!doctype html><script>alert(1)</script>'))).toBe(false);
    expect(contentMatches('invoice.pdf', bytes('#!/bin/sh\nrm -rf ~\n'))).toBe(false);
    expect(contentMatches('photo.jpg', bytes('MZ', [0x90, 0, 3, 0, 0, 0]))).toBe(false);
    expect(contentMatches('holiday.png', REAL.jpg)).toBe(false);
    expect(contentMatches('clip.mp4', bytes('just some words, not a video'))).toBe(false);
    expect(contentMatches('song.wav', REAL.webp)).toBe(false);
  });

  it('refuses an empty file of a kind shown in place', () => {
    for (const ext of Object.keys(REAL)) expect(contentMatches(`empty.${ext}`, new Uint8Array()), ext).toBe(false);
  });

  it('does not look at kinds that are not shown in place', () => {
    for (const name of ['setup.exe', 'notes.txt', 'page.html', 'README', 'drawing.svg']) {
      expect(contentKind(name), name).toBeNull();
      expect(contentMatches(name, new Uint8Array()), name).toBe(true);
    }
  });
});

describe('the words', () => {
  it('say what the file is not, as the server does', () => {
    expect(mismatchMessage('holiday.png', 'sent')).toBe('holiday.png is not really a PNG image, so it was not sent.');
    expect(mismatchMessage('plan.pdf', 'added')).toBe('plan.pdf is not really a PDF document, so it was not added.');
    expect(mismatchMessage('blank.png', 'sent', true)).toBe('blank.png is empty, so it was not sent.');
  });
});

describe('assertContentMatches', () => {
  it('reads only the start of the file and refuses a fake in words', async () => {
    const fake = new File(['<html><script>alert(1)</script></html>', 'x'.repeat(10_000)], 'holiday.png', { type: 'image/png' });
    await expect(assertContentMatches(fake, 'sent')).rejects.toThrow('holiday.png is not really a PNG image, so it was not sent.');
    await expect(assertContentMatches(fake, 'sent')).rejects.toBeInstanceOf(ContentMismatchError);
  });

  it('refuses an empty file of a kind shown in place', async () => {
    await expect(assertContentMatches(new File([], 'blank.pdf'), 'added')).rejects.toThrow('blank.pdf is empty, so it was not added.');
  });

  it('lets a real file and an unchecked kind through', async () => {
    await expect(assertContentMatches(new File([REAL.png as BlobPart], 'photo.png'), 'sent')).resolves.toBeUndefined();
    await expect(assertContentMatches(new File(['MZ'], 'setup.exe'), 'sent')).resolves.toBeUndefined();
  });
});

describe('contentRefusal', () => {
  it('reads the browser refusal and the server one, and nothing else', () => {
    expect(contentRefusal(new ContentMismatchError('a.png', 'a.png is not really a PNG image, so it was not sent.'))).toEqual({
      filename: 'a.png',
      message: 'a.png is not really a PNG image, so it was not sent.',
      kind: 'mismatch',
    });
    const server = new AxiosError('422', 'ERR_BAD_REQUEST', undefined, undefined, {
      status: 422,
      statusText: 'Unprocessable Entity',
      headers: {},
      config: { headers: new AxiosHeaders() },
      data: { code: 'FILE_MISMATCH', error: 'b.pdf is not really a PDF document, so it was not added.', filename: 'b.pdf' },
    });
    expect(contentRefusal(server)).toEqual({ filename: 'b.pdf', message: 'b.pdf is not really a PDF document, so it was not added.', kind: 'mismatch' });
    expect(contentRefusal(new Error('network'))).toBeNull();
    expect(contentRefusal(null)).toBeNull();
  });

  // Stage 11: a file carrying a virus is refused and thrown away like a fake;
  // one the scanner could not look at is kept for another try, so it is not.
  const answer = (status: number, data: object) =>
    new AxiosError(String(status), 'ERR_BAD_REQUEST', undefined, undefined, {
      status,
      statusText: '',
      headers: {},
      config: { headers: new AxiosHeaders() },
      data,
    });
  it('reads a virus refusal as its own kind', () => {
    const words = 'eicar.png carries a virus (TeamUp.Test.EICAR.UNOFFICIAL) and was not added.';
    expect(contentRefusal(answer(422, { code: 'INFECTED', error: words, filename: 'eicar.png' }))).toEqual({
      filename: 'eicar.png',
      message: words,
      kind: 'virus',
    });
  });
  it('leaves a scanner that does not answer to the ordinary error, in its own words', () => {
    const words = 'TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes.';
    const down = answer(503, { code: 'SCANNER_UNAVAILABLE', error: words, filename: 'a.png' });
    expect(contentRefusal(down)).toBeNull();
    expect(apiErrorMessage(down, 'fallback')).toBe(words);
    expect(apiErrorMessage(answer(503, { error: 'internal detail' }), 'fallback')).toBe('fallback');
  });
});
