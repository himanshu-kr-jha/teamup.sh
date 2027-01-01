import { useCallback, useEffect, useState } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { TriangleExclamationPoint, CalendarClock, CalendarX, CircleOff, LoaderCircle } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { callsApi } from '@/shared/api/client';
import { formatDate, formatTime } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { dayLabelKey, meetingStillOn } from '@/features/calendar/layout';
import { useNow } from '@/shared/hooks/useNow';
import { useActiveCall, type JoinOptions } from './ActiveCallProvider';
import { KnockScreen } from './KnockScreen';
import { lobbyFor } from './lobby';
import { PreJoinScreen } from './PreJoinScreen';
import { readJoinChoice, type JoinChoice } from './prejoin';
import { callName } from './callTitle';

/** How often the screen before a call looks again at who is in it, and whether somebody started it. */
const WHO_IS_HERE_RECHECK_MS = 5_000;

/**
 * How a ringing call brought you to its page: you answered it, or you placed it.
 * Either way you have decided, and somebody is waiting on the other end, so there
 * is no screen before it. Read once: the page takes it out of the history entry,
 * so coming back to it later with Back or Forward stops at the screen.
 */
export interface RingState {
  ring: 'answered' | 'placed';
}

function ringOf(state: unknown): RingState['ring'] | undefined {
  const ring = (state as Partial<RingState> | null)?.ring;
  return ring === 'answered' || ring === 'placed' ? ring : undefined;
}

/** The devices you used last, for a call that goes straight in. */
function rememberedDevices(userId: string | undefined): JoinOptions {
  const { audioInput, videoInput, audioOutput } = readJoinChoice(userId);
  return { audioInput, videoInput, audioOutput };
}

/**
 * A ringing call, answered or placed: the microphone on, as on a phone, and your
 * devices. The camera is off: nobody is on camera without having seen themselves
 * first, and it is one click away in the call.
 */
function ringingOptions(userId: string | undefined): JoinOptions {
  return { ...rememberedDevices(userId), mic: true, camera: false };
}

/**
 * The call's own page. The room itself lives in ActiveCallProvider, above the
 * router, so that navigating away shrinks the call into a corner instead of
 * dropping it. All this page does is decide how you come in and leave room for
 * the call on screen, or show the door when coming in was refused.
 *
 * A video call or a meeting stops first at the screen before it (PreJoinScreen),
 * where you set up your camera, microphone and background and see who is there.
 * A voice call goes straight in, as a phone does, and so does any ringing call you
 * answered or placed (RingState): somebody is waiting on the other end. The
 * screen also stands where the
 * lobby of a scheduled meeting nobody has started used to: asking for a token is
 * what opens such a meeting, so nothing asks for one until you press Join.
 */
export function CallViewPage() {
  const { roomName: callId } = useParams<{ roomName: string }>();
  return callId ? <CallRoute key={callId} callId={callId} /> : null;
}

/** 'deciding' until the call's details say which way in; 'join' once on the way, or in. */
type Phase = 'deciding' | 'prejoin' | 'missed' | 'join';

function CallRoute({ callId }: { callId: string }) {
  const navigate = useNavigate();
  const location = useLocation();
  const { user } = useAuth();
  const { activeCall, join, joining, failure, clearFailure, resuming } = useActiveCall();
  const inCall = activeCall?.callId === callId;
  // Being gone back into after a reload (ActiveCallProvider) is on its way in too.
  const reconnecting = resuming === callId;
  // Already in it, there is nothing to set up: back to the call.
  const [phase, setPhase] = useState<Phase>(() => (inCall || reconnecting ? 'join' : 'deciding'));
  // Kept from the first render, since the history entry is cleared of it below.
  const [ring] = useState(() => ringOf(location.state));

  const { data: call, error, isFetchedAfterMount, refetch } = useQuery({
    queryKey: ['call', callId],
    queryFn: () => callsApi.get(callId).then((res) => res.data),
    enabled: phase !== 'join',
    // A copy cached before somebody else opened it, or before you were let in, cannot
    // decide this.
    staleTime: 0,
    retry: false,
    refetchInterval: phase === 'prejoin' ? WHO_IS_HERE_RECHECK_MS : false,
  });

  // Looked at again as time passes, so a screen left open turns missed at the end.
  const now = useNow();
  const lobby = call ? lobbyFor(call, user?.id, now) : 'none';

  const go = useCallback(
    (options?: JoinOptions) => {
      setPhase('join');
      void join(callId, options);
    },
    [callId, join]
  );

  // Answering once is not answering every time this entry is visited again.
  // Only while this is still the page: a call that did not happen moves the caller
  // to the conversation, and replacing that with this page again put them back on
  // a call that was over.
  useEffect(() => {
    if (ringOf(location.state) && window.location.pathname === location.pathname) {
      navigate(location.pathname, { replace: true, state: null });
    }
  }, [location.state, location.pathname, navigate]);

  useEffect(() => {
    if (phase !== 'deciding') return;
    if (ring) {
      // Answered or placed: straight in, without waiting for the call's details.
      go(ringingOptions(user?.id));
    } else if (error) {
      // Joining is what says why it cannot be read, in the words for that: the door
      // of a call you are not in, or that it is over.
      go(rememberedDevices(user?.id));
    } else if (isFetchedAfterMount && call) {
      if (lobby === 'missed') setPhase('missed');
      // A call is answered or placed like a phone call, with no screen in between.
      else if (call.callType === 'audio') go(rememberedDevices(user?.id));
      // Somebody who could only ask to come in goes to the door, which opens nothing.
      else if (call.canKnock === true) go();
      // Nothing to set up for a call that is over or a meeting that was cancelled:
      // joining says which, in the words for it.
      else if (call.status === 'cancelled' || (call.status === 'ended' && !meetingStillOn(call, now))) go();
      else setPhase('prejoin');
    }
  }, [phase, ring, error, isFetchedAfterMount, call, lobby, go, user?.id, now]);

  const joinFromScreen = (choice: JoinChoice) => {
    go({
      mic: choice.mic,
      camera: choice.camera,
      audioInput: choice.audioInput,
      videoInput: choice.videoInput,
      audioOutput: choice.audioOutput,
      standing: !!call?.standingMeetingId,
    });
  };

  if (phase === 'missed' || (phase === 'prejoin' && lobby === 'missed')) {
    return <MissedMeeting call={call} organizer={!!user && call?.createdBy === user.id} />;
  }

  if (phase === 'prejoin' && lobby !== 'missed') {
    return <PreJoinScreen callId={callId} call={call} lobby={lobby} onJoin={joinFromScreen} />;
  }

  if (phase === 'join' && failure?.kind === 'knock') {
    return (
      <KnockScreen
        callId={callId}
        onAdmitted={async () => {
          // They asked to come in, so in they go, and asking is deciding: with what
          // they chose last time. But not into a meeting days away, which their
          // arriving would lock against moving: for that, being let in means being
          // invited, and the screen before it says what joining would do.
          clearFailure();
          const { data: fresh } = await refetch();
          if (fresh && lobbyFor(fresh, user?.id, new Date()) === 'early') {
            setPhase('prejoin');
          } else {
            // The camera off, as for a ringing call: nobody is on camera unseen.
            const last = readJoinChoice(user?.id);
            void join(callId, fresh?.callType === 'audio' ? rememberedDevices(user?.id) : { ...last, camera: false });
          }
        }}
      />
    );
  }

  if (phase === 'join' && failure) {
    const over = failure.kind === 'over';
    return (
      <div className="flex h-full items-center justify-center p-6">
        <div className="max-w-md text-center">
          {over ? (
            <CircleOff className="mx-auto mb-3 h-8 w-8 text-muted-foreground" aria-hidden="true" />
          ) : (
            <TriangleExclamationPoint className="mx-auto mb-3 h-8 w-8 text-destructive" aria-hidden="true" />
          )}
          <p className="font-medium" role="alert">
            {over
              ? /cancel/i.test(failure.message)
                ? 'This meeting was cancelled.'
                : /missed/i.test(failure.message)
                  ? 'This meeting was missed. Nobody joined it before it ended.'
                  : 'This call has ended.'
              : failure.kind === 'missing'
                ? 'This call does not exist, or is not in your organization.'
                : failure.message}
          </p>
          <Button className="mt-4" onClick={() => navigate('/calls')}>
            Back to calls
          </Button>
        </div>
      </div>
    );
  }

  if (reconnecting && !failure) {
    return (
      <div role="status" className="flex h-full items-center justify-center gap-2 text-sm text-muted-foreground">
        <LoaderCircle className="h-5 w-5 animate-spin" aria-hidden="true" />
        Reconnecting to the call{'\u2026'}
      </div>
    );
  }

  if (phase !== 'join' || joining || !inCall) {
    return (
      <div role="status" aria-label="Joining the call" className="flex h-full items-center justify-center">
        <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-hidden="true" />
      </div>
    );
  }

  // The provider draws the call over this space.
  return <div className="h-full" />;
}


/**
 * A scheduled meeting nobody started before its end. There is nothing to join;
 * whoever organized it can move it to a new time from the calendar.
 */
function MissedMeeting({
  call,
  organizer,
}: {
  call: { title?: string; displayTitle?: string; scheduledStart?: string; scheduledEnd?: string } | undefined;
  organizer: boolean;
}) {
  const navigate = useNavigate();
  const start = call?.scheduledStart;
  const end = call?.scheduledEnd;
  return (
    <div className="flex h-full items-center justify-center overflow-y-auto p-6">
      <div className="w-full max-w-md text-center">
        <CalendarX className="mx-auto mb-3 h-10 w-10 text-muted-foreground" aria-hidden="true" />
        <h1 className="text-lg font-semibold">This meeting was missed</h1>
        {call && callName(call, '') && <p className="mt-1 break-anywhere font-medium">{callName(call)}</p>}
        {start && end && (
          <p className="mt-1 text-sm tabular-nums text-muted-foreground">
            {formatDate(start)}, {formatTime(start)} to {formatTime(end)}
          </p>
        )}
        <p className="mt-3 text-sm text-muted-foreground">
          Nobody joined it before it ended, so it can no longer be started.
          {organizer && ' You can move it to a new time from the calendar.'}
        </p>
        <div className="mt-5 flex flex-wrap justify-center gap-2">
          <Button variant={organizer ? 'outline' : 'default'} onClick={() => navigate('/calls')}>
            Back to calls
          </Button>
          {organizer && start && (
            <Button asChild>
              <Link to={`/calendar?view=day&date=${dayLabelKey(new Date(start))}`}>
                <CalendarClock className="mr-2 h-4 w-4" aria-hidden="true" />
                Open the calendar
              </Link>
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
