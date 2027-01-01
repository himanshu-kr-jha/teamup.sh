/**
 * The BIMI card's words and rules (.scratch/mail/spec.md, "Sender pictures and
 * BIMI"). The server checks the logo against SVG Tiny PS and says what is
 * wrong; the screen stops only what it can tell before sending: the kind of
 * file and its size, and a certificate address that is not HTTPS.
 */

/** The largest logo the profile allows: 32 KB. */
export const BIMI_MAX_BYTES = 32 * 1024;

const kb = (bytes: number) => Math.max(1, Math.ceil(bytes / 1024));

/** Why a chosen file cannot be a BIMI logo, or '' when it may be sent. */
export function svgFileProblem(file: { name: string; type: string; size: number }): string {
  const svg = /\.svg$/i.test(file.name) || file.type === 'image/svg+xml';
  if (!svg) return 'Choose an SVG file. BIMI logos are SVG Tiny PS, not PNG or JPEG.';
  if (file.size > BIMI_MAX_BYTES) return `That file is ${kb(file.size)} KB; a BIMI logo can be at most 32 KB.`;
  return '';
}

/** "4 KB of 32 KB". */
export function logoSizeWords(bytes: number): string {
  return `${kb(bytes)} KB of 32 KB`;
}

/** Why a certificate address cannot be used, or '' (none is fine too). */
export function certificateProblem(text: string): string {
  const v = text.trim();
  if (!v) return '';
  try {
    const u = new URL(v);
    if (u.protocol === 'https:' && u.hostname) return '';
  } catch {
    // not an address at all
  }
  return 'The certificate address must start with https://.';
}

/** What the card says about who shows the logo, one sentence each. */
export const BIMI_WHO_SHOWS = [
  'Yahoo, AOL and Fastmail can show the logo with this record alone, once DMARC is at quarantine or reject.',
  'Gmail also needs a Verified Mark Certificate (VMC, for a registered trademark) or a Common Mark Certificate (CMC), and Apple Mail a VMC. Your organization buys one from a certificate authority; TeamUp does not make them.',
  'Receivers fetch the logo and keep their own copy, so a new or replaced logo can take a while to show: Google says up to 48 hours.',
  "No standard shows each person's own photo in other people's inboxes. Inside TeamUp Mail, colleagues see each other's pictures.",
];
