import { useCallback, useEffect, useRef, useState } from 'react';
import { useMatch, useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Phone, PhoneOff, Video } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Button } from '@/shared/components/ui/button';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { playSound, preloadSounds, type StopSound } from '@/shared/sounds';
import { callsApi } from '@/shared/api/client';
import { useActiveCall } from './ActiveCallProvider';
import type { RingState } from './CallViewPage';
import { incomingWording } from './addPeopleModel';
import { useAuth } from '@/features/auth/AuthProvider';
import { inTheCall, whoIsIn, type CallPerson } from './prejoin';
import { WhoIsHere } from './WhoIsHere';

interface IncomingCall {
  callId: string;
  callerName: string;
  callerId?: string;
  callType: string;
  channelId?: string;
  /** A stand-up ringing everybody it is for as it starts: callerName is its name. */
  standing?: boolean;
  /** Somebody in a call that is already going is ringing you into it. */
  ongoing?: boolean;
  /** Who else is in it, apart from whoever is calling. */
  with?: string[];
  /** What you call the call: "Call with Olivia", "#design call", or its name. */
  displayTitle?: string;
}

/** How long to keep ringing before treating it as missed. */
const RING_FOR_MS = 45_000;
/** How often a ring looks again at who is in the call, as the screen before a call does. */
const WHO_IS_IN_RECHECK_MS = 5_000;

/**
 * Who is in the call already, looked at again while it rings, so somebody
 * joining meanwhile appears. The same details the screen before the call reads,
 * so answering finds them there already.
 */
function useWhoIsIn(call: IncomingCall | null): CallPerson[] {
  const { user } = useAuth();
  const { data } = useQuery({
    queryKey: ['call', call?.callId],
    queryFn: () => callsApi.get(call!.callId).then((res) => res.data as { participants?: CallPerson[] }),
    enabled: !!call,
    staleTime: 0,
    retry: false,
    refetchInterval: call ? WHO_IS_IN_RECHECK_MS : false,
  });
  return call ? inTheCall(data?.participants, user?.id, call.callerId) : [];
}

/**
 * Rings when somebody calls. Mounted once, above the whole app, so a call
 * reaches you wherever you are rather than only on the calls page.
 *
 * The ringtone loops until the call is answered, declined or given up on. It is
 * best effort: a browser will refuse to play audio until the page has been
 * interacted with, so the dialog is the part that always works.
 */
export function IncomingCallDialog() {
  const navigate = useNavigate();
  const { on, send } = useWebSocket();
  // A queue rather than one slot: two people calling at once used to overwrite
  // each other, so the first call vanished without ever being answered.
  const [queue, setQueue] = useState<IncomingCall[]>([]);

  const dismiss = useCallback((callId: string) => {
    setQueue((all) => all.filter((c) => c.callId !== callId));
  }, []);

  // Already in the call, by its link or from another way in, is an answer. Left
  // ringing it would time out and tell the caller you did not pick up while you
  // sit there talking to them. So is being on its page on the way in: the socket
  // says you are being rung while the token is still being asked for, and a phone
  // should not ring at somebody who is walking through the door. Worked out here
  // rather than removed by an effect, which would let one ring out first.
  const { activeCall } = useActiveCall();
  const onItsPage = useMatch('/calls/:roomName')?.params.roomName;
  const call = queue.find((c) => c.callId !== activeCall?.callId && c.callId !== onItsPage) ?? null;
  useEffect(() => {
    if (activeCall) dismiss(activeCall.callId);
    if (onItsPage) dismiss(onItsPage);
  }, [activeCall, onItsPage, dismiss, queue]);

  const answerRef = useRef<HTMLButtonElement>(null);
  const stopToneRef = useRef<StopSound>();
  const giveUpTimerRef = useRef<ReturnType<typeof setTimeout>>();

  // Decoded ahead, so a call that comes in rings straight away.
  useEffect(() => preloadSounds(['ringtone']), []);

  const stopRinging = useCallback(() => {
    clearTimeout(giveUpTimerRef.current);
    stopToneRef.current?.();
    stopToneRef.current = undefined;
  }, []);

  useEffect(() => {
    return on('call.invited', (msg) => {
      const payload = msg.payload as any;
      // Your own call comes back to you so the caller lands in the room; there
      // is nothing to answer.
      if (!payload?.callId || !payload?.callerName) return;
      setQueue((all) =>
        all.some((c) => c.callId === payload.callId)
          ? all
          : [
              ...all,
              {
                callId: payload.callId,
                callerName: payload.callerName,
                callerId: typeof payload.callerId === 'string' ? payload.callerId : undefined,
                callType: payload.callType ?? 'video',
                channelId: payload.channelId,
                standing: payload.kind === 'standing',
                ongoing: !!payload.ongoing,
                with: Array.isArray(payload.with) ? payload.with : [],
                displayTitle: typeof payload.displayTitle === 'string' ? payload.displayTitle : undefined,
              },
            ]
      );
    });
  }, [on]);

  // The server rings for any call still waiting as soon as the socket opens,
  // but the socket can open before the app around this dialog is drawn, and a
  // ring nobody is listening for yet is gone. So once it listens, it asks; the
  // answers come back as call.invited, and one already queued is not doubled.
  const sendRef = useRef(send);
  sendRef.current = send;
  useEffect(() => {
    sendRef.current({ type: 'call.pending', payload: {} });
  }, []);

  // The caller hung up, or the call was ended: stop ringing rather than
  // carrying on until the timeout.
  useEffect(() => {
    const offEnded = on('call.ended', (msg) => {
      const payload = msg.payload as any;
      if (payload?.callId) dismiss(payload.callId);
    });
    // Answered on another of your devices: it stops ringing here too.
    const offAnswered = on('call.answered', (msg) => {
      const payload = msg.payload as any;
      if (payload?.callId) dismiss(payload.callId);
    });
    return () => {
      offEnded();
      offAnswered();
    };
  }, [on, dismiss]);

  useEffect(() => {
    if (!call) {
      stopRinging();
      return;
    }
    stopToneRef.current = playSound('ringtone', { loop: true });
    // It rings for a while and then gives up rather than for ever.
    const missed = call.callId;
    const standing = call.standing;
    giveUpTimerRef.current = setTimeout(() => {
      dismiss(missed);
      // A stand-up has nobody waiting on an answer; its attendance says who came.
      if (standing) return;
      // Tell the caller it rang out rather than leaving them waiting on a
      // room nobody is coming to.
      callsApi.decline(missed, 'no_answer').catch(() => {
        // They will notice the empty room instead.
      });
    }, RING_FOR_MS);
    return stopRinging;
  }, [call, stopRinging, dismiss]);

  // Shown when it says more than the ring does: a ring from somebody adding you
  // already names who is in it, and saying it again adds only faces. Whoever
  // comes in while it rings does add somebody, and then it shows.
  const inIt = useWhoIsIn(call);
  const named = new Set([call?.callerName, ...(call?.with ?? [])]);
  const present = inIt.some((p) => !named.has(p.userName)) ? inIt : [];

  const answer = () => {
    const id = call!.callId;
    const standing = call!.standing;
    dismiss(id);
    // Answering is deciding, and somebody is waiting: straight in. A stand-up
    // starting is a meeting, so it stops at the screen before it like any other.
    if (standing) navigate(`/calls/${id}`);
    else navigate(`/calls/${id}`, { state: { ring: 'answered' } satisfies RingState });
  };

  const decline = () => {
    const id = call!.callId;
    dismiss(id);
    // Nobody rang a stand-up, so there is nobody to tell, and the room stays
    // open for everybody else.
    if (call!.standing) return;
    // Tell whoever rang, so they are not left watching it ring out.
    callsApi.decline(id, 'declined').catch(() => {
      // They will see it time out instead.
    });
  };

  return (
    <Dialog open={!!call} onOpenChange={(open) => !open && call && decline()}>
      <DialogContent
        className="max-w-sm"
        // Enter answers, as the ring invites: the focus starts on Answer, not on
        // Decline, which comes first only in reading order.
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          answerRef.current?.focus();
        }}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {call?.callType === 'audio' ? (
              <Phone className="h-5 w-5 text-primary" aria-hidden="true" />
            ) : (
              <Video className="h-5 w-5 text-primary" aria-hidden="true" />
            )}
            {call?.standing ? 'Stand-up starting' : `Incoming ${call?.callType === 'audio' ? 'call' : 'video call'}`}
          </DialogTitle>
          {/* What you call the call, over who is calling. A stand-up's name is
              already who is calling. */}
          {call?.displayTitle && !call.standing && (
            <p className="break-anywhere text-sm font-medium text-foreground" data-testid="incoming-call-name">
              {call.displayTitle}
            </p>
          )}
          <DialogDescription className="break-anywhere">
            {call && incomingWording(call.callerName, call)}
          </DialogDescription>
        </DialogHeader>
        {present.length > 0 && (
          <WhoIsHere
            people={present}
            sentence={whoIsIn(present.map((p) => p.userName))}
            label="Who is in the call"
            className="rounded-lg bg-muted/50 px-3 py-2"
          />
        )}
        <DialogFooter className="gap-2 sm:justify-center">
          <Button variant="outline" onClick={decline}>
            <PhoneOff className="mr-2 h-4 w-4" />
            {call?.standing ? 'Not now' : 'Decline'}
          </Button>
          <Button ref={answerRef} onClick={answer}>
            <Phone className="mr-2 h-4 w-4" />
            {call?.standing ? 'Join' : 'Answer'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
