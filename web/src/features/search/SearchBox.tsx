import { useState, useEffect, useRef } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { TriangleExclamationPoint, Search, LoaderCircle, Paperclip, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { messagesApi, type SearchHit } from '@/shared/api/client';
import { messageLink, renderHighlight } from './highlight';
import { formatRelativeTime, cn } from '@/shared/utils/cn';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';

/** How many of each the box shows; the search page has the rest. */
const BOX_MESSAGES = 8;
const BOX_FILES = 6;

/**
 * The header search box was decorative and the endpoint behind it did not
 * exist. Both now do: this searches messages the user is allowed to read.
 */
export function SearchBox() {
  const navigate = useNavigate();
  const [term, setTerm] = useState('');
  const [debounced, setDebounced] = useState('');
  const [open, setOpen] = useState(false);
  // On a phone the box is an icon until tapped, then takes the header's whole
  // width. There was no search on a phone at all before.
  const [expanded, setExpanded] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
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

  // Debounced so typing does not fire a query per keystroke.
  useEffect(() => {
    const t = setTimeout(() => setDebounced(term.trim()), 250);
    return () => clearTimeout(t);
  }, [term]);

  useEffect(() => {
    const onClickAway = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onClickAway);
    return () => document.removeEventListener('mousedown', onClickAway);
  }, []);

  // A quick look: the best few. The whole list, with filters and paging, is the search page.
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ['search', debounced],
    queryFn: () => messagesApi.search({ q: debounced, limit: BOX_MESSAGES }),
    enabled: debounced.length > 1,
    retry: false,
  });
  // Files are matched by name from the same box: looking for something
  // somebody shared is the same act as looking for what they said about it.
  const { data: fileData, isFetching: fetchingFiles } = useQuery({
    queryKey: ['search-files', debounced],
    queryFn: () => messagesApi.searchFiles({ q: debounced, limit: BOX_FILES }),
    enabled: debounced.length > 1,
  });

  const results: SearchHit[] = data?.data ?? [];
  const files = fileData?.data ?? [];
  const searching = isFetching || fetchingFiles;
  const nothing = results.length === 0 && files.length === 0;
  // Everything the box found, with room for filters and more, on the page of its own.
  const seeAll = () => {
    const q = term.trim();
    if (q.length < 2) return;
    finish();
    navigate(`/search?q=${encodeURIComponent(q)}`);
  };

  return (
    <>
    <Button
      variant="ghost"
      size="icon"
      className={cn('ml-auto md:hidden', expanded && 'hidden')}
      aria-label="Search messages and files"
      onClick={() => {
        setExpanded(true);
        setOpen(true);
      }}
    >
      <Search className="h-5 w-5" />
    </Button>
    <div
      ref={containerRef}
      className={cn(
        expanded
          ? 'fixed inset-x-0 top-[env(safe-area-inset-top)] z-[60] flex h-16 items-center gap-2 border-b border-border bg-background px-3 md:relative md:inset-auto md:h-auto md:w-96 md:min-w-0 md:shrink md:border-0 md:p-0'
          : 'relative hidden min-w-0 shrink md:block md:w-96'
      )}
      onKeyDown={(e) => {
        if (e.key === 'Escape') finish();
        if (e.key === 'Enter' && e.target === inputRef.current) seeAll();
      }}
    >
      <div className="relative min-w-0 flex-1">
      <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
      <Input
        ref={inputRef}
        type="search"
        enterKeyHint="search"
        value={term}
        onChange={(e) => {
          setTerm(e.target.value);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        placeholder="Search messages and files…"
        aria-label="Search messages and files"
        {...shortcutHint('search', 'Search messages and files')}
        className="pl-10"
      />
      {searching && <LoaderCircle className="absolute right-3 top-1/2 h-4 w-4 -translate-y-1/2 animate-spin text-muted-foreground" />}
      </div>
      {expanded && (
        <Button variant="ghost" size="icon" className="shrink-0 md:hidden" aria-label="Close search" onClick={finish}>
          <X className="h-5 w-5" />
        </Button>
      )}

      {open && debounced.length > 1 && (
        <div className="absolute left-0 right-0 top-full z-50 mx-2 mt-1 max-h-[70vh] overflow-y-auto rounded-lg border border-border bg-popover shadow-lg md:mx-0 md:max-h-96">
          {isError && !searching && (
            <div role="alert" className="flex flex-col items-center gap-2 p-4 text-center text-sm">
              <TriangleExclamationPoint className="h-5 w-5 text-muted-foreground" aria-hidden="true" />
              <p>Search is not working right now.</p>
              <Button variant="outline" size="sm" onClick={() => void refetch()}>
                Try again
              </Button>
            </div>
          )}
          {nothing && !searching && !isError && (
            <p className="p-4 text-sm text-muted-foreground">Nothing matches “{debounced}”.</p>
          )}

          {files.length > 0 && (
            <div className="border-b border-border">
              <p className="px-3 pt-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                Files
              </p>
              {files.map((f: any) => (
                <button
                  key={f.id}
                  onClick={() => {
                    finish();
                    navigate(`/chat/${f.channelId}`);
                  }}
                  className="flex w-full items-center gap-2 p-3 text-left hover:bg-accent focus:bg-accent focus:outline-none"
                >
                  <Paperclip className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm">{f.filename}</span>
                    <span className="block truncate text-xs text-muted-foreground">
                      {f.channelName || 'channel'} · {f.uploaderName} · {formatRelativeTime(f.createdAt)}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          )}

          {results.length > 0 && files.length > 0 && (
            <p className="px-3 pt-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
              Messages
            </p>
          )}
          {results.map((r) => (
            <button
              key={r.id}
              onClick={() => {
                finish();
                navigate(messageLink(r));
              }}
              className={cn(
                'block w-full border-b border-border p-3 text-left last:border-0',
                'hover:bg-accent focus:bg-accent focus:outline-none'
              )}
            >
              <p className="text-xs text-muted-foreground">
                {r.channelName || 'channel'} · {r.userName} · {formatRelativeTime(r.createdAt)}
              </p>
              <p className="mt-0.5 text-sm">{renderHighlight(r.highlight || r.content)}</p>
            </button>
          ))}
          {!isError && !nothing && (
            <button
              onClick={seeAll}
              className="flex w-full items-center gap-2 border-t border-border p-3 text-left text-sm font-medium text-primary hover:bg-accent focus:bg-accent focus:outline-none"
            >
              <Search className="h-4 w-4 shrink-0" aria-hidden="true" />
              <span className="min-w-0 truncate">See all results for “{debounced}”</span>
            </button>
          )}
        </div>
      )}
    </div>
    </>
  );
}
