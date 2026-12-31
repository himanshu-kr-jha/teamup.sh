import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import type { BlockedOn } from '@/shared/types/dashboard';
import type { TaskAbilities } from '../abilities';
import { liveTaskQuery } from '../liveQuery';
import type { Priority, Status, TaskType } from './parts';
import type { TaskMailSource } from '@/features/mail/mailLinks';

export interface TaskDetail {
  id: string;
  title: string;
  key?: string;
  description: string;
  status: Status;
  priority: Priority;
  taskType: TaskType;
  assigneeId?: string;
  assigneeName?: string;
  assigneeAvatar?: string;
  reporterId?: string;
  reporterName?: string;
  dueDate?: string;
  labels: { id: string; name: string; color: string }[];
  projectId?: string;
  projectName?: string;
  createdAt: string;
  updatedAt: string;
  /** What this caller may do to it, worked out by the server. */
  can?: TaskAbilities;
  /** What it is blocked on, when it is blocked. */
  blockedOn?: BlockedOn;
  /** The mail it was made from, when it was made from one. */
  mailSource?: TaskMailSource | null;
}

export type TaskChange = Partial<Pick<TaskDetail, 'title' | 'description' | 'status' | 'priority' | 'taskType'>> & {
  assigneeId?: string;
  dueDate?: string | null;
};

export function useTaskQuery(taskId: string) {
  return useQuery({
    queryKey: ['task', taskId],
    queryFn: () => tasksApi.get(taskId),
    enabled: !!taskId,
    select: (r) => r.data as TaskDetail,
    ...liveTaskQuery,
  });
}

/**
 * Everything a change to a task has to refresh, wherever it is shown: the
 * task, the board and My tasks (['tasks']), the dashboard's counts and the
 * task's own history. The quick look and the page share it, so a change made
 * in either shows on the board behind it at once.
 */
export function useTaskRefresh(taskId: string) {
  const queryClient = useQueryClient();
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ['task', taskId] }),
      queryClient.invalidateQueries({ queryKey: ['tasks'] }),
      queryClient.invalidateQueries({ queryKey: ['dashboard'] }),
      queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] }),
    ]);
}

export function useTaskUpdate(taskId: string) {
  const toast = useToast();
  const refresh = useTaskRefresh(taskId);
  return useMutation({
    mutationFn: (change: TaskChange) => tasksApi.update(taskId, change),
    onSuccess: () => refresh(),
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not update that task.')),
  });
}
