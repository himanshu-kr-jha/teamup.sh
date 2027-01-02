import { Fragment, forwardRef, useEffect, useImperativeHandle, useMemo, useRef, useState } from 'react';
import * as TabsPrimitive from '@radix-ui/react-tabs';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronDown, ChevronRight, HardDrive, Paperclip, RotateCcwClock, Send, Upload } from 'lucide-react';
import { tasksApi, filesApi, orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { previewText } from '@/shared/richText/format';
import { useToast } from '@teamup/ui/use-toast';
import { useAuth } from '@/features/auth/AuthProvider';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { Button } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { ShowMoreButton, useShowMore } from '@/shared/components/ShowMore';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { AttachmentChip } from '@/features/files/AttachmentChip';
import { ImageGallery } from '@/features/files/ImageGallery';
import { DriveFilePicker } from '@/features/drive/DriveFilePicker';
import { driveApi, type DriveItem } from '@/features/drive/api';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { refreshStorage, storageApi } from '@/features/storage/api';
import { MentionTextarea } from '@/features/chat/MentionTextarea';
import { MessageText } from '@/features/chat/MentionUI';
import { useUpload } from '@/features/files/useUpload';
import { StagedFiles, type StagedFile } from '@/features/files/StagedFiles';
import { pastedAttachments } from '@/features/files/pasted';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropOverlay } from '@/features/files/DropOverlay';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { activityLine } from '../activityText';
import { isNewSince } from '@/features/notifications/taskNews';
import { bundleHistory, bundleSummary, type HistoryEvent, type HistoryItem } from './historyBundle';

type Tab = 'comments' | 'history' | 'all';

interface Comment {
  id: string;
  userId: string;
  userName?: string;
  content?: string;
  viaApiKey?: string;
  createdAt: string;
  attachments?: { id: string; removed?: boolean }[];
}

export interface ConversationHandle {
  /** Opens the comment box, on the Comments tab, and puts the caret in it. */
  comment: () => void;
}

/**
 * The conversation under a task: its comments, its history, or both in the
 * order they happened, as tabs with their counts. Comments come first, since
 * that is what people come back to read.
 */
export const Conversation = forwardRef<
  ConversationHandle,
  {
    taskId: string;
    taskKey?: string;
    /**
     * When the news you had not read began, if there was any when the task
     * opened: a line goes above what has come since, as in a conversation.
     */
    since?: string | null;
    /** The news was changes rather than comments: open on All, where they are. */
    changesFirst?: boolean;
    /**
     * A phone's page keeps the comment box in a bar at the bottom of the
     * screen, so the conversation does not offer a second one under it.
     */
    docked?: boolean;
  }
>(function Conversation({ taskId, taskKey, since, changesFirst = false, docked = false }, ref) {
  const queryClient = useQueryClient();
  const { on } = useWebSocket();
  const [tab, setTabState] = useState<Tab>(changesFirst ? 'all' : 'comments');
  // News that is known only once the page has drawn still opens on All, unless
  // somebody has already picked a tab themselves.
  const [picked, setPicked] = useState(false);
  const [sawChanges, setSawChanges] = useState(changesFirst);
  if (changesFirst && !sawChanges) {
    setSawChanges(true);
    if (!picked && tab === 'comments') setTabState('all');
  }
  const setTab = (next: Tab) => {
    setPicked(true);
    setTabState(next);
  };
  const [composing, setComposing] = useState(false);
  const composer = useRef<ComposerHandle>(null);

  const { data: commentsData, isLoading: loadingComments } = useQuery({
    queryKey: ['task-comments', taskId],
    queryFn: () => tasksApi.listComments(taskId),
  });
  const { data: activityData, isLoading: loadingHistory } = useQuery({
    queryKey: ['task-activities', taskId],
    queryFn: () => tasksApi.getActivities(taskId),
  });
  const comments = (commentsData?.data ?? []) as Comment[];
  // The server sends the newest first; read here in the order it happened,
  // like the comments, with the newest at the bottom beside the comment box.
  const events = useMemo(
    () => [...((activityData?.data ?? []) as HistoryEvent[])].filter((a) => a.field !== 'comment').reverse(),
    [activityData]
  );

  useImperativeHandle(ref, () => ({
    comment: () => {
      if (tab === 'history') setTab('comments');
      if (composing) composer.current?.focus();
      else setComposing(true);
    },
  }));

  // A comment somebody else leaves appears where you are, rather than waiting
  // for you to reload the page you are already reading.
  useEffect(() => {
    return on('task.comment', (msg) => {
      if ((msg.payload as { taskId?: string } | undefined)?.taskId !== taskId) return;
      queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
      queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
    });
  }, [on, taskId, queryClient]);

  // Files dragged onto the conversation are attached to a comment, as Attach
  // would: the comment box opens if it is not open, and they wait there.
  const pendingDrop = useRef<File[]>([]);
  const drop = useFileDrop({
    enabled: !!taskId,
    onFiles: (files) => {
      if (tab === 'history') setTab('comments');
      if (composer.current) composer.current.attach(files);
      else {
        pendingDrop.current.push(...files);
        setComposing(true);
      }
    },
  });

  const box = composing ? (
    <Composer
      ref={composer}
      taskId={taskId}
      initialFiles={pendingDrop}
      onDone={() => setComposing(false)}
    />
  ) : docked ? null : (
    <Button
      variant="outline"
      onClick={() => setComposing(true)}
      {...shortcutHint('task.comment', 'Add comment')}
      aria-label="Add comment"
      className="h-10 w-full justify-start px-3 text-left font-normal text-muted-foreground shadow-none hover:border-ring/50 hover:bg-accent/40 active:translate-y-0"
    >
      Add a comment… Type @ to mention someone.
    </Button>
  );

  const historyCount = events.length;
  return (
    <section className="relative" {...drop.zoneProps} data-testid="task-comments" aria-label="Conversation">
      <DropOverlay show={drop.dragging} label={`Drop to attach to your comment on ${taskKey || 'this task'}`} testId="task-comment-drop" />
      <TabsPrimitive.Root value={tab} onValueChange={(v) => setTab(v as Tab)}>
        <TabsPrimitive.List aria-label="Comments and history" className="flex gap-5 border-b border-border">
          <ConversationTab value="comments" label="Comments" count={comments.length} />
          <ConversationTab value="history" label="History" count={historyCount} />
          <ConversationTab value="all" label="All" count={comments.length + historyCount} />
        </TabsPrimitive.List>
        <TabsPrimitive.Content value="comments" className="pt-4 focus-visible:outline-none">
          {loadingComments ? (
            <Loading what="comments" />
          ) : (
            <CommentList taskId={taskId} comments={comments} since={since} />
          )}
          {box && <div className="mt-4">{box}</div>}
        </TabsPrimitive.Content>
        <TabsPrimitive.Content value="history" className="pt-4 focus-visible:outline-none">
          {loadingHistory ? <Loading what="history" /> : <HistoryList events={events} since={since} />}
        </TabsPrimitive.Content>
        <TabsPrimitive.Content value="all" className="pt-4 focus-visible:outline-none">
          {loadingComments || loadingHistory ? (
            <Loading what="conversation" />
          ) : (
            <Everything taskId={taskId} comments={comments} events={events} since={since} />
          )}
          {box && <div className="mt-4">{box}</div>}
        </TabsPrimitive.Content>
      </TabsPrimitive.Root>
    </section>
  );
});

function ConversationTab({ value, label, count }: { value: Tab; label: string; count: number }) {
  return (
    <TabsPrimitive.Trigger
      value={value}
      className="-mb-px inline-flex h-9 items-center gap-1.5 border-b-2 border-transparent text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring data-[state=active]:border-primary data-[state=active]:text-foreground"
    >
      <span>{label}</span>
      <span className="rounded-full bg-muted px-1.5 py-px text-caption font-medium tabular-nums text-muted-foreground" aria-label={`(${count})`}>
        {count}
      </span>
    </TabsPrimitive.Trigger>
  );
}

function Loading({ what }: { what: string }) {
  return <p className="py-4 text-sm text-muted-foreground">Loading {what}…</p>;
}

/**
 * Where the "new since you last looked" line goes among what is shown: before
 * the first new one, or at the top when the first new one is folded away
 * above. -1 when nothing shown is new.
 */
function lineAt<T>(all: T[], visible: T[], isNew: (item: T) => boolean): number {
  const first = all.findIndex(isNew);
  if (first < 0) return -1;
  const hiddenAbove = all.length - visible.length;
  return Math.max(0, first - hiddenAbove);
}

/** The line above what came since you last opened the task, as a conversation has above unread messages. */
function NewSince() {
  return (
    <li role="separator" aria-label="New since you last looked" className="flex items-center gap-2 text-xs font-medium text-warning-subtle-foreground" data-testid="new-since">
      <span className="h-px flex-1 bg-warning/70" aria-hidden="true" />
      New since you last looked
      <span className="h-px flex-1 bg-warning/70" aria-hidden="true" />
    </li>
  );
}

function useIsNew(since: string | null | undefined) {
  const { user } = useAuth();
  return (item: { createdAt: string; userId?: string }) => isNewSince(item, since, user?.id);
}

function historyItemIsNew(item: HistoryItem, isNew: (e: HistoryEvent) => boolean): boolean {
  return item.kind === 'single' ? isNew(item.event) : item.events.some(isNew);
}

function CommentList({ taskId, comments, since }: { taskId: string; comments: Comment[]; since?: string | null }) {
  // The newest few; the rest are a click away, above them.
  const more = useShowMore(comments, 5, 'end');
  const isNew = useIsNew(since);
  const line = lineAt(comments, more.visible, isNew);
  if (comments.length === 0) {
    return <p className="py-2 text-sm text-muted-foreground">No comments yet.</p>;
  }
  return (
    <div className="space-y-2">
      <ShowMoreButton state={more} noun={['comment', 'comments']} earlier />
      {/* The comments' pictures, stepped through in one viewer, oldest first. */}
      <ImageGallery>
        <ul className="space-y-5">
          {more.visible.map((c, i) => (
            <Fragment key={c.id}>
              {i === line && <NewSince />}
              <CommentItem taskId={taskId} comment={c} />
            </Fragment>
          ))}
        </ul>
      </ImageGallery>
    </div>
  );
}

function CommentItem({ taskId, comment }: { taskId: string; comment: Comment }) {
  const { user } = useAuth();
  const queryClient = useQueryClient();
  // Whoever posted a file can take it back; the comment stays, and everybody
  // else on the task is told through task.comment, which reads the list again.
  const removeFile = async (attachmentId: string) => {
    await storageApi.removeFile(attachmentId);
    await queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
    refreshStorage(queryClient);
  };
  const mine = comment.userId === user?.id;
  return (
    <li className="flex gap-3" data-testid="task-comment">
      <PersonAvatar userId={comment.userId} name={comment.userName} className="h-8 w-8" fallbackClassName="bg-primary/10 text-xs font-medium text-primary" />
      <div className="min-w-0 flex-1">
        <p className="text-sm leading-5">
          <span className="font-medium">{comment.userName || 'Someone'}</span>{' '}
          {comment.viaApiKey && <ViaKey name={comment.viaApiKey} />}
          <span className="text-xs text-muted-foreground" title={new Date(comment.createdAt).toLocaleString()}>
            {formatRelativeTime(comment.createdAt)}
          </span>
        </p>
        {comment.content && (
          <div className="mt-0.5 text-sm">
            <MessageText content={comment.content} isOwn={false} flavor="markdown" />
          </div>
        )}
        {(comment.attachments?.length ?? 0) > 0 && (
          <div className={cn('flex flex-wrap items-start gap-2', comment.content && 'mt-2')}>
            {comment.attachments!.map((a) => (
              <AttachmentChip
                key={a.id}
                attachment={a as never}
                onRemove={mine && !a.removed ? () => removeFile(a.id) : undefined}
                saveTo={!a.removed ? { kind: 'tasks', id: a.id } : undefined}
                from={{ name: comment.userName ?? 'Someone', at: comment.createdAt, mine }}
              />
            ))}
          </div>
        )}
      </div>
    </li>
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

const SOURCES: Record<string, string> = { github: 'GitHub', bitbucket: 'Bitbucket' };

/** Whoever a task was handed to, by name: everybody in the organization. */
function useNameOf() {
  const { data } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  return (id: string) => (data?.data as { id: string; name: string }[] | undefined)?.find((u) => u.id === id)?.name;
}

function whoDid(a: HistoryEvent): string {
  if (a.source) return a.userName ? `${a.userName}, through ${SOURCES[a.source] ?? a.source},` : SOURCES[a.source] ?? a.source;
  return a.userName || 'Someone';
}

/**
 * As much of a changed value as belongs in a one-line history entry: enough
 * to recognise which change it was, short enough to stay one line.
 */
function shorten(value: string): string {
  const flat = String(value).replace(/\s+/g, ' ').trim();
  return flat.length > 60 ? flat.slice(0, 60) + '…' : flat;
}

/** A value from a task's history as words: what people write in Markdown without its marks. */
function written(field: string, value: string): string {
  return field === 'description' || field === 'blockedOn' ? previewText(value) : value;
}

/** What one change did, after the person's name. */
function WhatChanged({ a, nameOf }: { a: HistoryEvent; nameOf: (id: string) => string | undefined }) {
  const line = activityLine(a, nameOf);
  if (a.source) {
    return (
      <>
        moved it to <span className="text-muted-foreground">{line.to}</span>
      </>
    );
  }
  return (
    <>
      {line.verb}
      {/* What it is blocked on is said whole: a blocker is never folded away. */}
      {line.detail ? (
        <span className="text-muted-foreground">
          : {a.field === 'blockedOn' ? written(a.field, line.detail) : shorten(written(a.field, line.detail))}
        </span>
      ) : null}
      {line.from ? (
        <>
          {' '}
          from <span className="text-muted-foreground">{shorten(written(a.field, line.from))}</span>
        </>
      ) : null}
      {line.to ? (
        <>
          {' '}
          to <span className="text-muted-foreground">{shorten(written(a.field, line.to))}</span>
        </>
      ) : null}
    </>
  );
}

function When({ at }: { at: string }) {
  return (
    <span className="text-xs text-muted-foreground" title={new Date(at).toLocaleString()}>
      {formatRelativeTime(at)}
    </span>
  );
}

function HistoryRow({ item, nameOf }: { item: HistoryItem; nameOf: (id: string) => string | undefined }) {
  const [open, setOpen] = useState(false);
  if (item.kind === 'single') {
    const a = item.event;
    return (
      <li className="flex items-start gap-3 text-sm" data-testid="history-entry">
        <RotateCcwClock className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <p className="min-w-0 flex-1 break-anywhere">
          <span className="font-medium">{whoDid(a)}</span> {a.viaApiKey && <ViaKey name={a.viaApiKey} />}
          <WhatChanged a={a} nameOf={nameOf} /> <When at={a.createdAt} />
        </p>
      </li>
    );
  }
  const first = item.events[0];
  const last = item.events[item.events.length - 1];
  return (
    <li className="text-sm" data-testid="history-entry">
      <div className="flex items-start gap-3">
        <RotateCcwClock className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <p className="break-anywhere">
            <span className="font-medium">{whoDid(first)}</span> {first.viaApiKey && <ViaKey name={first.viaApiKey} />}
            {bundleSummary(item.events)} <When at={last.createdAt} />
          </p>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => setOpen((o) => !o)}
            aria-expanded={open}
            className="-ml-1 mt-0.5 h-6 gap-0.5 rounded px-1 text-xs text-muted-foreground hover:text-foreground [&_svg]:size-3.5"
          >
            {open ? <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />}
            {open ? 'Hide the changes' : `${item.events.length} changes`}
          </Button>
          {open && (
            <ul className="mt-1 space-y-1 border-l border-border pl-3" aria-label="Changes">
              {item.events.map((a) => (
                <li key={a.id} className="break-anywhere text-sm">
                  <WhatChanged a={a} nameOf={nameOf} /> <When at={a.createdAt} />
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </li>
  );
}

function HistoryList({ events, since }: { events: HistoryEvent[]; since?: string | null }) {
  const nameOf = useNameOf();
  const items = useMemo(() => bundleHistory(events), [events]);
  // The latest few; the rest are a click away, above them.
  const more = useShowMore(items, 6, 'end');
  const isNew = useIsNew(since);
  const line = lineAt(items, more.visible, (item) => historyItemIsNew(item, isNew));
  if (events.length === 0) return <p className="py-2 text-sm text-muted-foreground">Nothing has changed yet.</p>;
  return (
    <div className="space-y-2">
      <ShowMoreButton state={more} noun={['change', 'changes']} earlier />
      <ul className="space-y-3" aria-label="History">
        {more.visible.map((item, i) => (
          <Fragment key={item.kind === 'single' ? item.event.id : item.id}>
            {i === line && <NewSince />}
            <HistoryRow item={item} nameOf={nameOf} />
          </Fragment>
        ))}
      </ul>
    </div>
  );
}

type Entry = { at: string; key: string } & ({ kind: 'comment'; comment: Comment } | { kind: 'history'; item: HistoryItem });

/** Comments and changes together, in the order they happened. */
function Everything({ taskId, comments, events, since }: { taskId: string; comments: Comment[]; events: HistoryEvent[]; since?: string | null }) {
  const nameOf = useNameOf();
  const entries = useMemo(() => {
    const all: Entry[] = [
      ...comments.map((c): Entry => ({ kind: 'comment', comment: c, at: c.createdAt, key: `c-${c.id}` })),
      ...bundleHistory(events).map(
        (item): Entry => ({
          kind: 'history',
          item,
          at: item.kind === 'single' ? item.event.createdAt : item.events[0].createdAt,
          key: item.kind === 'single' ? `h-${item.event.id}` : item.id,
        })
      ),
    ];
    return all.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  }, [comments, events]);
  const more = useShowMore(entries, 8, 'end');
  const isNew = useIsNew(since);
  const line = lineAt(entries, more.visible, (e) => (e.kind === 'comment' ? isNew(e.comment) : historyItemIsNew(e.item, isNew)));
  if (entries.length === 0) return <p className="py-2 text-sm text-muted-foreground">Nothing here yet.</p>;
  return (
    <div className="space-y-2">
      <ShowMoreButton state={more} noun={['entry', 'entries']} earlier />
      <ImageGallery>
        <ul className="space-y-4">
          {more.visible.map((e, i) => (
            <Fragment key={e.key}>
              {i === line && <NewSince />}
              {e.kind === 'comment' ? <CommentItem taskId={taskId} comment={e.comment} /> : <HistoryRow item={e.item} nameOf={nameOf} />}
            </Fragment>
          ))}
        </ul>
      </ImageGallery>
    </div>
  );
}

interface ComposerHandle {
  focus: () => void;
  attach: (files: File[]) => void;
}

/** The comment box: Markdown, @ mentions, and files attached from here, Drive, a paste or a drop. */
const Composer = forwardRef<
  ComposerHandle,
  { taskId: string; initialFiles: React.MutableRefObject<File[]>; onDone: () => void }
>(function Composer({ taskId, initialFiles, onDone }, ref) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  // Uploaded but not yet posted, so a file arrives with the words that explain
  // it rather than on its own the moment it finishes uploading.
  const [staged, setStaged] = useState<StagedFile[]>([]);
  const [posting, setPosting] = useState(false);
  const [fromDrive, setFromDrive] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const { uploadInTurn, uploading, progress, error, refusal, refusalKind, clearRefusal } = useUpload('tasks', taskId);

  const attach = (files: File[]) => {
    void uploadInTurn(files, (uploaded, local) => setStaged((all) => [...all, { ...uploaded, local }]));
  };

  useImperativeHandle(ref, () => ({
    focus: () => box.current?.querySelector('textarea')?.focus(),
    attach,
  }));

  // Files dropped before the box was open.
  useEffect(() => {
    const files = initialFiles.current.splice(0);
    if (files.length) attach(files);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (error) toast.error(error);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [error]);

  // Posted while a file was still going up, the comment went without it, and
  // the file then arrived in a box that had closed and was lost. So a comment
  // waits for every file chosen for it.
  const ready = (!!text.trim() || staged.length > 0) && !uploading;
  const post = async () => {
    if (!ready || posting) return;
    setPosting(true);
    try {
      await tasksApi.addComment(taskId, text, staged.map((f) => f.id));
      // The comment list is its own query; invalidating only the task left the
      // new comment invisible, so posting looked like it had failed.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] }),
        queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] }),
      ]);
      setText('');
      setStaged([]);
      onDone();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not post that comment.'));
    } finally {
      setPosting(false);
    }
  };

  // The comment box's From Drive: each file chosen goes as a copy, in a comment of its own.
  const attachFromDrive = async (items: DriveItem[]) => {
    for (const item of items) await driveApi.attach(item.id, taskId);
    setFromDrive(false);
    queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] });
    queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] });
    refreshStorage(queryClient);
  };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void post();
      }}
      className="space-y-3"
    >
      <div ref={box}>
        <MentionTextarea
          value={text}
          onValueChange={setText}
          onPaste={(e) => {
            // A screenshot on the clipboard is attached to the comment.
            const files = pastedAttachments(e.clipboardData);
            if (files.length === 0) return;
            e.preventDefault();
            attach(files);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              void post();
            }
          }}
          placeholder="Write a comment… Type @ to mention someone."
          aria-label="Comment"
          rows={3}
          autoFocus
        />
      </div>

      {refusal && <UploadRefusal text={refusal} kind={refusalKind} onDismiss={clearRefusal} />}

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
        ref={fileInput}
        type="file"
        multiple
        className="hidden"
        aria-label="Attach files to this comment"
        onChange={(e) => {
          const files = Array.from(e.target.files ?? []);
          e.target.value = '';
          attach(files);
        }}
      />

      <div className="flex flex-wrap justify-end gap-2">
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="outline" size="sm" className="mr-auto" disabled={progress !== null}>
              {progress !== null ? (
                <span className="text-xs font-medium">{progress}%</span>
              ) : (
                <>
                  <Paperclip className="mr-2 h-4 w-4" />
                  Attach
                </>
              )}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            <DropdownMenuItem onSelect={() => fileInput.current?.click()}>
              <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
              From this device
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => setFromDrive(true)}>
              <HardDrive className="mr-2 h-4 w-4" aria-hidden="true" />
              From Drive
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        {fromDrive && (
          <DriveFilePicker title="Attach from Drive" actionLabel="Attach" verb="Attaches" onClose={() => setFromDrive(false)} onPick={attachFromDrive} />
        )}
        <Button variant="ghost" size="sm" type="button" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" size="sm" disabled={!ready || posting}>
          {posting ? 'Posting…' : 'Post comment'}
        </Button>
      </div>
    </form>
  );
});

/**
 * A phone's comment box: one line at the bottom of the task's page, always in
 * reach, with @ mentions and a round send button. Its clip opens the full box
 * in the conversation, which attaches files, as a dropped file does.
 */
export function CommentBar({ taskId, onAttach }: { taskId: string; onAttach: () => void }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  const [posting, setPosting] = useState(false);
  const ready = !!text.trim() && !posting;
  const post = async () => {
    if (!ready) return;
    setPosting(true);
    try {
      await tasksApi.addComment(taskId, text, []);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['task-comments', taskId] }),
        queryClient.invalidateQueries({ queryKey: ['task-activities', taskId] }),
      ]);
      setText('');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not post that comment.'));
    } finally {
      setPosting(false);
    }
  };
  return (
    <form
      data-testid="comment-bar"
      className="flex shrink-0 items-end gap-2 border-t border-border bg-background px-3 py-2.5 pb-[max(0.625rem,env(safe-area-inset-bottom))]"
      onSubmit={(e) => {
        e.preventDefault();
        void post();
      }}
    >
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="size-11 shrink-0 rounded-full text-muted-foreground [&_svg]:size-5"
        onClick={onAttach}
        aria-label="Attach files"
        title="Attach files"
      >
        <Paperclip aria-hidden="true" />
      </Button>
      <div className="min-w-0 flex-1">
        <MentionTextarea
          value={text}
          onValueChange={setText}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              void post();
            }
          }}
          placeholder="Write a comment"
          aria-label="Comment"
          rows={1}
          // 16px whatever the density, so a phone does not zoom in on it.
          className="max-h-32 min-h-11 resize-none rounded-[1.375rem] px-4 py-2.5 text-base leading-6"
        />
      </div>
      <Button type="submit" size="icon" className="size-11 shrink-0 rounded-full" disabled={!ready} aria-label="Post comment" title="Post comment">
        <Send aria-hidden="true" />
      </Button>
    </form>
  );
}
