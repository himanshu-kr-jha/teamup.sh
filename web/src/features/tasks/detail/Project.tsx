import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FolderInput } from 'lucide-react';
import { FormDialog } from '@/shared/components/FormDialog';
import { projectsApi, tasksApi } from '@/shared/api/client';
import { useToast } from '@/shared/hooks/useToast';
import { AddLink, PlainValue } from './parts';

type ProjectChoice = { id: string; name: string; key: string };

/** The projects a task could move to, and whether the Project row is worth showing at all. */
export function useProjectChoices(projectId?: string) {
  const { data } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list() });
  const all = (data?.data ?? []) as ProjectChoice[];
  const elsewhere = all.filter((p) => p.id !== projectId);
  // Nowhere to move it: no projects, or only the one it is in.
  return { all, elsewhere, show: !!projectId || elsewhere.length > 0 };
}

/**
 * The project a task belongs to, and moving it into one. Research or a bug
 * being looked into is often filed with no project; once it is a project's
 * work it moves there and takes the project's key, TASK-7 becoming PHO-31,
 * keeping its whole story. Branches and commits that named the old key still
 * link to it.
 */
export function ProjectValue({
  taskId,
  taskKey,
  projectId,
  projectName,
  elsewhere,
  all,
}: {
  taskId: string;
  taskKey?: string;
  projectId?: string;
  projectName?: string;
  elsewhere: ProjectChoice[];
  all: ProjectChoice[];
}) {
  const [moving, setMoving] = useState(false);
  const [chosen, setChosen] = useState('');
  // Said as it was when the dialog opened: moved, the task is in a project, and
  // the title must not change under the dialog as it closes.
  const [wasIn, setWasIn] = useState(false);
  const queryClient = useQueryClient();
  const toast = useToast();
  const target = all.find((p) => p.id === chosen);

  const open = () => {
    setChosen(elsewhere[0].id);
    setWasIn(!!projectId);
    setMoving(true);
  };

  return (
    <>
      {projectName ? (
        <PlainValue className="justify-between gap-1">
          <span className="truncate" data-testid="task-project">{projectName}</span>
          {elsewhere.length > 0 && (
            <button
              type="button"
              onClick={open}
              title="Move to another project"
              aria-label="Move to another project"
              className="inline-flex h-6 shrink-0 items-center gap-1 rounded px-1.5 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground"
            >
              <FolderInput className="h-3.5 w-3.5" aria-hidden="true" />
              Move
            </button>
          )}
        </PlainValue>
      ) : (
        <AddLink onClick={open} title="Once it is a project's work, move it there to start its branch.">
          Move to a project
        </AddLink>
      )}
      <FormDialog
        open={moving}
        onOpenChange={setMoving}
        title={wasIn ? 'Move to another project' : 'Move to a project'}
        description="It keeps its comments, history, files and sub-tasks."
        submitLabel="Move"
        disabledReason={chosen ? undefined : 'Choose a project'}
        onSubmit={async () => {
          // A refusal is shown in the dialog, which stays open.
          const moved = (await tasksApi.moveToProject(taskId, chosen)).data as { key: string; projectName?: string };
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ['task', taskId] }),
            queryClient.invalidateQueries({ queryKey: ['tasks'] }),
            queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] }),
            queryClient.invalidateQueries({ queryKey: ['projects'] }),
          ]);
          toast.success(
            taskKey ? `Moved to ${moved.projectName ?? 'the project'} as ${moved.key}. ${taskKey} still links here.` : `Moved as ${moved.key}.`
          );
        }}
      >
        <div className="space-y-2">
          <label htmlFor="move-project" className="text-sm font-medium">
            Project
          </label>
          <select
            id="move-project"
            value={chosen}
            onChange={(e) => setChosen(e.target.value)}
            className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm"
          >
            {elsewhere.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} ({p.key})
              </option>
            ))}
          </select>
          {target && taskKey && (
            <p className="text-sm text-muted-foreground">
              It becomes <span className="font-mono">{target.key}-…</span>. Anything that names <span className="font-mono">{taskKey}</span>, a
              branch or a commit, still links here.
            </p>
          )}
        </div>
      </FormDialog>
    </>
  );
}
