// Test files whose content is genuinely of the kind their name says.
//
// The server (and the browser, before an upload) refuses a file named .png,
// .pdf, .mp4 and so on whose first bytes are not that kind of file, and an
// empty one. Specs that only need "some file of this size" use these helpers
// so the byte length stays what the test says while the start is genuine.

const ascii = (s: string) => Array.from(Buffer.from(s, 'latin1'));
const zeros = (n: number) => new Array<number>(n).fill(0);

// A 1x1 24-bit BMP: 14-byte file header, 40-byte info header, one pixel.
const BMP = [...ascii('BM'), 58, 0, 0, 0, 0, 0, 0, 0, 54, 0, 0, 0, 40, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 24, 0, ...zeros(4), 4, 0, 0, 0, ...zeros(16)];
const iso = (brand: string) => [0, 0, 0, 24, ...ascii('ftyp'), ...ascii(brand), 0, 0, 0, 0, ...ascii(brand), ...ascii('isom')];
const riff = (kind: string) => [...ascii('RIFF'), 36, 0, 0, 0, ...ascii(kind)];
const EBML = [0x1a, 0x45, 0xdf, 0xa3, 0x87, 0x42, 0x82, 0x84, ...ascii('webm')];
const OGG = [...ascii('OggS'), 0, 2, ...zeros(8)];
// An ID3v2.3 tag header; its size has to be more than nothing to count.
const MP3 = [...ascii('ID3'), 3, 0, 0, 0, 0, 0, 10];
const FLAC = [...ascii('fLaC'), 0, 0, 0, 0x22];
const PDF = ascii('%PDF-1.4\n');
const PNG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
const JPG = [0xff, 0xd8, 0xff, 0xe0, 0, 16, ...ascii('JFIF'), 0];
const GIF = ascii('GIF89a');
const AAC = [0xff, 0xf1, 0x50, 0x80, 0x00, 0x1f, 0xfc];

const BY_EXT: Record<string, number[]> = {
  png: PNG, jpg: JPG, jpeg: JPG, gif: GIF, webp: riff('WEBP'), avif: iso('avif'), bmp: BMP,
  mp4: iso('isom'), m4v: iso('isom'), mov: iso('qt  '), m4a: iso('M4A '),
  webm: EBML, ogg: OGG, oga: OGG, ogv: OGG, opus: OGG,
  mp3: MP3, wav: riff('WAVE'), aac: AAC, flac: FLAC, pdf: PDF,
};

/**
 * `body`, with the signature of the kind `name` claims written over its start,
 * so the file is accepted by the upload content check. The length is kept
 * (unless `body` is shorter than the signature, which then grows to fit). A
 * name of a kind that is not checked (.txt, .zip, ...) and a body that already
 * starts with the right signature come back unchanged.
 */
export function genuine(name: string, body: Buffer): Buffer {
  const dot = name.lastIndexOf('.');
  const sig = dot < 0 ? undefined : BY_EXT[name.slice(dot + 1).toLowerCase()];
  if (!sig) return body;
  if (body.length >= sig.length && sig.every((b, i) => body[i] === b)) return body;
  const out = Buffer.alloc(Math.max(body.length, sig.length));
  body.copy(out);
  Buffer.from(sig).copy(out);
  return out;
}

/** `size` bytes of `fill`, named `name`, genuine for its kind. Exactly `size` long (at least the signature's length). */
export function filled(name: string, size: number, fill: string | number = 'x'): Buffer {
  return genuine(name, Buffer.alloc(size, fill));
}
