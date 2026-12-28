import { describe, expect, it } from 'vitest';
import { BIMI_MAX_BYTES, BIMI_WHO_SHOWS, certificateProblem, logoSizeWords, svgFileProblem } from './bimi';

// The BIMI card's words (.scratch/mail/spec.md, "Sender pictures and BIMI").
// The server checks the logo against SVG Tiny PS; the screen only stops what
// it can tell before sending: the kind of file and its size.

describe('svgFileProblem', () => {
  it('takes an SVG file up to 32 KB', () => {
    expect(svgFileProblem({ name: 'logo.svg', type: 'image/svg+xml', size: 4_000 })).toBe('');
    expect(svgFileProblem({ name: 'LOGO.SVG', type: '', size: BIMI_MAX_BYTES })).toBe('');
  });
  it('refuses another kind of file', () => {
    expect(svgFileProblem({ name: 'logo.png', type: 'image/png', size: 4_000 })).toBe('Choose an SVG file. BIMI logos are SVG Tiny PS, not PNG or JPEG.');
  });
  it('refuses a file over 32 KB, saying how big it is', () => {
    expect(svgFileProblem({ name: 'logo.svg', type: 'image/svg+xml', size: 40 * 1024 })).toBe('That file is 40 KB; a BIMI logo can be at most 32 KB.');
  });
});

describe('logoSizeWords', () => {
  it('says the size against the limit, rounded up', () => {
    expect(logoSizeWords(3_200)).toBe('4 KB of 32 KB');
    expect(logoSizeWords(32 * 1024)).toBe('32 KB of 32 KB');
    expect(logoSizeWords(10)).toBe('1 KB of 32 KB');
  });
});

describe('certificateProblem', () => {
  it('takes nothing, or an https address', () => {
    expect(certificateProblem('')).toBe('');
    expect(certificateProblem('  ')).toBe('');
    expect(certificateProblem('https://certs.example.net/example.pem')).toBe('');
  });
  it('refuses anything else', () => {
    expect(certificateProblem('http://certs.example.net/a.pem')).toBe('The certificate address must start with https://.');
    expect(certificateProblem('certs.example.net/a.pem')).toBe('The certificate address must start with https://.');
    expect(certificateProblem('https://')).toBe('The certificate address must start with https://.');
  });
});

describe('BIMI_WHO_SHOWS', () => {
  it('says a new or replaced logo can take a while, since receivers keep their own copy', () => {
    expect(BIMI_WHO_SHOWS.join(' ')).toContain('48 hours');
  });
});
