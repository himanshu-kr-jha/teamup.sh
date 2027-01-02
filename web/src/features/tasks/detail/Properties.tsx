import { Button, IconButton } from '@teamup/ui/button';
import { useMemo, useRef, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Calendar, ChevronDown, ChevronUp, Lock, X } from 'lucide-react';
import { tasksApi } from '@/shared/api/client';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@teamup/ui/select';
import { SearchSelect, usePersonOptions } from '@/shared/components/SearchSelect';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot, presenceWords } from '@/features/presence/PresenceDot';
import { usePresence } from '@/features/presence/usePresence';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { byName } from '@/shared/utils/peopleSearch';
import { cn, formatDate, formatRelativeTime } from '@/shared/utils/cn';
import { DANGER_TEXT, dayOf, dueLabel, endOfDueDay } from '../dueDate';
import { blockedOnWords } from '../BlockedOnDialog';
import { PRIORITY_TEXT } from '../PriorityIcon';
import { DevelopmentValue, useDevelopment } from './Development';
import { FollowersValue } from './Followers';
import { LabelsValue } from './Labels';
import { ProjectValue, useProjectChoices } from './Project';
import {
  AddLink,
  GHOST_VALUE,
  PlainValue,
  PRIORITIES,
  PRIORITY_LABEL,
  PriorityMark,
  PropertyRow,
  STATUSES,
  STATUS_LABEL,
  StatusMark,
  TASK_TYPES,
  TYPE_LABEL,
  type Priority,
  type Status,
  type TaskType,
} from './parts';
import type { TaskChange, TaskDetail } from './useTask';

/** A property a single key opens: S, P, A, D, L. */
export type ShortcutProperty = 'status' | 'priority' | 'assignee' | 'due' | 'labels';

export interface PropertiesProps {
  task: TaskDetail;
  update: (change: TaskChange) => void;
  saving: boolean;
  /** Which of the pickers that cannot be opened by a click is open, if any. */
  openPicker: ShortcutProperty | null;
  setOpenPicker: (which: ShortcutProperty | null) => void;
  /** Status Blocked, or a change to what it is blocked on: asks why first. */
  onBlock: () => void;
  /**
   * On a phone and in the quick look the panel starts folded to the status,
   * the assignee and the due date, the facts asked about most.
   */
  foldable?: boolean;
  expanded?: boolean;
  onExpandedChange?: (expanded: boolean) => void;
  /** The properties somebody changed since you last opened the task: status, assignee, due... */
  changed?: ReadonlySet<string>;
  /**
   * A phone's page: the status is a pill under the title, so the rows leave it
   * out, and the facts are plain rows with lines between them, not a card.
   * Folded, they show the assignee, priority, due date, labels and branch.
   */
  rows?: boolean;
}

/**
 * The task's facts as one compact list: a small muted name beside each value,
 * and each value changed where it is. It replaced six cards whose headings
 * were as large as the task's title.
 */
export function Properties({
  task,
  update,
  saving,
  openPicker,
  setOpenPicker,
  onBlock,
  foldable = false,
  expanded = true,
  onExpandedChange,
  changed,
  rows = false,
}: PropertiesProps) {
  const lit = (which: string) => !!changed?.has(which);
  const mayChange = task.can?.edit !== false;
  const development = useDevelopment(task);
  const projects = useProjectChoices(task.projectId);
  const showFolded = foldable && !expanded;

  const status = (
    <PropertyRow label="Status" testId="prop-status" key="status" changed={lit('status')}>
      <StatusValue
        status={task.status}
        disabled={!mayChange}
        open={openPicker === 'status'}
        onOpenChange={(o) => setOpenPicker(o ? 'status' : null)}
        onChange={(s) => (s === 'blocked' && task.status !== 'blocked' ? onBlock() : update({ status: s }))}
      />
    </PropertyRow>
  );
  const assignee = (
    <PropertyRow label="Assignee" testId="prop-assignee" key="assignee" changed={lit('assignee')}>
      <AssigneeValue task={task} large={rows} onChange={(assigneeId) => update({ assigneeId })} />
    </PropertyRow>
  );
  const due = (
    <PropertyRow label={rows ? 'Due' : 'Due date'} testId="prop-due" key="due" changed={lit('due')}>
      <DueValue dueDate={task.dueDate} status={task.status} mayChange={mayChange} saving={saving} onChange={(dueDate) => update({ dueDate })} />
    </PropertyRow>
  );

  const rest: ReactNode[] = [
    <PropertyRow label="Priority" testId="prop-priority" key="priority" changed={lit('priority')}>
      <PriorityValue
        words={rows}
        priority={task.priority}
        disabled={!mayChange}
        open={openPicker === 'priority'}
        onOpenChange={(o) => setOpenPicker(o ? 'priority' : null)}
        onChange={(priority) => update({ priority })}
      />
    </PropertyRow>,
    <PropertyRow label="Labels" testId="prop-labels" key="labels" changed={lit('labels')}>
      <LabelsValue
        taskId={task.id}
        labels={task.labels ?? []}
        open={openPicker === 'labels'}
        onOpenChange={(o) => setOpenPicker(o ? 'labels' : null)}
      />
    </PropertyRow>,
  ];
  const second: ReactNode[] = [];
  if (projects.show) {
    second.push(
      <PropertyRow label="Project" testId="prop-project" key="project" changed={lit('project')}>
        <ProjectValue taskId={task.id} taskKey={task.key} projectId={task.projectId} projectName={task.projectName} elsewhere={projects.elsewhere} all={projects.all} />
      </PropertyRow>
    );
  }
  second.push(
    <PropertyRow label="Type" testId="prop-type" key="type" changed={lit('type')}>
      <TypeValue type={task.taskType} disabled={!mayChange} onChange={(taskType) => update({ taskType })} />
    </PropertyRow>,
    <PropertyRow label="Reporter" testId="prop-reporter" key="reporter">
      <PlainValue className="flex-wrap gap-x-2 gap-y-0">
        <span className="inline-flex min-w-0 items-center gap-2">
          <PersonAvatar userId={task.reporterId} name={task.reporterName} className="h-5 w-5" fallbackClassName="text-tiny" decorative />
          <span className="truncate">{task.reporterName || 'Someone'}</span>
        </span>
        <span className="text-xs text-muted-foreground" title={new Date(task.createdAt).toLocaleString()}>
          created {formatRelativeTime(task.createdAt)}
        </span>
      </PlainValue>
    </PropertyRow>,
    <PropertyRow label="Followers" testId="prop-followers" key="followers">
      <FollowersValue taskId={task.id} />
    </PropertyRow>
  );
  const third: ReactNode[] = [];
  if (development.show) {
    third.push(
      <PropertyRow label="Development" testId="prop-development" key="development">
        <DevelopmentValue task={task} data={development} />
      </PropertyRow>
    );
  }
  if (task.status === 'blocked' || mayChange) {
    third.push(
      <PropertyRow label="Blocked on" testId="prop-blocked" key="blocked">
        <BlockedValue task={task} mayChange={mayChange} onBlock={onBlock} />
      </PropertyRow>
    );
  }
  const hiddenCount = rest.length + second.length + third.length;

  if (rows) {
    const branch = third.find((n) => (n as { key?: string }).key === 'development');
    const first = [assignee, ...rest.slice(0, 1), due, ...rest.slice(1), ...(branch ? [branch] : [])];
    const others = [...second, ...third.filter((n) => n !== branch)];
    return (
      <section aria-label="Details" className="text-foreground [&>div>div>span:first-child]:text-sm [&>div>div]:mx-0 [&>div>div]:min-h-12 [&>div>div]:grid-cols-[6.75rem_minmax(0,1fr)] [&>div>div]:items-center [&>div>div]:rounded-none [&>div>div]:border-b [&>div>div]:border-border [&>div>div]:px-0 [&>div>div]:py-1.5 [&>div>div>span:first-child]:pt-0" data-testid="task-properties">
        <div>{first}</div>
        {!showFolded && <div>{others}</div>}
        {foldable && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => onExpandedChange?.(!expanded)}
            aria-expanded={expanded}
            className="-mx-2 mt-1 gap-1 text-xs text-muted-foreground hover:text-foreground [&_svg]:size-3.5"
          >
            {expanded ? <ChevronUp className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />}
            {expanded ? 'Fewer details' : `All details (${others.length} more)`}
          </Button>
        )}
      </section>
    );
  }

  return (
    <section aria-label="Details" className="rounded-lg border border-border bg-card px-3 py-2 text-card-foreground" data-testid="task-properties">
      <div className="space-y-0.5">
        {status}
        {assignee}
        {due}
        {!showFolded && rest}
      </div>
      {!showFolded && (
        <>
          <Divider />
          <div className="space-y-0.5">{second}</div>
          {third.length > 0 && (
            <>
              <Divider />
              <div className="space-y-0.5">{third}</div>
            </>
          )}
        </>
      )}
      {foldable && (
        <Button
          variant="ghost"
          size="sm"
          onClick={() => onExpandedChange?.(!expanded)}
          aria-expanded={expanded}
          className="-mx-1 mt-1 w-[calc(100%+0.5rem)] gap-1 text-xs text-muted-foreground hover:text-foreground [&_svg]:size-3.5"
        >
          {expanded ? <ChevronUp className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />}
          {expanded ? 'Fewer details' : `All details (${hiddenCount} more)`}
        </Button>
      )}
    </section>
  );
}

function Divider() {
  return <div className="-mx-3 my-1.5 h-px bg-border" aria-hidden="true" />;
}

/** How a status pill is tinted: its own colour, quiet, with the word in the strong shade. */
const PILL_TONE: Record<Status, string> = {
  todo: 'border-border bg-muted text-foreground',
  in_progress: 'border-warning/40 bg-warning-subtle text-warning-subtle-foreground',
  in_review: 'border-info/40 bg-info-subtle text-info-subtle-foreground',
  blocked: 'border-destructive/40 bg-destructive-subtle text-destructive-subtle-foreground',
  done: 'border-success/40 bg-success-subtle text-success-subtle-foreground',
};

/**
 * The status as a pill under a phone page's title: the first thing somebody
 * looks for, and changed with one tap.
 */
export function StatusPill({
  task,
  update,
  onBlock,
  open,
  onOpenChange,
  changed = false,
}: {
  task: TaskDetail;
  update: (change: TaskChange) => void;
  onBlock: () => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  changed?: boolean;
}) {
  const status = task.status as Status;
  return (
    <div data-testid="status-pill" data-changed={changed ? '' : undefined}>
      <Select
        value={status}
        onValueChange={(v) => (v === 'blocked' && task.status !== 'blocked' ? onBlock() : update({ status: v as Status }))}
        open={open}
        onOpenChange={onOpenChange}
        disabled={task.can?.edit === false}
      >
        <SelectTrigger
          aria-label="Status"
          {...shortcutHint('task.status', 'Change the status')}
          className={cn(
            'h-9 w-auto gap-1.5 whitespace-nowrap rounded-full border px-3.5 text-sm font-semibold shadow-none disabled:opacity-100 [&>span]:!flex [&>svg:last-child]:size-3.5 [&>svg:last-child]:opacity-80',
            PILL_TONE[status]
          )}
        >
          <span className="flex items-center gap-1.5">
            <StatusMark status={status} className="text-current" />
            {STATUS_LABEL[status]}
          </span>
        </SelectTrigger>
        <SelectContent>
          {STATUSES.map((s) => (
            <SelectItem key={s} value={s}>
              <span className="flex items-center gap-2">
                <StatusMark status={s} />
                {STATUS_LABEL[s]}
              </span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {changed && <span className="sr-only">Status changed since you last looked</span>}
    </div>
  );
}

function StatusValue({
  status,
  disabled,
  open,
  onOpenChange,
  onChange,
}: {
  status: Status;
  disabled: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChange: (status: Status) => void;
}) {
  return (
    <Select value={status} onValueChange={(v) => onChange(v as Status)} open={open} onOpenChange={onOpenChange} disabled={disabled}>
      <SelectTrigger className={GHOST_VALUE} aria-label="Status" {...shortcutHint('task.status', 'Change the status')}>
        <span className="flex min-w-0 items-center gap-2">
          <StatusMark status={status} />
          <span className="truncate">{STATUS_LABEL[status]}</span>
        </span>
      </SelectTrigger>
      <SelectContent>
        {STATUSES.map((s) => (
          <SelectItem key={s} value={s}>
            <span className="flex items-center gap-2">
              <StatusMark status={s} />
              {STATUS_LABEL[s]}
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function PriorityValue({
  words = false,
  priority,
  disabled,
  open,
  onOpenChange,
  onChange,
}: {
  /** The coloured word alone, as a phone's page draws it; the list still has the bars. */
  words?: boolean;
  priority: Priority;
  disabled: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChange: (priority: Priority) => void;
}) {
  return (
    <Select value={priority} onValueChange={(v) => onChange(v as Priority)} open={open} onOpenChange={onOpenChange} disabled={disabled}>
      <SelectTrigger
        className={cn(GHOST_VALUE, words ? cn('font-semibold', PRIORITY_TEXT[priority]) : priority === 'urgent' && DANGER_TEXT)}
        aria-label="Priority"
        {...shortcutHint('task.priority', 'Change the priority')}
      >
        <span className="flex min-w-0 items-center gap-2">
          {!words && <PriorityMark priority={priority} />}
          <span className="truncate">{PRIORITY_LABEL[priority]}</span>
        </span>
      </SelectTrigger>
      <SelectContent>
        {PRIORITIES.map((p) => (
          <SelectItem key={p} value={p}>
            <span className="flex items-center gap-2">
              <PriorityMark priority={p} />
              {PRIORITY_LABEL[p]}
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function TypeValue({ type, disabled, onChange }: { type: TaskType; disabled: boolean; onChange: (type: TaskType) => void }) {
  return (
    <Select value={type} onValueChange={(v) => onChange(v as TaskType)} disabled={disabled}>
      <SelectTrigger className={GHOST_VALUE} aria-label="Type">
        <SelectValue>{TYPE_LABEL[type] ?? type}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {TASK_TYPES.map((t) => (
          <SelectItem key={t} value={t}>
            {TYPE_LABEL[t]}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function AssigneeValue({ task, onChange, large = false }: { task: TaskDetail; onChange: (assigneeId: string) => void; large?: boolean }) {
  // Only the people the org chart will actually accept. Offering everybody in
  // the organisation meant the picker could hand back a name the PATCH refuses.
  const { data } = useQuery({ queryKey: ['assignable-users'], queryFn: () => tasksApi.assignableUsers() });
  const members = useMemo(
    () => [...(data?.data ?? [])].map((m) => ({ id: m.userId, name: m.name, email: m.email })).sort(byName),
    [data]
  );
  const options = usePersonOptions(members);
  const presence = usePresence([task.assigneeId]).personOf(task.assigneeId);
  const mayReassign = task.can?.reassign !== false;

  const who = task.assigneeName ? (
    <span className="flex min-w-0 items-center gap-2" title={presence ? presenceWords(presence.status, presence.note, presence.until) : undefined}>
      <span className="relative inline-flex shrink-0">
        <PersonAvatar userId={task.assigneeId} name={task.assigneeName} src={task.assigneeAvatar} className={large ? 'size-[1.625rem]' : 'h-5 w-5'} fallbackClassName="text-tiny" />
        {presence && <PresenceDot status={presence.status} note={presence.note} className="absolute -bottom-0.5 -right-0.5 h-2 w-2 ring-card" />}
      </span>
      <span className="truncate" data-testid="task-assignee">{task.assigneeName}</span>
    </span>
  ) : null;
  // A dot alone is easy to miss, so being busy, away or on leave is said too.
  const status =
    task.assigneeName && presence && (presence.status !== 'available' || presence.note) ? (
      <p className="truncate pb-1 text-xs text-muted-foreground" data-testid="assignee-presence">
        {presenceWords(presence.status, presence.note, presence.until)}
      </p>
    ) : null;

  // Moving work off somebody needs authority over them, so a task held by an
  // organisation admin shows who has it and why it cannot be moved, rather
  // than a picker that 403s.
  if (!mayReassign) {
    return (
      <div className="min-w-0">
        <PlainValue>{who ?? <span className="text-muted-foreground">Nobody</span>}</PlainValue>
        {status}
        <p className="flex items-start gap-1 pb-1 text-xs text-muted-foreground">
          <Lock className="mt-[3px] h-3 w-3 shrink-0" aria-hidden="true" />
          <span>{task.can?.reason ? `Cannot be reassigned - ${task.can.reason}.` : 'Cannot be reassigned.'}</span>
        </p>
      </div>
    );
  }
  return (
    <div data-shortcut="assignee" {...shortcutHint('task.assign', task.assigneeName ? 'Reassign' : 'Assign someone')}>
      <SearchSelect
        value=""
        onChange={onChange}
        options={options}
        display={who ?? undefined}
        placeholder="Assign someone"
        searchPlaceholder="Search people"
        aria-label={task.assigneeName ? 'Reassign' : 'Assign someone'}
        className={cn(GHOST_VALUE, !who && 'text-muted-foreground')}
      />
      {status}
    </div>
  );
}

/**
 * A task's due date, which anybody who may edit the task can change or remove
 * at any time. The date is said once; picking it opens the browser's own
 * calendar, kept under it.
 */
function DueValue({
  dueDate,
  status,
  mayChange,
  saving,
  onChange,
}: {
  dueDate?: string;
  status: string;
  mayChange: boolean;
  saving: boolean;
  /** The instant to store, or null to remove the date. */
  onChange: (dueDate: string | null) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const label = dueLabel({ status, dueDate });
  const pick = () => {
    const el = input.current;
    if (!el) return;
    try {
      el.showPicker();
    } catch {
      el.focus();
    }
  };
  const shown = dueDate ? (
    <>
      <Calendar className={cn('h-3.5 w-3.5 shrink-0', !label?.overdue && 'text-muted-foreground')} aria-hidden="true" />
      <span data-testid="due-date" className="whitespace-nowrap">{formatDate(dueDate)}</span>
      {label?.overdue && (
        <span className="rounded bg-destructive-subtle px-1.5 py-px text-caption font-medium" data-testid="due-date-overdue">
          Overdue
        </span>
      )}
    </>
  ) : null;

  if (!mayChange) {
    return (
      <PlainValue className={cn(label?.overdue && DANGER_TEXT)}>
        {shown ?? <span className="text-muted-foreground">No due date</span>}
      </PlainValue>
    );
  }
  return (
    <div className="relative flex min-w-0 items-center gap-0.5" data-shortcut="due">
      {dueDate ? (
        <Button
          variant="ghost"
          onClick={pick}
          disabled={saving}
          className={cn(GHOST_VALUE, 'active:translate-y-0', label?.overdue && DANGER_TEXT)}
          {...shortcutHint('task.due', 'Change the due date')}
        >
          {shown}
        </Button>
      ) : (
        <AddLink onClick={pick} disabled={saving} {...shortcutHint('task.due', 'Add a due date')}>
          Add due date
        </AddLink>
      )}
      {dueDate && (
        <IconButton
          size="sm"
          label="Remove due date"
          disabled={saving}
          onClick={() => onChange(null)}
          className="size-6 shrink-0 text-muted-foreground opacity-60 hover:text-foreground hover:opacity-100 focus-visible:opacity-100 [&_svg]:size-3.5"
        >
          <X aria-hidden="true" />
        </IconButton>
      )}
      <input
        ref={input}
        // Keyed on the saved date so the picker shows what the server holds
        // after every save, including one made by somebody else.
        key={dueDate ?? 'none'}
        type="date"
        tabIndex={-1}
        aria-label={dueDate ? 'Change due date' : 'Set due date'}
        defaultValue={dueDate ? dayOf(dueDate) : ''}
        disabled={saving}
        className="pointer-events-none absolute bottom-0 left-0 h-px w-px opacity-0"
        onChange={(e) => {
          const day = e.target.value;
          if (day && (!dueDate || day !== dayOf(dueDate))) onChange(endOfDueDay(day));
        }}
      />
    </div>
  );
}

function BlockedValue({ task, mayChange, onBlock }: { task: TaskDetail; mayChange: boolean; onBlock: () => void }) {
  if (task.status !== 'blocked') {
    return <AddLink onClick={onBlock}>Blocked on</AddLink>;
  }
  const b = task.blockedOn;
  const words = b
    ? blockedOnWords({ note: b.note, who: b.user?.name, task: b.task ? `${b.task.key ? `${b.task.key} ` : ''}${b.task.title}` : null })
    : 'No reason given';
  return (
    <div className="flex min-w-0 items-start gap-1">
      {/* The padding outside the clamped text, or a third line shows half cut. */}
      <div className="min-w-0 flex-1 py-[0.4375rem]">
        <p className={cn('line-clamp-2 text-sm leading-[1.125rem]', DANGER_TEXT)} title={words}>
          {words}
        </p>
      </div>
      {mayChange && (
        <Button
          variant="ghost"
          size="sm"
          onClick={onBlock}
          className="mt-1 h-6 shrink-0 px-1.5 text-xs text-muted-foreground hover:text-foreground"
          aria-label="Change what it is blocked on"
        >
          Edit
        </Button>
      )}
    </div>
  );
}

/** The parts of the panel a folded view keeps: used to know where a key lands. */
export const FOLDED_PROPERTIES: ShortcutProperty[] = ['status', 'assignee', 'due'];
/** What a phone page's folded rows show: the pill has the status, the rows these. */
export const FOLDED_ROWS: string[] = ['status', 'assignee', 'priority', 'due', 'labels', 'development'];
