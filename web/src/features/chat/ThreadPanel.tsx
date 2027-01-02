import { useState, useEffect, useRef, useMemo } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Send, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { channelsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { FormattedTextarea } from '@/shared/richText/composer';
import { WordChips, useWordSuggestions } from '@/shared/wordSuggestions/useWordSuggestions';
import { ImageGallery } from '@/features/files/ImageGallery';
import { usePresence, type PresenceStatus } from '@/features/presence/usePresence';
import { authorKey } from '@/features/feeds/botMessage';
import { focusWhenFree, typesOnOpen } from './composerFocus';
import { replyCountLabel } from './threads';
import type { ReactionMap } from './reactions';
import { MessageBubble } from './MessageRow';
import { FOUND_LIT_MS, type Message } from './types';

/**
 * One thread, beside the conversation it came out of.
 *
 * Fetched by the root's id, and the socket writes new replies straight into
 * the same cache entry, so a reply arriving while this is open appears here
 * rather than being discovered on a refresh. The whole thread comes back in
 * one request: a thread is one conversation about one message, so it is
 * bounded in a way channel history is not, and paging it would be machinery
 * for a case that does not happen. The server caps it at 200 anyway, and the
 * root's reply count still reports the true total, so a pathological thread
 * shows a gap rather than silently losing its beginning.
 */
export function ThreadPanel({
  rootId,
  currentUserId,
  statusOf,
  personOf,
  nameOf,
  onToggleReaction,
  onPatch,
  onSend,
  onClose,
  where,
  foundId,
  canDeleteBot = false,
  ownChat = false,
}: {
  /** Whether the viewer administers the conversation, and so may delete what a feed posted. */
  canDeleteBot?: boolean;
  /** A thread in your own chat: its replies are yours to delete whenever, as the chat's own messages are. */
  ownChat?: boolean;
  /** A reply found by search: the thread opens at it, and it is lit for a few seconds. */
  foundId?: string;
  rootId: string;
  currentUserId?: string;
  statusOf: (userId: string) => PresenceStatus;
  personOf: (userId: string) => { note?: string } | undefined;
  nameOf: (userId: string) => string | undefined;
  onToggleReaction: (messageId: string, emoji: string, current: ReactionMap | undefined) => void;
  onPatch: (messageId: string, update: (message: Message) => Message) => void;
  /** Absent in a feed's own conversation: its threads are a change's later events, and only read. */
  onSend?: (content: string) => void;
  onClose: () => void;
  /** The conversation it is in, as its header names it: #platform, or a person. */
  where?: string;
}) {
  const [draft, setDraft] = useState('');
  const endRef = useRef<HTMLDivElement>(null);
  // A thread is opened to answer in it.
  const replyRef = useRef<HTMLTextAreaElement>(null);
  const suggestions = useWordSuggestions(replyRef, draft, setDraft);
  useEffect(() => {
    // A thread opened at a found reply leaves the focus on that reply.
    if (!typesOnOpen() || foundId || !onSend) return;
    return focusWhenFree(() => replyRef.current);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rootId]);
  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['thread', rootId],
    queryFn: () => channelsApi.thread(rootId),
  });

  const root = data?.data?.root as Message | undefined;
  const threadChannelId = data?.data?.channelId;
  const queryClient = useQueryClient();
  const replies = useMemo<Message[]>(() => (data?.data?.replies as Message[]) ?? [], [data]);
  // The thread's people are followed too: a reply from somebody not in the
  // conversation's loaded messages would otherwise have no dot or name.
  usePresence(
    [root, ...replies].flatMap((m) => (m ? [m.userId, ...Object.values(m.reactions ?? {}).flat()] : []))
  );

  // A thread is read from the top — the question is the point of it — but a
  // reply arriving while you are in it should be visible without scrolling.
  const newestReplyId = replies[replies.length - 1]?.id;
  // A reply found by search is where the thread opens, rather than at its newest.
  const listRef = useRef<HTMLDivElement>(null);
  const [lit, setLit] = useState<string | null>(foundId ?? null);
  const shownFoundRef = useRef<string | null>(null);
  useEffect(() => setLit(foundId ?? null), [foundId]);
  useEffect(() => {
    if (!foundId || shownFoundRef.current === foundId) return;
    const el = listRef.current?.querySelector<HTMLElement>(`[data-message-id="${foundId}"]`);
    if (!el) return;
    shownFoundRef.current = foundId;
    el.scrollIntoView({ block: 'center' });
    el.focus({ preventScroll: true });
    const t = window.setTimeout(() => setLit(null), FOUND_LIT_MS);
    return () => window.clearTimeout(t);
  }, [foundId, replies]);
  const stayedAtFoundRef = useRef(false);
  useEffect(() => {
    if (!newestReplyId) return;
    // The first time it has replies, a thread opened at a found reply stays there.
    if (foundId && !stayedAtFoundRef.current) {
      stayedAtFoundRef.current = true;
      return;
    }
    endRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [newestReplyId, foundId]);

  // One still on its way out has no id the server knows yet.
  const newestSentId = useMemo(() => replies.filter((m) => !m.pending).pop()?.id, [replies]);

  // An open thread in front of you is read: its replies turn to a double tick
  // for whoever wrote them. A tab in the background has not been read yet.
  useEffect(() => {
    if (!newestSentId) return;
    const read = () => {
      if (document.visibilityState !== 'visible') return;
      channelsApi
        .markThreadRead(newestSentId)
        .then(() => {
          // Reading a thread clears what it held: its "new" in the Threads
          // list, and a mention of you in it from the red count.
          if (!threadChannelId) return;
          const list = queryClient.getQueryData<any>(['channels']);
          if (list?.data?.some((c: any) => c.id === threadChannelId && c.mentionCount)) {
            void queryClient.invalidateQueries({ queryKey: ['channels'] });
          }
          void queryClient.invalidateQueries({ queryKey: ['threads', threadChannelId] });
        })
        .catch(() => {
          // Marked again on the next reply, or the next time the thread opens.
        });
    };
    read();
    document.addEventListener('visibilitychange', read);
    return () => document.removeEventListener('visibilitychange', read);
  }, [newestSentId, threadChannelId, queryClient]);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!draft.trim() || !onSend) return;
    onSend(draft.trimEnd());
    setDraft('');
  };

  const count = replies.length === 0 ? 'No replies yet' : replyCountLabel(replies.length);
  return (
    <aside
      aria-labelledby="thread-heading"
      className="absolute inset-0 z-20 flex flex-col bg-background lg:static lg:z-auto lg:w-96 lg:shrink-0 lg:border-l lg:border-border"
    >
      <header className="flex h-[52px] shrink-0 items-center gap-2 border-b border-border pl-4 pr-2 max-lg:h-14">
        <div className="min-w-0 flex-1">
          <h2 id="thread-heading" className="text-body font-bold leading-tight">Thread</h2>
          <p className="truncate text-caption text-muted-foreground">{where ? `${where} · ${count}` : count}</p>
        </div>
        <IconButton label="Close thread" onClick={onClose}>
          <X />
        </IconButton>
      </header>

      <div ref={listRef} className="flex-1 overflow-y-auto px-4 pb-2">
        {isLoading && <SkeletonRows rows={3} label="Loading thread" className="px-0" />}
        {error && !root && (
          <div role="alert">
            <EmptyState
              title="Could not load this thread"
              actions={
                <Button variant="outline" onClick={() => void refetch()}>
                  Retry
                </Button>
              }
            >
              {apiErrorMessage(error, 'Check your connection and try again.')}
            </EmptyState>
          </div>
        )}
        {root && (
          // A thread's pictures are its own: the root's and its replies'.
          <ImageGallery>
            {/* The message the thread is about, whatever became of it: a root
                is soft-deleted and keeps its place precisely so the replies
                under it still have a parent, and it renders as the tombstone
                MessageBubble already knows how to draw. */}
            <MessageBubble
              message={root}
              isOwn={root.userId === currentUserId}
              status={statusOf(root.userId)}
              note={personOf(root.userId)?.note}
              grouped={false}
              currentUserId={currentUserId}
              nameOf={nameOf}
              canDeleteBot={canDeleteBot}
              ownChat={ownChat}
              onToggleReaction={onToggleReaction}
              onPatch={onPatch}
            />
            <div className="my-3 flex items-center gap-3" role="separator" aria-label={count}>
              <span className="text-caption font-semibold text-muted-foreground">{count}</span>
              <div className="h-px flex-1 bg-border" />
            </div>
            {replies.map((reply, i) => {
              const previous = replies[i - 1];
              const sameAuthor = !!previous && authorKey(previous) === authorKey(reply);
              const closeInTime =
                previous != null &&
                new Date(reply.createdAt).getTime() - new Date(previous.createdAt).getTime() <
                  5 * 60 * 1000;
              return (
                <MessageBubble
                  key={reply.clientKey ?? reply.id}
                  message={reply}
                  isOwn={reply.userId === currentUserId}
                  status={statusOf(reply.userId)}
                  note={personOf(reply.userId)?.note}
                  grouped={sameAuthor && closeInTime}
                  currentUserId={currentUserId}
                  nameOf={nameOf}
                  canDeleteBot={canDeleteBot}
                  ownChat={ownChat}
                  onToggleReaction={onToggleReaction}
                  onPatch={onPatch}
                  found={lit === reply.id}
                />
              );
            })}
            <div ref={endRef} />
          </ImageGallery>
        )}
      </div>

      {onSend ? (
        <form onSubmit={submit} className="relative shrink-0 px-4 pb-4 pt-1">
          <WordChips words={suggestions.words} marked={suggestions.marked} onTake={suggestions.take} className="left-4 right-4" />
          <div className="flex items-end gap-1 rounded-xl border border-input bg-background p-1 pl-0 shadow-raised transition-[border-color,box-shadow] duration-fast focus-within:border-primary focus-within:ring-[3px] focus-within:ring-primary-subtle">
            <FormattedTextarea
              value={draft}
              onValueChange={setDraft}
              placeholder="Reply…"
              aria-label="Reply in thread"
              ref={replyRef}
              className="max-h-40 min-h-9 border-0 bg-transparent py-1.5 text-body shadow-none [field-sizing:content] focus-visible:ring-0 focus-visible:ring-offset-0"
              onTyped={suggestions.onType}
              onSelect={(e) => suggestions.onMove(e.currentTarget.selectionStart, e.currentTarget.selectionEnd)}
              onBlur={suggestions.close}
              onKeyDown={(e) => {
                if (suggestions.onKey(e)) return;
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  submit(e);
                }
              }}
            />
            <IconButton type="submit" label="Send reply" variant="default" size="sm" disabled={!draft.trim()}>
              <Send />
            </IconButton>
          </div>
        </form>
      ) : (
        <p className="shrink-0 border-t border-border p-4 text-small text-muted-foreground">
          Later events of this change appear here.
        </p>
      )}
    </aside>
  );
}
