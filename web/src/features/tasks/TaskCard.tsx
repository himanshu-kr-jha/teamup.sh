import { useId, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Calendar, Check, EllipsisVertical, Lock } from 'lucide-react';
import { previewText } from '@/shared/richText/format';
import { Button } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuShortcut, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { QuickLookMenuItem } from './detail/QuickLook';
import { cn } from '@/shared/utils/cn';
import { NEWS_EDGE, TaskNewsMark, useHasNews } from '@/features/notifications/TaskNewsMark';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot } from '@/features/presence/PresenceDot';
import type { usePresence } from '@/features/presence/usePresence';
import { shortcutText } from '@/shared/shortcuts/catalogue';
import type { BlockedOn } from '@/shared/types/dashboard';
import type { TaskAbilities } from './abilities';
import { blockedOnWords } from './BlockedOnDialog';
import { MINE_WORDS, ownKinds, type Mine } from './boardFilters';
import { PRIORITY_WORDS, STATUSES, type BoardDisplay, type CardField, type Priority } from './boardState';
import { DANGER_TEXT, dueLabel } from './dueDate';
import { LabelBadge } from './LabelBadge';
import { gestureOf, HOLD_MS, swipeDone, type Gesture } from './phoneGestures';
import { PriorityIcon } from './PriorityIcon';

export { PriorityIcon };

export interface BoardTask {
  id: string;
  key?: string;
  title: string;
  description: string;
  status: 'todo' | 'in_progress' | 'in_review' | 'done' | 'blocked';
  priority: Priority;
  taskType: 'task' | 'bug' | 'story' | 'epic' | 'subtask';
  assigneeId?: string;
  assigneeName?: string;
  assigneeAvatar?: string;
  dueDate?: string;
  labels: { id?: string; name: string; color: string }[];
  projectId?: string;
  projectName?: string;
  createdAt: string;
  updatedAt: string;
  position?: number;
  /** What this caller may do to it, worked out by the server. */
  can?: TaskAbilities;
  /** How it is the caller's: assigned to them, created by them, followed. */
  mine?: Mine[];
  /** What it is blocked on, when it is blocked. */
  blockedOn?: BlockedOn;
}

/**
 * What a card says about being yours. 'own': on a board of everybody's work,
 * yours is striped and tinted, and says how it is yours in words (a stripe
 * alone is no help to a screen reader or to somebody who cannot tell the
 * tint). 'how': on My tasks with all of yours, each says how. 'none': My tasks
 * narrowed to one kind, where saying it again on every card is noise.
 */
export type CardMarks = 'own' | 'how' | 'none';

export function PriorityMark({ priority, className, word = true }: { priority: Priority; className?: string; word?: boolean }) {
  return (
    <span
      className={cn('inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-xs text-muted-foreground', className)}
      title={word ? undefined : `${PRIORITY_WORDS[priority]} priority`}
      data-testid="task-priority"
    >
      <PriorityIcon priority={priority} />
      {word ? PRIORITY_WORDS[priority] : <span className="sr-only">{PRIORITY_WORDS[priority]} priority</span>}
    </span>
  );
}

// Yours, on a board of everybody's: a 4px primary stripe inside the left edge,
// drawn over the padding so nothing on the card moves, and a primary tint laid
// over the opaque card colour so the column never shows through. 4% in light
// mode keeps the muted text above 4.5:1; dark mode needs 12% to be seen.
export const OWN_CARD = cn(
  'relative overflow-hidden',
  "before:absolute before:inset-y-0 before:left-0 before:w-1 before:bg-primary before:content-['']",
  'bg-[linear-gradient(hsl(var(--primary)/0.04),hsl(var(--primary)/0.04))]',
  'dark:bg-[linear-gradient(hsl(var(--primary)/0.12),hsl(var(--primary)/0.12))]'
);

/** The labels worth a card's room: two, and how many more. */
export function cardLabels(task: Pick<BoardTask, 'labels'>, max = 2) {
  return { shown: task.labels.slice(0, max), more: Math.max(0, task.labels.length - max) };
}

/** The task type, unless it is "task" or a label already says it ("bug" twice). */
export function typeWorthShowing(task: Pick<BoardTask, 'taskType' | 'labels'>): string | null {
  if (task.taskType === 'task') return null;
  return task.labels.some((l) => l.name.trim().toLowerCase() === task.taskType) ? null : task.taskType;
}

export function TaskActions({
  task,
  onUpdate,
  className,
  open,
  onOpenChange,
  onSelectSeveral,
}: {
  task: BoardTask;
  onUpdate: (data: { id: string; data: { status: string } }) => void;
  className?: string;
  /** Opened from outside too: a press and hold on a phone's row. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Starts picking several tasks, this one first: a phone's way to the bar. */
  onSelectSeveral?: () => void;
}) {
  return (
    <DropdownMenu open={open} onOpenChange={onOpenChange}>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className={cn('h-7 w-7 shrink-0 text-muted-foreground', className)}
          aria-label="Task actions"
          // Pressing the menu must open the menu, not pick the card up.
          onPointerDown={(e) => e.stopPropagation()}
          onKeyDown={(e) => e.stopPropagation()}
        >
          <EllipsisVertical className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {STATUSES.filter((c) => c.id !== task.status).map((c) => (
          <DropdownMenuItem key={c.id} disabled={task.can?.edit === false} onSelect={() => onUpdate({ id: task.id, data: { status: c.id } })}>
            {c.id === 'blocked' ? 'Mark Blocked' : c.id === 'done' ? 'Mark Done' : `Move to ${c.title}`}
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        {onSelectSeveral && <DropdownMenuItem onSelect={onSelectSeveral}>Select several</DropdownMenuItem>}
        <QuickLookMenuItem task={task} />
        <DropdownMenuItem asChild>
          <Link to={`/tasks/${task.id}`}>
            Open
            <DropdownMenuShortcut>{shortcutText('board.open')}</DropdownMenuShortcut>
          </Link>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/**
 * A card on the board: what somebody needs to pick the next task, and no
 * more. The column already says the status, so the card does not; anything
 * else is a choice in Display.
 */
export function TaskCard({
  task,
  onUpdate,
  marks = 'none',
  presence,
  display,
}: {
  task: BoardTask;
  onUpdate: (data: { id: string; data: { status: string } }) => void;
  marks?: CardMarks;
  /** The one roster the board reads, so no card asks for it again. */
  presence?: ReturnType<typeof usePresence>;
  display: Pick<BoardDisplay, 'size' | 'fields'>;
}) {
  const has = (f: CardField) => display.fields.includes(f);
  const compact = display.size === 'compact';
  const assignee = presence?.personOf(task.assigneeId);
  const own = marks === 'own' ? ownKinds(task.mine) : [];
  // On My tasks every card is yours, and most are assigned to you: only the other ways need saying.
  const how: Mine[] = marks === 'own' ? own : marks === 'how' ? (task.mine ?? []).filter((m) => m !== 'assigned') : [];
  const howId = useId();
  const due = has('due') ? dueLabel(task) : null;
  const { shown, more } = cardLabels(task, compact ? 1 : 2);
  const type = has('type') ? typeWorthShowing(task) : null;
  const locked = task.can?.edit === false;
  const news = useHasNews(task.id);
  // A card that says how it is yours gives that line to the words, and the
  // priority keeps its coloured dot (its word in the tooltip and for screen
  // readers): in a narrow column both cut each other to "As…" and "Hi…".
  const priority = has('priority') ? (
    <PriorityMark priority={task.priority} word={!compact && how.length === 0} />
  ) : null;

  const avatar =
    has('assignee') && task.assigneeName ? (
      <span className="relative inline-flex shrink-0" title={task.assigneeName} data-testid="task-assignee">
        <PersonAvatar
          userId={task.assigneeId}
          name={task.assigneeName}
          className={compact ? 'h-5 w-5' : 'h-6 w-6'}
          fallbackClassName={cn('text-tiny', own.length > 0 && 'text-foreground')}
          decorative
        />
        <span className="sr-only">Assigned to {task.assigneeName}</span>
        {/* The avatar is decorative, so the dot carries the label. */}
        {assignee && <PresenceDot status={assignee.status} note={assignee.note} className="absolute -bottom-0.5 -right-0.5 h-2 w-2 ring-card" />}
      </span>
    ) : null;

  const dueText = due ? (
    <span className={cn('inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-xs tabular-nums text-muted-foreground', due.overdue && DANGER_TEXT)} data-testid="task-due">
      {!compact && <Calendar className="h-3 w-3" aria-hidden />}
      {due.text}
    </span>
  ) : null;

  const title = (
    <Link
      to={`/tasks/${task.id}`}
      className={cn('min-w-0 break-anywhere text-sm font-medium leading-snug hover:underline', compact ? 'truncate' : 'line-clamp-3')}
      aria-describedby={how.length > 0 ? howId : undefined}
      // Enter on the link opens the task; it must not reach the card.
      onKeyDown={(e) => e.stopPropagation()}
      tabIndex={-1}
    >
      {task.title}
    </Link>
  );

  const keyLine: ReactNode = (
    <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
      {task.key && <span className="shrink-0 tabular-nums">{task.key}</span>}
      {locked && (
        <span className="inline-flex shrink-0" title="You cannot change this task">
          <Lock className="h-3 w-3" aria-hidden />
          <span className="sr-only">You cannot change this task</span>
        </span>
      )}
      {type && <span className="shrink-0 rounded border border-border px-1 text-caption capitalize leading-4">{type}</span>}
      {how.length > 0 && (
        <span id={howId} className="min-w-0 truncate" data-testid="task-mine">
          {how.map((m) => MINE_WORDS[m]).join(', ')}
        </span>
      )}
    </span>
  );

  if (compact) {
    return (
      <div
        data-testid="task-card"
        data-task-id={task.id}
        className={cn('group rounded-md border border-border bg-card px-2.5 py-2 shadow-sm transition-shadow hover:shadow', own.length > 0 && OWN_CARD, news && NEWS_EDGE)}
      >
        <div className="flex min-w-0 items-center gap-2">
          {priority}
          {task.key && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{task.key}</span>}
          {title}
          <TaskNewsMark taskId={task.id} className="max-w-[8.5rem] shrink-0" />
          <span className="ml-auto flex shrink-0 items-center gap-2">
            {dueText}
            {avatar}
          </span>
        </div>
        {task.status === 'blocked' && <BlockedLine task={task} className="mt-1 line-clamp-1" />}
      </div>
    );
  }

  const facts = shown.length > 0 || more > 0 || (has('project') && task.projectName) || dueText || avatar;
  return (
    <div
      data-testid="task-card"
      data-task-id={task.id}
      className={cn('group relative rounded-lg border border-border bg-card p-3 shadow-sm transition-shadow hover:shadow-md', own.length > 0 && OWN_CARD, news && NEWS_EDGE)}
    >
      {/* What happened, first: it is why the card is at the top of its column. */}
      <TaskNewsMark taskId={task.id} className="mb-1.5 flex w-fit" />
      <div className="flex min-w-0 items-center justify-between gap-2">
        {keyLine}
        <span className="flex shrink-0 items-center gap-1">
          {priority}
          {/* On a phone always there; on a computer it comes over the corner on
              hover or focus, so a hidden button takes none of the key line's room. */}
          <TaskActions
            task={task}
            onUpdate={onUpdate}
           
            className="-my-1 -mr-1.5 md:absolute md:right-2.5 md:top-2 md:my-0 md:mr-0 md:bg-card md:[@media(hover:hover)]:opacity-0 md:shadow-sm md:focus-visible:opacity-100 md:group-focus-within:opacity-100 md:group-hover:opacity-100 md:data-[state=open]:opacity-100"
          />
        </span>
      </div>
      <div className="mt-1 flex">{title}</div>
      {task.status === 'blocked' && <BlockedLine task={task} className="mt-1.5 line-clamp-2" />}
      {has('description') && task.description && (
        <p className="mt-1.5 line-clamp-2 break-anywhere text-xs text-muted-foreground">{previewText(task.description)}</p>
      )}
      {facts && (
        // Each fact is its own piece with a gap: a long date and a long
        // project name used to run together ("Overdue DecData Platform").
        // The labels and the rest wrap onto two lines rather than squeeze:
        // squeezed, a label shrank to its coloured dot alone.
        <div className="mt-2.5 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5" data-testid="task-footer">
          <span className="flex min-w-0 max-w-full items-center gap-1">
            {has('labels') &&
              shown.map((label) => <LabelBadge key={label.name} name={label.name} color={label.color} className="min-w-[3rem] max-w-[7.5rem] px-1.5 text-caption" />)}
            {has('labels') && more > 0 && (
              <span className="shrink-0 text-caption text-muted-foreground" title={task.labels.slice(2).map((l) => l.name).join(', ')}>
                +{more}
              </span>
            )}
            {has('project') && task.projectName && (
              <span className="min-w-0 truncate text-xs text-muted-foreground" title={task.projectName} data-testid="task-project">
                {task.projectName}
              </span>
            )}
          </span>
          <span className="ml-auto flex shrink-0 items-center gap-2">
            {dueText}
            {avatar}
          </span>
        </div>
      )}
    </div>
  );
}

const PRIORITY_TEXT: Record<Priority, string> = {
  urgent: 'text-destructive',
  high: 'text-warning',
  medium: 'text-muted-foreground',
  low: 'text-muted-foreground',
};

/**
 * A task on a phone, as a row of the list rather than a card: the title,
 * then its priority in words, key and due date on one line, and the
 * assignee's picture on the right. Swiping it right marks it done; pressing
 * and holding opens its menu, where its status changes. The menu's button is
 * there for a keyboard and a screen reader, out of sight until it has focus.
 */
export function PhoneTaskRow({
  task,
  onUpdate,
  marks = 'none',
  presence,
  display,
  selection,
}: {
  task: BoardTask;
  onUpdate: (data: { id: string; data: { status: string } }) => void;
  marks?: CardMarks;
  presence?: ReturnType<typeof usePresence>;
  display: Pick<BoardDisplay, 'size' | 'fields'>;
  /**
   * Picking several tasks for the bar: started from the row's menu; while
   * picking, a tap or a hold picks the row rather than opening it.
   */
  selection?: { selecting: boolean; selected: boolean; onToggle: () => void; onStart: () => void };
}) {
  const has = (f: CardField) => display.fields.includes(f);
  const selecting = !!selection?.selecting;
  const own = marks === 'own' ? ownKinds(task.mine) : [];
  const how: Mine[] = marks === 'own' ? own : marks === 'how' ? (task.mine ?? []).filter((m) => m !== 'assigned') : [];
  const due = has('due') ? dueLabel(task) : null;
  const assignee = presence?.personOf(task.assigneeId);
  const news = useHasNews(task.id);
  const [menuOpen, setMenuOpen] = useState(false);
  const [dx, setDx] = useState(0);
  const finger = useRef<{ x: number; y: number; t: number; gesture: Gesture; timer: number } | null>(null);
  const swallowClick = useRef(false);
  const canSwipe = !selecting && task.status !== 'done' && task.can?.edit !== false;
  const stop = () => {
    if (finger.current) window.clearTimeout(finger.current.timer);
    finger.current = null;
  };

  return (
    <div
      className="relative overflow-hidden touch-pan-y select-none [-webkit-touch-callout:none]"
      data-testid="phone-row"
      onPointerDown={(e) => {
        // Its menu is drawn elsewhere in the page but is still this row's child to React.
        if (e.pointerType === 'mouse' || e.button !== 0 || !e.currentTarget.contains(e.target as Node)) return;
        const timer = window.setTimeout(() => {
          const f = finger.current;
          if (!f || f.gesture !== 'pending') return;
          f.gesture = 'hold';
          swallowClick.current = true;
          if (selecting) selection?.onToggle();
          else setMenuOpen(true);
        }, HOLD_MS);
        finger.current = { x: e.clientX, y: e.clientY, t: e.timeStamp, gesture: 'pending', timer };
      }}
      onPointerMove={(e) => {
        const f = finger.current;
        if (!f) return;
        const moved = e.clientX - f.x;
        if (f.gesture === 'pending') {
          const g = gestureOf({ dx: moved, dy: e.clientY - f.y, ms: e.timeStamp - f.t });
          if (g === 'pending') return;
          window.clearTimeout(f.timer);
          f.gesture = g === 'swipe' && !canSwipe ? 'scroll' : g;
          if (f.gesture === 'swipe') e.currentTarget.setPointerCapture?.(e.pointerId);
        }
        if (f.gesture === 'swipe') setDx(Math.max(0, moved));
      }}
      onPointerUp={(e) => {
        const f = finger.current;
        // The click a lifted finger makes is the gesture's, not a tap; none may come, so it is only waited for briefly.
        if (f?.gesture === 'hold') window.setTimeout(() => (swallowClick.current = false), 400);
        if (f?.gesture === 'swipe') {
          swallowClick.current = true;
          window.setTimeout(() => (swallowClick.current = false), 400);
          if (swipeDone(e.clientX - f.x, e.currentTarget.offsetWidth)) onUpdate({ id: task.id, data: { status: 'done' } });
        }
        setDx(0);
        stop();
      }}
      onPointerCancel={() => {
        setDx(0);
        stop();
      }}
      onClickCapture={(e) => {
        if (!e.currentTarget.contains(e.target as Node)) return;
        if (swallowClick.current) {
          swallowClick.current = false;
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        // While picking, a tap picks; the box does that itself.
        if (selecting && !(e.target as HTMLElement).closest('input[type="checkbox"]')) {
          e.preventDefault();
          e.stopPropagation();
          selection?.onToggle();
        }
      }}
      // A long press on a link would open the phone's own link menu over ours.
      onContextMenu={(e) => e.currentTarget.contains(e.target as Node) && (e.nativeEvent as PointerEvent).pointerType !== 'mouse' && e.preventDefault()}
    >
      {dx > 0 && (
        <div className="absolute inset-0 flex items-center gap-2 bg-success pl-4 text-sm font-semibold text-success-foreground" aria-hidden="true">
          <Check className="size-5" />
          Done
        </div>
      )}
      <div
        data-testid="task-card"
        data-task-id={task.id}
        style={dx ? { transform: `translateX(${dx}px)` } : undefined}
        className={cn(
          'group relative flex min-h-[4.125rem] items-center gap-3 border-b border-border bg-background py-3 transition-transform',
          dx && 'transition-none',
          own.length > 0 && cn(OWN_CARD, 'pl-3'),
          news && 'bg-warning-subtle/40',
          selection?.selected && 'bg-primary-subtle/60'
        )}
      >
        {selecting && (
          <input
            type="checkbox"
            className="size-5 shrink-0 rounded border-border accent-primary"
            checked={!!selection?.selected}
            onChange={() => selection?.onToggle()}
            aria-label={`Select ${task.key ? `${task.key} ` : ''}${task.title}`}
            data-testid="task-select"
          />
        )}
        <div className="min-w-0 flex-1">
          <TaskNewsMark taskId={task.id} className="mb-1 flex w-fit" />
          <Link
            to={`/tasks/${task.id}`}
            tabIndex={-1}
            draggable={false}
            onKeyDown={(e) => e.stopPropagation()}
            className="line-clamp-2 break-anywhere text-body font-medium leading-snug"
          >
            {task.title}
          </Link>
          <p className="mt-0.5 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-caption text-muted-foreground" data-testid="task-meta">
            {has('priority') && (
              <span className={cn('font-semibold', PRIORITY_TEXT[task.priority])} data-testid="task-priority">
                {PRIORITY_WORDS[task.priority]}
              </span>
            )}
            {task.key && <span className="tabular-nums">{task.key}</span>}
            {due && (
              <span className={cn('whitespace-nowrap tabular-nums', due.overdue && DANGER_TEXT)} data-testid="task-due">
                {due.text}
              </span>
            )}
            {how.length > 0 && <span data-testid="task-mine">{how.map((m) => MINE_WORDS[m]).join(', ')}</span>}
          </p>
          {task.status === 'blocked' && <BlockedLine task={task} className="mt-0.5 line-clamp-1" />}
        </div>
        {has('assignee') && task.assigneeName && (
          <span className="relative inline-flex shrink-0" title={task.assigneeName} data-testid="task-assignee">
            <PersonAvatar userId={task.assigneeId} name={task.assigneeName} className="h-7 w-7" fallbackClassName="text-tiny" decorative />
            <span className="sr-only">Assigned to {task.assigneeName}</span>
            {assignee && <PresenceDot status={assignee.status} note={assignee.note} className="absolute -bottom-0.5 -right-0.5 h-2 w-2 ring-background" />}
          </span>
        )}
        <TaskActions
          task={task}
          onUpdate={onUpdate}
          open={menuOpen}
          onOpenChange={setMenuOpen}
          onSelectSeveral={selection && !selecting ? selection.onStart : undefined}
          className="pointer-events-none absolute right-0 top-1/2 size-9 -translate-y-1/2 bg-background opacity-0 focus-visible:pointer-events-auto focus-visible:opacity-100 data-[state=open]:opacity-0"
        />
      </div>
    </div>
  );
}

function BlockedLine({ task, className }: { task: BoardTask; className?: string }) {
  return (
    <p className={cn('break-anywhere text-xs', DANGER_TEXT, className)} data-testid="task-blocked-on">
      Blocked on: {blockedOnWords({ note: task.blockedOn?.note, who: task.blockedOn?.user?.name, task: task.blockedOn?.task?.title })}
    </p>
  );
}
