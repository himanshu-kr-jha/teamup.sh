import type { AxiosError } from 'axios';

/**
 * A file shown in place (a picture, a video, a recording, a PDF) has to really
 * be what its name says: a `.png` that is a page or a program is refused. The
 * server is the real check (internal/files/content.go), reading the first bytes
 * of every upload once it lands; this one reads the same bytes before anything
 * is sent, so an obvious fake is refused at once, in the same words.
 *
 * It is deliberately no stricter than the server: a family's formats overlap
 * (an iPhone .mov holds an MP4, an .ogg holds Opus), so within one family any
 * member passes.
 */

/** How much of a file's start is read, as on the server. */
export const SNIFF_BYTES = 3072;

type Rule = (b: Uint8Array) => boolean;

const ascii = (b: Uint8Array, at: number, text: string) => {
  if (b.length < at + text.length) return false;
  for (let i = 0; i < text.length; i++) if (b[at + i] !== text.charCodeAt(i)) return false;
  return true;
};
const bytesAt = (b: Uint8Array, at: number, want: number[]) =>
  b.length >= at + want.length && want.every((v, i) => b[at + i] === v);

const png: Rule = (b) => bytesAt(b, 0, [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const jpeg: Rule = (b) => bytesAt(b, 0, [0xff, 0xd8, 0xff]);
const gif: Rule = (b) => ascii(b, 0, 'GIF87a') || ascii(b, 0, 'GIF89a');
const riff = (form: string): Rule => (b) => b.length > 12 && ascii(b, 0, 'RIFF') && ascii(b, 8, form);
const bmp: Rule = (b) => b.length >= 18 && ascii(b, 0, 'BM');
/** An ISO base media file (MP4, QuickTime, M4A, AVIF): a first box, or an old QuickTime atom. */
const isoMedia: Rule = (b) =>
  b.length >= 12 && b[0] === 0 && ['ftyp', 'moov', 'mdat', 'free', 'skip', 'wide', 'pnot'].some((box) => ascii(b, 4, box));
const ftyp: Rule = (b) => b.length >= 12 && b[0] === 0 && ascii(b, 4, 'ftyp');
const matroska: Rule = (b) => bytesAt(b, 0, [0x1a, 0x45, 0xdf, 0xa3]);
const ogg: Rule = (b) => ascii(b, 0, 'OggS') && b.length > 4 && b[4] === 0;
const id3: Rule = (b) => ascii(b, 0, 'ID3');
const mpegFrame: Rule = (b) => b.length > 1 && b[0] === 0xff && (b[1] & 0xe0) === 0xe0;
const adts: Rule = (b) => b.length > 1 && b[0] === 0xff && (b[1] === 0xf1 || b[1] === 0xf9);
const flac: Rule = (b) => ascii(b, 0, 'fLaC');
const pdf: Rule = (b) => {
  const head = b.subarray(0, 1024);
  for (let i = 0; i + 5 <= head.length; i++) if (ascii(head, i, '%PDF-')) return true;
  return false;
};
const any = (...rules: Rule[]): Rule => (b) => rules.some((r) => r(b));

/** What each extension shown in place has to be: the words for it, and the test of its first bytes. */
const KINDS: Record<string, { label: string; test: Rule }> = {
  png: { label: 'a PNG image', test: png },
  jpg: { label: 'a JPEG image', test: jpeg },
  jpeg: { label: 'a JPEG image', test: jpeg },
  gif: { label: 'a GIF image', test: gif },
  webp: { label: 'a WebP image', test: riff('WEBP') },
  avif: { label: 'an AVIF image', test: ftyp },
  bmp: { label: 'a BMP image', test: bmp },
  mp4: { label: 'an MP4 video', test: isoMedia },
  m4v: { label: 'an M4V video', test: isoMedia },
  mov: { label: 'a QuickTime video', test: isoMedia },
  webm: { label: 'a WebM video', test: matroska },
  ogv: { label: 'an Ogg video', test: ogg },
  mp3: { label: 'an MP3 audio file', test: any(id3, mpegFrame) },
  m4a: { label: 'an M4A audio file', test: isoMedia },
  ogg: { label: 'an Ogg audio file', test: ogg },
  oga: { label: 'an Ogg audio file', test: ogg },
  opus: { label: 'an Opus audio file', test: ogg },
  wav: { label: 'a WAV audio file', test: riff('WAVE') },
  aac: { label: 'an AAC audio file', test: any(adts, id3, isoMedia) },
  flac: { label: 'a FLAC audio file', test: flac },
  pdf: { label: 'a PDF document', test: pdf },
};

const extensionOf = (name: string) => {
  const dot = name.lastIndexOf('.');
  return dot > 0 || (dot === 0 && name.length > 1) ? name.slice(dot + 1).toLowerCase() : '';
};

/** What a file named `name` has to really be, in words ("a PNG image"), or null if it is not checked. */
export function contentKind(name: string): string | null {
  return KINDS[extensionOf(name)]?.label ?? null;
}

/** Whether `head`, a file's first bytes, is what a file named `name` has to be. Unchecked kinds always are. */
export function contentMatches(name: string, head: Uint8Array): boolean {
  const kind = KINDS[extensionOf(name)];
  if (!kind) return true;
  if (head.length === 0) return false;
  return kind.test(head);
}

/** The words for a file that is not what its name says, as the server puts them. */
export function mismatchMessage(name: string, outcome: 'sent' | 'added', empty = false): string {
  if (empty) return `${name} is empty, so it was not ${outcome}.`;
  return `${name} is not really ${contentKind(name) ?? 'what its name says'}, so it was not ${outcome}.`;
}

/** A file refused before upload because it is not what its name says. */
export class ContentMismatchError extends Error {
  readonly filename: string;
  constructor(filename: string, message: string) {
    super(message);
    this.name = 'ContentMismatchError';
    this.filename = filename;
  }
}

async function headOf(file: Blob): Promise<Uint8Array> {
  const slice = file.slice(0, SNIFF_BYTES);
  // Blob.arrayBuffer is everywhere this app runs; FileReader is the fallback for old engines.
  if (typeof slice.arrayBuffer === 'function') return new Uint8Array(await slice.arrayBuffer());
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.onerror = () => reject(reader.error);
    reader.readAsArrayBuffer(slice);
  });
}

/**
 * Throws a ContentMismatchError, with the words to show, when `file` is
 * obviously not what its name says. A file that cannot be read here is let
 * through: the server checks it anyway.
 */
export async function assertContentMatches(file: File, outcome: 'sent' | 'added'): Promise<void> {
  if (!contentKind(file.name)) return;
  if (file.size === 0) throw new ContentMismatchError(file.name, mismatchMessage(file.name, outcome, true));
  let head: Uint8Array;
  try {
    head = await headOf(file);
  } catch {
    return;
  }
  if (!contentMatches(file.name, head)) throw new ContentMismatchError(file.name, mismatchMessage(file.name, outcome));
}

/**
 * The words for a file refused for what it is, by this browser or by the
 * server, and thrown away: not what its name says (code FILE_MISMATCH, kind
 * mismatch), or carrying a virus (code INFECTED, kind virus). Null for any
 * other failure, a virus scanner that does not answer among them: that file
 * is kept for another try.
 */
export function contentRefusal(err: unknown): { filename: string; message: string; kind: 'mismatch' | 'virus' } | null {
  if (err instanceof ContentMismatchError) return { filename: err.filename, message: err.message, kind: 'mismatch' };
  const e = err as AxiosError<{ code?: string; error?: string; filename?: string }>;
  const data = e?.response?.data;
  if (data?.code === 'FILE_MISMATCH' && data.error) return { filename: data.filename ?? '', message: data.error, kind: 'mismatch' };
  if (data?.code === 'INFECTED' && data.error) return { filename: data.filename ?? '', message: data.error, kind: 'virus' };
  return null;
}
