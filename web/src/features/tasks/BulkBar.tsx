import { useEffect, useState, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { useToast } from '@teamup/ui/use-toast';
import { FormDialog } from '@/shared/components/FormDialog';
import { Button } from '@teamup/ui/button';
import { TaskStatusIcon } from '@teamup/ui/status-icon';
import { projectsApi, tasksApi } from '@/shared/api/client';
import { isTypingTarget } from '@/shared/shortcuts/keys';
import { overlayOpen } from '@/shared/shortcuts/ShortcutsProvider';
import { byName } from '@/shared/utils/peopleSearch';
import { cn } from '@/shared/utils/cn';
import { STATUSES } from './boardState';
import { applyToEach, bulkWords, deletedWords, TASK_UNDO_MS } from './bulk';
import { BlockedOnDialog } from './BlockedOnDialog';

type Menu = 'status' | 'assign' | 'labels' | 'move' | null;

/**
 * What several picked tasks can have done to them at once, in a dark bar at
 * the bottom of the list: a status, an assignee, a label, a project, or
 * delete. Each works task by task, as the server takes them, and says how
 * many it changed. Its letters work while tasks are picked.
 */
export function BulkBar({ ids, onClear, titleOf }: { ids: string[]; onClear: () => void; titleOf?: (id: string) => string | undefined }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [menu, setMenu] = useState<Menu>(null);
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  // Blocked asks what they wait for, once for all of them.
  const [blocking, setBlocking] = useState(false);
  const { data: people } = useQuery({ queryKey: ['assignable-users'], queryFn: () => tasksApi.assignableUsers(), enabled: menu === 'assign' });
  const { data: labelsData } = useQuery({ queryKey: ['labels'], queryFn: () => tasksApi.listLabels(), enabled: menu === 'labels' });
  const { data: projectsData } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list(), enabled: menu === 'move' });
  const labels = ((labelsData?.data ?? []) as { id: string; name: string; color: string }[]).slice().sort((a, b) => a.name.localeCompare(b.name));
  const projects = (projectsData?.data ?? []).slice().sort((a, b) => a.key.localeCompare(b.key));

  const run = async (what: string, act: (id: string) => Promise<unknown>) => {
    setMenu(null);
    setBusy(true);
    const { done, failed } = await applyToEach(ids, act);
    setBusy(false);
    await queryClient.invalidateQueries({ queryKey: ['tasks'] });
    const words = bulkWords(what, done.length, failed.length);
    if (failed.length) toast.error(words);
    else toast.success(words);
    if (done.length) onClear();
  };
  // Deleting says what went, with Undo for ten seconds that brings back
  // every task that was deleted.
  const removeAll = async () => {
    setMenu(null);
    setBusy(true);
    const { done, failed } = await applyToEach(ids, (id) => tasksApi.delete(id));
    setBusy(false);
    await queryClient.invalidateQueries({ queryKey: ['tasks'] });
    if (failed.length) toast.error(bulkWords('Deleted', done.length, failed.length));
    if (done.length) {
      const titles = done.map((id) => titleOf?.(id) ?? '');
      toast.undoable(
        deletedWords(titles),
        {
          label: 'Undo',
          onClick: () => {
            void applyToEach(done, (id) => tasksApi.restore(id)).then(({ failed: notBack }) => {
              void queryClient.invalidateQueries({ queryKey: ['tasks'] });
              void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
              if (notBack.length) toast.error(`${notBack.length} could not be brought back.`);
            });
          },
        },
        TASK_UNDO_MS
      );
      onClear();
    }
  };
  const remove = () => {
    setMenu(null);
    setConfirming(true);
  };

  // S, A, L and M open their menus, Delete deletes, Esc lets go of the tasks.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || isTypingTarget(e.target) || busy || confirming || blocking) return;
      if (e.key === 'Escape' && !menu && !overlayOpen()) {
        onClear();
        return;
      }
      if (overlayOpen()) return;
      const open: Record<string, Menu> = { s: 'status', a: 'assign', l: 'labels', m: 'move' };
      const which = open[e.key.toLowerCase()];
      if (which) {
        e.preventDefault();
        e.stopImmediatePropagation();
        setMenu(which);
      } else if (e.key === 'Delete' || e.key === 'Backspace') {
        e.preventDefault();
        e.stopImmediatePropagation();
        remove();
      }
    };
    window.addEventListener('keydown', onKey, { capture: true });
    return () => window.removeEventListener('keydown', onKey, { capture: true });
  });

  const action = (id: Exclude<Menu, null>, label: string, key: string, content: ReactNode) => (
    <DropdownMenu open={menu === id} onOpenChange={(o) => setMenu(o ? id : null)}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" disabled={busy} className={BAR_BUTTON} aria-keyshortcuts={key}>
          {label}
          <BarKey>{key.toUpperCase()}</BarKey>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="start" sideOffset={10} className="max-h-80 w-56 overflow-y-auto">
        {content}
      </DropdownMenuContent>
    </DropdownMenu>
  );

  return (
    <div
      role="toolbar"
      aria-label={`${ids.length} selected`}
      data-testid="bulk-bar"
      // A phone has no room for one line: the count and Clear, then the actions sharing the width.
      className="absolute inset-x-3 bottom-4 z-30 flex flex-wrap items-center gap-1 rounded-xl bg-foreground p-1.5 pl-4 text-background shadow-xl md:inset-x-auto md:bottom-6 md:left-1/2 md:max-w-[calc(100%-2rem)] md:-translate-x-1/2 md:flex-nowrap"
    >
      <span className="mr-2 flex-1 whitespace-nowrap text-sm font-semibold md:flex-none" aria-live="polite">
        {ids.length} selected
      </span>
      <div className="order-last flex basis-full gap-1 md:order-none md:basis-auto">
      {action(
        'status',
        'Status',
        's',
        STATUSES.map((s) => (
          <DropdownMenuItem
            key={s.id}
            onSelect={() => (s.id === 'blocked' ? setBlocking(true) : void run(`Moved to ${s.title}`, (id) => tasksApi.update(id, { status: s.id })))}
          >
            <TaskStatusIcon status={s.id} decorative className="mr-2" />
            {s.title}
          </DropdownMenuItem>
        ))
      )}
      {action(
        'assign',
        'Assign',
        'a',
        <>
          <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Assign to</DropdownMenuLabel>
          {[...(people?.data ?? [])]
            .map((p) => ({ id: p.userId, name: p.name }))
            .sort(byName)
            .map((p) => (
              <DropdownMenuItem key={p.id} onSelect={() => void run(`Assigned to ${p.name}`, (id) => tasksApi.update(id, { assigneeId: p.id }))}>
                {p.name}
              </DropdownMenuItem>
            ))}
        </>
      )}
      {action(
        'labels',
        'Labels',
        'l',
        <>
          <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Add a label</DropdownMenuLabel>
          {labels.length === 0 && <p className="px-2 py-1.5 text-sm text-muted-foreground">No labels yet.</p>}
          {labels.map((l) => (
            <DropdownMenuItem key={l.id} onSelect={() => void run(`Labelled ${l.name}`, (id) => tasksApi.addLabel(id, l.id))}>
              <span className="mr-2 size-2 rounded-full" style={{ backgroundColor: l.color }} aria-hidden="true" />
              {l.name}
            </DropdownMenuItem>
          ))}
        </>
      )}
      {action(
        'move',
        'Move',
        'm',
        <>
          <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Move to project</DropdownMenuLabel>
          {projects.length === 0 && <p className="px-2 py-1.5 text-sm text-muted-foreground">No projects yet.</p>}
          {projects.map((p) => (
            <DropdownMenuItem key={p.id} onSelect={() => void run(`Moved to ${p.name}`, (id) => tasksApi.moveToProject(id, p.id))}>
              <span className="mr-2 w-10 shrink-0 text-xs tabular-nums text-muted-foreground">{p.key}</span>
              <span className="truncate">{p.name}</span>
            </DropdownMenuItem>
          ))}
        </>
      )}
      <Button variant="ghost" size="sm" disabled={busy} className={BAR_BUTTON} onClick={remove} aria-keyshortcuts="Delete">
        Delete
        <BarKey>⌫</BarKey>
      </Button>
      </div>
      <Button variant="ghost" size="sm" onClick={onClear} className={cn(BAR_BUTTON, 'w-[2.125rem] flex-none justify-center bg-transparent px-0 text-background/70 md:px-0')} aria-label="Clear selection" title="Clear selection (Esc)">
        <X className="size-4" aria-hidden="true" />
      </Button>
      {blocking && (
        <BlockedOnDialog
          open
          onOpenChange={(o) => !o && setBlocking(false)}
          taskId={ids[0]}
          taskTitle=""
          alsoExcluding={ids}
          description={`Say what ${ids.length === 1 ? 'this task is' : `these ${ids.length} tasks are`} waiting for. It shows on each task and in the scrum.`}
          onSave={async (blockedOn) => {
            setBlocking(false);
            await run('Moved to Blocked', (id) => tasksApi.update(id, { status: 'blocked', blockedOn }));
          }}
        />
      )}
      {confirming && (
        <FormDialog
          open
          onOpenChange={(o) => !o && setConfirming(false)}
          title={ids.length === 1 ? 'Delete this task?' : `Delete these ${ids.length} tasks?`}
          description="Their comments and history go with them."
          submitLabel="Delete"
          destructive
          onSubmit={async () => {
            setConfirming(false);
            await removeAll();
          }}
        />
      )}
    </div>
  );
}

const BAR_BUTTON =
  'inline-flex h-[2.125rem] min-h-0 min-w-0 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-md bg-background/10 px-1.5 md:flex-none md:px-3 text-sm font-medium text-background transition-colors hover:bg-background/20 hover:text-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-background/60 disabled:opacity-60 data-[state=open]:bg-background/25';

function BarKey({ children }: { children: ReactNode }) {
  return (
    <kbd className="hidden h-4 min-w-4 items-center justify-center rounded border border-background/25 px-1 font-sans text-tiny font-medium text-background/60 md:inline-flex" aria-hidden="true">
      {children}
    </kbd>
  );
}
