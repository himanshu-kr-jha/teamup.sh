import type { Config } from 'tailwindcss';
import animate from 'tailwindcss-animate';
import plugin from 'tailwindcss/plugin';

/** A colour from tokens.css, so classes can add opacity (bg-primary/10). */
const token = (name: string) => `hsl(var(--${name}) / <alpha-value>)`;

/** A tone: its solid fill, the text on it, its subtle fill and the text on that. */
const tone = (name: string) => ({
  DEFAULT: token(name),
  foreground: token(`${name}-foreground`),
  subtle: token(`${name}-subtle`),
  'subtle-foreground': token(`${name}-subtle-foreground`),
});

/** The text sizes, by what they are for. Their pixel sizes follow the density (tokens.css). */
export const TEXT_SIZES = ['caption', 'small', 'body', 'large', 'section', 'page', 'title'] as const;

/**
 * The one size that does not follow the density: 10 px, only for a count in a
 * 16 px circle and the initials in a 20 px picture, where anything larger does
 * not fit. Never for words someone has to read.
 */
export const TINY_TEXT = ['0.625rem', { lineHeight: '0.875rem' }] as const;

/** The shadows, by what casts them. */
export const SHADOWS = ['raised', 'menu', 'dialog'] as const;

/**
 * TeamUp's Tailwind preset: the app's tailwind.config.ts starts from it, so a
 * class such as `bg-primary` or `text-caption` means the same on every screen.
 */
export default {
  darkMode: 'class',
  content: [],
  theme: {
    extend: {
      colors: {
        border: token('border'),
        input: token('input'),
        ring: token('ring'),
        background: token('background'),
        foreground: token('foreground'),
        sidebar: { DEFAULT: token('sidebar'), active: token('sidebar-active') },
        primary: tone('primary'),
        destructive: tone('destructive'),
        success: tone('success'),
        warning: tone('warning'),
        info: tone('info'),
        secondary: { DEFAULT: token('secondary'), foreground: token('secondary-foreground') },
        muted: { DEFAULT: token('muted'), foreground: token('muted-foreground') },
        accent: { DEFAULT: token('accent'), foreground: token('accent-foreground') },
        popover: { DEFAULT: token('popover'), foreground: token('popover-foreground') },
        card: { DEFAULT: token('card'), foreground: token('card-foreground') },
        // A call's own dark (the app's globals.css, .call-surface): only inside a call.
        call: {
          tile: token('call-tile'),
          raised: token('call-raised'),
          tab: token('call-tab'),
          rec: token('call-rec'),
          'rec-foreground': token('call-rec-foreground'),
          dot: token('call-dot'),
          waiting: token('call-waiting'),
          ink: token('call-ink'),
          icon: token('call-icon'),
          hover: token('call-hover'),
          soft: token('call-soft'),
          time: token('call-time'),
          chip: token('call-chip'),
        },
        tint: Object.fromEntries([1, 2, 3, 4, 5, 6, 7].map((n) => [n, token(`tint-${n}`)])),
        tile: Object.fromEntries(
          ['red', 'blue', 'slate', 'amber', 'sky', 'ink', 'teal', 'orange', 'green', 'violet', 'indigo', 'pine'].map((n) => [n, token(`tile-${n}`)])
        ),
      },
      fontFamily: {
        sans: [
          "'IBM Plex Sans Variable'",
          "'IBM Plex Sans Devanagari'",
          'ui-sans-serif',
          'system-ui',
          'sans-serif',
          "'Apple Color Emoji'",
          "'Segoe UI Emoji'",
        ],
      },
      fontSize: {
        ...Object.fromEntries(
          TEXT_SIZES.map((size) => [size, [`var(--text-${size})`, { lineHeight: `var(--leading-${size})` }]])
        ),
        tiny: [...TINY_TEXT],
      },
      borderRadius: {
        lg: 'var(--radius)',
        md: 'calc(var(--radius) - 2px)',
        sm: 'calc(var(--radius) - 4px)',
      },
      boxShadow: {
        raised: '0 1px 2px 0 rgb(16 24 40 / 0.06), 0 1px 3px 0 rgb(16 24 40 / 0.08)',
        menu: '0 4px 8px -2px rgb(16 24 40 / 0.08), 0 12px 24px -4px rgb(16 24 40 / 0.12)',
        dialog: '0 8px 16px -4px rgb(16 24 40 / 0.1), 0 24px 48px -12px rgb(16 24 40 / 0.22)',
      },
      transitionDuration: {
        fast: 'var(--duration-fast)',
        base: 'var(--duration-base)',
        slow: 'var(--duration-slow)',
      },
      transitionTimingFunction: {
        out: 'var(--ease-out)',
      },
    },
  },
  plugins: [
    animate,
    plugin(({ addVariant }) => {
      // A finger rather than a mouse: tap targets grow to 44 px there (Button, IconButton).
      addVariant('coarse', '@media (pointer: coarse)');
    }),
  ],
} satisfies Config;
