import { useMemo, useState } from 'react';
import { MARKDOWN_HINT, MarkdownPreview } from '@/shared/richText/RichText';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { FormField } from '@/shared/components/FormField';
import { Textarea } from '@/shared/components/ui/textarea';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { FormDialog } from '@/shared/components/FormDialog';
import { SearchSelect, usePersonOptions } from '@/shared/components/SearchSelect';
import { byName } from '@/shared/utils/peopleSearch';
import { projectsApi, tasksApi } from '@/shared/api/client';
import { endOfDueDay } from './dueDate';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated?: (taskId: string) => void;
  /** The project a new task starts in: the board's, when it is filtered to exactly one. */
  initialProjectId?: string;
}

/** The longest a task's title may be; the server holds the same number. */
const MAX_TITLE = 500;

const UNASSIGNED = 'unassigned';
const NO_PROJECT = 'none';

export function CreateTaskDialog({ open, onOpenChange, onCreated, initialProjectId }: Props) {
  const queryClient = useQueryClient();
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState('medium');
  const [taskType, setTaskType] = useState('task');
  const [assigneeId, setAssigneeId] = useState(UNASSIGNED);
  const [dueDate, setDueDate] = useState('');
  const [projectId, setProjectId] = useState(initialProjectId ?? NO_PROJECT);
  // Opened again on a board filtered to another project, it starts in that one.
  const [startedIn, setStartedIn] = useState(initialProjectId);
  if (open && startedIn !== initialProjectId) {
    setStartedIn(initialProjectId);
    setProjectId(initialProjectId ?? NO_PROJECT);
  }
  const { data: projectsData } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list(), enabled: open });
  const projects = projectsData?.data ?? [];

  // Only the people the org chart will actually accept: offering everybody
  // meant filling in the whole form and being refused on submit.
  const { data: usersData } = useQuery({
    queryKey: ['assignable-users'],
    queryFn: () => tasksApi.assignableUsers(),
    enabled: open,
  });
  const users = useMemo(
    () => (usersData?.data ?? []).map((u) => ({ id: u.userId, name: u.name, email: u.email })).sort(byName),
    [usersData]
  );
  const assigneeOptions = usePersonOptions(users, { extra: [{ value: UNASSIGNED, label: 'Unassigned' }] });

  const titleProblem = title.length > MAX_TITLE ? `At most ${MAX_TITLE} characters.` : '';

  const reset = () => {
    setTitle('');
    setDescription('');
    setPriority('medium');
    setTaskType('task');
    setAssigneeId(UNASSIGNED);
    setDueDate('');
    setProjectId(initialProjectId ?? NO_PROJECT);
  };

  return (
    <FormDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) reset();
        onOpenChange(o);
      }}
      title="New task"
      description="Only a title is required."
      submitLabel="Create task"
      disabledReason={titleProblem || (!title.trim() ? 'Give the task a title' : undefined)}
      onSubmit={async () => {
        const res = await tasksApi.create({
          title: title.trim(),
          description: description.trim() || undefined,
          priority,
          taskType,
          assigneeId: assigneeId === UNASSIGNED ? undefined : assigneeId,
          projectId: projectId === NO_PROJECT ? undefined : projectId,
          // The API takes RFC3339; a date input gives us a plain day.
          dueDate: dueDate ? endOfDueDay(dueDate) : undefined,
        });
        await queryClient.invalidateQueries({ queryKey: ['tasks'] });
        queryClient.invalidateQueries({ queryKey: ['dashboard'] });
        onCreated?.(res.data.id);
        reset();
      }}
    >
      <FormField name="title" label="Title" error={titleProblem}>
        <Input id="taskTitle" value={title} onChange={(e) => setTitle(e.target.value)} autoFocus />
      </FormField>

      <div className="space-y-2">
        <Label htmlFor="taskDescription">Description (optional)</Label>
        <Textarea
          id="taskDescription"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          rows={3}
          aria-describedby="taskDescriptionHint"
        />
        <p id="taskDescriptionHint" className="text-xs text-muted-foreground">
          {MARKDOWN_HINT}
        </p>
        <MarkdownPreview text={description} />
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor="taskPriority">Priority</Label>
          <Select value={priority} onValueChange={setPriority}>
            <SelectTrigger id="taskPriority"><SelectValue /></SelectTrigger>
            <SelectContent>
              {['low', 'medium', 'high', 'urgent'].map((p) => (
                <SelectItem key={p} value={p}>{p}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-2">
          <Label htmlFor="taskType">Type</Label>
          <Select value={taskType} onValueChange={setTaskType}>
            <SelectTrigger id="taskType"><SelectValue /></SelectTrigger>
            <SelectContent>
              {['task', 'bug', 'story', 'epic', 'subtask'].map((t) => (
                <SelectItem key={t} value={t}>{t}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        {projects.length > 0 && (
          <div className="space-y-2">
            <Label htmlFor="taskProject">Project</Label>
            <Select value={projectId} onValueChange={setProjectId}>
              <SelectTrigger id="taskProject"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_PROJECT}>No project</SelectItem>
                {projects.map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name} <span className="font-mono text-xs text-muted-foreground">{p.key}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}

        <div className="space-y-2">
          <Label htmlFor="taskAssignee">Assignee</Label>
          <SearchSelect
            id="taskAssignee"
            value={assigneeId}
            onChange={setAssigneeId}
            options={assigneeOptions}
            searchPlaceholder="Search people"
          />
        </div>

        <FormField name="dueDate" label="Due date">
          <Input id="taskDueDate" type="date" value={dueDate} onChange={(e) => setDueDate(e.target.value)} />
        </FormField>
      </div>
    </FormDialog>
  );
}
