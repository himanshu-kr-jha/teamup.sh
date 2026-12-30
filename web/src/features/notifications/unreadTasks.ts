import { useCallback, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { notificationsApi } from '@/shared/api/client';
import { useWebSocket } from '@/features/websocket/WSProvider';
import type { TaskNews } from './taskNews';

/** Under ['notifications'], so whatever refreshes the bell refreshes this too. */
export const UNREAD_TASKS_KEY = ['notifications', 'unread-tasks'] as const;

/**
 * The tasks you have been told something about and not yet opened: the number
 * on Tasks, and the dot on each of them wherever they are listed. Tasks, not
 * notifications, because "3" should mean three tasks to look at.
 */
export function useUnreadTasks(): Set<string> {
  const { data } = useQuery({
    queryKey: UNREAD_TASKS_KEY,
    queryFn: () => notificationsApi.unreadTasks(),
    select: toSet,
    staleTime: 30_000,
  });
  return data ?? EMPTY;
}

/** What happened on each task you have not read about: who did it, and what. */
export function useTaskNews(): Map<string, TaskNews> {
  const { data } = useQuery({
    queryKey: UNREAD_TASKS_KEY,
    queryFn: () => notificationsApi.unreadTasks(),
    select: toMap,
    staleTime: 30_000,
  });
  return data ?? EMPTY_MAP;
}

const EMPTY = new Set<string>();
const EMPTY_MAP = new Map<string, TaskNews>();

type Answer = { data?: { taskIds?: string[]; tasks?: TaskNews[] } };

// Outside the hook, so every card listening shares one Set rather than building its own.
function toSet(res: Answer): Set<string> {
  return new Set(res.data?.taskIds ?? []);
}

// A server from before it said what happened still says which tasks: those
// read as plain news.
function toMap(res: Answer): Map<string, TaskNews> {
  const map = new Map<string, TaskNews>();
  for (const id of res.data?.taskIds ?? []) map.set(id, { taskId: id, count: 1, type: '', fields: [], latestAt: '', since: '' });
  for (const t of res.data?.tasks ?? []) map.set(t.taskId, { ...t, fields: t.fields ?? [] });
  return map;
}

/**
 * Reads a task's notifications while it is open in front of you: on opening it,
 * on coming back to the tab, and when something new about it arrives meanwhile.
 *
 * Answers with the news there was when it opened, kept for the whole visit
 * once it has been read: the task page draws its "new since you last looked"
 * line from it. Captured as the page draws, before the read that clears it.
 */
export function useReadTaskWhileOpen(taskId: string | undefined): TaskNews | null {
  const queryClient = useQueryClient();
  const { on } = useWebSocket();
  const news = useTaskNews();
  const current = taskId ? news.get(taskId) : undefined;
  const hasUnread = !!current;
  const unreadRef = useRef(hasUnread);
  unreadRef.current = hasUnread;
  // Set while drawing, React's way of keeping what a render saw: the read
  // that follows clears the news, and the page must still know what it was.
  const [opened, setOpened] = useState<{ taskId?: string; news: TaskNews | null }>({ taskId, news: current ?? null });
  if (opened.taskId !== taskId) setOpened({ taskId, news: current ?? null });
  else if (!opened.news && current) setOpened({ taskId, news: current });

  const read = useCallback(() => {
    if (!taskId || document.visibilityState !== 'visible') return;
    void notificationsApi
      .markTaskRead(taskId)
      .then(() => {
        void queryClient.invalidateQueries({ queryKey: ['notifications'] });
        // The board lifts news to the top of its column; read, it goes back.
        void queryClient.invalidateQueries({ queryKey: ['tasks', 'board'] });
      })
      .catch(() => {
        // The badge stays until the next time; nothing else depends on it.
      });
  }, [taskId, queryClient]);

  useEffect(() => {
    if (hasUnread) read();
  }, [hasUnread, read]);

  useEffect(() => {
    if (!taskId) return;
    const stop = on('notification.new', (msg) => {
      const about = (msg.payload as { data?: { taskId?: string } })?.data?.taskId;
      if (about === taskId) read();
    });
    const back = () => {
      if (unreadRef.current) read();
    };
    document.addEventListener('visibilitychange', back);
    return () => {
      stop();
      document.removeEventListener('visibilitychange', back);
    };
  }, [taskId, on, read]);

  return opened.taskId === taskId ? opened.news : null;
}
