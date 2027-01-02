import { useInfiniteQuery } from '@tanstack/react-query';
import { MessagesSquare, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { channelsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { plainText } from '@/shared/richText/format';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { lastReplyText } from './MessageRow';
import { replyCountLabel } from './threads';
import { mailCardPreview } from '@/features/mail/mailLinks';
import type { Message, ThreadSummary } from './types';

/** As many threads as the server sends in one page when nothing says otherwise. */
const PAGE = 30;

/**
 * Every thread in a conversation, the one that moved last first, from the
 * Threads button in its header: beside the conversation on a laptop, in its
 * place on a phone, as the thread itself is. Choosing one opens that thread.
 */
export function ThreadsPanel({
  channelId,
  where,
  onOpen,
  onClose,
}: {
  channelId: string;
  /** The conversation, as its header names it: #platform, or a person. */
  where?: string;
  onOpen: (rootId: string) => void;
  onClose: () => void;
}) {
  const { data, isLoading, error, refetch, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ['threads', channelId],
    initialPageParam: undefined as { at: string; id: string } | undefined,
    queryFn: ({ pageParam }) => channelsApi.threads(channelId, pageParam),
    getNextPageParam: (last) => {
      const page = last?.data?.threads ?? [];
      const end = page[page.length - 1];
      return page.length >= PAGE && end ? { at: end.lastReplyAt, id: end.root.id } : undefined;
    },
  });
  const threads: ThreadSummary[] = data?.pages.flatMap((p) => p?.data?.threads ?? []) ?? [];

  return (
    <aside
      aria-labelledby="threads-heading"
      className="absolute inset-0 z-20 flex flex-col bg-background lg:static lg:z-auto lg:w-96 lg:shrink-0 lg:border-l lg:border-border"
    >
      <header className="flex h-[52px] shrink-0 items-center gap-2 border-b border-border pl-4 pr-2 max-lg:h-14">
        <div className="min-w-0 flex-1">
          <h2 id="threads-heading" className="text-body font-bold leading-tight">
            Threads
          </h2>
          {where && <p className="truncate text-caption text-muted-foreground">{where}</p>}
        </div>
        <IconButton label="Close threads" onClick={onClose}>
          <X />
        </IconButton>
      </header>

      <div className="flex-1 overflow-y-auto">
        {isLoading && <SkeletonRows rows={4} label="Loading threads" className="px-4" />}
        {error && threads.length === 0 && (
          <div role="alert">
            <EmptyState
              title="Could not load the threads"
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
        {!isLoading && !error && threads.length === 0 && (
          <EmptyState icon={<MessagesSquare />} title="No threads yet">
            Reply to a message to start one.
          </EmptyState>
        )}
        {threads.length > 0 && (
          <ul className="divide-y divide-border">
            {threads.map((t) => (
              <ThreadRow key={t.root.id} thread={t} onOpen={onOpen} />
            ))}
          </ul>
        )}
        {hasNextPage && (
          <div className="flex justify-center p-3">
            <Button variant="ghost" size="sm" disabled={isFetchingNextPage} onClick={() => void fetchNextPage()}>
              Show older threads
            </Button>
          </div>
        )}
      </div>
    </aside>
  );
}

/** Who wrote a message, as a row names them: a feed by its own name. */
function authorOf(m: Message): string {
  return (m.kind === 'bot' ? m.bot?.name : undefined) || m.userName || 'Somebody';
}

/** A message's words for a one-line preview, whatever kind it is; empty when it has none. */
function previewOf(m: Message): string {
  if (m.kind === 'mail_card') return mailCardPreview(m.content);
  if (m.content?.trim()) return plainText(m.content);
  if (m.card?.title) return m.card.title;
  return '';
}

function ThreadRow({ thread: t, onOpen }: { thread: ThreadSummary; onOpen: (rootId: string) => void }) {
  const root = t.root;
  const rootText = root.deletedAt ? 'This message was deleted' : previewOf(root) || 'Sent a file';
  const last = t.lastReply;
  const lastWords = last && !last.deletedAt ? previewOf(last) : '';
  const lastText = last
    ? `${authorOf(last)}: ${last.deletedAt ? 'deleted a reply' : lastWords || 'sent a file'}`
    : '';
  return (
    <li data-thread={root.id}>
      <Button
        type="button"
        variant="ghost"
        onClick={() => onOpen(root.id)}
        className="h-auto w-full flex-col items-stretch gap-1 rounded-none px-4 py-3 text-left font-normal focus-visible:ring-inset focus-visible:ring-offset-0"
      >
        <span className="flex min-w-0 items-center gap-2">
          <PersonAvatar userId={root.userId} name={authorOf(root)} src={root.userAvatar} className="size-6" decorative />
          <b className="truncate text-small font-semibold">{authorOf(root)}</b>
          {t.unread > 0 && (
            <span
              data-thread-unread
              className="ml-auto shrink-0 rounded-full bg-primary px-2 text-caption font-semibold leading-5 text-primary-foreground"
            >
              {t.unread} new
            </span>
          )}
        </span>
        <span className="line-clamp-2 whitespace-normal text-body text-foreground">{rootText}</span>
        {lastText && <span className="truncate text-small text-muted-foreground">{lastText}</span>}
        <span className="flex items-center gap-1.5 text-small">
          <span className="flex" aria-hidden="true">
            {t.participants.slice(0, 3).map((p, i) => (
              <span
                key={p.id}
                data-participant={p.id}
                title={p.name}
                className={
                  i > 0 ? '-ml-1.5 rounded-full ring-2 ring-background' : 'rounded-full ring-2 ring-background'
                }
              >
                <PersonAvatar
                  userId={p.id}
                  name={p.name}
                  src={p.avatar}
                  className="size-[18px]"
                  fallbackClassName="bg-primary-subtle text-transparent"
                  decorative
                />
              </span>
            ))}
          </span>
          <span className="font-semibold text-primary">{replyCountLabel(t.replyCount)}</span>
          <span className="text-muted-foreground">Last reply {lastReplyText(t.lastReplyAt)}</span>
        </span>
      </Button>
    </li>
  );
}
