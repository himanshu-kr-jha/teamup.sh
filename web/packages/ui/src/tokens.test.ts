import { describe, expect, it } from 'vitest';
import css from './tokens.css?raw';

/*
 * Every text colour in tokens.css against the background it is drawn on, in
 * both themes: body text and small text both need 4.5:1.
 */

function block(selector: string): Record<string, string> {
  const start = css.indexOf(`${selector} {`);
  const body = css.slice(start, css.indexOf('\n  }', start));
  return Object.fromEntries([...body.matchAll(/--([a-z-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
}

const light = block(':root');
const dark = { ...light, ...block('.dark') };

/** A token's colour, with var(--primary-h) and calc(... * k) worked out as the browser does. */
function hsl(tokens: Record<string, string>, name: string): [number, number, number] {
  const value = tokens[name].replace(/var\(--([a-z-]+)\)/g, (_, v) => tokens[v]);
  const parts = value.match(/calc\([^)]*\)|[\d.]+%?/g)!;
  const num = (p: string) => {
    const calc = p.match(/calc\(([\d.]+)%\s*\*\s*([\d.]+)\)/);
    return calc ? Number(calc[1]) * Number(calc[2]) : parseFloat(p);
  };
  return [num(parts[0]), num(parts[1]), num(parts[2])];
}

function luminance([h, s, l]: [number, number, number]): number {
  const a = (s / 100) * Math.min(l / 100, 1 - l / 100);
  const f = (n: number) => {
    const k = (n + h / 30) % 12;
    const c = l / 100 - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * f(0) + 0.7152 * f(8) + 0.0722 * f(4);
}

function contrast(tokens: Record<string, string>, fg: string, bg: string) {
  const [a, b] = [luminance(hsl(tokens, fg)), luminance(hsl(tokens, bg))].sort((x, y) => y - x);
  return (a + 0.05) / (b + 0.05);
}

const PAIRS: Array<[string, string]> = [
  ['foreground', 'background'],
  ['foreground', 'sidebar'],
  ['muted-foreground', 'background'],
  ['muted-foreground', 'sidebar'],
  ['foreground', 'sidebar-active'],
  ['muted-foreground', 'muted'],
  ['primary-foreground', 'primary'],
  ['primary', 'background'],
  ['primary-subtle-foreground', 'primary-subtle'],
  ['secondary-foreground', 'secondary'],
  ['accent-foreground', 'accent'],
  ['popover-foreground', 'popover'],
  ['card-foreground', 'card'],
  ...(['destructive', 'success', 'warning', 'info'] as const).flatMap((t): Array<[string, string]> => [
    [`${t}-foreground`, t],
    [t, 'background'],
    [`${t}-subtle-foreground`, `${t}-subtle`],
  ]),
];

describe.each([
  ['light', light],
  ['dark', dark],
])('%s theme', (_, tokens) => {
  it.each(PAIRS)('%s on %s reads at 4.5:1 or more', (fg, bg) => {
    expect(contrast(tokens, fg, bg)).toBeGreaterThanOrEqual(4.5);
  });

  it('draws a field edge at 3:1 or more, so a field reads as one', () => {
    expect(contrast(tokens, 'input', 'background')).toBeGreaterThanOrEqual(3);
  });
});
