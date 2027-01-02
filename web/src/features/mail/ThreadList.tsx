import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Archive, CloudOff, Inbox, LoaderCircle, Mail, MailOpen, Paperclip, RefreshCw, SearchX, Trash } from 'lucide-react';
import { EmptyState } from '@teamup/ui/empty-state';
import { Skeleton, useDelayedFlag } from '@teamup/ui/skeleton';
import { Button, IconButton } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import {
  attachmentNote,
  emptyWords,
  mailHref,
  offersArchive,
  rowTime,
  senderLine,
  subjectLine,
  unreadDot,
  type FolderKey,
  type ThreadItem,
} from './list';
import { openDraft } from './composeOpen';
import { mailError } from './readApi';
import { SenderAvatar } from './SenderAvatar';
import { rowSender } from './senders';

/** How far a row is pulled before letting go archives it, as a share of its width, and at least this many pixels. */
const SWIPE_SHARE = 0.35;
const SWIPE_MIN_PX = 72;

/**
 * A row that archives when it is pulled to the left on a touch screen. The
 * drag follows the finger; letting go past the line archives, anywhere short
 * of it springs back. Vertical scrolling is left to the browser.
 */
function SwipeRow({
  onArchive,
  onMark,
  unread,
  enabled,
  children,
}: {
  onArchive: () => void;
  /** Pulled to the right: marks it read, or unread again (PhoneMail board). */
  onMark?: () => void;
  unread: boolean;
  enabled: boolean;
  children: ReactNode;
}) {
  const [dx, setDx] = useState(0);
  const [away, setAway] = useState(false);
  const start = useRef<{ x: number; y: number; id: number; locked: boolean } | null>(null);
  const moved = useRef(false);
  const box = useRef<HTMLDivElement>(null);

  const down = (e: ReactPointerEvent) => {
    if (!enabled || e.pointerType !== 'touch') return;
    start.current = { x: e.clientX, y: e.clientY, id: e.pointerId, locked: false };
    moved.current = false;
  };
  const move = (e: ReactPointerEvent) => {
    const s = start.current;
    if (!s || s.id !== e.pointerId) return;
    const mx = e.clientX - s.x;
    const my = e.clientY - s.y;
    if (!s.locked) {
      if (Math.abs(my) > 10 && Math.abs(my) > Math.abs(mx)) {
        start.current = null;
        return;
      }
      if (Math.abs(mx) < 8) return;
      s.locked = true;
      (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
    }
    moved.current = true;
    setDx(onMark ? mx : Math.min(0, mx));
  };
  const up = (e: ReactPointerEvent) => {
    const s = start.current;
    start.current = null;
    if (!s || s.id !== e.pointerId || !s.locked) return;
    const width = box.current?.offsetWidth ?? 360;
    if (-dx >= Math.max(SWIPE_MIN_PX, width * SWIPE_SHARE)) {
      setAway(true);
      setDx(-width);
      window.setTimeout(onArchive, 160);
    } else if (onMark && dx >= Math.max(SWIPE_MIN_PX, width * SWIPE_SHARE)) {
      // Marking keeps the row: it springs back, drawn read (or unread) again.
      setDx(0);
      onMark();
    } else {
      setDx(0);
    }
  };

  return (
    <div ref={box} className="relative overflow-hidden">
      {dx < 0 && (
        <div className="absolute inset-y-0 right-0 flex w-full items-center justify-end bg-success px-6 text-success-foreground" aria-hidden="true">
          <Archive className="mr-2 h-5 w-5" />
          <span className="text-small font-semibold">Archive</span>
        </div>
      )}
      {dx > 0 && (
        <div className="absolute inset-y-0 left-0 flex w-full items-center justify-start bg-primary px-6 text-primary-foreground" aria-hidden="true">
          {unread ? <MailOpen className="mr-2 h-5 w-5" /> : <Mail className="mr-2 h-5 w-5" />}
          <span className="text-small font-semibold">{unread ? 'Mark read' : 'Mark unread'}</span>
        </div>
      )}
      <div
        className={cn('relative bg-background', (dx === 0 || away) && 'transition-transform duration-150')}
        style={{ transform: dx ? `translateX(${dx}px)` : undefined, touchAction: enabled ? 'pan-y' : undefined }}
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={() => {
          start.current = null;
          setDx(0);
        }}
        // A swipe ends with a click on whatever the finger was over.
        onClickCapture={(e) => {
          if (moved.current) {
            e.preventDefault();
            e.stopPropagation();
            moved.current = false;
          }
        }}
      >
        {children}
      </div>
    </div>
  );
}

function Row({
  box,
  folder,
  item,
  q,
  open,
  cursor,
  onArchive,
  onTrash,
  onMark,
  tidy,
  selected,
  selecting,
  onSelect,
}: {
  selected?: boolean;
  /** Some row is chosen: every row's box shows. */
  selecting?: boolean;
  onSelect?: (id: string) => void;
  box: string;
  folder: FolderKey;
  item: ThreadItem;
  q: string;
  open: boolean;
  cursor: boolean;
  onArchive: (id: string) => void;
  onTrash?: (id: string) => void;
  onMark?: (id: string, read: boolean) => void;
  tidy: boolean;
}) {
  const dot = unreadDot(item);
  const ref = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    if (cursor) ref.current?.scrollIntoView({ block: 'nearest' });
  }, [cursor]);
  return (
    <li
      data-testid="mail-thread"
      data-thread-id={item.id}
      data-unread={item.unread ? 'true' : 'false'}
      data-cursor={cursor ? 'true' : undefined}
      className="group/row relative border-b border-border"
    >
      <SwipeRow
        enabled={tidy && offersArchive(folder)}
        onArchive={() => onArchive(item.id)}
        onMark={tidy && onMark ? () => onMark(item.id, item.unread) : undefined}
        unread={item.unread}
      >
        <Link
          ref={ref}
          to={mailHref(box, folder, item.id, q)}
          aria-current={open ? 'true' : undefined}
          // A draft is not read: opening it goes on with writing it.
          onClick={
            folder === 'drafts'
              ? (e) => {
                  e.preventDefault();
                  openDraft(box, item.messageIds?.[item.messageIds.length - 1] ?? item.id);
                }
              : undefined
          }
          className={cn(
            'relative flex min-w-0 gap-3 py-3 pl-2 pr-3 transition-colors lg:py-2.5',
            onSelect && 'lg:pl-9',
            selected && 'bg-primary-subtle/40',
            'duration-fast hover:bg-accent/60 focus-visible:bg-accent/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring lg:pr-4',
            open && 'bg-primary-subtle/60 shadow-[inset_3px_0_0_hsl(var(--primary))] hover:bg-primary-subtle/60',
            cursor && !open && 'bg-accent/50 shadow-[inset_3px_0_0_hsl(var(--primary))]'
          )}
        >
          <span className="mt-3.5 flex h-2 w-2 shrink-0 items-start" aria-hidden={!dot.shown}>
            {dot.shown && <span className="h-2 w-2 rounded-full bg-primary" data-testid="mail-unread-dot" />}
          </span>
          {dot.shown && <span className="sr-only">{dot.spoken}. </span>}
          <SenderAvatar person={rowSender(item.from)} className="mt-0.5 h-10 w-10 lg:h-8 lg:w-8" />
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-baseline gap-2">
              <span className={cn('min-w-0 flex-1 truncate text-body', item.unread ? 'font-semibold text-foreground' : 'font-medium text-foreground')}>
                {senderLine(item.from, item.count)}
              </span>
              <span className={cn('shrink-0 text-caption tabular-nums', item.unread ? 'font-semibold text-foreground' : 'text-muted-foreground')}>
                {rowTime(item.receivedAt)}
              </span>
            </span>
            {/* On a phone the subject and the start of the mail are two lines (PhoneMail board); on a laptop they run on
                as one line, cut once at its end, so more rows show (MailMain board). The clip stays outside the cut. */}
            <span className="flex min-w-0 items-end gap-2 lg:items-center lg:gap-1.5">
              <span data-testid="mail-row-line" className="flex min-w-0 flex-1 flex-col text-small lg:block lg:truncate">
                <span className={cn('truncate lg:inline', item.unread ? 'font-semibold text-foreground' : 'text-foreground')}>{subjectLine(item.subject)}</span>
                {item.snippet && (
                  <>
                    <span aria-hidden="true" className="hidden text-muted-foreground lg:inline">
                      {' \u00b7 '}
                    </span>
                    <span className="truncate text-muted-foreground lg:inline">{item.snippet}</span>
                  </>
                )}
              </span>
              {item.hasAttachments && (
                <>
                  <Paperclip className="mb-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground lg:mb-0" aria-hidden="true" />
                  <span className="sr-only">{attachmentNote(item)}</span>
                </>
              )}
            </span>
          </span>
        </Link>
      </SwipeRow>
      {onSelect && (
        // On a laptop a box to choose the row, left of its dot, when the pointer is on it or some row is chosen (MailMain board).
        <input
          type="checkbox"
          aria-label={`Select ${rowSender(item.from)?.name || rowSender(item.from)?.address || subjectLine(item.subject)}`}
          checked={!!selected}
          onChange={() => onSelect(item.id)}
          className={cn(
            'absolute left-3 top-1/2 hidden size-4 -translate-y-1/2 cursor-pointer accent-primary lg:block',
            selected || selecting ? 'opacity-100' : 'opacity-0 focus-visible:opacity-100 group-hover/row:opacity-100'
          )}
        />
      )}
      {tidy && folder !== 'drafts' && (
        // On a laptop the row's own actions show over its time when the pointer or the focus is on it (MailMain board).
        <div
          role="group"
          aria-label={`Actions for ${subjectLine(item.subject)}`}
          className="absolute right-3 top-2 hidden items-center gap-0.5 rounded-md bg-background/95 opacity-0 shadow-raised transition-opacity duration-fast focus-within:opacity-100 group-hover/row:opacity-100 lg:flex"
        >
          {offersArchive(folder) && (
            <IconButton label="Archive" title="Archive · E" size="sm" className="size-8 text-muted-foreground" onClick={() => onArchive(item.id)}>
              <Archive aria-hidden="true" />
            </IconButton>
          )}
          {onTrash && folder !== 'trash' && folder !== 'sent' && (
            <IconButton label="Move to trash" title="Move to trash · #" size="sm" className="size-8 text-muted-foreground" onClick={() => onTrash(item.id)}>
              <Trash aria-hidden="true" />
            </IconButton>
          )}
          {onMark && (
            <IconButton label={item.unread ? 'Mark read' : 'Mark unread'} title={item.unread ? 'Mark read · Shift+I' : 'Mark unread · Shift+U'} size="sm" className="size-8 text-muted-foreground" onClick={() => onMark(item.id, item.unread)}>
              {item.unread ? <MailOpen aria-hidden="true" /> : <Mail aria-hidden="true" />}
            </IconButton>
          )}
        </div>
      )}
    </li>
  );
}

/** A grey stand-in for a row while the first page is on its way. */
function RowSkeleton() {
  return (
    <li className="flex gap-3 border-b border-border py-3 pl-2 pr-3" aria-hidden="true">
      <span className="h-2 w-2 shrink-0" />
      <Skeleton className="mt-0.5 h-10 w-10 shrink-0 rounded-full" />
      <span className="min-w-0 flex-1 space-y-2">
        <Skeleton className="h-3.5 w-2/5" />
        <Skeleton className="h-3.5 w-4/5" />
        <Skeleton className="h-3 w-3/5" />
      </span>
    </li>
  );
}

/** The first page on its way: nothing for a short wait, rows in the list's shape after 300 ms. */
function LoadingRows() {
  const shown = useDelayedFlag(true);
  return (
    <ul aria-label="Conversations" aria-busy="true" className="min-h-0 flex-1 overflow-hidden">
      {shown && Array.from({ length: 8 }, (_, i) => <RowSkeleton key={i} />)}
    </ul>
  );
}

/**
 * The folder's conversations, newest first, a page at a time. Says what an
 * empty folder is for in the spec's words, and when the mail server is down
 * says so in its own.
 */
export function ThreadList({
  box,
  folder,
  items,
  q,
  openId,
  cursorId,
  loading,
  error,
  hasMore,
  loadingMore,
  onMore,
  onRetry,
  onArchive,
  onTrash,
  onMark,
  tidy = true,
  selected,
  onSelect,
}: {
  /** The rows chosen to act on together, and the way to choose one; absent where rows are not chosen. */
  selected?: Set<string>;
  onSelect?: (id: string) => void;
  box: string;
  folder: FolderKey;
  items: ThreadItem[];
  q: string;
  openId?: string;
  cursorId: string | null;
  loading: boolean;
  error: unknown;
  hasMore: boolean;
  loadingMore: boolean;
  onMore: () => void;
  onRetry: () => void;
  onArchive: (id: string) => void;
  onTrash?: (id: string) => void;
  /** Marks a conversation read (true) or unread (false). */
  onMark?: (id: string, read: boolean) => void;
  /** False in a mailbox opened for reading: rows are not swiped away. */
  tidy?: boolean;
}) {
  if (loading && items.length === 0) return <LoadingRows />;
  if (error && items.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center" role="alert" data-testid="mail-error">
        <CloudOff className="h-8 w-8 text-muted-foreground" aria-hidden="true" />
        <p className="max-w-xs text-small text-muted-foreground">{mailError(error, 'Could not load your mail.')}</p>
        <Button size="sm" variant="outline" onClick={onRetry}>
          <RefreshCw aria-hidden="true" />
          Try again
        </Button>
      </div>
    );
  }
  if (items.length === 0) {
    const searching = !!q.trim();
    return (
      <div className="flex flex-1 items-center justify-center" data-testid="mail-empty">
        <EmptyState icon={searching ? <SearchX /> : <Inbox />} title={searching ? 'No results' : 'Nothing here'} className="py-10">
          {emptyWords(folder, searching)}
        </EmptyState>
      </div>
    );
  }
  return (
    <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <ul aria-label="Conversations">
        {items.map((item) => (
          <Row key={item.id} box={box} folder={folder} item={item} q={q} open={openId === item.id} cursor={cursorId === item.id} onArchive={onArchive} onTrash={onTrash} onMark={onMark} tidy={tidy} selected={selected?.has(item.id)} selecting={!!selected?.size} onSelect={onSelect} />
        ))}
      </ul>
      {hasMore && (
        <div className="flex justify-center p-3">
          <Button size="sm" variant="ghost" onClick={onMore} disabled={loadingMore}>
            {loadingMore && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Show older mail
          </Button>
        </div>
      )}
    </div>
  );
}
