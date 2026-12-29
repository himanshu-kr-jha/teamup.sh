import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus } from 'lucide-react';
import { tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { Input } from '@/shared/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/shared/components/ui/popover';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { LabelBadge } from '../LabelBadge';
import { MAX_LABEL, colorFor, existingLabel } from '../labels';
import { AddLink } from './parts';

type Label = { id: string; name: string; color: string };

/**
 * Labels sort tasks into kinds that cut across projects and people, such as
 * "bug" or "frontend", and the board can be narrowed to one. A label is made
 * by typing its name; one the organization already has is offered instead.
 */
export function LabelsValue({
  taskId,
  labels,
  open,
  onOpenChange,
}: {
  taskId: string;
  labels: Label[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();

  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: ['task', taskId] });
    queryClient.invalidateQueries({ queryKey: ['tasks'] });
    queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
  };

  const detach = async (labelId: string) => {
    try {
      await tasksApi.removeLabel(taskId, labelId);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that label.'));
    }
  };

  const trigger =
    labels.length === 0 ? (
      <AddLink aria-label="Add labels" {...shortcutHint('task.labels', 'Add a label')}>
        Add labels
      </AddLink>
    ) : (
      <button
        type="button"
        aria-label="Add labels"
        {...shortcutHint('task.labels', 'Add a label')}
        className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-dashed border-border text-muted-foreground hover:border-solid hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <Plus className="h-3.5 w-3.5" aria-hidden="true" />
      </button>
    );

  const picker = (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent align="start" className="w-72 p-2" data-testid="label-picker">
        <LabelPicker taskId={taskId} labels={labels} onAdded={refresh} />
      </PopoverContent>
    </Popover>
  );

  return (
    <div className="flex min-h-8 items-center py-1" data-shortcut="labels">
      {labels.length > 0 ? (
        <ul className="flex min-w-0 flex-wrap items-center gap-1.5" aria-label="Labels on this task">
          {labels.map((l) => (
            <li key={l.id} className="flex max-w-full">
              <LabelBadge name={l.name} color={l.color}>
                <button
                  type="button"
                  onClick={() => detach(l.id)}
                  aria-label={`Remove ${l.name}`}
                  className="-mr-1 rounded-full px-1 leading-none text-muted-foreground hover:bg-accent hover:text-foreground"
                >
                  ×
                </button>
              </LabelBadge>
            </li>
          ))}
          <li className="flex">{picker}</li>
        </ul>
      ) : (
        picker
      )}
    </div>
  );
}

function LabelPicker({ taskId, labels, onAdded }: { taskId: string; labels: Label[]; onAdded: () => void }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data } = useQuery({ queryKey: ['labels'], queryFn: () => tasksApi.listLabels() });
  const all = (data?.data ?? []) as Label[];
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);

  const name = text.trim();
  const known = name ? existingLabel(all, name) : undefined;
  const onTask = (id: string) => labels.some((x) => x.id === id);

  const attach = async (labelId: string) => {
    setBusy(true);
    try {
      await tasksApi.addLabel(taskId, labelId);
      setText('');
      onAdded();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not add that label.'));
    } finally {
      setBusy(false);
    }
  };

  const addTyped = async () => {
    if (!name || busy) return;
    if (known) {
      if (onTask(known.id)) setText('');
      else await attach(known.id);
      return;
    }
    if (name.length > MAX_LABEL) {
      toast.error(`A label can be at most ${MAX_LABEL} characters.`);
      return;
    }
    setBusy(true);
    try {
      const made = await tasksApi.createLabel({ name, color: colorFor(name) });
      await queryClient.invalidateQueries({ queryKey: ['labels'] });
      await tasksApi.addLabel(taskId, made.data.id);
      setText('');
      onAdded();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not make that label.'));
    } finally {
      setBusy(false);
    }
  };

  const suggestions = all.filter((l) => !onTask(l.id) && l.name.toLowerCase().includes(name.toLowerCase())).slice(0, 8);
  const offerNew = !!name && !known;

  return (
    <div className="space-y-2">
      <Input
        value={text}
        disabled={busy}
        autoFocus
        placeholder={all.length ? 'Add a label, or type a new one' : 'Type a label, such as bug'}
        aria-label="Add a label"
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            void addTyped();
          }
        }}
        className="h-9"
      />
      {(suggestions.length > 0 || offerNew) && (
        <ul aria-label="Labels to add" className="max-h-60 overflow-y-auto">
          {suggestions.map((l) => (
            <li key={l.id}>
              <button
                type="button"
                className="flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm hover:bg-accent"
                onClick={() => void attach(l.id)}
              >
                <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: l.color }} aria-hidden="true" />
                <span className="truncate">{l.name}</span>
              </button>
            </li>
          ))}
          {offerNew && (
            <li>
              <button
                type="button"
                className="flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm hover:bg-accent"
                onClick={() => void addTyped()}
              >
                <Plus className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <span className="min-w-0 truncate">
                  Make the label <span className="font-medium">&ldquo;{name}&rdquo;</span>
                </span>
              </button>
            </li>
          )}
        </ul>
      )}
      <p className="px-1 text-xs text-muted-foreground">
        Labels sort tasks into kinds, such as bug or frontend. The board can show only the tasks with one.
      </p>
    </div>
  );
}
