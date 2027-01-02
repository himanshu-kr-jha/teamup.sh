import { useState, useEffect, useMemo, useRef, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Bot, Hash, LoaderCircle, Megaphone, Paperclip, Search, SquareCheckBig, TriangleExclamationPoint, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { Kbd } from '@teamup/ui/kbd';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { channelsApi, messagesApi, orgApi, type SearchHit } from '@/shared/api/client';
import { useAuth } from '@/features/auth/AuthProvider';
import { useDebounced } from '@/shared/hooks/useDebounced';
import { messageLink, renderHighlight } from './highlight';
import { previewText } from '@/shared/richText/format';
import { asksServer as worthAsking, findConversations, findPeople, findsYou, findTasks, SEARCH_FRESH_MS, SERVER_MIN_LETTERS, SERVER_PAUSE_MS, taskSearch, unreadText } from './find';
import { useOpenChat } from './useOpenChat';
import { formatRelativeTime, cn } from '@/shared/utils/cn';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { IS_MAC } from '@/shared/shortcuts/keys';

/** What the box finds, said in full to a screen reader and in the tooltip. */
export const SEARCH_LABEL = 'Search people, groups, messages, files and tasks';

/** How many of each the box shows; the search page has every message. */
const BOX = { people: 5, groups: 5, messages: 5, files: 4, tasks: 5 };

const SECTIONS = ['People', 'Groups', 'Messages', 'Files', 'Tasks'] as const;
type Section = (typeof SECTIONS)[number];

interface Result {
  key: string;
  /** None for the last row, the search page. */
  section: Section | null;
  /** What a screen reader reads for the option. */
  label: string;
  content: ReactNode;
  run: () => void | Promise<void>;
}

const LISTBOX_ID = 'topbar-search-results';
const optionId = (key: string) => `topbar-search-${key}`;
const headingId = (s: Section) => `topbar-search-section-${s.toLowerCase()}`;

/** The round picture at the start of a row that is not a person. */
function Disc({ children }: { children: ReactNode }) {
  return <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground">{children}</span>;
}

function ConversationIcon({ type }: { type: string }) {
  const Icon = type === 'feed' ? Bot : type === 'announcement' ? Megaphone : Hash;
  return (
    <Disc>
      <Icon className="h-4 w-4" aria-hidden="true" />
    </Disc>
  );
}

/** A row with a picture, a name and a line under it. */
function Row({ picture, title, detail, end }: { picture: ReactNode; title: ReactNode; detail?: ReactNode; end?: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-3">
      {picture}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm">{title}</span>
        {detail && <span className="block truncate text-xs text-muted-foreground">{detail}</span>}
      </span>
      {end}
    </span>
  );
}

/**
 * The search box in the top bar. It finds people, groups, messages, files and
 * tasks in one go, each in a section of its own, as WhatsApp's search does:
 * people typed a colleague's name here and found nothing when it searched
 * messages only. People and groups come from lists the app already holds, so
 * they show as you type; messages, files and tasks are asked of the server
 * once typing pauses.
 */
export function SearchBox({ variant = 'bar' }: { variant?: 'bar' | 'sidebar' } = {}) {
  const inSidebar = variant === 'sidebar';
  const navigate = useNavigate();
  const { user } = useAuth();
  const openChat = useOpenChat();
  const [term, setTerm] = useState('');
  const [open, setOpen] = useState(false);
  // Which result the arrow keys are on, by key, so results arriving from the
  // server do not move it to another one. None until an arrow is pressed.
  const [activeKey, setActiveKey] = useState<string | null>(null);
  // On a phone the box is an icon until tapped, then takes the header's whole
  // width. There was no search on a phone at all before.
  const [expanded, setExpanded] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  // The box is already in the page, hidden, so autofocus never fires; opened,
  // it takes the focus so the keyboard comes up at once.
  useEffect(() => {
    if (expanded) inputRef.current?.focus();
  }, [expanded]);
  // "/" lands here on a page with no search of its own; a page that has one
  // binds it at a higher priority.
  useShortcut(
    'search',
    () => {
      if (window.matchMedia('(min-width: 768px)').matches) inputRef.current?.focus();
      else {
        setExpanded(true);
        setOpen(true);
      }
    },
    { priority: -1 }
  );
  const finish = () => {
    setOpen(false);
    setTerm('');
    setExpanded(false);
  };

  const typed = term.trim();
  // Asked once typing pauses, and only from three letters (see find.ts).
  const debounced = useDebounced(typed, SERVER_PAUSE_MS);
  const asksServer = worthAsking(debounced);

  useEffect(() => {
    const onClickAway = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onClickAway);
    return () => document.removeEventListener('mousedown', onClickAway);
  }, []);

  // The lists the app already keeps, so people and groups answer the first letter.
  const { data: usersData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const { data: channelsData } = useQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list() });

  // A quick look: the best few. The whole list, with filters and paging, is the search page.
  // Each takes the signal React Query cancels when the words change, so a
  // search for words already replaced stops on the server too.
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ['search', debounced],
    queryFn: ({ signal }) => messagesApi.search({ q: debounced, limit: BOX.messages }, { signal }),
    enabled: asksServer,
    staleTime: SEARCH_FRESH_MS,
    retry: false,
  });
  // Files are matched by name from the same box: looking for something
  // somebody shared is the same act as looking for what they said about it.
  const { data: fileData, isFetching: fetchingFiles } = useQuery({
    queryKey: ['search-files', debounced],
    queryFn: ({ signal }) => messagesApi.searchFiles({ q: debounced, limit: BOX.files }, { signal }),
    enabled: asksServer,
    staleTime: SEARCH_FRESH_MS,
    retry: false,
  });
  const { data: taskData, isFetching: fetchingTasks } = useQuery({ ...taskSearch(debounced), enabled: asksServer });

  const searching = asksServer && (isFetching || fetchingFiles || fetchingTasks);
  // Typed more than the server has been asked about yet.
  const waiting = worthAsking(typed) && debounced !== typed;

  const seeAll = () => {
    if (typed.length < 2) return;
    finish();
    navigate(`/search?q=${encodeURIComponent(typed)}`);
  };

  const results = useMemo<Result[]>(() => {
    if (!typed) return [];
    const go = (path: string) => () => {
      finish();
      navigate(path);
    };
    const out: Result[] = [];

    // Your own chat, first among the people, as WhatsApp's "You".
    if (user && findsYou(user as any, typed)) {
      const name = `${user.name || user.email} (You)`;
      out.push({
        key: 'person-you',
        section: 'People',
        label: `${name}, message yourself`,
        content: (
          <Row
            picture={<PersonAvatar userId={user.id} name={user.name} className="h-8 w-8" fallbackClassName="text-xs" decorative />}
            title={<span className="font-medium">{name}</span>}
            detail="Message yourself"
          />
        ),
        run: async () => {
          const id = await openChat(user.id);
          if (id) go(`/chat/${id}`)();
        },
      });
    }

    for (const p of findPeople<any>(usersData?.data ?? [], typed, user?.id).slice(0, BOX.people)) {
      const name = p.name || p.email;
      out.push({
        key: `person-${p.id}`,
        section: 'People',
        label: name,
        content: (
          <Row
            picture={<PersonAvatar userId={p.id} name={p.name} src={p.avatarUrl} className="h-8 w-8" fallbackClassName="text-xs" decorative />}
            title={<span className="font-medium">{name}</span>}
            detail={p.jobTitle || p.email}
          />
        ),
        run: async () => {
          const id = await openChat(p.id);
          if (id) go(`/chat/${id}`)();
        },
      });
    }

    for (const c of findConversations<any>(channelsData?.data ?? [], typed).slice(0, BOX.groups)) {
      const name = c.name || 'Unnamed';
      const unread = c.unreadCount > 0 ? unreadText(c.unreadCount) : null;
      out.push({
        key: `group-${c.id}`,
        section: 'Groups',
        label: unread ? `${name}, ${unread} unread` : name,
        content: (
          <Row
            picture={<ConversationIcon type={c.type} />}
            title={<span className={unread ? 'font-semibold' : 'font-medium'}>{name}</span>}
            detail={c.type === 'feed' ? 'Feed' : c.memberCount ? `${c.memberCount} ${c.memberCount === 1 ? 'member' : 'members'}` : undefined}
            end={
              unread && (
                <span className="flex h-5 min-w-[1.25rem] shrink-0 items-center justify-center rounded-full bg-primary px-1.5 text-xs font-semibold text-primary-foreground">
                  {unread}
                </span>
              )
            }
          />
        ),
        run: go(`/chat/${c.id}`),
      });
    }

    if (asksServer) {
      for (const r of (data?.data ?? []) as SearchHit[]) {
        out.push({
          key: `message-${r.id}`,
          section: 'Messages',
          label: `${r.userName} in ${r.channelName || 'channel'}: ${previewText(r.content, 'chat')}`,
          content: (
            <span className="block min-w-0">
              <span className="block truncate text-xs text-muted-foreground">
                {r.channelName || 'channel'} · {r.userName} · {formatRelativeTime(r.createdAt)}
              </span>
              <span className="mt-0.5 line-clamp-2 block break-words text-sm">{renderHighlight(r.highlight || r.content)}</span>
            </span>
          ),
          run: go(messageLink(r)),
        });
      }
      for (const f of (fileData?.data ?? []) as any[]) {
        out.push({
          key: `file-${f.id}`,
          section: 'Files',
          label: f.filename,
          content: (
            <Row
              picture={
                <Disc>
                  <Paperclip className="h-4 w-4" aria-hidden="true" />
                </Disc>
              }
              title={f.filename}
              detail={`${f.channelName || 'channel'} · ${f.uploaderName} · ${formatRelativeTime(f.createdAt)}`}
            />
          ),
          run: go(`/chat/${f.channelId}`),
        });
      }
      for (const t of findTasks<any>(taskData?.data ?? [], debounced).slice(0, BOX.tasks)) {
        out.push({
          key: `task-${t.id}`,
          section: 'Tasks',
          label: t.key ? `${t.title}, ${t.key}` : t.title,
          content: (
            <Row
              picture={
                <Disc>
                  <SquareCheckBig className="h-4 w-4" aria-hidden="true" />
                </Disc>
              }
              title={t.title}
              detail={[t.key, t.assigneeName].filter(Boolean).join(' · ') || undefined}
            />
          ),
          run: go(`/tasks/${t.id}`),
        });
      }
    }
    if (typed.length > 1 && !isError) {
      out.push({
        key: 'see-all',
        section: null,
        label: `See all messages for “${typed}”`,
        content: (
          <span className="flex min-w-0 items-center gap-2 text-sm font-medium text-primary">
            <Search className="h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0 truncate">See all messages for “{typed}”</span>
          </span>
        ),
        run: seeAll,
      });
    }
    return out;
    // finish, seeAll and go close over state setters and navigate only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typed, debounced, asksServer, usersData, channelsData, data, fileData, taskData, isError, user, openChat]);

  // A new search starts with nothing chosen.
  useEffect(() => setActiveKey(null), [typed]);
  const activeIndex = results.findIndex((r) => r.key === activeKey);

  useEffect(() => {
    if (activeKey) document.getElementById(optionId(activeKey))?.scrollIntoView({ block: 'nearest' });
  }, [activeKey]);

  const showList = open && typed.length > 0;

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') {
      finish();
      return;
    }
    if (e.target !== inputRef.current) return;
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && showList && results.length > 0) {
      e.preventDefault();
      const n = results.length;
      const step = e.key === 'ArrowDown' ? 1 : -1;
      const next = activeIndex < 0 ? (step === 1 ? 0 : n - 1) : (activeIndex + step + n) % n;
      setActiveKey(results[next].key);
    } else if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      e.preventDefault();
      if (showList && activeIndex >= 0) void results[activeIndex].run();
      else seeAll();
    }
  };

  const found = results.some((r) => r.section);
  const option = (r: Result) => (
    <div
      key={r.key}
      id={optionId(r.key)}
      role="option"
      aria-selected={r.key === activeKey}
      aria-label={r.label}
      // The input keeps the focus, and with it the keyboard on a phone.
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => void r.run()}
      className={cn('mx-1 cursor-pointer rounded-md px-2 py-2 hover:bg-accent', r.key === activeKey && 'bg-accent text-accent-foreground')}
    >
      {r.content}
    </div>
  );

  return (
    <>
    {!inSidebar && (
    <Button
      variant="ghost"
      size="icon"
      className={cn('ml-auto md:hidden', expanded && 'hidden')}
      aria-label={SEARCH_LABEL}
      onClick={() => {
        setExpanded(true);
        setOpen(true);
      }}
    >
      <Search className="h-5 w-5" />
    </Button>
    )}
    <div
      ref={containerRef}
      className={cn(
        inSidebar
          ? 'relative w-full min-w-0'
          : expanded
          ? 'fixed inset-x-0 top-[env(safe-area-inset-top)] z-[60] flex h-16 items-center gap-2 border-b border-border bg-background px-3 md:relative md:inset-auto md:h-auto md:w-96 md:min-w-0 md:shrink md:border-0 md:p-0'
          : 'relative hidden min-w-0 shrink md:block md:w-96'
      )}
      onKeyDown={onKeyDown}
    >
      <div className="relative min-w-0 flex-1">
      <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
      <Input
        ref={inputRef}
        type="search"
        enterKeyHint="search"
        role="combobox"
        aria-expanded={showList}
        aria-controls={LISTBOX_ID}
        aria-autocomplete="list"
        aria-activedescendant={showList && activeKey ? optionId(activeKey) : undefined}
        value={term}
        onChange={(e) => {
          setTerm(e.target.value);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        placeholder={inSidebar ? 'Search or jump to' : 'Search people, groups, messages…'}
        aria-label={SEARCH_LABEL}
        {...shortcutHint('search', SEARCH_LABEL)}
        className={cn('pl-10', inSidebar && 'h-[2.125rem] bg-background pr-12 text-small [&::-webkit-search-cancel-button]:hidden')}
      />
      {inSidebar && !searching && !term && (
        // Ctrl+K (Cmd+K on a Mac) comes here while the sidebar shows this box; see the Sidebar.
        <Kbd className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 bg-transparent" aria-hidden="true">
          {IS_MAC ? '⌘K' : 'Ctrl K'}
        </Kbd>
      )}
      {/* TeamUp's own clear in place of the browser's blue cross. */}
      {inSidebar && !searching && term && (
        <IconButton
          label="Clear search"
          variant="ghost"
          size="sm"
          className="absolute right-1 top-1/2 h-7 w-7 -translate-y-1/2 text-muted-foreground"
          onClick={() => {
            setTerm('');
            inputRef.current?.focus();
          }}
        >
          <X aria-hidden="true" />
        </IconButton>
      )}
      {searching && <LoaderCircle className="absolute right-3 top-1/2 h-4 w-4 -translate-y-1/2 animate-spin text-muted-foreground" />}
      </div>
      {expanded && (
        <Button variant="ghost" size="icon" className="shrink-0 md:hidden" aria-label="Close search" onClick={finish}>
          <X className="h-5 w-5" />
        </Button>
      )}

      {showList && (
        <div
          ref={listRef}
          id={LISTBOX_ID}
          role="listbox"
          aria-label="Search results"
          className={cn(
            'absolute left-0 top-full z-50 mt-1 max-h-[calc(100dvh-5rem)] overflow-y-auto overscroll-contain rounded-lg border border-border bg-popover text-popover-foreground shadow-lg md:max-h-[min(36rem,calc(100dvh-6rem))]',
            // From the sidebar the results open wider than it, over the page.
            inSidebar ? 'w-[min(28rem,calc(100vw-2rem))]' : 'right-0 mx-2 md:mx-0'
          )}
        >
          {SECTIONS.map((s) => {
            const rows = results.filter((r) => r.section === s);
            const failed = s === 'Messages' && asksServer && isError && !isFetching;
            if (rows.length === 0 && !failed) return null;
            return (
              <div key={s} role="group" aria-labelledby={headingId(s)} className="border-b border-border pb-1 last:border-b-0">
                <p id={headingId(s)} className="px-3 pb-1 pt-2.5 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                  {s}
                </p>
                {failed && (
                  <div role="alert" className="flex flex-col items-center gap-2 p-4 text-center text-sm">
                    <TriangleExclamationPoint className="h-5 w-5 text-muted-foreground" aria-hidden="true" />
                    <p>Search is not working right now.</p>
                    <Button variant="outline" size="sm" onMouseDown={(e) => e.preventDefault()} onClick={() => void refetch()}>
                      Try again
                    </Button>
                  </div>
                )}
                {rows.map(option)}
              </div>
            );
          })}
          {!found && !searching && !waiting && !(asksServer && isError) && (
            <p className="px-3 py-3 text-sm text-muted-foreground">
              {typed.length >= SERVER_MIN_LETTERS ? (
                <>Nothing matches “{typed}”.</>
              ) : (
                <>No people or groups match “{typed}”. Type more to search messages, files and tasks.</>
              )}
            </p>
          )}
          {results
            .filter((r) => !r.section)
            .map((r) => (
              <div key={r.key} className="py-1">
                {option(r)}
              </div>
            ))}
        </div>
      )}
    </div>
    </>
  );
}
