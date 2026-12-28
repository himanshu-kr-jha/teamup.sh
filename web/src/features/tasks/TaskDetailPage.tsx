import { useState, useEffect, useMemo, useRef } from 'react';
import { RichText, MarkdownPreview, MARKDOWN_HINT } from '@/shared/richText/RichText';
import { previewText } from '@/shared/richText/format';
import { Link, useParams, useNavigate } from 'react-router-dom';
import { ChevronLeft, Calendar, MessageSquare, EllipsisVertical, UserPlus, RotateCcwClock, Paperclip, Plus, HardDrive, Upload } from 'lucide-react';
import { DriveFilePicker } from '@/features/drive/DriveFilePicker';
import { driveApi, type DriveItem } from '@/features/drive/api';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Textarea } from '@/shared/components/ui/textarea';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Badge } from '@/shared/components/ui/badge';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, DropdownMenuSeparator } from '@/shared/components/ui/dropdown-menu';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { formatRelativeTime, formatDate } from '@/shared/utils/cn';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { tasksApi, filesApi, orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { FormDialog } from '@/shared/components/FormDialog';
import { useAuth } from '@/features/auth/AuthProvider';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { AttachmentChip } from '@/features/files/AttachmentChip';
import { ImageGallery } from '@/features/files/ImageGallery';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { refreshStorage, storageApi } from '@/features/storage/api';
import { MentionTextarea } from '@/features/chat/MentionTextarea';
import { MessageText } from '@/features/chat/MentionUI';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot, presenceWords } from '@/features/presence/PresenceDot';
import { usePresence } from '@/features/presence/usePresence';
import { DevelopmentCard } from './DevelopmentCard';
import { ProjectCard } from './ProjectCard';
import { LabelBadge } from './LabelBadge';
import { MAX_LABEL, colorFor, existingLabel } from './labels';
import { ShowMoreButton, useShowMore } from '@/shared/components/ShowMore';
import { PeoplePicker, addEach, addLabel } from '@/shared/components/PeoplePicker';
import { SearchSelect, usePersonOptions } from '@/shared/components/SearchSelect';
import { byName } from '@/shared/utils/peopleSearch';
import { useUpload } from '@/features/files/useUpload';
import { StagedFiles, type StagedFile } from '@/features/files/StagedFiles';
import { pastedAttachments } from '@/features/files/pasted';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropOverlay } from '@/features/files/DropOverlay';
import { cn } from '@/shared/utils/cn';
import { restrictionNote, type TaskAbilities } from './abilities';
import { useReadTaskWhileOpen } from '@/features/notifications/unreadTasks';
import { activityLine } from './activityText';
import { DANGER_TEXT, dayOf, dueLabel, endOfDueDay } from './dueDate';
import { BlockedOnDialog } from './BlockedOnDialog';
import type { BlockedOn } from '@/shared/types/dashboard';
import { liveTaskQuery } from './liveQuery';
import { CreateTaskDialog } from './CreateTaskDialog';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';

interface Task {
  id: string;
  title: string;
  key?: string;
  description: string;
  status: 'todo' | 'in_progress' | 'in_review' | 'done' | 'blocked';
  priority: 'low' | 'medium' | 'high' | 'urgent';
  taskType: 'task' | 'bug' | 'story' | 'epic' | 'subtask';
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
}

const statusColors = {
  todo: 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200',
  in_progress: 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200',
  in_review: 'bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200',
  done: 'bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200',
  blocked: 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200',
};

const priorityColors = {
  low: 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200',
  medium: 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200',
  high: 'bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200',
  urgent: 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200',
};

const statuses = ['todo', 'in_progress', 'in_review', 'done', 'blocked'] as const;
const priorities = ['low', 'medium', 'high', 'urgent'] as const;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * A task, by its id or by its key: a link written PHO-12 in a comment or a
 * pull request opens it too, and lands on its usual address.
 */
export function TaskDetailPage() {
  const { taskId } = useParams<{ taskId: string }>();
  if (taskId && !UUID.test(taskId)) return <TaskByKey taskKey={taskId} />;
  return <TaskDetailView />;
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

function TaskDetailView() {
  const { taskId } = useParams<{ taskId: string }>();
  // Only the people the org chart will actually accept. Offering everybody in
  // the organisation meant the picker could hand back a name the PATCH refuses.
  const { data: membersData } = useQuery({
    queryKey: ['assignable-users'],
    queryFn: () => tasksApi.assignableUsers(),
  });
  const members = useMemo(
    () => [...(membersData?.data ?? [])].map((m) => ({ id: m.userId, name: m.name, email: m.email })).sort(byName),
    [membersData]
  );
  const assigneeOptions = usePersonOptions(members);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const toast = useToast();
  const { on } = useWebSocket();
  const [editing, setEditing] = useState(false);
  const [showCommentForm, setShowCommentForm] = useState(false);
  const [statusOpen, setStatusOpen] = useState(false);
  const [blockingOpen, setBlockingOpen] = useState(false);
  const [commentText, setCommentText] = useState('');
  // Uploaded but not yet posted, so a file arrives with the words that explain
  // it rather than on its own the moment it finishes uploading.
  const [staged, setStaged] = useState<StagedFile[]>([]);
  const commentFileRef = useRef<HTMLInputElement>(null);
  const {
    upload,
    progress: uploadProgress,
    error: uploadError,
    refusal: uploadRefusal,
    refusalKind: uploadRefusalKind,
    clearRefusal,
  } = useUpload('tasks', taskId ?? '');
  /** Uploads one file after another, each with its own progress, and stages them for the comment. */
  const attachToComment = async (files: File[]) => {
    for (const file of files) {
      const uploaded = await upload(file);
      if (uploaded) setStaged((all) => [...all, { ...uploaded, local: file }]);
    }
  };

  const { data: taskResponse, isLoading } = useQuery({
    queryKey: ['task', taskId],
    queryFn: () => tasksApi.get(taskId!),
    enabled: !!taskId,
    ...liveTaskQuery,
  });

  const task = taskResponse?.data;
  const assigneePresence = usePresence().personOf(task?.assigneeId);
  // Opening a task is reading what you were told about it.
  useReadTaskWhileOpen(task?.id);

  const updateTaskMutation = useMutation({
    mutationFn: (data: Partial<Omit<Task, 'blockedOn'>>) => tasksApi.update(taskId!, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['task', taskId] });
      // ['tasks'] covers the board, My tasks and the calendar's due entries;
      // the dashboard holds the scrum table and the overdue counts.
      queryClient.invalidateQueries({ queryKey: ['tasks'] });
      queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not update that task.')),
  });

  const deleteTaskMutation = useMutation({
    mutationFn: () => tasksApi.delete(taskId!),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['tasks'] });
      navigate('/tasks');
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not delete that task.')),
  });

  const addCommentMutation = useMutation({
    mutationFn: ({ content, attachmentIds }: { content: string; attachmentIds: string[] }) =>
      tasksApi.addComment(taskId!, content, attachmentIds),
    onSuccess: () => {
      // The comment list is its own query; invalidating only the task left the
      // new comment invisible, so posting looked like it had failed.
      queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
      queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
      setCommentText('');
      setStaged([]);
      setShowCommentForm(false);
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not post that comment.')),
  });

  // The comment box's From Drive: each file chosen goes as a copy, in a comment of its own.
  const [attachingFromDrive, setAttachingFromDrive] = useState(false);
  const attachFromDrive = async (items: DriveItem[]) => {
    for (const item of items) await driveApi.attach(item.id, taskId!);
    setAttachingFromDrive(false);
    queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
    queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
    refreshStorage(queryClient);
  };

  // A comment somebody else leaves appears where you are, rather than waiting
  // for you to reload the page you are already reading.
  useEffect(() => {
    return on('task.comment', (msg) => {
      if ((msg.payload as any)?.taskId !== taskId) return;
      queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
      queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
    });
  }, [on, taskId, queryClient]);

  useEffect(() => {
    if (uploadError) toast.error(uploadError);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [uploadError]);

  // Files dragged onto the comments are attached to a comment, as Attach would:
  // the comment box opens if it is not open, and they wait there to be posted.
  const dropQueue = useRef<Promise<void>>(Promise.resolve());
  const commentDrop = useFileDrop({
    enabled: !!taskId,
    onFiles: (files) => {
      setShowCommentForm(true);
      dropQueue.current = dropQueue.current.then(() => attachToComment(files));
    },
  });

  if (isLoading) {
    return <div className="flex h-full items-center justify-center">Loading...</div>;
  }

  if (!task) {
    return <div className="flex h-full items-center justify-center">Task not found</div>;
  }

  const handleStatusChange = (status: typeof statuses[number]) => {
    // Blocked asks what it is blocked on first.
    if (status === 'blocked' && task.status !== 'blocked') {
      setBlockingOpen(true);
      return;
    }
    updateTaskMutation.mutate({ status });
  };

  const handlePriorityChange = (priority: typeof priorities[number]) => {
    updateTaskMutation.mutate({ priority });
  };

  // The board already told the caller what they may do here; the detail page
  // has to draw the same answer rather than offering a Delete that 403s.
  // Absent means an older server that did not say, and the old behaviour —
  // offer it and let the API decide — is the safe fallback.
  const mayDelete = task.can?.delete !== false;
  const mayReassign = task.can?.reassign !== false;
  const mayChange = task.can?.edit !== false;
  const restriction = restrictionNote(task.can);

  return (
    <div className="flex h-full flex-col bg-background">
      <BlockedOnDialog
        open={blockingOpen}
        onOpenChange={setBlockingOpen}
        taskId={task.id}
        taskTitle={task.title}
        current={task.status === 'blocked' ? task.blockedOn : null}
        editing={task.status === 'blocked'}
        onSave={async (blockedOn) => {
          await tasksApi.update(task.id, task.status === 'blocked' ? { blockedOn } : { status: 'blocked', blockedOn });
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ['task', taskId] }),
            queryClient.invalidateQueries({ queryKey: ['tasks'] }),
            queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] }),
          ]);
        }}
      />
      <TaskShortcuts
        task={task}
        onEdit={() => setEditing(true)}
        onStatus={() => setStatusOpen(true)}
        onAssign={(assigneeId) =>
          updateTaskMutation.mutate({ assigneeId } as Partial<Task>, { onSuccess: () => toast.success('Assigned to you.') })
        }
        onComment={() => {
          // Open, the box takes the focus itself; already open, it is given it.
          if (showCommentForm) document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Comment"]')?.focus();
          else setShowCommentForm(true);
        }}
      />
      {/* Header */}
      <div className="flex h-16 items-center justify-between px-4 md:px-6 border-b border-border">
        <Button variant="ghost" size="icon" aria-label="Back" onClick={() => navigate(-1)}>
          <ChevronLeft className="h-5 w-5" />
        </Button>
        <div className="flex-1" />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label="Task actions">
              <EllipsisVertical className="h-5 w-5" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem onSelect={() => setEditing(true)}>
              Edit
              <kbd className="ml-auto pl-4 font-sans text-xs text-muted-foreground">E</kbd>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            {mayDelete ? (
              <DropdownMenuItem
                className="text-destructive"
                onSelect={() => {
                  if (window.confirm('Delete this task?')) deleteTaskMutation.mutate();
                }}
              >
                Delete
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem disabled>
                Delete - {task.can?.reason ?? 'not yours to remove'}
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {isLoading ? (
        <div className="flex-1 items-center justify-center">Loading...</div>
      ) : (
        <div className="flex-1 overflow-auto p-4 md:p-6">
          <div className="mx-auto max-w-6xl space-y-6">
            {/* Main task info */}
            <div className="flex min-w-0 flex-col gap-6 md:flex-row md:items-start">
              <div className="min-w-0 flex-1 space-y-4">
                {/* On a phone the status and priority go under the title: beside it they
                    squeezed it to a few letters a line. */}
                {/* The title and the two pickers share a row only once the main column is
                    wide enough. Beside the side panel on a tablet the pickers' 288px left
                    the title a few letters wide, one broken word per line. */}
                <div className="flex min-w-0 flex-col gap-3 2xl:flex-row 2xl:items-start 2xl:justify-between 2xl:gap-4">
                  <div className="min-w-0 flex-1">
                    {editing ? (
                      <Input
                        defaultValue={task.title}
                        className="text-2xl font-bold"
                        autoFocus
                        // Commit on blur or Enter: firing per keystroke saved
                        // the first character and closed the editor mid-word.
                        data-task-edit
                        aria-label="Title"
                        onBlur={(e) => {
                          const value = e.target.value.trim();
                          // Moving on to the description is still editing.
                          const leaving = !stillEditing(e.relatedTarget);
                          if (value && value !== task.title) {
                            updateTaskMutation.mutate({ title: value }, { onSuccess: () => leaving && setEditing(false) });
                          } else if (leaving) setEditing(false);
                        }}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') e.currentTarget.blur();
                          if (e.key === 'Escape') setEditing(false);
                        }}
                      />
                    ) : (
                      <h1 className="break-anywhere text-2xl font-bold">{task.title}</h1>
                    )}
                    {task.key && (
                      <p className="mt-1 flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                        <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs font-medium" data-testid="task-key">{task.key}</span>
                        {task.projectName && <span>{task.projectName}</span>}
                      </p>
                    )}
                    {restriction && (
                      <p className="mt-2 rounded-md border border-dashed border-border bg-muted/40 px-3 py-2 text-sm text-muted-foreground">
                        {restriction}
                      </p>
                    )}
                  </div>
                  <div className="flex w-full items-center gap-2 sm:max-w-sm 2xl:w-auto 2xl:max-w-none 2xl:shrink-0">
                    <Select value={task.status} onValueChange={handleStatusChange} open={statusOpen} onOpenChange={setStatusOpen}>
                      <SelectTrigger
                        className="min-w-0 flex-1 2xl:w-[140px] 2xl:flex-none"
                        aria-label="Status"
                        {...shortcutHint('task.status', 'Change the status')}
                      >
                        <SelectValue placeholder="Status" />
                      </SelectTrigger>
                      <SelectContent>
                        {statuses.map(s => (
                          <SelectItem key={s} value={s}>{s.replace('_', ' ')}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Select value={task.priority} onValueChange={handlePriorityChange}>
                      <SelectTrigger className="min-w-0 flex-1 2xl:w-[140px] 2xl:flex-none" aria-label="Priority">
                        <SelectValue placeholder="Priority" />
                      </SelectTrigger>
                      <SelectContent>
                        {priorities.map(p => (
                          <SelectItem key={p} value={p}>{p}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                {/* Description */}
                <div className="space-y-2">
                  <label className="text-sm font-medium">Description</label>
                  {editing ? (
                    <DescriptionEditor
                      initial={task.description ?? ''}
                      onDone={(value, leaving) => {
                        if (value !== (task.description ?? '')) {
                          updateTaskMutation.mutate({ description: value }, { onSuccess: () => leaving && setEditing(false) });
                        } else if (leaving) setEditing(false);
                      }}
                    />
                  ) : task.description ? (
                    <RichText text={task.description} flavor="markdown" className="text-sm leading-relaxed" data-testid="task-description" />
                  ) : (
                    <p className="text-sm text-muted-foreground">No description</p>
                  )}
                </div>

                {/* Metadata */}
                <div className="flex flex-wrap items-center gap-3 pt-4 border-t border-border">
                  <Badge variant="secondary" className={statusColors[task.status]}>
                    {task.status.replace('_', ' ')}
                  </Badge>
                  <Badge variant="secondary" className={priorityColors[task.priority]}>
                    {task.priority}
                  </Badge>
                  <Badge variant="outline">{task.taskType}</Badge>
                  {task.labels.map((label) => (
                    <LabelBadge key={label.name} name={label.name} color={label.color} />
                  ))}
                </div>

                {task.status === 'blocked' && (
                  <BlockedOnPanel blockedOn={task.blockedOn} mayChange={mayChange} onChange={() => setBlockingOpen(true)} />
                )}

                {/* What was done for it in GitHub, under what it is. */}
                {task.key && <DevelopmentCard taskId={taskId!} taskKey={task.key} title={task.title} projectId={task.projectId} />}
              </div>

              {/* Sidebar */}
              <div className="w-full md:w-80 space-y-6">
                {/* Assignee */}
                <Card>
                  <CardHeader>
                    <CardTitle>Assignee</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-3">
                    {task.assigneeName && (
                      <div className="flex items-center gap-3">
                        <span className="relative inline-flex shrink-0">
                          <PersonAvatar
                            userId={task.assigneeId}
                            name={task.assigneeName}
                            src={task.assigneeAvatar}
                            className="h-10 w-10"
                            fallbackClassName="bg-primary/10 text-sm font-medium text-primary"
                          />
                          {assigneePresence && (
                            <PresenceDot
                              status={assigneePresence.status}
                              note={assigneePresence.note}
                              className="absolute -bottom-0.5 -right-0.5 ring-card"
                            />
                          )}
                        </span>
                        <div className="min-w-0">
                          <p className="break-anywhere font-medium">{task.assigneeName}</p>
                          {/* A dot alone is easy to miss, so the status is said too. */}
                          <p className="break-anywhere text-sm text-muted-foreground">
                            {assigneePresence
                              ? presenceWords(assigneePresence.status, assigneePresence.note, assigneePresence.until)
                              : 'Assignee'}
                          </p>
                        </div>
                      </div>
                    )}
                    {/* Moving work off somebody needs authority over them, so a
                        task held by an organisation admin shows who has it and
                        why it cannot be moved, rather than a picker that 403s. */}
                    {mayReassign ? (
                      <SearchSelect
                        value=""
                        onChange={(v) => updateTaskMutation.mutate({ assigneeId: v } as any)}
                        options={assigneeOptions}
                        placeholder={task.assigneeName ? 'Reassign' : 'Assign someone'}
                        searchPlaceholder="Search people"
                        aria-label={task.assigneeName ? 'Reassign' : 'Assign someone'}
                      />
                    ) : (
                      <p className="text-sm text-muted-foreground">
                        {task.can?.reason
                          ? `Cannot be reassigned — ${task.can.reason}.`
                          : 'Cannot be reassigned.'}
                      </p>
                    )}
                  </CardContent>
                </Card>

                {/* Due Date */}
                <Card>
                  <CardHeader>
                    <CardTitle>Due Date</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <DueDateField
                      dueDate={task.dueDate}
                      status={task.status}
                      mayChange={mayChange}
                      saving={updateTaskMutation.isPending}
                      onChange={(dueDate) => updateTaskMutation.mutate({ dueDate } as any)}
                    />
                  </CardContent>
                </Card>

                <LabelsCard taskId={taskId!} labels={task.labels ?? []} />
                <WatchersCard taskId={taskId!} />

                {/* Reporter */}
                <Card>
                  <CardHeader>
                    <CardTitle>Reporter</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <div className="flex items-center gap-3">
                      <PersonAvatar userId={task.reporterId} name={task.reporterName} />
                      <div>
                        <p className="font-medium">{task.reporterName}</p>
                        <p className="text-sm text-muted-foreground">Created {formatRelativeTime(task.createdAt)}</p>
                      </div>
                    </div>
                  </CardContent>
                </Card>

                {/* Project, and moving it into one */}
                <ProjectCard taskId={taskId!} taskKey={task.key} projectId={task.projectId} projectName={task.projectName} />
              </div>
            </div>

            {/* Comments */}
            <Card className="relative" {...commentDrop.zoneProps} data-testid="task-comments">
              <DropOverlay
                show={commentDrop.dragging}
                label={`Drop to attach to your comment on ${task.key || 'this task'}`}
                testId="task-comment-drop"
              />
              <CardHeader className="flex flex-row items-center justify-between">
                <CardTitle>Comments</CardTitle>
                <Button variant="ghost" size="sm" onClick={() => setShowCommentForm(true)} {...shortcutHint('task.comment', 'Write a comment')}>
                  <MessageSquare className="mr-2 h-4 w-4" />
                  Add Comment
                </Button>
              </CardHeader>
              <CardContent>
                {showCommentForm && (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      if (!commentText.trim() && staged.length === 0) return;
                      addCommentMutation.mutate({
                        content: commentText,
                        attachmentIds: staged.map((f) => f.id),
                      });
                    }}
                    className="mb-4 space-y-3"
                  >
                    <MentionTextarea
                      value={commentText}
                      onValueChange={setCommentText}
                      onPaste={(e) => {
                        // A screenshot on the clipboard is attached to the comment.
                        const files = pastedAttachments(e.clipboardData);
                        if (files.length === 0) return;
                        e.preventDefault();
                        void attachToComment(files);
                      }}
                      placeholder="Write a comment… Type @ to mention someone."
                      aria-label="Comment"
                      rows={3}
                      autoFocus
                    />

                    {uploadRefusal && <UploadRefusal text={uploadRefusal} kind={uploadRefusalKind} onDismiss={clearRefusal} />}

                    <StagedFiles
                      sendWord="Post comment"
                      files={staged}
                      onRemove={(file) => {
                        setStaged((all) => all.filter((f) => f.id !== file.id));
                        filesApi.discard(file.id).catch(() => {
                          // The sweep collects it either way.
                        });
                      }}
                    />

                    <input
                      ref={commentFileRef}
                      type="file"
                      multiple
                      className="hidden"
                      aria-label="Attach files to this comment"
                      onChange={async (e) => {
                        const files = Array.from(e.target.files ?? []);
                        e.target.value = '';
                        await attachToComment(files);
                      }}
                    />

                    <div className="flex flex-wrap justify-end gap-2">
                      <DropdownMenu modal={false}>
                        <DropdownMenuTrigger asChild>
                          <Button type="button" variant="outline" className="mr-auto" disabled={uploadProgress !== null}>
                            {uploadProgress !== null ? (
                              <span className="text-xs font-medium">{uploadProgress}%</span>
                            ) : (
                              <>
                                <Paperclip className="mr-2 h-4 w-4" />
                                Attach
                              </>
                            )}
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="start">
                          <DropdownMenuItem onSelect={() => commentFileRef.current?.click()}>
                            <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
                            From this device
                          </DropdownMenuItem>
                          <DropdownMenuItem onSelect={() => setAttachingFromDrive(true)}>
                            <HardDrive className="mr-2 h-4 w-4" aria-hidden="true" />
                            From Drive
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                      {attachingFromDrive && (
                        <DriveFilePicker
                          title="Attach from Drive"
                          actionLabel="Attach"
                          verb="Attaches"
                          onClose={() => setAttachingFromDrive(false)}
                          onPick={attachFromDrive}
                        />
                      )}
                      <Button variant="outline" type="button" onClick={() => setShowCommentForm(false)}>
                        Cancel
                      </Button>
                      <Button
                        type="submit"
                        disabled={
                          (!commentText.trim() && staged.length === 0) || addCommentMutation.isPending
                        }
                      >
                        {addCommentMutation.isPending ? 'Posting…' : 'Post comment'}
                      </Button>
                    </div>
                  </form>
                )}

                <CommentList taskId={taskId!} />
              </CardContent>
            </Card>

            {/* Activity */}
            <Card>
              <CardHeader>
                <CardTitle>Activity</CardTitle>
              </CardHeader>
              <CardContent>
                <ActivityList taskId={taskId!} />
              </CardContent>
            </Card>
          </div>
        </div>
      )}
    </div>
  );
}


// Labels sort tasks into kinds that cut across projects and people, such as
// "bug" or "frontend", and the board can be narrowed to one. A label is made by
// typing its name here; one the organization already has is offered instead.
/**
 * A task's single keys: C for a new task, E to edit, A to take it, S for its
 * status and M to comment. Each is bound only when the server says the action
 * is allowed, so a key never offers what a button would not.
 */
function TaskShortcuts({
  task,
  onEdit,
  onStatus,
  onAssign,
  onComment,
}: {
  task: Task;
  onEdit: () => void;
  onStatus: () => void;
  onAssign: (userId: string) => void;
  onComment: () => void;
}) {
  const { user } = useAuth();
  const [creating, setCreating] = useState(false);
  const mayEdit = task.can?.edit !== false;
  useShortcut('task.new', () => setCreating(true));
  useShortcut('task.edit', onEdit, { enabled: mayEdit });
  useShortcut('task.status', onStatus, { enabled: mayEdit });
  useShortcut(
    'task.assign',
    () => {
      if (!user || task.assigneeId === user.id) return false;
      onAssign(user.id);
    },
    { enabled: task.can?.reassign !== false }
  );
  useShortcut('task.comment', onComment);
  return <CreateTaskDialog open={creating} onOpenChange={setCreating} />;
}

function LabelsCard({ taskId, labels }: { taskId: string; labels: { id: string; name: string; color: string }[] }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data } = useQuery({ queryKey: ['labels'], queryFn: () => tasksApi.listLabels() });
  const all = (data?.data ?? []) as { id: string; name: string; color: string }[];
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: ['task', taskId] });
    queryClient.invalidateQueries({ queryKey: ['tasks'] });
    queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
  };

  const attach = async (labelId: string) => {
    setBusy(true);
    try {
      await tasksApi.addLabel(taskId, labelId);
      setText('');
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not add that label.'));
    } finally {
      setBusy(false);
    }
  };

  const detach = async (labelId: string) => {
    try {
      await tasksApi.removeLabel(taskId, labelId);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that label.'));
    }
  };

  const name = text.trim();
  const known = name ? existingLabel(all, name) : undefined;
  const onTask = (id: string) => labels.some((x) => x.id === id);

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
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not make that label.'));
    } finally {
      setBusy(false);
    }
  };

  const suggestions = all
    .filter((l) => !onTask(l.id) && l.name.toLowerCase().includes(name.toLowerCase()))
    .slice(0, 8);
  const offerNew = !!name && !known;

  return (
    <Card>
      <CardHeader><CardTitle>Labels</CardTitle></CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap gap-1.5" aria-label="Labels on this task">
          {labels.length === 0 && <span className="text-sm text-muted-foreground">None yet.</span>}
          {labels.map((l) => (
            <LabelBadge key={l.id} name={l.name} color={l.color}>
              <button
                type="button"
                onClick={() => detach(l.id)}
                aria-label={`Remove ${l.name}`}
                className="-mr-1 rounded-full px-1 leading-none text-muted-foreground hover:bg-accent hover:text-foreground"
              >
                ×
              </button>
            </LabelBadge>
          ))}
        </div>
        <div className="relative">
          <Input
            value={text}
            disabled={busy}
            placeholder={all.length ? 'Add a label, or type a new one' : 'Type a label, such as bug'}
            aria-label="Add a label"
            onFocus={() => setOpen(true)}
            onBlur={() => window.setTimeout(() => setOpen(false), 150)}
            onChange={(e) => {
              setText(e.target.value);
              setOpen(true);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                void addTyped();
              } else if (e.key === 'Escape') {
                setText('');
                setOpen(false);
              }
            }}
            className="h-9"
          />
          {open && (suggestions.length > 0 || offerNew) && (
            <ul
              aria-label="Labels to add"
              className="absolute left-0 right-0 top-full z-20 mt-1 max-h-60 overflow-y-auto rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-md"
            >
              {suggestions.map((l) => (
                <li key={l.id}>
                  <button
                    type="button"
                    className="flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm hover:bg-accent"
                    onMouseDown={(e) => e.preventDefault()}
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
                    onMouseDown={(e) => e.preventDefault()}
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
        </div>
        <p className="text-xs text-muted-foreground">
          Labels sort tasks into kinds, such as bug or frontend. The board can show only the tasks with one.
        </p>
      </CardContent>
    </Card>
  );
}

/** Comments were posted but never displayed, so the page always read
 *  "No comments yet" no matter how many you left. */
function CommentList({ taskId }: { taskId: string }) {
  const { user } = useAuth();
  const queryClient = useQueryClient();
  const { data, isLoading } = useQuery({
    queryKey: ['task-comments', taskId],
    queryFn: () => tasksApi.listComments(taskId),
  });
  // Whoever posted a file can take it back; the comment stays, and everybody
  // else on the task is told through task.comment, which reads the list again.
  const removeFile = async (attachmentId: string) => {
    await storageApi.removeFile(attachmentId);
    await queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
    refreshStorage(queryClient);
  };
  const comments = data?.data ?? [];
  // The newest few; the rest are a click away, above them.
  const more = useShowMore<any>(comments, 5, 'end');

  if (isLoading) return <p className="py-4 text-sm text-muted-foreground">Loading comments…</p>;
  if (comments.length === 0) {
    return <p className="py-8 text-center text-muted-foreground">No comments yet. Be the first to comment!</p>;
  }

  return (
    <div className="space-y-2">
      <ShowMoreButton state={more} noun={['comment', 'comments']} earlier />
      {/* The comments' pictures, stepped through in one viewer, oldest first. */}
      <ImageGallery>
      <ul className="space-y-4">
      {more.visible.map((comment: any) => (
        <li key={comment.id} className="flex gap-3">
          <PersonAvatar userId={comment.userId} name={comment.userName} fallbackClassName="bg-primary/10 font-medium text-primary" />
          <div className="min-w-0 flex-1">
            <p className="text-sm">
              <span className="font-medium">{comment.userName || 'Someone'}</span>{' '}
              {comment.viaApiKey && <ViaKey name={comment.viaApiKey} />}
              <span className="text-muted-foreground">{formatRelativeTime(comment.createdAt)}</span>
            </p>
            {comment.content && (
              <div className="text-sm">
                <MessageText content={comment.content} isOwn={false} flavor="markdown" />
              </div>
            )}
            {comment.attachments?.length > 0 && (
              <div className={cn('flex flex-wrap gap-2', comment.content && 'mt-2')}>
                {comment.attachments.map((a: any) => (
                  <AttachmentChip
                    key={a.id}
                    attachment={a}
                    onRemove={comment.userId === user?.id && !a.removed ? () => removeFile(a.id) : undefined}
                    saveTo={!a.removed ? { kind: 'tasks', id: a.id } : undefined}
                    from={{ name: comment.userName, at: comment.createdAt, mine: comment.userId === user?.id }}
                  />
                ))}
              </div>
            )}
          </div>
        </li>
      ))}
      </ul>
      </ImageGallery>
    </div>
  );
}

/** Said after the person's name when they did it with one of their API keys, an agent or a script. */
function ViaKey({ name }: { name: string }) {
  return (
    <span className="text-muted-foreground" data-testid="via-api-key">
      via API key &lsquo;<span className="break-anywhere">{name}</span>&rsquo;{' '}
    </span>
  );
}

/** The task's history. Every field change is already recorded server-side;
 *  the page just never asked for it. */
const SOURCES: Record<string, string> = { github: 'GitHub', bitbucket: 'Bitbucket' };

function ActivityList({ taskId }: { taskId: string }) {
  const { data, isLoading } = useQuery({
    queryKey: ['task-activities', taskId],
    queryFn: () => tasksApi.getActivities(taskId),
  });
  const activities = data?.data ?? [];
  // The latest few changes; the rest are a click away, below them.
  const more = useShowMore<any>(activities, 5);
  // Whoever a task was handed to, by name: everybody in the organization.
  const { data: usersData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const nameOf = (id: string) => (usersData?.data as { id: string; name: string }[] | undefined)?.find((u) => u.id === id)?.name;

  if (isLoading) return <p className="py-4 text-sm text-muted-foreground">Loading history…</p>;
  if (activities.length === 0) {
    return <p className="py-8 text-center text-muted-foreground">Nothing has changed yet.</p>;
  }

  return (
    <div className="space-y-2">
      <ul className="space-y-3">
      {more.visible.map((a: any) => (
        <li key={a.id} className="flex items-start gap-3 text-sm">
          <RotateCcwClock className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0 flex-1">
            <p className="break-anywhere">
              <span className="font-medium">
                {a.source ? (a.userName ? `${a.userName}, through ${SOURCES[a.source] ?? a.source},` : SOURCES[a.source] ?? a.source) : a.userName || 'Someone'}
              </span>{' '}
              {a.viaApiKey && <ViaKey name={a.viaApiKey} />}
              {a.source ? (
                <>
                  moved it to <span className="text-muted-foreground">{activityLine(a, nameOf).to}</span>
                </>
              ) : (
                (() => {
                  const line = activityLine(a, nameOf);
                  if (a.field === 'comment') {
                    return (
                      <>
                        {line.verb}
                        {line.to ? <span className="text-muted-foreground">: {shorten(previewText(line.to))}</span> : null}
                      </>
                    );
                  }
                  return (
                    <>
                      {line.verb}
                      {line.from ? <> from <span className="text-muted-foreground">{shorten(written(a.field, line.from))}</span></> : null}
                      {line.to ? <> to <span className="text-muted-foreground">{shorten(written(a.field, line.to))}</span></> : null}
                    </>
                  );
                })()
              )}
            </p>
            <p className="text-xs text-muted-foreground">{formatRelativeTime(a.createdAt)}</p>
          </div>
        </li>
      ))}
      </ul>
      <ShowMoreButton state={more} noun={['change', 'changes']} />
    </div>
  );
}

/**
 * As much of a changed value as belongs in a one-line history entry.
 *
 * The whole value was printed, so changing a comment put the entire comment in
 * the history twice — once as it was and once as it now is. Long enough to
 * recognise which change this was, short enough to stay one line.
 */
function shorten(value: string): string {
  const flat = String(value).replace(/\s+/g, ' ').trim();
  return flat.length > 60 ? flat.slice(0, 60) + '…' : flat;
}

/** Who is on this task. Anybody can put themselves on it; putting somebody
 *  else on it follows the same org chart as assigning them work. */
function WatchersCard({ taskId }: { taskId: string }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { user } = useAuth();
  const [adding, setAdding] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);

  const { data } = useQuery({
    queryKey: ['task-watchers', taskId],
    queryFn: () => tasksApi.listWatchers(taskId),
  });
  // Putting somebody else on a task follows the same org chart as assigning
  // them work, so the picker offers the same list — the whole organisation
  // included people the POST would refuse.
  const { data: usersData } = useQuery({
    queryKey: ['assignable-users'],
    queryFn: () => tasksApi.assignableUsers(),
  });

  const watchers = data?.data ?? [];
  const addable = usersData?.data ?? [];
  const following = watchers.some((w: any) => w.userId === user?.id);
  const candidates = addable.filter((u: any) => !watchers.some((w: any) => w.userId === u.userId));

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['task-watchers', taskId] });

  const toggle = async () => {
    try {
      if (following) await tasksApi.removeWatcher(taskId, user!.id);
      else await tasksApi.addWatcher(taskId, user!.id);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not change what you follow.'));
    }
  };

  const remove = async (userId: string) => {
    try {
      await tasksApi.removeWatcher(taskId, userId);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove them.'));
    }
  };

  return (
    <>
      <Card>
        <CardHeader className="flex flex-row items-center justify-between space-y-0">
          <CardTitle>Members</CardTitle>
          <Button variant="ghost" size="sm" onClick={() => setAdding(true)}>
            <UserPlus className="mr-2 h-4 w-4" />
            Add
          </Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {watchers.length === 0 && <p className="text-sm text-muted-foreground">Nobody is on this task yet.</p>}
          <ul className="space-y-1">
            {watchers.map((w: any) => (
              <li key={w.userId} className="flex items-center justify-between gap-2 text-sm">
                <span className="flex min-w-0 items-center gap-2">
                  <PersonAvatar userId={w.userId} name={w.name} className="h-6 w-6" fallbackClassName="text-[10px]" />
                  <span className="truncate">{w.name}</span>
                </span>
                <button
                  onClick={() => remove(w.userId)}
                  aria-label={`Remove ${w.name}`}
                  className="shrink-0 text-muted-foreground hover:text-foreground"
                >
                  ×
                </button>
              </li>
            ))}
          </ul>
          <Button variant="outline" size="sm" className="w-full" onClick={toggle}>
            {following ? 'Stop following' : 'Follow this task'}
          </Button>
        </CardContent>
      </Card>

      <FormDialog
        open={adding}
        onOpenChange={(o) => {
          if (!o) setPicked([]);
          setAdding(o);
        }}
        title="Add people to this task"
        description="They will see it in their notifications and follow every change."
        submitLabel={addLabel(picked.length)}
        disabledReason={picked.length === 0 ? 'Choose somebody to add.' : undefined}
        onSubmit={async () => {
          try {
            await addEach(
              picked,
              (id) => tasksApi.addWatcher(taskId, id),
              (id) => candidates.find((u: any) => u.userId === id)?.name ?? 'somebody',
              setPicked
            );
            setPicked([]);
          } finally {
            refresh();
          }
        }}
      >
        <PeoplePicker
          people={candidates.map((u: any) => ({ id: u.userId, name: u.name, email: u.email, avatarUrl: u.avatarUrl }))}
          selected={picked}
          onChange={setPicked}
          empty="Everybody you can add is already on this task."
          autoFocus
        />
      </FormDialog>
    </>
  );
}

/** What a blocked task is waiting for, under what it is, with a way to change it. */
function BlockedOnPanel({
  blockedOn,
  mayChange,
  onChange,
}: {
  blockedOn?: BlockedOn;
  mayChange: boolean;
  onChange: () => void;
}) {
  const note = blockedOn?.note?.trim();
  return (
    <section
      aria-label="Blocked on"
      data-testid="task-blocked-on"
      className="rounded-lg border border-red-200 bg-red-50 p-3 dark:border-red-900/60 dark:bg-red-950/30"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h2 className={cn('text-sm font-semibold', DANGER_TEXT)}>Blocked on</h2>
          {note ? (
            <RichText text={note} flavor="markdown" className="text-sm" />
          ) : (
            <p className="text-sm text-muted-foreground">No reason given</p>
          )}
          {blockedOn?.user && <p className="text-sm text-muted-foreground">Waiting on {blockedOn.user.name}</p>}
          {blockedOn?.task && (
            <p className="break-anywhere text-sm text-muted-foreground">
              Waiting for{' '}
              <Link to={`/tasks/${blockedOn.task.id}`} className="font-medium text-foreground hover:underline">
                {blockedOn.task.key ? `${blockedOn.task.key} ` : ''}
                {blockedOn.task.title}
              </Link>
            </p>
          )}
        </div>
        {mayChange && (
          <Button variant="outline" size="sm" className="shrink-0" onClick={onChange}>
            {note ? 'Change' : 'Say why'}
          </Button>
        )}
      </div>
    </section>
  );
}

/**
 * A task's due date, which anybody who may edit the task can change or remove
 * at any time. It used to offer a picker only while there was no date, so the
 * first date anybody chose could never be moved.
 */
function DueDateField({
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
  const label = dueLabel({ status, dueDate });
  return (
    <div className="space-y-3">
      {dueDate ? (
        <div className={cn('flex items-center gap-2 text-sm', label?.overdue && DANGER_TEXT)}>
          <Calendar className={cn('h-4 w-4 shrink-0', !label?.overdue && 'text-muted-foreground')} />
          <span data-testid="due-date">{formatDate(dueDate)}</span>
          {label?.overdue && <span className="text-xs font-medium" data-testid="due-date-overdue">Overdue</span>}
        </div>
      ) : (
        !mayChange && <p className="text-sm text-muted-foreground">No due date</p>
      )}
      {mayChange && (
        <div className="flex items-center gap-2">
          <Input
            // Keyed on the saved date so the picker shows what the server holds
            // after every save, including one made by somebody else.
            key={dueDate ?? 'none'}
            type="date"
            className="min-w-0 flex-1"
            aria-label={dueDate ? 'Change due date' : 'Set due date'}
            defaultValue={dueDate ? dayOf(dueDate) : ''}
            disabled={saving}
            onChange={(e) => {
              const day = e.target.value;
              if (day && (!dueDate || day !== dayOf(dueDate))) onChange(endOfDueDay(day));
            }}
          />
          {dueDate && (
            <Button type="button" variant="ghost" size="sm" className="shrink-0" aria-label="Remove due date" disabled={saving} onClick={() => onChange(null)}>
              Remove
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

/** Whether focus is going to another of the task's fields being edited, so editing goes on. */
function stillEditing(next: EventTarget | null): boolean {
  return next instanceof HTMLElement && !!next.closest('[data-task-edit]');
}

/** A task's description being written: its Markdown as written, and below it how it will look. */
function DescriptionEditor({ initial, onDone }: { initial: string; onDone: (value: string, leaving: boolean) => void }) {
  const [value, setValue] = useState(initial);
  return (
    <div className="space-y-2">
      <Textarea
        data-task-edit
        aria-label="Description"
        aria-describedby="task-description-hint"
        value={value}
        rows={6}
        onChange={(e) => setValue(e.target.value)}
        onBlur={(e) => onDone(value, !stillEditing(e.relatedTarget))}
      />
      <p id="task-description-hint" className="text-xs text-muted-foreground">
        {MARKDOWN_HINT}
      </p>
      <MarkdownPreview text={value} />
    </div>
  );
}

/** A value from a task's history as words: what people write in Markdown without its marks. */
function written(field: string, value: string): string {
  return field === 'description' || field === 'blockedOn' ? previewText(value) : value;
}
