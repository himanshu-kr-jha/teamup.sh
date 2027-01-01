import { useEffect, useMemo, useState } from 'react';
import { TriangleExclamationPoint, Video, Phone, Users, Search, LoaderCircle, Clock, CircleCheckBig, CircleX, RotateCcwClock, LinkHorizontal, NotebookPen, ChevronRight, PhoneMissed, PhoneOff, PhoneForwarded, CalendarX, Repeat, CircleDot } from 'lucide-react';
import { useAuth } from '@/features/auth/AuthProvider';
import { readsNotes } from '@/shared/permissions';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Card, CardContent } from '@/shared/components/ui/card';
import { Badge } from '@/shared/components/ui/badge';
import { formatDate, formatTime } from '@/shared/utils/cn';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { callsApi, channelsApi } from '@/shared/api/client';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { JOIN_EARLY_MINUTES, meetingMissed, meetingStillOn } from '@/features/calendar/layout';
import { useNow } from '@/shared/hooks/useNow';
import { CallLogDialog } from './CallLogDialog';
import { CreateCallDialog } from './CreateCallDialog';
import { copyCallLink } from './copyLink';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { StandingMeetings } from './standing/StandingMeetings';
import type { RingState } from './CallViewPage';
import { callName } from './callTitle';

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
  /** Why a call between two people never happened. */
  missedReason?: 'no_answer' | 'declined' | 'busy' | 'on_leave';
  participants?: { userId: string; userName: string; userAvatar?: string; role: string }[];
  createdAt: string;
}

const statusConfig = {
  scheduled: { color: 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-200', icon: Clock },
  active: { color: 'bg-green-100 text-green-800 dark:bg-green-950 dark:text-green-200', icon: Video },
  ended: { color: 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200', icon: CircleCheckBig },
  cancelled: { color: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-200', icon: CircleX },
};

const NEUTRAL = 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200';
const MISSED = 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-200';

/**
 * The mark on a call that never happened, as each side would say it: the
 * person called missed it (red, as on a phone), or turned it down, or was
 * busy; the caller got no answer, was declined, or found them busy.
 */
function missedMark(reason: NonNullable<Call['missedReason']>, isCaller: boolean) {
  switch (reason) {
    case 'declined':
      return { label: isCaller ? 'Declined' : 'You declined', icon: PhoneOff, color: NEUTRAL };
    case 'busy':
      return isCaller
        ? { label: 'Busy', icon: PhoneForwarded, color: NEUTRAL }
        : { label: 'Missed while busy', icon: PhoneMissed, color: MISSED };
    case 'on_leave':
      return isCaller
        ? { label: 'On leave', icon: PhoneForwarded, color: NEUTRAL }
        : { label: 'Missed while on leave', icon: PhoneMissed, color: NEUTRAL };
    default:
      return isCaller
        ? { label: 'No answer', icon: PhoneMissed, color: NEUTRAL }
        : { label: 'Missed', icon: PhoneMissed, color: MISSED };
  }
}

export function CallsPage() {
  const navigate = useNavigate();
  // Meeting notes are only for whoever is given them (16 November).
  const notesVisible = readsNotes(useAuth().user);
  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [createOpen, setCreateOpen] = useState(false);
  const queryClient = useQueryClient();
  const { on } = useWebSocket();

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
  const chooseChannel = (id: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (id) next.set('channel', id);
        else next.delete('channel');
        return next;
      },
      { replace: true }
    );
  // A recording that is ready, from the bell, opens its call's log, where it plays.
  const logOf = params.get('log');

  const { data: callsResponse, isLoading, error, refetch } = useQuery({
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

  const calls = callsResponse?.data || [];

  const filteredCalls = calls.filter((call) => {
    // Each call is matched on what you call it: "Bob" finds "Call with Bob".
    if (searchQuery && !callName(call).toLowerCase().includes(searchQuery.toLowerCase())) return false;
    // The status was filtered by the server, which knows what counts as missed.
    return true;
  });

  const filters = (
    <>
      <select
        value={statusFilter}
        onChange={(e) => setStatusFilter(e.target.value)}
        aria-label="Filter calls by status"
        className="min-w-0 flex-1 rounded-md border border-input bg-background px-2 py-2 text-sm sm:flex-none md:px-3"
      >
        <option value="all">All Status</option>
        <option value="scheduled">Scheduled</option>
        <option value="missed">Missed</option>
        <option value="active">Active</option>
        <option value="ended">Ended</option>
        <option value="cancelled">Cancelled</option>
      </select>
      <select
        value={channelFilter}
        onChange={(e) => chooseChannel(e.target.value)}
        aria-label="Filter calls by channel"
        className="min-w-0 flex-1 truncate rounded-md border border-input bg-background px-2 py-2 text-sm sm:max-w-48 sm:flex-none md:px-3"
      >
        <option value="">All conversations</option>
        {channels.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </select>
    </>
  );

  return (
    <div className="flex h-full flex-col bg-background">
      {/* Header */}
      <div className="flex h-16 shrink-0 items-center justify-between gap-2 border-b border-border px-4 md:px-6">
        <div className="flex items-center gap-4">
          <h1 className="text-2xl font-bold">Calls</h1>
        </div>
        <div className="flex min-w-0 items-center gap-2 md:gap-4">
          <div className="relative hidden sm:block">
            <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              placeholder="Search calls..."
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              className="pl-10 w-64"
            />
          </div>
          {/* On a phone the filters are a row of their own, under the header. */}
          <div className="hidden items-center gap-2 sm:flex md:gap-4">{filters}</div>
          <Button className="shrink-0" onClick={() => setCreateOpen(true)}>New Call</Button>
        </div>
      </div>
      <div className="flex shrink-0 gap-2 border-b border-border px-4 py-2 sm:hidden">{filters}</div>

      {/* The sidebar has it on a computer; a phone's bottom bar has no room. */}
      {notesVisible && (
      <Link
        to="/meeting-notes"
        className="flex shrink-0 items-center gap-3 border-b border-border px-4 py-3 text-sm font-medium transition-colors hover:bg-accent lg:hidden"
      >
        <NotebookPen className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
        <span className="flex-1">Meeting notes</span>
        <ChevronRight className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
      </Link>
      )}

      {/* Calls List */}
      <div className="flex-1 space-y-6 overflow-auto p-4 md:p-6">
        <StandingMeetings />
        {isLoading ? (
          <div role="status" aria-label="Loading calls" className="flex h-48 items-center justify-center"><LoaderCircle className="h-8 w-8 animate-spin" aria-hidden="true" /></div>
        ) : error ? (
          <div role="alert" className="flex h-48 flex-col items-center justify-center gap-3 text-center text-sm">
            <TriangleExclamationPoint className="h-6 w-6 text-muted-foreground" aria-hidden="true" />
            <p>{apiErrorMessage(error, 'Could not load your calls.')}</p>
            <Button variant="outline" size="sm" onClick={() => refetch()}>Try again</Button>
          </div>
        ) : filteredCalls.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-center text-muted-foreground">
            <Video className="h-12 w-12 mb-4 opacity-50" />
            <p className="text-lg">No calls found</p>
            <p className="text-sm">Create a new call or check your filters</p>
          </div>
        ) : (
          <div className="space-y-4">
            {filteredCalls.map((call) => (
              <CallCard key={call.id} call={call} onJoin={(id) => navigate(`/calls/${id}`, { state: { join: true } })} />
            ))}
          </div>
        )}
      </div>
      {logOf && (
        <CallLogDialog
          callId={logOf}
          open
          onOpenChange={(open) => {
            if (!open) setParams((p) => (p.delete('log'), p), { replace: true });
          }}
        />
      )}
      <CreateCallDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        // Starting a call rings whoever is on it, so its caller goes straight in to hear it ring.
        onCreated={(id) => navigate(`/calls/${id}`, { state: { ring: 'placed' } satisfies RingState })}
      />
    </div>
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

function CallCard({ call, onJoin }: { call: Call; onJoin: (id: string) => void }) {
  // A meeting whose room emptied before its end has not finished (decision 23).
  const now = useNow();
  const stillOn = meetingStillOn(call, now);
  // Nobody started it, and its time is up.
  const missed = meetingMissed(call, now);
  const status = stillOn ? 'scheduled' : call.status;
  const config = statusConfig[status];
  const { user } = useAuth();
  const mark = missed
    ? { label: 'Missed', icon: CalendarX, color: MISSED }
    : status === 'ended' && call.missedReason
      ? missedMark(call.missedReason, call.createdBy === user?.id)
      : null;
  const toast = useToast();
  const [showingLog, setShowingLog] = useState(false);

  return (
    <Card>
      <CardContent className="p-4">
        <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
          <div className="flex-1 min-w-0">
            <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1">
              <h3 className="min-w-0 break-anywhere text-lg font-semibold">{callName(call)}</h3>
              {call.recorded && (
                <span
                  role="img"
                  aria-label="Recorded"
                  title="Recorded. The call log has the recording."
                  className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-red-100 text-red-700 dark:bg-red-950 dark:text-red-300"
                >
                  <CircleDot className="h-3.5 w-3.5" aria-hidden="true" />
                </span>
              )}
              <Badge variant="secondary" className={mark ? mark.color : config.color} data-testid="call-status">
                {mark ? <mark.icon className="mr-1 h-3 w-3" aria-hidden="true" /> : <config.icon className="mr-1 h-3 w-3" />}
                {mark ? mark.label : status}
              </Badge>
              <Badge variant="outline" className="text-xs">
                {call.callType === 'video' ? <Video className="mr-1 h-3 w-3" /> : <Phone className="mr-1 h-3 w-3" />}
                {call.callType}
              </Badge>
            </div>

            <div className="mb-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
              {call.channelName && (
                <span className="flex items-center gap-1">
                  <Users className="h-3 w-3" />
                  {call.channelName}
                </span>
              )}
              {call.createdByName && (
                <span>
                  {call.scheduledStart ? 'Organized by' : 'Started by'} {call.createdBy === user?.id ? 'you' : call.createdByName}
                </span>
              )}
              <span>
                {call.startedAt && !stillOn ? (
                  <>
                    Started {formatDate(call.startedAt)} at {formatTime(call.startedAt)}
                    {call.endedAt && (
                      <>
                        {' • '}
                        Ended {formatDate(call.endedAt)} at {formatTime(call.endedAt)}
                        {/* A count of nothing printed itself as a stray "0". */}
                        {!!call.durationSeconds && (
                          <>
                            {' • '}
                            Duration: {Math.floor(call.durationSeconds / 60)}m {call.durationSeconds % 60}s
                          </>
                        )}
                      </>
                    )}
                  </>
                ) : missed ? (
                  <>
                    Was due {formatDate(call.scheduledStart ?? call.createdAt)} at {formatTime(call.scheduledStart ?? call.createdAt)}, nobody joined
                  </>
                ) : (
                  <>
                    {call.repeats ? 'Next on' : 'Scheduled for'} {formatDate(call.scheduledStart ?? call.createdAt)} at{' '}
                    {formatTime(call.scheduledStart ?? call.createdAt)}
                  </>
                )}
              </span>
              {call.repeats && (
                <span className="flex min-w-0 items-center gap-1.5 text-sm text-muted-foreground" data-testid="call-repeats">
                  <Repeat className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  <span className="min-w-0 break-anywhere">{call.repeats}</span>
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {(call.participants ?? []).slice(0, 5).map((p) => (
                <div key={p.userId} className="relative -ml-1" title={p.userName}>
                  <PersonAvatar
                    userId={p.userId}
                    name={p.userName}
                    className="border-2 border-background"
                    fallbackClassName="bg-primary/20 font-medium text-primary"
                  />
                </div>
              ))}
              {(call.participants ?? []).length > 5 && (
                <div className="h-8 w-8 rounded-full bg-muted flex items-center justify-center border-2 border-background">
                  <span className="text-xs font-medium text-muted-foreground">+{(call.participants ?? []).length - 5}</span>
                </div>
              )}
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-2">
            <Button
              variant="ghost"
              size="icon"
              className="h-9 w-9"
              aria-label={`Copy the link to ${callName(call, 'this call')}`}
              title="Copy link"
              onClick={async () => {
                if (await copyCallLink(call.id)) toast.success('Link copied. Anybody not on the call will have to ask to join.');
                else toast.error('Could not copy. Your browser did not allow it.');
              }}
            >
              <LinkHorizontal className="h-4 w-4" />
            </Button>
            {call.canReadLog !== false && (
              <Button
                variant="ghost"
                size="icon"
                className="h-9 w-9"
                aria-label={`Show the log of ${callName(call, 'this call')}`}
                title="Call log"
                onClick={() => setShowingLog(true)}
              >
                <RotateCcwClock className="h-4 w-4" />
              </Button>
            )}
            {joinable(call, now) ? (
              <Button variant="outline" size="sm" onClick={() => onJoin(call.id)}>
                Join
              </Button>
            ) : status === 'scheduled' && !missed ? (
              <span className="text-xs text-muted-foreground">Opens {JOIN_EARLY_MINUTES} min before</span>
            ) : null}
          </div>
        </div>
        <CallLogDialog callId={call.id} open={showingLog} onOpenChange={setShowingLog} live={call.status === 'active'} />
      </CardContent>
    </Card>
  );
}
