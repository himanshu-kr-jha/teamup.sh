import { useEffect } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { PINS_KEY, SAVED_KEY } from './useSaved';

/**
 * Keeps the saved list and the pins the same on every device: a change made
 * on one is told to the person's other sessions, which read them again.
 */
export function SavedLive() {
  const { on } = useWebSocket();
  const queryClient = useQueryClient();
  useEffect(() => {
    const stops = [
      on('saved.changed', () => void queryClient.invalidateQueries({ queryKey: SAVED_KEY })),
      on('pins.changed', () => void queryClient.invalidateQueries({ queryKey: PINS_KEY })),
    ];
    return () => stops.forEach((stop) => stop());
  }, [on, queryClient]);
  return null;
}

