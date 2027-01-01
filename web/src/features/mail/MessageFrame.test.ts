import { describe, expect, it } from 'vitest';
import { frameDocument, textAsHtml } from './MessageFrame';

const styleOf = (doc: string) => doc.match(/<style>([\s\S]*)<\/style>/)?.[1] ?? '';

const page = { dark: false, text: '223 14% 10%', muted: '222 8% 41%', link: '170 83% 25%', rule: '220 13% 91%' };

describe('the frame a message sits in', () => {
  it('keeps an HTML email on white paper, whatever the theme', () => {
    const style = styleOf(frameDocument('<p>Hi</p>'));
    expect(style).toContain('background: #ffffff');
    expect(style).toContain('color-scheme: light');
  });

  it('lets a plain-text message sit on the page itself, in the app’s own colours', () => {
    const style = styleOf(frameDocument(textAsHtml('Hi'), page));
    expect(style).toContain('background: transparent');
    expect(style).toContain('color: hsl(223 14% 10%)');
    expect(style).toContain('color: hsl(170 83% 25%)');
    expect(style).not.toContain('#ffffff');
  });

  it('says dark to the browser for a plain-text message in the dark theme, so the frame stays see-through', () => {
    const style = styleOf(frameDocument(textAsHtml('Hi'), { ...page, dark: true, text: '216 12% 92%' }));
    expect(style).toContain('color-scheme: dark');
    expect(style).toContain('color: hsl(216 12% 92%)');
  });

  it('writes a plain-text message in the app’s own typeface, lined up with the sender above it', () => {
    const style = styleOf(frameDocument(textAsHtml('Hi'), page));
    expect(style).toContain('IBM Plex Sans');
    expect(style).toMatch(/body \{[^}]*padding: 0/);
  });
});
