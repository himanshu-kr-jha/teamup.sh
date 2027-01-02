import { useEffect, useMemo, useState } from 'react';
import { TriangleExclamationPoint, Video, Phone, Search, RotateCcwClock, LinkHorizontal, NotebookPen, PhoneMissed, PhoneOff, PhoneForwarded, CalendarX, Repeat, CircleDot, FileText, Hash, MousePointerClick } from 'lucide-react';
import { useAuth } from '@/features/auth/AuthProvider';
import { readsNotes } from '@/shared/permissions';
import { Button, IconButton } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { Badge } from '@teamup/ui/badge';
import { EmptyState } from '@teamup/ui/empty-state';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { cn } from '@/shared/utils/cn';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { callsApi, channelsApi } from '@/shared/api/client';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { JOIN_EARLY_MINUTES, meetingMissed, meetingStillOn } from '@/features/calendar/layout';
import { useNow } from '@/shared/hooks/useNow';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { MeetingsActions } from '@/features/meetings/MeetingsPage';
import { CallNow } from '@/features/meetings/CallNow';
import { ScheduleButton } from '@/features/meetings/ScheduleButton';
import { CallLogBody } from './CallLogDialog';
import { copyCallLink } from './copyLink';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { callName } from './callTitle';
import { callWhen } from './callWhen';

interface Call {
  id: string;
  roomName: string;
  title: string;
  callType: 'video' | 'audio';
  status: 'scheduled' | 'active' | 'ended' | 'cancelled';
  channelId?: string;
  channelName?: string;
  createdBy: string;
  createdByName: string;
  scheduledStart?: string;
  scheduledEnd?: string;
  standingMeetingId?: string;
  /** Set on an occurrence of a recurring meeting, which is listed by its next one. */
  seriesId?: string;
  repeats?: string;
  canReadLog?: boolean;
  startedAt?: string;
  endedAt?: string;
  durationSeconds?: number;
  /** Whether it has a recording you may watch. */
  recorded?: boolean;
  /** Whether its minutes are written and you may read them. */
  notesReady?: boolean;
  /** Why a call between two people never happened. */
  missedReason?: 'no_answer' | 'declined' | 'busy' | 'on_leave';
  participants?: { userId: string; userName: string; userAvatar?: string; role: string }[];
  createdAt: string;
}

/**
 * The mark on a call that never happened, as each side would say it: the
 * person called missed it (red, as on a phone), or turned it down, or was
 * busy; the caller got no answer, was declined, or found them busy.
 */
function missedMark(reason: NonNullable<Call['missedReason']>, isCaller: boolean) {
  switch (reason) {
    case 'declined':
      return { label: isCaller ? 'Declined' : 'You declined', icon: PhoneOff, tone: 'secondary' as const };
    case 'busy':
      return isCaller
        ? { label: 'Busy', icon: PhoneForwarded, tone: 'secondary' as const }
        : { label: 'Missed while busy', icon: PhoneMissed, tone: 'destructive' as const };
    case 'on_leave':
      return isCaller
        ? { label: 'On leave', icon: PhoneForwarded, tone: 'secondary' as const }
        : { label: 'Missed while on leave', icon: PhoneMissed, tone: 'secondary' as const };
    default:
      return isCaller
        ? { label: 'No answer', icon: PhoneMissed, tone: 'secondary' as const }
        : { label: 'Missed', icon: PhoneMissed, tone: 'destructive' as const };
  }
}

/**
 * The Past calls tab of Meetings (ticket 08): every call you were in or were
 * rung for, newest first, a call on now as a banner at the top with Join, and
 * the one you choose beside the list on a laptop with its recording, chat and
 * log. A phone opens it over the list. The chosen call is in the address
 * (?call=); the bell's older ?log= links open it the same way.
 */
export function CallsPage() {
  const navigate = useNavigate();
  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const queryClient = useQueryClient();
  const { on } = useWebSocket();
  const wide = useMediaQuery('(min-width: 1024px)');

  // The conversation the list is narrowed to lives in the address, so a reload
  // or a link keeps it. Direct messages are left out: a DM's call is already
  // named after the person.
  const [params, setParams] = useSearchParams();
  const channelParam = params.get('channel') ?? '';
  const { data: channelsData, isSuccess: channelsLoaded } = useQuery({
    queryKey: ['channels'],
    queryFn: () => channelsApi.list(),
  });
  const channels = useMemo(
    () =>
      ((channelsData?.data ?? []) as { id: string; name?: string; type: string }[])
        .filter((c) => c.type !== 'dm' && c.type !== 'self' && c.name)
        .sort((a, b) => (a.name ?? '').localeCompare(b.name ?? '')),
    [channelsData]
  );
  // An id that is not one of the reader's conversations is the same as none.
  const channelFilter = channelParam && channels.some((c) => c.id === channelParam) ? channelParam : '';
  const setParam = (changes: Record<string, string | null>) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [key, value] of Object.entries(changes)) {
          if (value) next.set(key, value);
          else next.delete(key);
        }
        return next;
      },
      { replace: true }
    );
  // The chosen call. A recording that is ready, from the bell, comes as ?log=.
  const chosenId = params.get('call') ?? params.get('log');
  const choose = (id: string | null) => setParam({ call: id, log: null });

  const { data: callsResponse, isPending, error, refetch } = useQuery({
    queryKey: ['calls', { status: statusFilter, channel: channelFilter }],
    queryFn: () =>
      callsApi.list({
        status: statusFilter !== 'all' ? statusFilter : undefined,
        channelId: channelFilter || undefined,
      }),
    // Wait for the reader's conversations before asking for one named in the address.
    enabled: !channelParam || channelsLoaded,
    // A list of calls goes stale as they end: it is read again whenever it opens.
    staleTime: 0,
    refetchOnMount: 'always',
    // A channel member who was never in a call is told nothing when it ends, so
    // while one is on, the list asks again.
    refetchInterval: (q) => (q.state.data?.data.some((c: { status: string }) => c.status === 'active') ? 30_000 : false),
  });

  // The call a person is in, or was rung for, ending or being renamed changes the list.
  useEffect(() => {
    const refresh = () => void queryClient.invalidateQueries({ queryKey: ['calls'] });
    const stops = [on('call.ended', refresh), on('call.renamed', refresh)];
    return () => stops.forEach((stop) => stop());
  }, [on, queryClient]);

  const calls: Call[] = useMemo(() => callsResponse?.data || [], [callsResponse]);
  // Each call is matched on what you call it: "Bob" finds "Call with Bob".
  // The status was filtered by the server, which knows what counts as missed.
  const filteredCalls = calls.filter((call) => !searchQuery || callName(call).toLowerCase().includes(searchQuery.toLowerCase()));
  // A call on now is a banner above the list, with Join, rather than a row in it.
  const live = filteredCalls.filter((c) => c.status === 'active');
  const listed = filteredCalls.filter((c) => c.status !== 'active');
  // As on the board: what has happened under "Today and earlier"; meetings still to come above it, soonest first.
  const listNow = useNow();
  const toCome = (c: Call) => c.status === 'scheduled' && !meetingMissed(c, listNow);
  const upcoming = listed
    .filter(toCome)
    .sort((a, b) => new Date(a.scheduledStart ?? a.createdAt).getTime() - new Date(b.scheduledStart ?? b.createdAt).getTime());
  const earlier = listed.filter((c) => !toCome(c));
  const listedChosen = chosenId ? calls.find((c) => c.id === chosenId) : undefined;
  // A link can name a call the list does not hold: an older one, or one a filter
  // hides. It is read on its own, as the call log used to be opened by its id.
  const { data: fetchedChosen, isError: chosenMissing } = useQuery({
    queryKey: ['call', chosenId],
    queryFn: () => callsApi.get(chosenId!).then((res) => res.data as Call),
    enabled: !!chosenId && !isPending && !listedChosen,
    retry: false,
  });
  const chosen = listedChosen ?? (fetchedChosen?.id === chosenId ? fetchedChosen : undefined);
  const join = (id: string) => navigate(`/calls/${id}`, { state: { join: true } });
  const narrowed = !!searchQuery || statusFilter !== 'all' || !!channelFilter;

  const selectClass =
    'h-9 min-w-0 flex-1 truncate rounded-md border border-input bg-background px-2 text-small focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring coarse:text-body';

  return (
    <div className="flex h-full min-h-0">
      <MeetingsActions>
        <CallNow />
        <ScheduleButton />
      </MeetingsActions>

      <section aria-label="Calls" className="flex min-w-0 flex-1 flex-col border-border lg:w-[24rem] lg:flex-none lg:border-r xl:w-[30rem]">
        <div className="shrink-0 space-y-2 border-b border-border p-3">
          <div className="relative">
            <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input
              type="search"
              placeholder="Search calls"
              aria-label="Search calls"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              className="pl-9"
            />
          </div>
          <div className="flex gap-2">
            <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)} aria-label="Filter calls by status" className={selectClass}>
              <option value="all">All calls</option>
              <option value="scheduled">Scheduled</option>
              <option value="missed">Missed</option>
              <option value="active">On now</option>
              <option value="ended">Ended</option>
              <option value="cancelled">Cancelled</option>
            </select>
            <select value={channelFilter} onChange={(e) => setParam({ channel: e.target.value || null })} aria-label="Filter calls by channel" className={selectClass}>
              <option value="">All conversations</option>
              {channels.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          {isPending ? (
            <SkeletonRows rows={5} label="Loading calls" />
          ) : error ? (
            <div role="alert" className="flex flex-col items-center gap-3 px-6 py-12 text-center text-small">
              <TriangleExclamationPoint className="size-6 text-destructive" aria-hidden="true" />
              <p>{apiErrorMessage(error, 'Could not load your calls.')} Check your connection and try again.</p>
              <Button variant="outline" size="sm" onClick={() => refetch()}>
                Try again
              </Button>
            </div>
          ) : filteredCalls.length === 0 ? (
            narrowed ? (
              <EmptyState icon={<Search />} title="No calls match">
                Nothing fits {searchQuery ? `“${searchQuery}”` : 'these filters'}. Try other words or all calls.
              </EmptyState>
            ) : (
              <EmptyState icon={<Video />} title="No calls yet">
                Calls you make, join or are rung for are kept here, with their recordings and chat.
              </EmptyState>
            )
          ) : (
            <>
              {live.length > 0 && (
                <ul className="space-y-2 p-3" aria-label="On now">
                  {live.map((call) => (
                    <LiveBanner key={call.id} call={call} onJoin={join} onOpen={() => choose(call.id)} />
                  ))}
                </ul>
              )}
              {[
                { label: 'Coming up', calls: upcoming },
                { label: 'Today and earlier', calls: earlier },
              ].map(
                (group) =>
                  group.calls.length > 0 && (
                    <div key={group.label}>
                      <h2 className="px-4 pb-1 pt-3 text-caption font-semibold text-muted-foreground">{group.label}</h2>
                      <ul>
                        {group.calls.map((call) => (
                          <CallRow key={call.id} call={call} selected={call.id === chosenId} onOpen={() => choose(call.id)} onJoin={join} />
                        ))}
                      </ul>
                    </div>
                  )
              )}
            </>
          )}
        </div>
      </section>

      {/* A laptop: the chosen call beside the list. */}
      {wide && (
        <section aria-label="The chosen call" className="hidden min-w-0 flex-1 overflow-y-auto lg:block">
          {chosen ? (
            <CallDetail call={chosen} onJoin={join} />
          ) : chosenId && chosenMissing ? (
            <ChosenMissing onClose={() => choose(null)} />
          ) : filteredCalls.length > 0 ? (
            <EmptyState icon={<MousePointerClick />} title="Choose a call" className="py-24">
              Its recording, chat and log show here.
            </EmptyState>
          ) : null}
        </section>
      )}

      {!wide && !chosen && chosenId && chosenMissing && (
        <Dialog open onOpenChange={(open) => !open && choose(null)}>
          <DialogContent className="max-w-xl">
            <DialogHeader className="sr-only">
              <DialogTitle>Call not found</DialogTitle>
              <DialogDescription>The call this link names could not be opened.</DialogDescription>
            </DialogHeader>
            <ChosenMissing onClose={() => choose(null)} />
          </DialogContent>
        </Dialog>
      )}

      {/* A phone: over the list. */}
      {!wide && chosen && (
        <Dialog open onOpenChange={(open) => !open && choose(null)}>
          <DialogContent className="max-h-[90dvh] max-w-xl overflow-y-auto">
            <DialogHeader className="sr-only">
              <DialogTitle>{callName(chosen)}</DialogTitle>
              <DialogDescription>The call, its recording, chat and log.</DialogDescription>
            </DialogHeader>
            <CallDetail call={chosen} onJoin={join} inDialog />
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}

/** A link to a call that is gone, or that you may not see. */
function ChosenMissing({ onClose }: { onClose: () => void }) {
  return (
    <div role="alert" className="flex flex-col items-center gap-3 px-6 py-12 text-center text-small">
      <TriangleExclamationPoint className="size-6 text-destructive" aria-hidden="true" />
      <p>This call could not be opened. It may have been removed, or it is not one you were on.</p>
      <Button variant="outline" size="sm" onClick={onClose}>
        Close
      </Button>
    </div>
  );
}

/** When a call was, and what became of one that never happened: "Today 10:58 AM · missed". */
function whenText(call: Call, now: Date, stillOn: boolean, mark: { label: string } | null): string {
  // A meeting whose room emptied before its end is still on: its planned time.
  const shown = stillOn ? { ...call, startedAt: undefined, endedAt: undefined } : call;
  return callWhen(shown, now, mark ? mark.label.toLowerCase() : undefined);
}

/** "Started by Pat", "Organized by you": who is behind a call. */
function starterText(call: Call, mine: boolean): string {
  if (!call.createdByName) return '';
  return `${call.scheduledStart ? 'Organized by' : 'Started by'} ${mine ? 'you' : call.createdByName}`;
}

/** What a call's state is, in words, with a tint that only helps. */
function useCallState(call: Call) {
  // A meeting whose room emptied before its end has not finished (decision 23).
  const now = useNow();
  const { user } = useAuth();
  const stillOn = meetingStillOn(call, now);
  // Nobody started it, and its time is up.
  const missed = meetingMissed(call, now);
  const status = stillOn ? 'scheduled' : call.status;
  const mark = missed
    ? { label: 'Missed', icon: CalendarX, tone: 'destructive' as const }
    : status === 'ended' && call.missedReason
      ? missedMark(call.missedReason, call.createdBy === user?.id)
      : null;
  const tone = ({ scheduled: 'info', active: 'success', ended: 'secondary', cancelled: 'secondary' } as const)[status];
  return { now, stillOn, missed, status, mark, tone, missedCall: mark?.tone === 'destructive', mine: call.createdBy === user?.id };
}

function StatusBadge({ call }: { call: Call }) {
  const { status, mark, tone } = useCallState(call);
  return (
    <Badge variant={mark ? mark.tone : tone} data-testid="call-status" className="capitalize">
      {mark && <mark.icon aria-hidden="true" />}
      {mark ? mark.label : status}
    </Badge>
  );
}

function People({ call, max = 4 }: { call: Call; max?: number }) {
  const people = call.participants ?? [];
  if (people.length === 0) return null;
  return (
    <span className="flex items-center -space-x-1.5" aria-label={`${people.length} ${people.length === 1 ? 'person' : 'people'}`}>
      {people.slice(0, max).map((p) => (
        <span key={p.userId} title={p.userName} aria-hidden="true">
          <PersonAvatar userId={p.userId} name={p.userName} className="size-6 border-2 border-background text-tiny" fallbackClassName="bg-primary-subtle font-semibold text-primary-subtle-foreground" />
        </span>
      ))}
      {people.length > max && (
        <span className="flex size-6 items-center justify-center rounded-full border-2 border-background bg-muted text-tiny font-medium text-muted-foreground" aria-hidden="true">
          +{people.length - max}
        </span>
      )}
    </span>
  );
}

function LiveBanner({ call, onJoin, onOpen }: { call: Call; onJoin: (id: string) => void; onOpen: () => void }) {
  const { mine } = useCallState(call);
  const others = (call.participants ?? []).map((p) => p.userName);
  const who = others.length === 0 ? '' : others.length <= 2 ? others.join(' and ') : `${others.slice(0, 2).join(', ')} and ${others.length - 2} more`;
  const now = useNow();
  // As on the board: who is in it, and for how long it has been going.
  const minutes = call.startedAt ? Math.max(0, Math.floor((now.getTime() - new Date(call.startedAt).getTime()) / 60_000)) : null;
  const line = [who || starterText(call, mine), minutes !== null && `${minutes} min`].filter(Boolean).join(' · ');
  return (
    // A row of the list like any other (its status says active), drawn as a banner.
    <li data-testid="call-row" data-live="true" className="flex items-center gap-3 rounded-lg bg-success-subtle p-3 text-success-subtle-foreground">
      <span className="size-2.5 shrink-0 rounded-full bg-success" aria-hidden="true" />
      <Button variant="ghost" onClick={onOpen} className="h-auto min-w-0 flex-1 flex-col items-start gap-0 whitespace-normal p-0 text-left font-normal hover:bg-transparent hover:text-current active:translate-y-0">
        <span className="break-anywhere text-small">
          <span className="font-semibold" data-testid="call-name">{callName(call)}</span> is on now
        </span>
        <span className="sr-only">
          <StatusBadge call={call} />
        </span>
        {line && <span className="block max-w-full truncate text-caption opacity-90">{line}</span>}
      </Button>
      <Button size="sm" className="shrink-0 bg-success text-success-foreground hover:bg-success/90" onClick={() => onJoin(call.id)}>
        <Video aria-hidden="true" />
        Join
      </Button>
    </li>
  );
}

function CallRow({ call, selected, onOpen, onJoin }: { call: Call; selected: boolean; onOpen: () => void; onJoin: (id: string) => void }) {
  const { now, stillOn, missed, status, mark, missedCall } = useCallState(call);
  // The board keeps the call's own icon and says missed with the red tile.
  const Icon = call.callType === 'video' ? Video : Phone;
  const canJoin = joinable(call, now);
  return (
    <li data-testid="call-row" className={cn('flex items-center border-b border-border', selected && 'bg-primary-subtle/60')}>
      <Button
        variant="ghost"
        aria-current={selected || undefined}
        onClick={onOpen}
        className="h-auto min-w-0 flex-1 items-start justify-start gap-3 whitespace-normal rounded-none px-4 py-3 text-left font-normal hover:bg-accent/60 focus-visible:ring-inset focus-visible:ring-offset-0 active:translate-y-0 coarse:after:content-none"
      >
        <span
          className={cn(
            'flex size-9 shrink-0 items-center justify-center rounded-lg [&_svg]:size-[1.125rem]',
            missedCall ? 'bg-destructive-subtle text-destructive-subtle-foreground' : 'bg-primary-subtle text-primary-subtle-foreground'
          )}
          aria-hidden="true"
        >
          <Icon />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block min-w-0 truncate text-small font-semibold text-foreground" data-testid="call-name">
            {callName(call)}
          </span>
          <span className={cn('block text-caption tabular-nums', missedCall ? 'text-destructive' : 'text-muted-foreground')}>
            {whenText(call, now, stillOn, mark)}
          </span>
          {call.repeats && (
            <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground" data-testid="call-repeats">
              <Repeat className="size-3 shrink-0" aria-hidden="true" />
              <span className="min-w-0 break-anywhere">{call.repeats}</span>
            </span>
          )}
          {/* Its state for a screen reader: the line above already says it to the eye. */}
          <span className="sr-only">
            <StatusBadge call={call} />
          </span>
          {(call.recorded || call.notesReady) && (
            <span className="flex flex-wrap items-center gap-1.5 pt-1">
              {/* In the board's order: the notes first, then the recording. */}
              {call.notesReady && (
                <Badge variant="secondary" className="bg-tile-violet/10 font-semibold text-tile-violet" title="The minutes are written." data-testid="notes-ready">
                  <FileText aria-hidden="true" />
                  Notes ready
                </Badge>
              )}
              {call.recorded && (
                <Badge variant="destructive" title="Recorded. The call log has the recording.">
                  <CircleDot aria-hidden="true" />
                  Recording
                </Badge>
              )}
            </span>
          )}
        </span>
        <span className="hidden shrink-0 self-center sm:block">
          <People call={call} max={3} />
        </span>
      </Button>
      {canJoin ? (
        <Button variant="outline" size="sm" className="mr-3 shrink-0" onClick={() => onJoin(call.id)}>
          Join
        </Button>
      ) : status === 'scheduled' && !missed ? (
        <span className="mr-3 max-w-20 shrink-0 text-right text-caption text-muted-foreground">Opens {JOIN_EARLY_MINUTES} min before</span>
      ) : null}
    </li>
  );
}

/** One call, whole: when, who, Join or the notes, and its log with the recording and chat. */
function CallDetail({ call, onJoin, inDialog }: { call: Call; onJoin: (id: string) => void; inDialog?: boolean }) {
  const { now, stillOn, mark, mine } = useCallState(call);
  const toast = useToast();
  const starter = starterText(call, mine);
  const notes = readsNotes(useAuth().user);
  const people = call.participants ?? [];
  const canJoin = joinable(call, now);
  return (
    <article data-testid="call-detail" className={cn('mx-auto max-w-3xl space-y-5', inDialog ? 'pt-2' : 'p-6')}>
      <header className="space-y-2">
        <p className="text-caption font-medium tabular-nums text-muted-foreground">
          {whenText(call, now, stillOn, mark)}
          {people.length > 0 && ` · ${people.length} ${people.length === 1 ? 'person' : 'people'}`}
        </p>
        <h2 className="break-anywhere text-page font-semibold tracking-tight">{callName(call)}</h2>
        <span className="sr-only">
          <StatusBadge call={call} />
        </span>
        {(call.channelName || starter) && (
          <p className="flex flex-wrap items-center gap-x-2 text-caption text-muted-foreground">
            {call.channelName && (
              <span className="flex items-center gap-0.5">
                <Hash className="size-3" aria-hidden="true" />
                {call.channelName}
              </span>
            )}
            {starter && <span data-testid="call-starter">{starter}</span>}
          </p>
        )}
      </header>

      <div className="flex flex-wrap items-center gap-2">
        {canJoin && (
          <Button onClick={() => onJoin(call.id)}>
            <Video aria-hidden="true" />
            Join
          </Button>
        )}
        {notes && call.status === 'ended' && (
          <Button variant="outline" asChild>
            <Link to={`/calls/${call.id}/minutes`}>
              <NotebookPen aria-hidden="true" />
              Meeting notes
            </Link>
          </Button>
        )}
        <IconButton
          variant="outline"
          label={`Copy the link to ${callName(call, 'this call')}`}
          onClick={async () => {
            if (await copyCallLink(call.id)) toast.success('Link copied. Anybody not on the call will have to ask to join.');
            else toast.error('Could not copy. Your browser did not allow it.');
          }}
        >
          <LinkHorizontal aria-hidden="true" />
        </IconButton>
      </div>

      {people.length > 0 && (
        <section aria-label="Who was on it" className="flex flex-wrap gap-2">
          {people.slice(0, 12).map((p) => (
            <span key={p.userId} className="flex items-center gap-1.5 rounded-full bg-muted py-0.5 pl-0.5 pr-2.5 text-caption">
              <PersonAvatar userId={p.userId} name={p.userName} className="size-6 text-tiny" fallbackClassName="bg-primary-subtle text-primary-subtle-foreground" />
              <span className="max-w-40 truncate">{p.userName}</span>
            </span>
          ))}
          {people.length > 12 && <span className="self-center text-caption text-muted-foreground">and {people.length - 12} more</span>}
        </section>
      )}

      {call.canReadLog !== false ? (
        <section aria-labelledby={`log-${call.id}`} className="rounded-lg border border-border p-4">
          <h3 id={`log-${call.id}`} className="mb-3 flex items-center gap-2 text-small font-semibold">
            <RotateCcwClock className="size-4 text-muted-foreground" aria-hidden="true" />
            Call log
          </h3>
          <CallLogBody callId={call.id} live={call.status === 'active'} />
        </section>
      ) : (
        <p className="text-small text-muted-foreground">Only the people on this call, and administrators, can read its log.</p>
      )}
    </article>
  );
}

/**
 * Whether Join is on offer. Joining opens a scheduled meeting, and a meeting that
 * has opened can no longer be moved, so it is not offered long before its time.
 */
function joinable(call: Call, now: Date): boolean {
  if (meetingMissed(call, now)) return false;
  const stillOn = meetingStillOn(call, now);
  if ((call.status === 'ended' && !stillOn) || call.status === 'cancelled') return false;
  if ((call.status !== 'scheduled' && !stillOn) || !call.scheduledStart) return true;
  return now.getTime() >= new Date(call.scheduledStart).getTime() - JOIN_EARLY_MINUTES * 60_000;
}

