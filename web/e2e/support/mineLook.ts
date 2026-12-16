import { expect, type Locator } from '@playwright/test';

// How the task board marks a card as yours ("My tasks first on the board",
// .scratch/my-tasks-first/spec.md): read from computed styles and the DOM, not
// from pixels, and without assuming how the stripe or the tint is drawn.

export interface BoardEntry {
  kind: 'card' | 'divider';
  /** The card's title link as read (key and title), or the divider's text. */
  text: string;
  /** The words of its "how it is yours" chips, in order. */
  chips: string[];
}

/** The cards and dividers drawn inside a container, top to bottom, skipping what is not on screen. */
export async function entriesIn(container: Locator): Promise<BoardEntry[]> {
  return container.evaluate((root) => {
    const shown = (el: Element) => {
      if (el.getClientRects().length === 0) return false;
      for (let p: Element | null = el; p; p = p.parentElement) {
        const s = getComputedStyle(p);
        if (s.display === 'none' || s.visibility === 'hidden') return false;
      }
      return true;
    };
    const out: { kind: 'card' | 'divider'; text: string; chips: string[] }[] = [];
    for (const el of Array.from(root.querySelectorAll('[data-testid="task-card"], [role="separator"]'))) {
      if (!shown(el)) continue;
      // A menu's own separators are not the board's divider.
      if (el.getAttribute('role') === 'separator' && el.closest('[role="menu"], [role="listbox"]')) continue;
      // Nor is a separator anywhere else on the page: the divider sits among the cards.
      if (el.getAttribute('role') === 'separator' && !el.parentElement?.parentElement?.querySelector('[data-testid="task-card"]')) continue;
      if (el.getAttribute('data-testid') === 'task-card') {
        const link = el.querySelector('a[href^="/tasks/"]');
        const chips = Array.from(el.querySelectorAll('[data-testid="task-mine"]')).map((c) => (c.textContent ?? '').trim());
        out.push({ kind: 'card', text: (link?.textContent ?? '').replace(/\s+/g, ' ').trim(), chips });
      } else {
        out.push({ kind: 'divider', text: (el.textContent ?? '').replace(/\s+/g, ' ').trim(), chips: [] });
      }
    }
    return out;
  });
}

/**
 * Yours first: every card above the one "Everyone else" divider says how it is
 * yours, assigned before following, and none below it does. `yours` and
 * `others` are titles that must be on the right side, `yours` in that order.
 */
export function expectYoursFirst(entries: BoardEntry[], { yours, others }: { yours: string[]; others: string[] }) {
  const dividers = entries.filter((e) => e.kind === 'divider');
  expect(dividers.map((d) => d.text), 'one "Everyone else" divider').toEqual(['Everyone else']);
  const at = entries.findIndex((e) => e.kind === 'divider');
  const above = entries.slice(0, at);
  const below = entries.slice(at + 1);
  for (const e of above) expect(e.chips.length, `"${e.text}" is above the divider but does not say it is yours`).toBeGreaterThan(0);
  for (const e of below) expect(e.chips, `"${e.text}" is below the divider but says it is yours`).toEqual([]);
  const followingOnly = (e: BoardEntry) => !e.chips.includes('Assigned to you');
  const firstFollowing = above.findIndex(followingOnly);
  if (firstFollowing >= 0) {
    for (const e of above.slice(firstFollowing)) {
      expect(e.chips, `"${e.text}": assigned to you comes before following`).not.toContain('Assigned to you');
    }
  }
  const index = (title: string) => entries.findIndex((e) => e.kind === 'card' && e.text.includes(title));
  let last = -1;
  for (const title of yours) {
    const i = index(title);
    expect(i, `"${title}" is on the board`).toBeGreaterThanOrEqual(0);
    expect(i, `"${title}" is above the divider`).toBeLessThan(at);
    expect(i, `"${title}" is in its place among yours`).toBeGreaterThan(last);
    last = i;
  }
  for (const title of others) {
    const i = index(title);
    expect(i, `"${title}" is on the board`).toBeGreaterThanOrEqual(0);
    expect(i, `"${title}" is below the divider`).toBeGreaterThan(at);
  }
}

/** No divider, and the titles in this order (only these, of the ones named). */
export function expectNoDivider(entries: BoardEntry[]) {
  expect(entries.filter((e) => e.kind === 'divider'), 'no divider when only one group is left').toEqual([]);
}

export interface CardLook {
  /** The bar down the card's left edge, if there is one. */
  stripe: { width: number; color: [number, number, number, number]; againstCard: number; againstColumn: number } | null;
  /** Whether the card's own background colour is opaque. */
  opaque: boolean;
  /** The colour the card's background comes out as, everything behind it composited. */
  background: [number, number, number];
  /** The --card token, as a colour. */
  card: [number, number, number];
  /** The --primary token, as a colour. */
  primary: [number, number, number];
  /** Where the title link starts, in page pixels. */
  titleLeft: number;
  /** Contrast of each "how it is yours" chip's text on the chip. */
  chipContrast: { text: string; ratio: number }[];
  /** Contrast of each piece of muted text on the card. */
  mutedContrast: { text: string; ratio: number }[];
}

/** Reads how a card looks, from computed styles. */
export async function lookOf(card: Locator): Promise<CardLook> {
  return card.evaluate((el) => {
    type RGBA = [number, number, number, number];
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!;
    /** Any CSS colour, as the browser draws it, in 0-255 and alpha 0-1. */
    const rgba = (css: string): RGBA => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = '#000';
      ctx.fillStyle = css;
      ctx.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
      return [r, g, b, a / 255];
    };
    const over = (top: RGBA, under: [number, number, number]): [number, number, number] => [
      top[0] * top[3] + under[0] * (1 - top[3]),
      top[1] * top[3] + under[1] * (1 - top[3]),
      top[2] * top[3] + under[2] * (1 - top[3]),
    ];
    const COLOR = /(?:rgba?|hsla?|oklch|oklab|lab|lch|color)\([^()]*\)|#[0-9a-fA-F]{3,8}\b/g;
    /** An element's own paint: its background colour, then any gradient laid over it. */
    const layers = (e: Element): RGBA[] => {
      const s = getComputedStyle(e);
      const out: RGBA[] = [rgba(s.backgroundColor)];
      if (s.backgroundImage && s.backgroundImage !== 'none' && /gradient/.test(s.backgroundImage)) {
        const stops = (s.backgroundImage.match(COLOR) ?? []).map(rgba);
        if (stops.length) {
          const n = stops.length;
          out.push([
            stops.reduce((t, c) => t + c[0], 0) / n,
            stops.reduce((t, c) => t + c[1], 0) / n,
            stops.reduce((t, c) => t + c[2], 0) / n,
            stops.reduce((t, c) => t + c[3], 0) / n,
          ]);
        }
      }
      return out;
    };
    /** What shows behind an element's content: its paint over its ancestors', down to the first opaque one. */
    const backdrop = (e: Element | null): [number, number, number] => {
      const stack: RGBA[][] = [];
      for (let p = e; p; p = p.parentElement) {
        const l = layers(p);
        stack.push(l);
        if (l[0][3] >= 0.999) break;
      }
      let color: [number, number, number] = [255, 255, 255];
      for (let i = stack.length - 1; i >= 0; i--) for (const layer of stack[i]) color = over(layer, color);
      return color;
    };
    const luminance = ([r, g, b]: [number, number, number]) => {
      const lin = (v: number) => {
        const c = v / 255;
        return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
    };
    const contrast = (a: [number, number, number], b: [number, number, number]) => {
      const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
      return (hi + 0.05) / (lo + 0.05);
    };
    const token = (name: string): [number, number, number] => {
      const probe = document.createElement('span');
      probe.style.color = `hsl(var(${name}))`;
      el.appendChild(probe);
      const c = rgba(getComputedStyle(probe).color);
      probe.remove();
      return [c[0], c[1], c[2]];
    };

    const box = el.getBoundingClientRect();
    const background = backdrop(el);
    // The column (or list) behind the card.
    const column = backdrop(el.parentElement);

    const stripeOf = (): { width: number; color: RGBA } | null => {
      for (const pseudo of ['::before', '::after']) {
        const s = getComputedStyle(el, pseudo);
        if (s.content === 'none' || s.content === 'normal' || s.display === 'none') continue;
        const width = parseFloat(s.width);
        const height = parseFloat(s.height);
        const left = parseFloat(s.left);
        if (s.position === 'absolute' && width >= 2 && width <= 6 && (isNaN(left) || left <= 2) && (isNaN(height) || height >= box.height * 0.6)) {
          const fill = rgba(s.backgroundColor);
          return { width, color: fill[3] > 0 ? fill : rgba(s.borderLeftColor) };
        }
      }
      const s = getComputedStyle(el);
      if (parseFloat(s.borderLeftWidth) >= 3 && s.borderLeftStyle !== 'none') {
        return { width: parseFloat(s.borderLeftWidth), color: rgba(s.borderLeftColor) };
      }
      const inset = s.boxShadow.match(/((?:rgba?|hsla?|oklch|color)\([^()]*\))\s+(\d+(?:\.\d+)?)px\s+0px\s+0px\s+0px\s+inset|inset\s+(\d+(?:\.\d+)?)px\s+0px\s+0px\s+0px\s+((?:rgba?|hsla?|oklch|color)\([^()]*\))/);
      if (inset) return { width: parseFloat(inset[2] ?? inset[3]), color: rgba(inset[1] ?? inset[4]) };
      for (const child of Array.from(el.querySelectorAll('*'))) {
        const r = child.getBoundingClientRect();
        if (Math.abs(r.left - box.left) <= 2 && r.width >= 2 && r.width <= 6 && r.height >= box.height * 0.6) {
          return { width: r.width, color: rgba(getComputedStyle(child).backgroundColor) };
        }
      }
      return null;
    };
    const found = stripeOf();
    const stripe = found
      ? {
          width: found.width,
          color: found.color,
          againstCard: contrast(over(found.color, background), background),
          againstColumn: contrast(over(found.color, column), column),
        }
      : null;

    const muted = token('--muted-foreground');
    const same = (a: RGBA, b: [number, number, number]) => Math.abs(a[0] - b[0]) + Math.abs(a[1] - b[1]) + Math.abs(a[2] - b[2]) <= 6;
    const textOf = (e: Element) =>
      Array.from(e.childNodes)
        .filter((n) => n.nodeType === Node.TEXT_NODE)
        .map((n) => n.textContent ?? '')
        .join('')
        .trim();
    const mutedContrast: { text: string; ratio: number }[] = [];
    for (const e of Array.from(el.querySelectorAll('*'))) {
      const text = textOf(e);
      if (!text || e.getClientRects().length === 0) continue;
      const c = rgba(getComputedStyle(e).color);
      if (!same(c, muted)) continue;
      const behind = backdrop(e);
      mutedContrast.push({ text, ratio: contrast(over(c, behind), behind) });
    }
    const chipContrast = Array.from(el.querySelectorAll('[data-testid="task-mine"]')).map((chip) => {
      const behind = backdrop(chip);
      const c = rgba(getComputedStyle(chip).color);
      return { text: (chip.textContent ?? '').trim(), ratio: contrast(over(c, behind), behind) };
    });
    const link = el.querySelector('a[href^="/tasks/"]');
    const own = rgba(getComputedStyle(el).backgroundColor);
    return {
      stripe,
      opaque: own[3] >= 0.999,
      background,
      card: token('--card'),
      primary: token('--primary'),
      titleLeft: link ? link.getBoundingClientRect().left : NaN,
      chipContrast,
      mutedContrast,
    };
  });
}

const near = (a: number[], b: number[], tolerance = 6) => a.slice(0, 3).every((v, i) => Math.abs(v - b[i]) <= tolerance);

/** A card of yours: a primary stripe about 4px wide, and an opaque background tinted away from --card. */
export async function expectStripedAndTinted(card: Locator, label: string) {
  const look = await lookOf(card);
  expect(look.stripe, `${label}: a stripe down its left edge`).not.toBeNull();
  expect(look.stripe!.width, `${label}: the stripe is 4px wide`).toBeCloseTo(4, 0);
  expect(near(look.stripe!.color, look.primary), `${label}: the stripe is the primary colour (${look.stripe!.color} vs ${look.primary})`).toBe(true);
  expect(look.stripe!.color[3], `${label}: the stripe is solid`).toBeGreaterThan(0.95);
  expect(look.opaque, `${label}: the card is opaque, so the column does not show through`).toBe(true);
  expect(near(look.background, look.card, 1), `${label}: the card is tinted (${look.background} vs card ${look.card})`).toBe(false);
  return look;
}

/** Somebody else's card: no stripe, and no tint of the primary colour. */
export async function expectPlain(card: Locator, label: string, yours?: CardLook) {
  const look = await lookOf(card);
  expect(look.stripe, `${label}: no stripe on somebody else's card`).toBeNull();
  if (yours) expect(near(look.background, yours.background, 1), `${label}: not tinted like yours`).toBe(false);
  return look;
}
