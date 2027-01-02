import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { callsApi } from '@/shared/api/client';
import { useWebSocket } from '@/features/websocket/WSProvider';

/**
 * Whether a call you can see is going on right now, for the "Now" beside
 * Meetings. It reads the calls the server lists as active, asks again every
 * minute, and at once when you are rung or a call ends.
 */
export function useCallOnNow(): boolean {
  const queryClient = useQueryClient();
  const { on } = useWebSocket();
  const { data } = useQuery({
    queryKey: ['calls', 'on-now'],
    queryFn: () => callsApi.list({ status: 'active' }),
    refetchInterval: 60_000,
    staleTime: 30_000,
  });
  useEffect(() => {
    const refresh = () => void queryClient.invalidateQueries({ queryKey: ['calls', 'on-now'] });
    const stops = [on('call.invite', refresh), on('call.ended', refresh)];
    return () => stops.forEach((stop) => stop());
  }, [on, queryClient]);
  const calls = (data?.data ?? []) as { status?: string }[];
  return calls.some((c) => c.status === 'active');
}
