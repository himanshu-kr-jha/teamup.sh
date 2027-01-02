import { useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Bookmark, BookmarkCheck, ChevronLeft, EllipsisVertical, FileText, Link2, Maximize2, Pencil, SearchX, Trash2, X } from 'lucide-react';
import { EmptyState } from '@teamup/ui/empty-state';
import { TaskPageSkeleton } from '../TasksSkeleton';
import { tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { Button, IconButton } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { useToast } from '@teamup/ui/use-toast';
import { useSaveToggle } from '@/features/saved/useSaved';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutText } from '@/shared/shortcuts/catalogue';
import { useReadTaskWhileOpen } from '@/features/notifications/unreadTasks';
import { isNewSince, PROPERTY_OF_FIELD } from '@/features/notifications/taskNews';
import { useAuth } from '@/features/auth/AuthProvider';
import { cn } from '@/shared/utils/cn';
import { BlockedOnDialog } from '../BlockedOnDialog';
import { BlockerStrip } from './BlockerStrip';
import { CommentBar, Conversation, type ConversationHandle } from './Conversation';
import { Description, stillEditing } from './Description';
import { FOLDED_PROPERTIES, FOLDED_ROWS, Properties, StatusPill, type ShortcutProperty } from './Properties';
import { Kbd, TaskCrumb } from './parts';
import { useTaskQuery, useTaskRefresh, useTaskUpdate, type TaskDetail } from './useTask';
import { TaskSourceLine } from '@/features/mail/TaskSourceLine';

export type TaskBodyVariant = 'page' | 'peek';

/**
 * A task, whole: what it is and the conversation on the left, its facts in
 * one compact panel on the right. The same body is the task's page and its
 * quick look over the board, so the two never drift apart; the quick look is
 * one column, with the facts under the title.
 */
export function TaskBody({
  taskId,
  variant,
  onClose,
  peekHref,
}: {
  taskId: string;
  variant: TaskBodyVariant;
  /** The quick look's close. */
  onClose?: () => void;
  /** Where a task this one waits for opens, from the quick look: its own quick look. */
  peekHref?: (task: { id: string; key?: string }) => string;
}) {
  const { data: task, isLoading, isError } = useTaskQuery(taskId);
  // Esc closes a quick look still loading too; once loaded, the body's own Esc does.
  useShortcut('close', () => onClose?.(), { priority: 10, enabled: variant === 'peek' && !!onClose && (isLoading || !task || isError) });
  if (isLoading) {
    return (
      <div className="flex h-full flex-col">
        <BodyHeader variant={variant} onClose={onClose} />
        <TaskPageSkeleton />
      </div>
    );
  }
  if (!task || isError) {
    return (
      <div className="flex h-full flex-col">
        <BodyHeader variant={variant} onClose={onClose} />
        <div role="alert" className="flex flex-1 items-center justify-center">
          <EmptyState
            icon={<SearchX />}
            title="Task not found"
            actions={
              variant === 'peek' ? (
                <Button variant="outline" onClick={onClose}>
                  Close
                </Button>
              ) : (
                <Button asChild variant="outline">
                  <Link to="/tasks">Back to tasks</Link>
                </Button>
              )
            }
          >
            It may have been deleted, or it is in a project you cannot see.
          </EmptyState>
        </div>
      </div>
    );
  }
  return <LoadedBody task={task} variant={variant} onClose={onClose} peekHref={peekHref} />;
}

type Editing = null | 'title' | 'description';

function LoadedBody({
  task,
  variant,
  onClose,
  peekHref,
}: {
  task: TaskDetail;
  variant: TaskBodyVariant;
  onClose?: () => void;
  peekHref?: (task: { id: string; key?: string }) => string;
}) {
  const navigate = useNavigate();
  const toast = useToast();
  const queryClient = useQueryClient();
  const update = useTaskUpdate(task.id);
  const refresh = useTaskRefresh(task.id);
  const conversation = useRef<ConversationHandle>(null);
  const root = useRef<HTMLDivElement>(null);
  const editingFromMenu = useRef<'title' | 'description' | null>(null);
  const [editing, setEditing] = useState<Editing>(null);
  const [blocking, setBlocking] = useState(false);
  const [openPicker, setOpenPicker] = useState<ShortcutProperty | null>(null);
  const wide = useMediaQuery('(min-width: 1024px)') && variant === 'page';
  // A phone's page, as its board draws it: the status a pill under the title,
  // the facts as rows, and the comment box in a bar at the bottom.
  const narrowPage = !wide && variant === 'page';
  // Folded on a phone and in the quick look, where the description and the
  // conversation matter more than every fact.
  const [expanded, setExpanded] = useState(false);
  const foldable = !wide;

  // Opening a task is reading what you were told about it. What there was to
  // read is kept for this visit: the line above what is new, and the fields
  // lit up that somebody changed.
  const opened = useReadTaskWhileOpen(task.id);
  const since = opened?.since || null;
  const { user } = useAuth();
  const { data: activityData } = useQuery({
    queryKey: ['task-activities', task.id],
    queryFn: () => tasksApi.getActivities(task.id),
    enabled: !!since,
  });
  const changed = useMemo(() => {
    const out = new Set<string>();
    if (!opened) return out;
    const add = (field: string) => PROPERTY_OF_FIELD[field] && out.add(PROPERTY_OF_FIELD[field]);
    opened.fields.forEach(add);
    for (const a of (activityData?.data ?? []) as { field: string; userId?: string; createdAt: string }[]) {
      if (isNewSince(a, since, user?.id)) add(a.field);
    }
    return out;
  }, [opened, activityData, since, user?.id]);
  // A change to something the folded panel hides unfolds it, once, so it is seen.
  const [unfoldedForNews, setUnfoldedForNews] = useState(false);
  const foldedShows: string[] = narrowPage ? FOLDED_ROWS : FOLDED_PROPERTIES;
  if (!unfoldedForNews && foldable && [...changed].some((p) => !foldedShows.includes(p))) {
    setUnfoldedForNews(true);
    setExpanded(true);
  }
  const changesFirst = !!opened && opened.type !== 'task.comment' && opened.type !== 'task.mention' && changed.size > 0;

  const mayChange = task.can?.edit !== false;
  const mayDelete = task.can?.delete !== false;
  const mayReassign = task.can?.reassign !== false;

  const remove = useMutation({
    mutationFn: () => tasksApi.delete(task.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['tasks'] });
      queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      if (onClose) onClose();
      else navigate('/tasks');
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not delete that task.')),
  });

  /** A single key's property: unfolded first if the panel is folded and it is not showing. */
  const openProperty = (which: ShortcutProperty, how: 'state' | 'click') => {
    const hidden = foldable && !expanded && !foldedShows.includes(which);
    if (hidden) setExpanded(true);
    const go = () => {
      if (how === 'state') setOpenPicker(which);
      else {
        const target = root.current?.querySelector<HTMLElement>(
          `[data-shortcut="${which}"] button[role="combobox"], [data-shortcut="${which}"] > button`
        );
        target?.click();
      }
    };
    if (hidden) requestAnimationFrame(go);
    else go();
  };

  // Single keys, on the page and in the quick look. The engine never fires
  // them while somebody is typing or while a dialog or menu is open.
  const keys = { priority: variant === 'peek' ? 10 : 0 };
  useShortcut('task.status', () => openProperty('status', 'state'), { ...keys, enabled: mayChange });
  useShortcut('task.priority', () => openProperty('priority', 'state'), { ...keys, enabled: mayChange });
  useShortcut('task.assign', () => openProperty('assignee', 'click'), { ...keys, enabled: mayReassign });
  useShortcut('task.due', () => openProperty('due', 'click'), { ...keys, enabled: mayChange });
  useShortcut('task.labels', () => openProperty('labels', 'state'), keys);
  useShortcut('task.comment', () => conversation.current?.comment(), keys);
  useShortcut('task.edit', () => setEditing('description'), { ...keys, enabled: mayChange });
  useShortcut('close', () => onClose?.(), { priority: 10, enabled: variant === 'peek' && !!onClose && editing === null });

  const saveTitle = (value: string, leaving: boolean) => {
    if (value && value !== task.title) update.mutate({ title: value }, { onSuccess: () => leaving && setEditing(null) });
    else if (leaving) setEditing(null);
  };
  const saveDescription = (value: string, leaving: boolean) => {
    if (value !== (task.description ?? '')) update.mutate({ description: value }, { onSuccess: () => leaving && setEditing(null) });
    else if (leaving) setEditing(null);
  };

  const copyLink = () => {
    const url = `${window.location.origin}/tasks/${task.key ?? task.id}`;
    navigator.clipboard.writeText(url).then(
      () => toast.success('Link copied.'),
      () => toast.error('Could not copy the link.')
    );
  };

  const linkTo = peekHref ?? ((t: { id: string }) => `/tasks/${t.id}`);
  const blocker =
    task.status === 'blocked' ? (
      <BlockerStrip blockedOn={task.blockedOn} mayChange={mayChange} onChange={() => setBlocking(true)} linkTo={linkTo} />
    ) : null;

  const titleBlock = (
    <div className="min-w-0">
      {/* The page says where the task lives in its header; the quick look, over the board, above the title. */}
      {variant === 'peek' && <TaskCrumb projectName={task.projectName} taskKey={task.key} className="mb-1.5" />}
      {editing !== null ? (
        <Input
          defaultValue={task.title}
          className={cn('h-auto py-1 font-semibold', variant === 'peek' ? 'text-section' : 'text-page')}
          autoFocus={editing === 'title'}
          data-task-edit="title"
          aria-label="Title"
          // Commit on blur or Enter: firing per keystroke saved the first
          // character and closed the editor mid-word.
          onBlur={(e) => saveTitle(e.target.value.trim(), !stillEditing(e.relatedTarget))}
          onKeyDown={(e) => {
            if (e.key === 'Enter') e.currentTarget.blur();
            if (e.key === 'Escape') setEditing(null);
          }}
        />
      ) : (
        <h1
          className={cn(
            'break-anywhere font-semibold leading-tight',
            // A phone's page draws it bold, as its board does.
            variant === 'peek' ? 'text-section' : narrowPage ? 'text-page font-bold' : 'text-page',
            mayChange && 'cursor-text'
          )}
          onClick={() => {
            if (mayChange && !window.getSelection()?.toString()) setEditing('title');
          }}
          title={mayChange ? 'Click to rename' : undefined}
        >
          {task.title}
        </h1>
      )}
    </div>
  );

  const properties = (
    <Properties
      task={task}
      update={(change) => update.mutate(change)}
      saving={update.isPending}
      openPicker={openPicker}
      setOpenPicker={setOpenPicker}
      onBlock={() => setBlocking(true)}
      foldable={foldable}
      expanded={expanded}
      onExpandedChange={setExpanded}
      changed={changed}
      rows={narrowPage}
    />
  );
  const statusPill = narrowPage ? (
    <StatusPill
      task={task}
      update={(change) => update.mutate(change)}
      onBlock={() => setBlocking(true)}
      open={openPicker === 'status'}
      onOpenChange={(o) => setOpenPicker(o ? 'status' : null)}
      changed={changed.has('status')}
    />
  ) : null;
  // A task made from a mail says which, just above its description.
  const description = (
    <>
      <TaskSourceLine source={task.mailSource} />
      <Description
        text={task.description ?? ''}
        editing={editing !== null}
        focus={editing === 'description'}
        mayChange={mayChange}
        onEdit={() => setEditing('description')}
        onDone={saveDescription}
      />
    </>
  );
  const conversationEl = (
    <Conversation ref={conversation} taskId={task.id} taskKey={task.key} since={since} changesFirst={changesFirst} docked={narrowPage} />
  );

  let body: ReactNode;
  if (wide) {
    body = (
      <div className="mx-auto grid max-w-6xl grid-cols-[minmax(0,1fr)_18rem] items-start gap-8 xl:grid-cols-[minmax(0,1fr)_20rem] xl:gap-10">
        <div className="min-w-0 space-y-6">
          {blocker}
          {titleBlock}
          {description}
          {conversationEl}
        </div>
        <aside className="min-w-0" aria-label="Task details">
          {properties}
        </aside>
      </div>
    );
  } else if (variant === 'peek') {
    body = (
      <div className="space-y-5">
        {blocker}
        {titleBlock}
        {properties}
        {description}
        {conversationEl}
      </div>
    );
  } else {
    body = (
      <div className="mx-auto max-w-3xl">
        {blocker && <div className="mb-4">{blocker}</div>}
        {titleBlock}
        <div className="mt-3">{statusPill}</div>
        <div className="mt-3">{properties}</div>
        <div className="mt-4">{description}</div>
        <div className="mt-5">{conversationEl}</div>
      </div>
    );
  }

  return (
    <div ref={root} className="flex h-full min-h-0 flex-col bg-background" data-testid={variant === 'peek' ? 'quick-look-body' : 'task-page'}>
      <BlockedOnDialog
        open={blocking}
        onOpenChange={setBlocking}
        taskId={task.id}
        taskTitle={task.title}
        current={task.status === 'blocked' ? task.blockedOn : null}
        editing={task.status === 'blocked'}
        onSave={async (blockedOn) => {
          await tasksApi.update(task.id, task.status === 'blocked' ? { blockedOn } : { status: 'blocked', blockedOn });
          await refresh();
        }}
      />
      <BodyHeader
        variant={variant}
        onClose={onClose}
        task={task}
        onCopyLink={copyLink}
        actions={
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <IconButton label="Task actions">
                <EllipsisVertical aria-hidden="true" />
              </IconButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent
              align="end"
              className="w-60"
              // Picking Edit puts you in the box, not back on the menu's button.
              onCloseAutoFocus={(e) => {
                const which = editingFromMenu.current;
                if (which) {
                  // The box opened while the menu held the focus, so it is given it now.
                  e.preventDefault();
                  root.current?.querySelector<HTMLElement>(`[data-task-edit="${which}"]`)?.focus();
                }
                editingFromMenu.current = null;
              }}
            >
              {mayChange && (
                <>
                  <DropdownMenuItem
                    onSelect={() => {
                      editingFromMenu.current = 'title';
                      setEditing('title');
                    }}
                  >
                    <Pencil className="mr-2 h-4 w-4" aria-hidden="true" />
                    Edit title
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onSelect={() => {
                      editingFromMenu.current = 'description';
                      setEditing('description');
                    }}
                  >
                    <FileText className="mr-2 h-4 w-4" aria-hidden="true" />
                    Edit description
                    <Kbd className="ml-auto">{shortcutText('task.edit')}</Kbd>
                  </DropdownMenuItem>
                </>
              )}
              {/* The page has Copy link beside this menu; only the quick look needs it here. */}
              {variant === 'peek' && (
                <DropdownMenuItem onSelect={copyLink}>
                  <Link2 className="mr-2 h-4 w-4" aria-hidden="true" />
                  Copy link
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
              {mayDelete ? (
                <DropdownMenuItem
                  className="text-destructive focus:text-destructive"
                  onSelect={() => {
                    if (window.confirm('Delete this task?')) remove.mutate();
                  }}
                >
                  <Trash2 className="mr-2 h-4 w-4" aria-hidden="true" />
                  Delete
                </DropdownMenuItem>
              ) : (
                // Said where deleting is tried, not as a note over the whole task.
                <DropdownMenuItem disabled className="items-start" data-testid="delete-refused">
                  <Trash2 className="mr-2 mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                  <span className="min-w-0">
                    <span className="block">Delete</span>
                    <span className="block text-xs">You cannot delete it - {task.can?.reason ?? 'it is not yours to remove'}.</span>
                  </span>
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        }
      />
      <div data-testid="task-scroll" className={cn('min-h-0 flex-1 overflow-auto', variant === 'peek' ? 'px-4 py-4 sm:px-5' : 'px-4 py-5 md:px-6 md:py-6')}>
        {body}
      </div>
      {narrowPage && <CommentBar taskId={task.id} onAttach={() => conversation.current?.comment()} />}
    </div>
  );
}

/** Save for later on the task's page: onto the person's own Saved, in Activity. */
function SaveTaskButton({ task }: { task: TaskDetail }) {
  const { saved, toggle } = useSaveToggle({ kind: 'task', itemId: task.id, label: `${task.key} ${task.title}` });
  return (
    <IconButton label={saved ? 'Remove from Saved' : 'Save for later'} aria-pressed={saved} className={saved ? 'text-primary' : undefined} onClick={() => void toggle()}>
      {saved ? <BookmarkCheck aria-hidden="true" /> : <Bookmark aria-hidden="true" />}
    </IconButton>
  );
}

function BodyHeader({
  variant,
  onClose,
  task,
  actions,
  onCopyLink,
}: {
  variant: TaskBodyVariant;
  onClose?: () => void;
  task?: TaskDetail;
  actions?: ReactNode;
  onCopyLink?: () => void;
}) {
  const navigate = useNavigate();
  if (variant === 'peek') {
    return (
      <div className="flex h-12 shrink-0 items-center gap-1 border-b border-border px-2 sm:px-3">
        <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="Close quick look" title={`Close (${shortcutText('close')})`} onClick={onClose}>
          <X className="h-5 w-5" />
        </Button>
        <span className="ml-1 flex min-w-0 items-center gap-2 text-sm text-muted-foreground">
          <span className="font-medium text-foreground">Quick look</span>
          <Kbd className="hidden sm:inline-flex">{shortcutText('task.peek')}</Kbd>
        </span>
        <div className="flex-1" />
        {task && (
          <Button asChild variant="ghost" size="sm" className="h-9 gap-1.5 px-2.5">
            <Link to={`/tasks/${task.id}`} title="Open the full page">
              <Maximize2 className="h-4 w-4" aria-hidden="true" />
              <span className="hidden sm:inline">Open</span>
            </Link>
          </Button>
        )}
        {actions}
      </div>
    );
  }
  return (
    <div className="flex h-12 shrink-0 items-center gap-1 border-b border-border px-2 md:px-4">
      <IconButton label="Back" onClick={() => navigate(-1)}>
        <ChevronLeft aria-hidden="true" />
      </IconButton>
      {task && <TaskCrumb projectName={task.projectName} taskKey={task.key} className="ml-1 min-w-0 flex-1 font-semibold" />}
      <div className="ml-auto flex shrink-0 items-center gap-1">
        {task && <SaveTaskButton task={task} />}
        {task && onCopyLink && (
          <IconButton label="Copy link" onClick={onCopyLink}>
            <Link2 aria-hidden="true" />
          </IconButton>
        )}
        {actions}
      </div>
    </div>
  );
}
