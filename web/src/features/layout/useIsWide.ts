import { useMediaQuery } from '@/shared/hooks/useMediaQuery';

/** A screen wide enough for the sidebar (Tailwind's lg); narrower has the phone's tabs. */
export function useIsWide(): boolean {
  return useMediaQuery('(min-width: 1024px)');
}
