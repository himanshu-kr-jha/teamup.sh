import { useQuery } from '@tanstack/react-query';
import { notificationsApi } from '@/shared/api/client';
import { useUnreadChatCount } from '@/features/chat/useUnreadChats';
import { useUnreadTasks } from '@/features/notifications/unreadTasks';
import { useUnreadMail } from '@/features/mail/readApi';
import type { Unread } from './navBadge';

/**
 * What is new in each place, for the marks in the sidebar and the tabs. The
 * notifications count is read under the same key as the Activity page's, so the two
 * never disagree and it is asked for once.
 */
export function useFrameCounts(): Required<Unread> {
  const chats = useUnreadChatCount();
  const tasks = useUnreadTasks().size;
  const mail = useUnreadMail();
  const { data } = useQuery({
    queryKey: ['notifications', 'unread-count'],
    queryFn: () => notificationsApi.unreadCount(),
    refetchInterval: 60_000,
  });
  const activity: number = data?.data?.count ?? 0;
  return { chats, tasks, mail, activity };
}
