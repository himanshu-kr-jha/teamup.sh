import { useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { AlertTriangle, Loader2, MessageSquare, Search, SlidersHorizontal } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { SearchSelect, usePersonOptions, useTeamOptions } from '@/shared/components/SearchSelect';
import { channelsApi, messagesApi, orgApi, type SearchHit } from '@/shared/api/client';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { byName } from '@/shared/utils/peopleSearch';
import { formatDate, formatTime } from '@/shared/utils/cn';
import { messageLink, renderHighlight } from './highlight';

/** How many results a page of the list adds. */
const PAGE = 25;
/** The server pages no deeper than this, so past it the list says to narrow the search. */
const MAX_RESULTS = 10_000;
const ALL = '';

/** The start of a calendar day where the reader is, as the instant the server compares with. */
const startOf = (day: string) => new Date(`${day}T00:00:00`).toISOString();
/** The last millisecond of a calendar day where the reader is. */
const endOf = (day: string) => new Date(`${day}T23:59:59.999`).toISOString();

/**
 * Every message that matches, with filters and paging: what the header box
 * gives a quick look at. The query and the filters live in the address, so Back
 * and a reload keep them.
 */
export function SearchPage() {
  const [params, setParams] = useSearchParams();
  const q = params.get('q') ?? '';
  const channel = params.get('channel') ?? ALL;
  const person = params.get('person') ?? ALL;
  const from = params.get('from') ?? '';
  const to = params.get('to') ?? '';
  const phone = useMediaQuery('(max-width: 767px)');
  const [filtersOpen, setFiltersOpen] = useState(false);

  const change = (updates: Record<string, string>) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [key, value] of Object.entries(updates)) {
          if (value) next.set(key, value);
          else next.delete(key);
        }
        return next;
      },
      { replace: true }
    );

  // Typing waits a moment before it becomes the address, so it is not a query per key.
  const [text, setText] = useState(q);
  useEffect(() => setText(q), [q]);
  useEffect(() => {
    if (text === q) return;
    const t = setTimeout(() => change({ q: text }), 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);

  const { data: channelData } = useQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list() });
  const { data: peopleData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const channelOptions = useTeamOptions(
    ((channelData?.data ?? []) as { id: string; name?: string }[]).filter((c) => c.name).map((c) => ({ id: c.id, name: c.name! })),
    [{ value: ALL, label: 'All conversations' }]
  );
  const people = useMemo(
    () => ((peopleData?.data ?? []) as { id: string; name: string; email?: string }[]).map((u) => ({ id: u.id, name: u.name, email: u.email })).sort(byName),
    [peopleData]
  );
  const personOptions = usePersonOptions(people, { extra: [{ value: ALL, label: 'Anybody' }] });

  const rangeProblem = from && to && from > to ? 'Choose a day on or before the last day.' : '';
  const filtersSet = [channel, person, from, to].filter(Boolean).length;
  const asked = q.trim().length >= 2;

  const results = useInfiniteQuery({
    queryKey: ['search-page', q.trim(), channel, person, from, to],
    queryFn: ({ pageParam }) =>
      messagesApi.searchPage({
        q: q.trim(),
        channelId: channel || undefined,
        userId: person || undefined,
        dateFrom: from ? startOf(from) : undefined,
        dateTo: to ? endOf(to) : undefined,
        limit: PAGE,
        offset: pageParam,
      }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.hasMore ? all.length * PAGE : undefined),
    enabled: asked && !rangeProblem,
    retry: false,
    staleTime: 30_000,
  });
  const hits: SearchHit[] = useMemo(() => results.data?.pages.flatMap((p) => p.results) ?? [], [results.data]);
  // The server stops paging at its cap, and says there is no more; the list reaching it is how to tell.
  const capped = hits.length >= MAX_RESULTS && !results.hasNextPage;

  const filterControls = (
    <>
      <div className="min-w-0 space-y-1.5">
        <Label htmlFor="searchChannel">Channel</Label>
        <SearchSelect
          id="searchChannel"
          aria-label="Channel"
          value={channel}
          onChange={(v) => change({ channel: v })}
          options={channelOptions}
          searchPlaceholder="Search conversations"
        />
      </div>
      <div className="min-w-0 space-y-1.5">
        <Label htmlFor="searchPerson">Person</Label>
        <SearchSelect
          id="searchPerson"
          aria-label="Person"
          value={person}
          onChange={(v) => change({ person: v })}
          options={personOptions}
          searchPlaceholder="Search people"
        />
      </div>
      <div className="grid min-w-0 grid-cols-2 gap-2">
        <div className="min-w-0 space-y-1.5">
          <Label htmlFor="searchFrom">From</Label>
          <Input id="searchFrom" type="date" value={from} max={to || undefined} onChange={(e) => change({ from: e.target.value })} />
        </div>
        <div className="min-w-0 space-y-1.5">
          <Label htmlFor="searchTo">To</Label>
          <Input id="searchTo" type="date" value={to} min={from || undefined} onChange={(e) => change({ to: e.target.value })} />
        </div>
      </div>
      {rangeProblem && <p className="text-sm text-destructive sm:col-span-2 lg:col-span-4">{rangeProblem}</p>}
    </>
  );
  const clearFilters = () => change({ channel: '', person: '', from: '', to: '' });

  return (
    <div className="flex h-full flex-col bg-background">
      <div className="shrink-0 space-y-3 border-b border-border px-4 py-3 md:px-6">
        <h1 className="text-2xl font-bold">Search</h1>
        <div className="relative">
          <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input
            type="search"
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') change({ q: text });
            }}
            placeholder="Search messages"
            aria-label="Search all messages"
            className="pl-10"
            autoFocus={!q}
          />
        </div>
        {phone ? (
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => setFiltersOpen(true)}>
              <SlidersHorizontal className="mr-2 h-4 w-4" aria-hidden="true" />
              Filters{filtersSet > 0 && <span className="ml-1.5 rounded-full bg-primary px-1.5 text-xs text-primary-foreground">{filtersSet}</span>}
            </Button>
            {filtersSet > 0 && (
              <Button variant="ghost" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            )}
          </div>
        ) : (
          <div className="space-y-2">
            <div className="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-4">{filterControls}</div>
            {filtersSet > 0 && (
              <Button variant="ghost" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            )}
          </div>
        )}
      </div>

      <Dialog open={phone && filtersOpen} onOpenChange={setFiltersOpen}>
        <DialogContent className="top-auto bottom-0 translate-y-0 sm:top-1/2 sm:bottom-auto sm:-translate-y-1/2">
          <DialogHeader>
            <DialogTitle>Filters</DialogTitle>
            <DialogDescription>Narrow the results by conversation, person and day.</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">{filterControls}</div>
          <div className="flex justify-between gap-2">
            <Button variant="ghost" onClick={clearFilters} disabled={filtersSet === 0}>
              Clear filters
            </Button>
            <Button onClick={() => setFiltersOpen(false)}>Done</Button>
          </div>
        </DialogContent>
      </Dialog>

      <div className="flex-1 overflow-y-auto p-4 md:p-6">
        {!asked ? (
          <p className="py-12 text-center text-sm text-muted-foreground">Type at least two letters to search every message you can read.</p>
        ) : rangeProblem ? null : results.isError ? (
          <div role="alert" className="flex flex-col items-center gap-3 py-12 text-center text-sm">
            <AlertTriangle className="h-6 w-6 text-muted-foreground" aria-hidden="true" />
            <p>Search is not working right now.</p>
            <Button variant="outline" size="sm" onClick={() => void results.refetch()}>
              Try again
            </Button>
          </div>
        ) : results.isPending ? (
          <div role="status" aria-label="Searching" className="flex justify-center py-12">
            <Loader2 className="h-6 w-6 animate-spin" aria-hidden="true" />
          </div>
        ) : hits.length === 0 ? (
          <div className="flex flex-col items-center gap-3 py-12 text-center text-muted-foreground">
            <MessageSquare className="h-10 w-10 opacity-40" aria-hidden="true" />
            <p className="break-anywhere text-lg">Nothing matches “{q.trim()}”</p>
            {filtersSet > 0 && (
              <Button variant="outline" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            )}
          </div>
        ) : (
          <>
            <ul aria-label="Search results" className="mx-auto max-w-3xl divide-y divide-border rounded-lg border border-border">
              {hits.map((hit) => (
                <li key={hit.id}>
                  <Link to={messageLink(hit)} className="block min-w-0 p-3 hover:bg-accent focus:bg-accent focus:outline-none">
                    <p className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                      <span className="font-medium text-foreground">{hit.userName}</span>
                      <span>{hit.channelName || 'Conversation'}</span>
                      <span>
                        {formatDate(hit.createdAt)} at {formatTime(hit.createdAt)}
                      </span>
                      {hit.threadRootId && <span className="rounded bg-muted px-1.5 py-0.5">in a thread</span>}
                    </p>
                    <p className="mt-1 break-anywhere text-sm">{renderHighlight(hit.highlight || hit.content)}</p>
                  </Link>
                </li>
              ))}
            </ul>
            <div className="mx-auto mt-4 flex max-w-3xl justify-center">
              {results.hasNextPage ? (
                <Button variant="outline" disabled={results.isFetchingNextPage} onClick={() => void results.fetchNextPage()}>
                  {results.isFetchingNextPage && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                  Show more results
                </Button>
              ) : capped ? (
                <p className="text-sm text-muted-foreground">Narrow your search to see older results.</p>
              ) : null}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
