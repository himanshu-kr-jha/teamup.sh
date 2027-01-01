import { describe, expect, it } from 'vitest';
import indexHtml from '../../index.html?raw';
import { DEFAULT_BRAND_HEX } from '@/shared/branding';

// The pictures in public/, by name: the one a link shows has to be among them.
const publicPictures = Object.keys(import.meta.glob('../../public/*.png')).map((p) => p.replace('../../public', ''));

// Ticket 71: a link to TeamUp pasted in a chat or an email shows a picture and
// a name, and the phone's bar takes the main colour chosen on 1 Jan 2027.

const meta = (attr: 'name' | 'property', key: string) =>
  new RegExp(`<meta\\s+${attr}="${key.replace(/[:.]/g, '\\$&')}"\\s+content="([^"]*)"`).exec(indexHtml)?.[1];

describe('index.html', () => {
  it('colours the browser’s bar in Pine, the colour the branding code starts from', () => {
    expect(meta('name', 'theme-color')).toBe('#0b7665');
    expect(DEFAULT_BRAND_HEX).toBe('#0b7665');
  });

  it('gives a shared link a title, a description and a picture that exists', () => {
    expect(meta('property', 'og:title')).toBe('TeamUp');
    expect(meta('property', 'og:description')).toMatch(/chat/i);
    expect(meta('property', 'og:type')).toBe('website');
    const image = meta('property', 'og:image');
    expect(image).toBe('/og-image.png');
    expect(publicPictures).toContain(image);
    expect(meta('property', 'og:image:width')).toBe('1200');
    expect(meta('property', 'og:image:height')).toBe('630');
    expect(meta('name', 'twitter:card')).toBe('summary_large_image');
  });

  it('says in its description what TeamUp is now, Mail and Drive included', () => {
    expect(meta('name', 'description')).toBe('TeamUp - chat, mail, meetings, tasks and files for your team');
  });
});
