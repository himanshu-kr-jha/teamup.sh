import type { Config } from 'tailwindcss';
import preset from '@teamup/ui/tailwind-preset';

export default {
  presets: [preset],
  // A hover style only where there is a pointer that hovers: on a touch screen a tap
  // otherwise leaves it stuck on the row until the next tap somewhere else.
  future: { hoverOnlyWhenSupported: true },
  // The pieces in packages/ui use classes too, and Tailwind only makes the ones it finds.
  content: ['./src/**/*.{ts,tsx}', './packages/ui/src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      keyframes: {
        'accordion-down': {
          from: { height: '0' },
          to: { height: 'var(--radix-accordion-content-height)' },
        },
        'accordion-up': {
          from: { height: 'var(--radix-accordion-content-height)' },
          to: { height: '0' },
        },
        'slide-in-from-top': {
          from: { transform: 'translateY(-100%)' },
          to: { transform: 'translateY(0)' },
        },
        'slide-in-from-bottom': {
          from: { transform: 'translateY(100%)' },
          to: { transform: 'translateY(0)' },
        },
        // A stripe running along a bar, for a wait of unknown length.
        'loading-bar': {
          from: { transform: 'translateX(-100%)' },
          to: { transform: 'translateX(300%)' },
        },
        // The welcome tour: the light on a place breathes, the bell rings, and
        // the welcome ends with a little confetti.
        'tour-pulse': {
          '0%, 100%': { opacity: '1', transform: 'scale(1)' },
          '50%': { opacity: '0.35', transform: 'scale(1.06)' },
        },
        'tour-ring': {
          '0%, 60%, 100%': { transform: 'rotate(0)' },
          '10%, 30%, 50%': { transform: 'rotate(-14deg)' },
          '20%, 40%': { transform: 'rotate(14deg)' },
        },
        'tour-confetti': {
          '0%': { opacity: '0', transform: 'translate(0, -10px) rotate(0)' },
          '10%': { opacity: '1' },
          '100%': { opacity: '0', transform: 'translate(var(--drift), 150px) rotate(var(--turn))' },
        },
        // A reaction in a call rises over its sender's tile and fades.
        'reaction-rise': {
          '0%': { opacity: '0', transform: 'translateY(0) scale(0.6)' },
          '12%': { opacity: '1', transform: 'translateY(-12px) scale(1)' },
          '80%': { opacity: '1' },
          '100%': { opacity: '0', transform: 'translateY(-140px) scale(1)' },
        },
      },
      animation: {
        'accordion-down': 'accordion-down 0.2s ease-out',
        'accordion-up': 'accordion-up 0.2s ease-out',
        'slide-in-from-top': 'slide-in-from-top 0.3s ease-out',
        'slide-in-from-bottom': 'slide-in-from-bottom 0.3s ease-out',
        'loading-bar': 'loading-bar 1.2s cubic-bezier(0.4, 0, 0.2, 1) infinite',
        'tour-pulse': 'tour-pulse 1.8s ease-in-out infinite',
        'tour-ring': 'tour-ring 2.4s ease-in-out infinite',
        'tour-confetti': 'tour-confetti 1.8s ease-out forwards',
        'reaction-rise': 'reaction-rise 4s ease-out forwards',
      },
    },
  },
} satisfies Config;
