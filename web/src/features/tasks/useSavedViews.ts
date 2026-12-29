import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { tasksApi, type SavedTaskView } from '@/shared/api/client';
import type { ViewConfig } from './boardState';

const KEY = ['task-views'];

/** The views this person saved, kept on the server so every device has them. */
export function useSavedViews() {
  return useQuery({
    queryKey: KEY,
    queryFn: () => tasksApi.listViews().then((res) => res.data),
    staleTime: 60_000,
  });
}

export function useSavedViewChanges() {
  const queryClient = useQueryClient();
  const refresh = () => queryClient.invalidateQueries({ queryKey: KEY });
  const put = (view: SavedTaskView) =>
    queryClient.setQueryData<SavedTaskView[]>(KEY, (old) => {
      const list = old ?? [];
      return list.some((v) => v.id === view.id) ? list.map((v) => (v.id === view.id ? view : v)) : [...list, view];
    });

  const create = useMutation({
    mutationFn: (data: { name: string; config: ViewConfig }) => tasksApi.createView(data).then((res) => res.data),
    onSuccess: put,
    onSettled: refresh,
  });
  const update = useMutation({
    mutationFn: ({ id, ...data }: { id: string; name?: string; config?: ViewConfig }) => tasksApi.updateView(id, data).then((res) => res.data),
    onSuccess: put,
    onSettled: refresh,
  });
  const remove = useMutation({
    mutationFn: (id: string) => tasksApi.deleteView(id),
    onSuccess: (_res, id) => queryClient.setQueryData<SavedTaskView[]>(KEY, (old) => (old ?? []).filter((v) => v.id !== id)),
    onSettled: refresh,
  });
  return { create, update, remove };
}

/** As many views as one person may keep; the server holds the same number. */
export const MAX_SAVED_VIEWS = 20;
