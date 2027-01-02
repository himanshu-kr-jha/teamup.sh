import { useQuery } from '@tanstack/react-query';
import { leaveApi } from '@/shared/api/client';
import { useAuth } from '@/features/auth/AuthProvider';
import { useMailOn } from '@/features/mail/useMailOn';
import { forServer, unseen } from '@/features/whatsnew/releases';

/**
 * The days of leave you have left this year, over every type that counts
 * them; null when none does, or before it is known. Asked for only when the
 * account menu opens.
 */
export function useLeaveLeft(enabled = true): number | null {
  const { data } = useQuery({
    queryKey: ['leave', 'balance', 'me'],
    queryFn: () => leaveApi.balance(),
    enabled,
    staleTime: 60_000,
  });
  const counted = (data?.balances ?? []).filter((b) => b.left !== null);
  if (counted.length === 0) return null;
  return counted.reduce((sum, b) => sum + (b.left ?? 0), 0);
}

/** How many of the updates in What's new you have not seen yet. */
export function useWhatsNewCount(): number {
  const { user } = useAuth();
  const mailOn = useMailOn();
  if (!user || user.whatsNewSeen === undefined) return 0;
  return forServer(unseen(user.whatsNewSeen), { mail: mailOn }).length;
}
