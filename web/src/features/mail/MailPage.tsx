import { useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { Navigate, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, LoaderCircle, Mail, MailOpen, PenLine, Search, Trash, X } from 'lucide-react';
import { Switch } from '@teamup/ui/switch';
import { Button, IconButton } from '@teamup/ui/button';
import { Badge } from '@teamup/ui/badge';
import { Kbd } from '@teamup/ui/kbd';
import { Input } from '@teamup/ui/input';
import { cn } from '@/shared/utils/cn';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { useToast } from '@teamup/ui/use-toast';
import { useMailMe } from './api';
import { openDraft, useOpenCompose } from './composeOpen';
import { Conversation, NothingOpen } from './Conversation';
import { FolderNav } from './FolderNav';
import { ThreadList } from './ThreadList';
import { ListHeader, searchWords } from './ListHeader';
import { SWIPE_TIP, markSwipeTipSeen, swipeTipDue } from './swipeTip';
import { ScheduledPane } from './Scheduled';
import { LIST_FILTERS, MAIL_REFRESH_MS, filterThreads, offersArchive, isFolderKey, isOtherFolder, mailHref, positionWords, stepCursor, type FolderKey, type ListFilter } from './list';
import { UndoToast, refreshMail, useMailMoves } from './moves';
import { AccessBand } from './AccessBand';
import { accessOver, bareName, endedAccessName, endedSentence, rememberOpened } from './access';
import { canWrite, isAccess, isOwn, isShared, mayTidy } from './shared';
import { MAIL_KEYS, mailError, mailReadApi, mailStatus, mailUnreachable, useMailBoxes, type ThreadPage } from './readApi';

/** How long typing rests before the results follow it. */
const SEARCH_PAUSE_MS = 300;

/** A key pressed on a button, link or menu item means that control, not "open the row". */
function onControl(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  return !!el?.closest?.('a, button, [role="menuitem"], [role="option"], [role="tab"]');
}

function SearchBox({
  q,
  onSearch,
  inputRef,
  words,
  children,
}: {
  q: string;
  onSearch: (q: string) => void;
  inputRef: RefObject<HTMLInputElement>;
  words: string;
  children?: ReactNode;
}) {
  const [text, setText] = useState(q);
  const sent = useRef(q);
  const timer = useRef<ReturnType<typeof setTimeout>>();

  // The address is the truth: Back, or a link, puts its words in the box.
  useEffect(() => {
    if (q !== sent.current) {
      sent.current = q;
      setText(q);
    }
  }, [q]);
  useEffect(() => () => clearTimeout(timer.current), []);

  const go = (value: string) => {
    clearTimeout(timer.current);
    if (value === sent.current) return;
    sent.current = value;
    onSearch(value);
  };

  return (
    <div role="search" className="shrink-0 border-b border-border px-3 py-2 lg:px-4">
      <div className="relative">
        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input
          ref={inputRef}
          type="search"
          enterKeyHint="search"
          aria-label={words}
          placeholder={words}
          value={text}
          onChange={(e) => {
            const value = e.target.value;
            setText(value);
            clearTimeout(timer.current);
            timer.current = setTimeout(() => go(value), SEARCH_PAUSE_MS);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') go(text);
            if (e.key === 'Escape') {
              if (text) {
                setText('');
                go('');
              } else (e.target as HTMLElement).blur();
            }
          }}
          className="h-10 rounded-lg bg-muted/50 pl-9 pr-10 [&::-webkit-search-cancel-button]:hidden"
        />
        {text ? (
          <IconButton
            label="Clear search"
            size="sm"
            className="absolute right-1 top-1/2 size-8 -translate-y-1/2 text-muted-foreground"
            onClick={() => {
              setText('');
              go('');
              inputRef.current?.focus();
            }}
          >
            <X aria-hidden="true" />
          </IconButton>
        ) : (
          <Kbd className="pointer-events-none absolute right-3 top-1/2 hidden -translate-y-1/2 lg:inline-flex" aria-hidden="true">
            /
          </Kbd>
        )}
      </div>
      {children}
    </div>
  );
}

/** All, Unread, From people, Attachments: which of the listed conversations show (MailMain board). */
export function FilterTabs({ filter, onFilter }: { filter: ListFilter; onFilter: (f: ListFilter) => void }) {
  return (
    <div role="group" aria-label="Show" className="mt-2 hidden gap-1.5 lg:flex">
      {LIST_FILTERS.map((f) => {
        const on = f.key === filter;
        return (
          <Button
            key={f.key}
            type="button"
            variant="ghost"
            aria-pressed={on}
            onClick={() => onFilter(f.key)}
            className={cn(
              'h-7 shrink-0 whitespace-nowrap rounded-full px-3 text-small font-normal',
              on ? 'bg-foreground font-semibold text-background hover:bg-foreground/90 hover:text-background' : 'border border-input bg-background text-foreground hover:bg-accent'
            )}
          >
            {f.label}
          </Button>
        );
      })}
    </div>
  );
}

/** Once, on a phone: rows swipe (PhoneMail board). Goes after a few seconds. */
function SwipeTip() {
  const phone = !useMediaQuery('(min-width: 1024px)');
  const [shown, setShown] = useState(() => phone && swipeTipDue(localStore()));
  useEffect(() => {
    if (!shown) return;
    markSwipeTipSeen(localStore());
    const t = setTimeout(() => setShown(false), 6000);
    return () => clearTimeout(t);
  }, [shown]);
  if (!shown || !phone) return null;
  return (
    <div role="status" className="pointer-events-none fixed inset-x-4 bottom-[calc(8.5rem+env(safe-area-inset-bottom))] z-30 flex justify-center lg:hidden">
      {/* Never in the way: a tap goes through to the row under it. */}
      <p className="rounded-lg bg-foreground px-4 py-2.5 text-small text-background shadow-overlay">{SWIPE_TIP}</p>
    </div>
  );
}

function localStore(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** Over the list while rows are chosen: how many, and what can be done to them together (MailMain board). */
function ChosenBar({
  count,
  folder,
  onArchive,
  onTrash,
  onRead,
  onClear,
}: {
  count: number;
  folder: FolderKey;
  onArchive: () => void;
  onTrash: () => void;
  onRead: (read: boolean) => void;
  onClear: () => void;
}) {
  return (
    <div role="toolbar" aria-label="Chosen conversations" data-testid="mail-chosen" className="hidden shrink-0 items-center gap-1 border-b border-border bg-primary-subtle/50 px-3 py-1.5 lg:flex lg:px-4">
      <span className="min-w-0 flex-1 truncate text-small font-medium">{count === 1 ? '1 selected' : `${count} selected`}</span>
      {offersArchive(folder) && (
        <IconButton label="Archive" size="sm" onClick={onArchive}>
          <Archive aria-hidden="true" />
        </IconButton>
      )}
      {folder !== 'trash' && folder !== 'sent' && folder !== 'drafts' && (
        <IconButton label="Move to trash" size="sm" onClick={onTrash}>
          <Trash aria-hidden="true" />
        </IconButton>
      )}
      <IconButton label="Mark read" size="sm" onClick={() => onRead(true)}>
        <MailOpen aria-hidden="true" />
      </IconButton>
      <IconButton label="Mark unread" size="sm" onClick={() => onRead(false)}>
        <Mail aria-hidden="true" />
      </IconButton>
      <IconButton label="Clear the choice" size="sm" onClick={onClear}>
        <X aria-hidden="true" />
      </IconButton>
    </div>
  );
}

/** "Notify me about new mail here": nobody is told about a shared inbox until they switch this on. */
function WatchSwitch({ box }: { box: { id: string; watching?: boolean; role?: string } }) {
  const client = useQueryClient();
  const toast = useToast();
  const id = useId();
  const [on, setOn] = useState(!!box.watching);
  const [busy, setBusy] = useState(false);
  // The server's answer wins when the list of boxes comes again.
  useEffect(() => setOn(!!box.watching), [box.watching]);
  // The switch moves once the server has kept the choice, so it never shows a choice that a
  // reload or a dropped request would lose.
  const change = async (next: boolean) => {
    setBusy(true);
    try {
      await mailReadApi.watch(box.id, next);
      setOn(next);
      await client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
    } catch (err) {
      toast.error(mailError(err, 'Could not change that.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex shrink-0 items-center gap-3 px-3 py-2 lg:px-4">
      <label htmlFor={id} className="min-w-0 flex-1 cursor-pointer text-small text-muted-foreground">
        Notify me about new mail here
      </label>
      {/* A read grant reads, archives, marks and moves, but neither replies nor deletes for good. */}
      {box.role === 'read' && (
        <Badge variant="secondary" className="shrink-0" title="You can read and tidy this inbox, but not reply from it.">
          Read only
        </Badge>
      )}
      <Switch id={id} checked={on} disabled={busy} onCheckedChange={(next) => void change(next)} />
    </div>
  );
}

function EmptyTrash({ box }: { box: string }) {
  const client = useQueryClient();
  const toast = useToast();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      await mailReadApi.emptyTrash(box);
      setAsking(false);
    } catch (err) {
      toast.error(mailError(err, 'Could not empty the trash.'));
    } finally {
      setBusy(false);
      refreshMail(client);
    }
  };
  return (
    <>
      <div className="flex shrink-0 items-center gap-2 border-b border-border bg-muted/40 px-3 py-1.5 text-caption text-muted-foreground lg:px-4">
        <span className="min-w-0 flex-1">Mail in the trash is deleted after 30 days.</span>
        <Button size="sm" variant="ghost" className="shrink-0" onClick={() => setAsking(true)}>
          <Trash aria-hidden="true" />
          Empty trash
        </Button>
      </div>
      <Dialog open={asking} onOpenChange={(next) => !busy && setAsking(next)}>
        <DialogContent role="alertdialog" className="max-w-md">
          <DialogHeader>
            <DialogTitle>Empty the trash?</DialogTitle>
            <DialogDescription>Everything in the trash is deleted for good. This cannot be undone.</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setAsking(false)} disabled={busy}>
              Cancel
            </Button>
            <Button variant="destructive" onClick={() => void run()} disabled={busy}>
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Empty trash
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

/**
 * TeamUp Mail: folders on the left, the folder's conversations in the middle,
 * the open conversation on the right. On a phone these are one screen at a
 * time: the folder picker and the list, or the conversation full screen.
 */
export function MailPage() {
  const { box: boxParam, folder: folderParam, thread: threadId } = useParams();
  const [params, setParams] = useSearchParams();
  const q = params.get('q') ?? '';
  const me = useMailMe();
  const boxes = useMailBoxes();

  if (me.isLoading) return null;
  // Mail is for people who have a mailbox; anybody else has nothing here.
  if (me.data?.on !== true) return <Navigate to="/chat" replace />;
  if (boxes.isLoading) {
    return (
      <div className="flex h-full items-center justify-center text-muted-foreground" role="status">
        <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
        Loading
      </div>
    );
  }
  if (boxes.error || !boxes.data) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center" role="alert" data-testid="mail-error">
        <p className="max-w-sm text-sm text-muted-foreground">{mailError(boxes.error, 'Could not load your mail.')}</p>
        <Button size="sm" variant="outline" onClick={() => void boxes.refetch()}>
          Try again
        </Button>
      </div>
    );
  }
  rememberOpened(boxes.data);
  const own = boxes.data.find(isOwn) ?? boxes.data[0];
  if (!own) return <Navigate to="/chat" replace />;
  // Send later's Scheduled folder, beside the six.
  if (boxParam && folderParam === 'scheduled' && boxes.data.some((b) => b.id === boxParam)) {
    return <ScheduledScreen box={boxParam} boxes={boxes.data} q={q} />;
  }
  if (!boxParam || !isFolderKey(folderParam)) {
    return <Navigate to={mailHref(boxParam ?? own.id, 'inbox', undefined, q)} replace />;
  }
  const box = boxes.data.find((b) => b.id === boxParam);
  // A mailbox opened for reading whose opening has ended says so, rather than the page moving on without a word.
  if (!box && endedAccessName(boxParam)) return <AccessEnded name={endedAccessName(boxParam)} ownId={own.id} />;
  if (!box) return <Navigate to={mailHref(own.id, 'inbox')} replace />;
  // A folder besides the six that the mailbox no longer has goes back to the Inbox.
  if (isOtherFolder(folderParam) && !box.otherFolders?.some((f) => `folder-${f.id}` === folderParam)) {
    return <Navigate to={mailHref(box.id, 'inbox', undefined, q)} replace />;
  }

  return (
    <MailScreen
      box={box.id}
      boxes={boxes.data}
      folder={folderParam}
      threadId={threadId}
      q={q}
      onSearch={(value) =>
        setParams(
          (prev) => {
            const next = new URLSearchParams(prev);
            if (value.trim()) next.set('q', value.trim());
            else next.delete('q');
            return next;
          },
          { replace: true }
        )
      }
    />
  );
}

/** The Scheduled folder beside the folder column. */
function ScheduledScreen({ box, boxes, q }: { box: string; boxes: NonNullable<ReturnType<typeof useMailBoxes>['data']>; q: string }) {
  const { compose } = useOpenCompose(box);
  return (
    <div className="relative flex h-full min-h-0 flex-col bg-background" data-testid="mail-page">
      <div className="relative flex min-h-0 flex-1">
        <FolderNav box={box} boxes={boxes} q={q} onCompose={() => void compose()} />
        <ScheduledPane box={box} />
      </div>
    </div>
  );
}

/** In place of a mailbox whose opening has ended: whose it was, and the way back to the person's own mail. */
function AccessEnded({ name, ownId }: { name: string; ownId: string }) {
  const navigate = useNavigate();
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center" role="status" data-testid="access-ended">
      <p className="max-w-sm text-sm text-muted-foreground">{endedSentence(name)}</p>
      <Button size="sm" variant="outline" onClick={() => void navigate(mailHref(ownId, 'inbox'))}>
        Go to your Inbox
      </Button>
    </div>
  );
}

/** Now, again every 30 seconds, so a page left open notices an opening's time is over. */
function useNow(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = window.setInterval(() => setNow(new Date()), 30_000);
    return () => window.clearInterval(t);
  }, []);
  return now;
}

function MailScreen({
  box,
  boxes,
  folder,
  threadId,
  q,
  onSearch,
}: {
  box: string;
  boxes: NonNullable<ReturnType<typeof useMailBoxes>['data']>;
  folder: FolderKey;
  threadId?: string;
  q: string;
  onSearch: (q: string) => void;
}) {
  const navigate = useNavigate();
  const { move, mark } = useMailMoves(box, folder);
  const searchRef = useRef<HTMLInputElement>(null);
  const { compose } = useOpenCompose(box);
  const write = useCallback(() => void compose(), [compose]);
  const [cursor, setCursor] = useState<string | null>(null);
  const here = boxes.find((b) => b.id === box);
  const watchBox = isShared(here) ? here : undefined;
  // A mailbox opened for reading is looked at, never changed: no shortcut writes, moves or flags in it.
  const tidy = mayTidy(here);
  const reading = isAccess(here);
  const recorded = reading || here?.kind === 'left';
  const now = useNow();

  const list = useInfiniteQuery({
    queryKey: [...MAIL_KEYS.threads, box, folder, q],
    queryFn: ({ pageParam }) => mailReadApi.threads(box, folder, q, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: (last: ThreadPage) => last.next,
    staleTime: 15_000,
    // Every page listed in a mailbox whose reading is recorded is a row of the record: it is listed when asked, not
    // again by itself.
    refetchInterval: recorded ? false : MAIL_REFRESH_MS,
    refetchOnWindowFocus: !recorded,
    retry: (count, err) => !mailUnreachable(err) && mailStatus(err) !== 409 && !(reading && mailStatus(err) === 404) && count < 1,
  });
  // A search page whose place in the list has gone (409) starts again from the top.
  const listClient = useQueryClient();
  const changed = mailStatus(list.error) === 409;
  useEffect(() => {
    if (changed) void listClient.resetQueries({ queryKey: [...MAIL_KEYS.threads, box, folder, q] });
  }, [changed, listClient, box, folder, q]);
  const [filter, setFilter] = useState<ListFilter>('all');
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const items = useMemo(() => {
    const seen = new Set<string>();
    const listed = (list.data?.pages ?? []).flatMap((p) => p.threads).filter((t) => (seen.has(t.id) ? false : (seen.add(t.id), true)));
    return filterThreads(listed, filter);
  }, [list.data, filter]);
  const ids = useMemo(() => items.map((t) => t.id), [items]);
  // The opening is over (its time has passed, or the server no longer opens the mailbox): the box goes from the list,
  // and the page says so in its place.
  const accessEnded = reading && (accessOver(here?.until, now) || mailStatus(list.error) === 404);
  useEffect(() => {
    if (accessEnded) void listClient.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
  }, [accessEnded, listClient]);

  // A new folder or a new search starts at the top.
  useEffect(() => {
    setCursor(null);
    setFilter('all');
    setChosen(new Set());
  }, [box, folder, q]);
  // Only rows still listed stay chosen (a move takes them out).
  const picked = useMemo(() => ids.filter((id) => chosen.has(id)), [ids, chosen]);
  const choose = useCallback(
    (id: string) =>
      setChosen((prev) => {
        const next = new Set(prev);
        if (next.has(id)) next.delete(id);
        else next.add(id);
        return next;
      }),
    []
  );
  const actOnChosen = async (run: () => Promise<unknown>) => {
    setChosen(new Set());
    await run();
  };

  const open = useCallback(
    (id: string) => {
      // A draft is continued, not read.
      if (folder === 'drafts') {
        const item = items.find((t) => t.id === id);
        openDraft(box, item?.messageIds?.[item.messageIds.length - 1] ?? id);
        return;
      }
      void navigate(mailHref(box, folder, id, q));
    },
    [navigate, box, folder, q, items]
  );
  const toList = useCallback(() => void navigate(mailHref(box, folder, undefined, q)), [navigate, box, folder, q]);
  const target = threadId ?? cursor;

  // After something moved out of the list, the cursor lands on its neighbour.
  const neighbour = (id: string) => {
    const at = ids.indexOf(id);
    return ids[at + 1] ?? ids[at - 1] ?? null;
  };

  const act = async (to: 'archive' | 'trash', id: string) => {
    if (id === threadId) toList();
    setCursor(neighbour(id));
    await move([id], to);
  };

  useShortcut('mail.compose', () => {
    if (reading) return false;
    write();
  });
  useShortcut('mail.next', () => {
    const next = stepCursor(ids, threadId ?? cursor, 1);
    if (!next) return false;
    setCursor(next);
    if (threadId) open(next);
  });
  useShortcut('mail.previous', () => {
    const prev = stepCursor(ids, threadId ?? cursor, -1);
    if (!prev) return false;
    setCursor(prev);
    if (threadId) open(prev);
  });
  useShortcut('mail.open', (e) => {
    if (threadId || !cursor || onControl(e.target)) return false;
    open(cursor);
  });
  useShortcut('mail.archive', () => {
    if (!tidy || !target || folder !== 'inbox') return false;
    void act('archive', target);
  });
  useShortcut('mail.trash', () => {
    if (!tidy || !target || folder === 'trash' || folder === 'sent' || folder === 'drafts') return false;
    void act('trash', target);
  });
  useShortcut('mail.markRead', () => {
    if (!tidy || !target) return false;
    void mark([target], true);
  });
  useShortcut('mail.markUnread', () => {
    if (!tidy || !target) return false;
    void mark([target], false);
  });
  useShortcut('mail.search', () => {
    if (!searchRef.current) return false;
    searchRef.current.focus();
  });

  if (accessEnded) {
    return <AccessEnded name={bareName(here?.name || here?.address || '')} ownId={(boxes.find(isOwn) ?? boxes[0]).id} />;
  }
  return (
    <div className="relative flex h-full min-h-0 flex-col bg-background" data-testid="mail-page">
      {reading && here && !accessEnded && <AccessBand name={here.name || here.address || ''} until={here.until} sessionId={here.sessionId} />}
      <div className="relative flex min-h-0 flex-1">
      {/* The folders and the list: all of a phone's screen until a conversation is opened. */}
      <div className={cn(threadId ? 'hidden lg:flex' : 'flex', 'min-h-0 w-full min-w-0 flex-col lg:w-auto lg:flex-row')}>
        <FolderNav box={box} boxes={boxes} q={q} onCompose={write} />
        <div className="flex min-h-0 min-w-0 flex-1 flex-col lg:w-[22rem] lg:flex-none lg:border-r lg:border-border xl:w-[24rem] 2xl:w-[28rem]">
          <ListHeader
            box={here}
            boxes={boxes}
            folder={folder}
            q={q}
            onMarkAllRead={
              tidy && items.some((t) => t.unread) ? () => void mark(items.filter((t) => t.unread).map((t) => t.id), true) : undefined
            }
            onSelectAll={tidy && items.length > 0 ? () => setChosen(picked.length === ids.length ? new Set() : new Set(ids)) : undefined}
            allSelected={picked.length > 0 && picked.length === ids.length}
          />
          {watchBox && <WatchSwitch box={watchBox} />}
          <SearchBox q={q} onSearch={onSearch} inputRef={searchRef} words={searchWords(here)}>
            <FilterTabs filter={filter} onFilter={setFilter} />
          </SearchBox>
          {picked.length > 0 && (
            <ChosenBar
              count={picked.length}
              folder={folder}
              onArchive={() => void actOnChosen(() => move(picked, 'archive'))}
              onTrash={() => void actOnChosen(() => move(picked, 'trash'))}
              onRead={(read) => void actOnChosen(() => mark(picked, read))}
              onClear={() => setChosen(new Set())}
            />
          )}
          {folder === 'trash' && items.length > 0 && !q && here?.role !== 'read' && here?.kind !== 'left' && tidy && <EmptyTrash box={box} />}
          <ThreadList
            box={box}
            folder={folder}
            items={items}
            q={q}
            openId={threadId}
            cursorId={cursor}
            loading={list.isLoading}
            error={list.error}
            hasMore={!!list.hasNextPage}
            loadingMore={list.isFetchingNextPage}
            onMore={() => void list.fetchNextPage()}
            onRetry={() => void list.refetch()}
            onArchive={(id) => void act('archive', id)}
            onTrash={(id) => void act('trash', id)}
            onMark={(id, read) => void mark([id], read)}
            tidy={tidy}
            selected={tidy ? chosen : undefined}
            onSelect={tidy ? choose : undefined}
          />
          {tidy && items.length > 0 && folder !== 'drafts' && <SwipeTip />}
        </div>
      </div>
      {threadId ? (
        <Conversation
          key={`${box}/${threadId}`}
          box={box}
          folder={folder}
          threadId={threadId}
          q={q}
          position={{
            words: positionWords(ids, threadId, filter === 'all' && !q ? (here?.folders.find((f) => f.role === folder)?.total ?? 0) : 0),
            newer: ids.indexOf(threadId) > 0 ? () => open(ids[ids.indexOf(threadId) - 1]) : undefined,
            older: ids.indexOf(threadId) >= 0 && ids.indexOf(threadId) < ids.length - 1 ? () => open(ids[ids.indexOf(threadId) + 1]) : undefined,
          }}
        />
      ) : (
        <NothingOpen />
      )}
      {/* On a phone New email floats over the list, above the bottom bar. */}
      {!threadId && canWrite(boxes) && !reading && (
        <Button
          type="button"
          size="lg"
          onClick={write}
          className="absolute bottom-[calc(1rem+var(--update-offer-lift,0px))] right-4 z-20 h-14 gap-2 rounded-2xl px-5 shadow-dialog lg:hidden"
        >
          <PenLine aria-hidden="true" />
          New email
        </Button>
      )}
      </div>
      <UndoToast />
    </div>
  );
}
