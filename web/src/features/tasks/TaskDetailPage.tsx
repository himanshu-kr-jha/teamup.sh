import { useEffect } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Button } from '@/shared/components/ui/button';
import { tasksApi } from '@/shared/api/client';
import { TaskBody } from './detail/TaskBody';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * A task, by its id or by its key: a link written PHO-12 in a comment or a
 * pull request opens it too, and lands on its usual address.
 */
export function TaskDetailPage() {
  const { taskId } = useParams<{ taskId: string }>();
  if (taskId && !UUID.test(taskId)) return <TaskByKey taskKey={taskId} />;
  // Keyed, so moving from one task to another starts the page afresh.
  return taskId ? <TaskBody key={taskId} taskId={taskId} variant="page" /> : null;
}

function TaskByKey({ taskKey }: { taskKey: string }) {
  const navigate = useNavigate();
  const { data, error } = useQuery({ queryKey: ['task-by-key', taskKey], queryFn: () => tasksApi.get(taskKey), retry: false });
  useEffect(() => {
    if (data?.data?.id) navigate(`/tasks/${data.data.id}`, { replace: true });
  }, [data, navigate]);
  if (error) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <p className="font-medium">There is no task {taskKey.toUpperCase()}.</p>
        <Button variant="outline" onClick={() => navigate('/tasks')}>Back to tasks</Button>
      </div>
    );
  }
  return <p className="p-6 text-sm text-muted-foreground">Opening {taskKey.toUpperCase()}…</p>;
}
