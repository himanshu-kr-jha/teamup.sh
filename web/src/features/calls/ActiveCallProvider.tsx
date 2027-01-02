import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  ReactNode,
} from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import {
  LiveKitRoom,
  RoomAudioRenderer,
  useAudioPlayback,
  useConnectionState,
  useRoomContext,
  useSpeakingParticipants,
} from '@livekit/components-react';
import { ConnectionState, DisconnectReason, RoomEvent, type RoomOptions } from 'livekit-client';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { createPortal } from 'react-dom';
import { CallStage } from './CallStage';
import { PopOutButton, PoppedOutNote, useCallPopout } from './CallPopout';
import { ROOM_OPTIONS } from './roomOptions';
import { MeetingChatButton, MeetingChatProvider, StageWithChat, UnreadChatMark, memberChatTransport } from './MeetingChat';
import { NotesBanner, NotesButton, isNotetaker, memberNotes, useOtherConnections, useOtherPeople } from './notetaker';
import { countPeople, movedMessage, samePerson, thisDevice } from './devices';
import { CompanionChoice, CompanionNote, DeviceMoves, SoundToggle, type CompanionAnswer } from './Companion';
import { CallControls, CallShortcuts, CompactCallControls, ShareUnavailableNote } from './CallControls';
import { GuestAccess } from './GuestAccess';
import { HandsInBar, HandsProvider, useHands } from './Hands';
import { CallBar, LeaveCallButton, MoreItem } from './CallBar';
import { CallLayoutDialog, ChangeLayoutButton } from './ChangeLayoutDialog';
import { layoutSummary, useCallLayout } from './callLayout';
import { CALL_SURFACE, controlClass } from './controlLook';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { forgetCallHands, tabStorage } from './handProofStore';
import { AddPeopleButton, RingingStrip, useAddedRings } from './AddPeople';
import { endsTheCallForYou } from './addPeopleModel';
import { CallLogDialog } from './CallLogDialog';
import { RecMark, RecordButton, RecordingNotice, RecordingProvider, useCallRecording } from './Recording';
import { CallTimer } from './CallTimer';
import { ReactionsProvider } from './Reactions';
import { PeopleButton, PeoplePanelProvider, usePeopleCount, type CallInfo } from './PeoplePanel';
import { copyCallLink } from './copyLink';
import { classifyJoinError, type JoinFailure } from './knock';
import { createMissedCalls } from './missedCalls';
import { BURST_WINDOW_MS, createJoinTracker, joinedMessage } from './joinPing';
import {
  ChevronDown,
  Globe,
  RotateCcwClock,
  LinkHorizontal,
  LoaderCircle,
  Maximize2,
  Minimize2,
  EllipsisVertical,
  LayoutGrid,
  MoveDiagonal2,
  Pencil,
  PhoneOff,
  Volume2,
} from 'lucide-react';
import '@livekit/components-styles';
import { Button, IconButton } from '@teamup/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@teamup/ui/dialog';
import { callsApi, presenceApi, type OtherDevice } from '@/shared/api/client';
import { useChime } from '@/shared/hooks/useChime';
import { playSound, preloadSounds } from '@/shared/sounds';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { useToast } from '@teamup/ui/use-toast';
import { frameLeft, useUIStore } from '@/shared/store';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { cn } from '@/shared/utils/cn';
import { CameraBackground } from './BackgroundPicker';
import { StopTracksOnLeave } from './StopTracksOnLeave';
import { RESIZE_STEP, fitCallWindow, keepSize, savedSize, toastLift, viewport } from './callWindow';
import { saveJoinChoice } from './prejoin';
import { callName, callTabTitle } from './callTitle';
import { RenameCallDialog, useCallRenames } from './RenameCall';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { useAuth } from '@/features/auth/AuthProvider';
import { MediaErrorBanner } from './MediaErrorBanner';
import { forgetCall, recallCall, type CallMemory } from './callMemory';
import { RememberCall, isLeavingPage, useBackStaysInApp } from './CallContinuity';
import { currentBackgroundChoice, preloadCameraEffects, sameChoice, setBackgroundChoice, wantsEffects, withCameraEffects } from './background';
import { useAuthStore } from '@/shared/store/authStore';
import { preloadNoiseCancellation, withNoiseCapture } from './noiseCancellation';
import { NoiseCancellation } from './NoiseControls';
import { AudioOnlyMenuItem, CompactLowConnectionMark, LowConnectionBanner, LowConnectionProvider } from './LowConnection';
import { forgetChoices } from './lowConnectionModel';
import { BackgroundCall } from './BackgroundCall';
import { hasNativeCall } from './nativeCall';

interface ActiveCall {
  callId: string;
  token: string;
  /** A standing meeting's room has no members, so nobody there answers knocks. */
  standing?: boolean;
  /**
   * A call, as opposed to a video call or a meeting: the microphone is on from
   * the start, as on a phone, and the camera stays off until somebody turns it on.
   */
  voice?: boolean;
  /** What was chosen on the screen before it (PreJoinScreen); nothing for a call, which goes straight in. */
  media?: JoinOptions;
  /** Gone back into after a reload of the page (callMemory.ts), rather than joined. */
  resumed?: boolean;
  /**
   * A second camera (companion mode): you are in the call from another device too,
   * so this one starts with its microphone and its sound off, to avoid an echo.
   */
  companion?: boolean;
  /** Your other devices in the call, told to leave once this one is in ("Use this device for everything"). */
  takeOverFrom?: string[];
}

/** A call joined while you are already in it from another device, waiting on how this one should join. */
interface PendingCompanion {
  call: ActiveCall;
  others: OtherDevice[];
}

/**
 * How to come in: the microphone and camera on or off, and on which devices.
 * Left out, the microphone is on for a call and off for anything else, the camera
 * is off, and the browser's default devices are used.
 */
export interface JoinOptions {
  /** Joining as a second camera (companion mode): the sound off as well as the microphone. */
  companion?: boolean;
  /** A second camera's sound, off unless it was turned on (kept through a reload). */
  soundOff?: boolean;
  mic?: boolean;
  camera?: boolean;
  audioInput?: string;
  videoInput?: string;
  audioOutput?: string;
  /** A day of a standing meeting, whose room nobody answers knocks from. */
  standing?: boolean;
}

interface ActiveCallContextValue {
  activeCall: ActiveCall | null;
  /** Joins a call, or does nothing if already in it. */
  join: (callId: string, options?: JoinOptions) => Promise<void>;
  /** Goes into a standing meeting's room, with the token its join gave, and where else you are in it. */
  enter: (callId: string, token: string, options?: JoinOptions, others?: OtherDevice[]) => void;
  /** Leaves without ending it for anybody else. */
  leave: () => void;
  joining: boolean;
  /** Why the last attempt to join did not work. */
  failure: JoinFailure | null;
  /** Forgets why, for a page deciding afresh whether to join. */
  clearFailure: () => void;
  /** The call whose door somebody is watching from its page, without being in it. */
  watchedDoor: string | null;
  watchDoor: (callId: string | null) => void;
  /** The call being gone back into after a reload, until it is joined or that fails. */
  resuming: string | null;
  /** Whether this device's sound is off, as a second camera's is until turned on. */
  soundOff: boolean;
  /** Turns this device's sound on or off; a second camera starts with it off. */
  setSound: (on: boolean) => void;
}

const ActiveCallContext = createContext<ActiveCallContextValue | undefined>(undefined);

export function useActiveCall() {
  const context = useContext(ActiveCallContext);
  if (!context) throw new Error('useActiveCall must be used within an ActiveCallProvider');
  return context;
}

/** Whether the phone at the other end is ringing, switched off, or already on a call. */
type Reach = boolean | 'busy' | 'on_leave';

/**
 * What to call the wait. A phone that is switched off is not ringing, and
 * telling the caller it is leaves them wondering why nobody picks up.
 */
function waitingLabel(reachable: Reach | null): string {
  if (reachable === 'busy') return 'In another call or meeting';
  if (reachable === 'on_leave') return 'On leave';
  if (reachable === true) return 'Ringing\u2026';
  if (reachable === false) return 'Calling\u2026';
  return 'Waiting for others';
}

/** How long somebody may sit alone before being asked whether they meant to. */
const ALONE_BEFORE_ASKING_MS = 90_000;
/** How long they have to answer before the call is dropped. */
const ANSWER_WINDOW_MS = 30_000;

/** How long the caller hears it ring: as long as the other end rings (IncomingCallDialog). */
const RINGBACK_FOR_MS = 45_000;


/**
 * A sound and a toast when somebody else comes in. Not for you, and not for
 * everybody already there when you connect (see joinPing). Arrivals close together
 * are one announcement rather than a burst of sounds. If the browser will not play
 * the sound yet, the toast still says it.
 */
function useJoinAnnouncements() {
  const room = useRoomContext();
  const toast = useToast();
  const { joined: chime, stop: closeChime } = useChime();
  const { notify } = useDesktopNotifications();
  // A new function on every render, and resubscribing would forget who is here.
  const toastRef = useRef(toast.toast);
  toastRef.current = toast.toast;

  useEffect(() => {
    const tracker = createJoinTracker();
    let pending: string[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;

    const flush = () => {
      const message = joinedMessage(pending);
      pending = [];
      chime();
      toastRef.current(message);
      if (document.visibilityState !== 'visible') notify({ title: 'TeamUp call', body: message, tag: 'call-joined' });
    };
    // The note-taker is not somebody joining: no sound, no toast. Nor is another
    // device of somebody already here, yours included (companion mode).
    const presentNow = () => [...room.remoteParticipants.values()].filter((p) => !isNotetaker(p)).map((p) => p.identity);
    const onConnected = () => tracker.connected(presentNow(), Date.now());
    const onJoined = (participant: { identity: string; name?: string; isAgent?: boolean }) => {
      if (isNotetaker(participant) || !tracker.joined(participant.identity, Date.now())) return;
      const already = [room.localParticipant.identity, ...room.remoteParticipants.keys()].some(
        (id) => id !== participant.identity && samePerson(id, participant.identity)
      );
      if (already) return;
      pending.push(participant.name || participant.identity);
      clearTimeout(timer);
      timer = setTimeout(flush, BURST_WINDOW_MS);
    };
    const onLeft = (participant: { identity: string }) => tracker.left(participant.identity, Date.now());

    if (room.state === ConnectionState.Connected) onConnected();
    room.on(RoomEvent.Connected, onConnected);
    room.on(RoomEvent.Reconnected, onConnected);
    room.on(RoomEvent.ParticipantConnected, onJoined);
    room.on(RoomEvent.ParticipantDisconnected, onLeft);
    return () => {
      clearTimeout(timer);
      room.off(RoomEvent.Connected, onConnected);
      room.off(RoomEvent.Reconnected, onConnected);
      room.off(RoomEvent.ParticipantConnected, onJoined);
      room.off(RoomEvent.ParticipantDisconnected, onLeft);
      // Its audio context otherwise runs until the tab closes, one for each call.
      closeChime();
    };
  }, [room, chime, closeChime, notify]);
}

/**
 * A browser may refuse to play a call's sound on a page nobody has touched, which is
 * how a page arrived at from a link starts. The call then shows people who cannot be
 * heard, and nothing else would retry: only a click on this does.
 */
export function BlockedAudioPrompt({ compact }: { compact: boolean }) {
  const room = useRoomContext();
  const { canPlayAudio, startAudio } = useAudioPlayback(room);
  if (canPlayAudio) return null;
  return (
    <div
      role="alert"
      className={cn(
        'flex shrink-0 items-center justify-center gap-2 border-b border-border bg-muted text-sm',
        compact ? 'px-2 py-1' : 'flex-wrap px-3 py-2'
      )}
    >
      {!compact && <span>Your browser has not started this call's sound.</span>}
      <Button size="sm" className="h-7" onClick={() => void startAudio()}>
        <Volume2 className="mr-1 h-4 w-4" aria-hidden="true" />
        Turn on sound
      </Button>
    </div>
  );
}

/**
 * Keeps toasts above the call's controls while it fills the screen, however tall they
 * are: they wrap on a phone, and gain a note where a browser cannot share a screen.
 *
 * It takes the element itself (from a callback ref) rather than a ref object: the
 * controls can appear after the first render, as on a guest's page, and a ref
 * read once in an effect then never saw them.
 */
export function useToastsAbove(element: HTMLElement | null, active: boolean) {
  useEffect(() => {
    if (!active || !element) return;
    const root = document.documentElement;
    const place = () => root.style.setProperty('--toast-bottom', `${element.offsetHeight}px`);
    place();
    const observer = new ResizeObserver(place);
    observer.observe(element);
    return () => {
      observer.disconnect();
      root.style.removeProperty('--toast-bottom');
    };
  }, [element, active]);
}

/**
 * Holds the call for as long as you are in it.
 *
 * The room used to live on the call page, so navigating anywhere in the app
 * unmounted it and dropped the call. It lives here instead, above the router:
 * the page you are on only decides whether it is shown full size or shrunk into
 * a corner you can drag around.
 */
export function ActiveCallProvider({ children }: { children: ReactNode }) {
  const [activeCall, setActiveCall] = useState<ActiveCall | null>(null);
  // Keyed by call, because the server says whether the other end is there as
  // soon as the call goes out - which is before joining has finished, and
  // before there is an active call to attribute it to.
  const [reach, setReach] = useState<Record<string, Reach>>({});
  const [joining, setJoining] = useState(false);
  const [failure, setFailure] = useState<JoinFailure | null>(null);
  const [watchedDoor, watchDoor] = useState<string | null>(null);
  const [pending, setPending] = useState<PendingCompanion | null>(null);
  const [soundOff, setSoundOff] = useState(false);
  const setSound = useCallback((on: boolean) => setSoundOff(!on), []);
  const clearFailure = useCallback(() => setFailure(null), []);
  const toast = useToast();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { on } = useWebSocket();
  const activeCallIdRef = useRef<string | null>(null);
  activeCallIdRef.current = activeCall?.callId ?? null;
  // The call this tab last set out to be in. It outlives the call, because the room can
  // close on the caller just before the frame saying nobody answered arrives.
  const latestCallIdRef = useRef<string | null>(null);
  // Calls said to be missed before this tab knew it was waiting on them: turned
  // down, or found busy, before the caller's own page had opened the call. On
  // a slow connection the person called can decline before the call page has
  // even appeared, and that word, dropped as being about some other call, left
  // the caller to join a call already over and sit in it until it gave up.
  const missedRef = useRef(createMissedCalls());

  // Into the call, or, when you are in it already from another device, first asked
  // how this one joins. A reload is not asked: it goes back in as it was.
  const begin = useCallback((call: ActiveCall, others: OtherDevice[] | undefined) => {
    if (call.resumed || !others?.length) {
      setSoundOff(call.media?.soundOff ?? !!call.companion);
      setActiveCall(call);
      return;
    }
    setPending({ call, others });
  }, []);

  const answerPending = useCallback(
    (answer: CompanionAnswer) => {
      if (!pending) return;
      const { call, others } = pending;
      setPending(null);
      if (answer === 'camera') {
        // A second angle: the camera on, the microphone and the sound off.
        setSoundOff(true);
        setActiveCall({ ...call, companion: true, media: { ...call.media, companion: true, mic: false, camera: true } });
      } else {
        setSoundOff(false);
        setActiveCall({ ...call, takeOverFrom: others.map((o) => o.identity) });
      }
    },
    [pending]
  );

  const cancelPending = useCallback(() => {
    // Not joining after all: off the call's own page, which would only ask again.
    if (pending && window.location.pathname === `/calls/${pending.call.callId}`) navigate('/calls', { replace: true });
    setPending(null);
  }, [pending, navigate]);

  const join = useCallback(
    async (callId: string, options?: JoinOptions, resumed?: boolean) => {
      setFailure(null);
      latestCallIdRef.current = callId;
      const missedIn = missedRef.current.take(callId);
      if (missedIn) {
        // Over before it opened here: back to the conversation, which says why.
        navigate(`/chat/${missedIn}`, { replace: true });
        return;
      }
      if (activeCall?.callId === callId) return;
      setJoining(true);
      try {
        const res = await callsApi.getToken(callId, thisDevice());
        const voice = res.data.callType === 'audio';
        begin(
          {
            callId,
            token: res.data.token,
            voice,
            standing: options?.standing,
            // A voice call starts with the camera off, whatever a video call last chose.
            media: voice && options ? { ...options, camera: false } : options,
            resumed,
            companion: options?.companion,
          },
          res.data.otherDevices
        );
      } catch (err) {
        const why = classifyJoinError(err);
        // Over because it did not happen (turned down, or busy: that is over as it
        // is made), and the word saying so came while this was asking: the
        // conversation, not a page saying the call has ended.
        const missedAfter = why.kind === 'over' ? missedRef.current.take(callId) : undefined;
        if (missedAfter) {
          if (window.location.pathname === `/calls/${callId}`) navigate(`/chat/${missedAfter}`, { replace: true });
          return;
        }
        setFailure(why);
        // Off the call's own page nothing else would say that coming back did not work.
        if (resumed && window.location.pathname !== `/calls/${callId}`) {
          toast.error(why.kind === 'over' ? 'The call you were in has ended.' : 'Could not reconnect to the call.');
        }
      } finally {
        setJoining(false);
      }
    },
    [activeCall?.callId, navigate, toast, begin]
  );

  // A reload moments after being in a call goes straight back into it, with the
  // microphone and camera as they were, wherever in the app the reload happened.
  const { user } = useAuth();
  const [resume] = useState<CallMemory | null>(() => recallCall(user?.id, Date.now()));
  const [resuming, setResuming] = useState<string | null>(() => resume?.callId ?? null);
  const resumedRef = useRef(false);
  useEffect(() => {
    if (!resume || resumedRef.current) return;
    resumedRef.current = true;
    if (resume.background && !sameChoice(resume.background, currentBackgroundChoice())) setBackgroundChoice(resume.background);
    const { mic, camera, audioInput, videoInput, audioOutput, standing, companion, soundOff: off } = resume;
    void join(resume.callId, { mic, camera, audioInput, videoInput, audioOutput, standing, companion, soundOff: off }, true).finally(() =>
      setResuming(null)
    );
  }, [resume, join]);

  const enter = useCallback(
    (callId: string, token: string, options?: JoinOptions, others?: OtherDevice[]) => {
      setFailure(null);
      latestCallIdRef.current = callId;
      begin({ callId, token, standing: true, media: options }, others);
    },
    [begin]
  );

  const leave = useCallback(() => {
    // The page going away closes the room too; that is a reload or a closed tab,
    // not leaving, and the call is gone back into from the next page.
    if (isLeavingPage()) return;
    setActiveCall((current) => {
      // Standing on the call's own page after leaving would rejoin it
      // immediately, because that page's whole job is to join whatever the
      // URL names. Step off it. Where you are now, not where you were when
      // this was made: the room closing can be reported by a handler holding
      // an older copy, and a caller already moved to the conversation (a
      // declined call) was then sent on from it to the calls list.
      if (current && window.location.pathname === `/calls/${current.callId}`) {
        navigate('/calls', { replace: true });
      }
      return null;
    });
    setFailure(null);
    // The list of calls is read again on the way, so a call this ended shows as
    // ended the moment it is on screen.
    void queryClient.invalidateQueries({ queryKey: ['calls'] });
  }, [navigate, queryClient]);

  // "Busy" can come from either of two frames, depending on which arrives
  // first; it is said once per person per call.
  const toldBusyRef = useRef(new Set<string>());
  const sayBusy = useCallback(
    (callId: string, name?: string, reason: 'busy' | 'on_leave' = 'busy') => {
      const key = `${callId}/${name ?? ''}`;
      if (toldBusyRef.current.has(key)) return;
      toldBusyRef.current.add(key);
      if (reason === 'on_leave') {
        toast.toast(name ? `${name} is on leave, so was not rung.` : 'They are on leave, so were not rung.');
        return;
      }
      toast.toast(name ? `${name} is in another call or meeting.` : 'They are in another call or meeting.');
    },
    [toast]
  );

  // Somebody declining, or the call being ended, has to reach whoever started
  // it - otherwise they sit in an empty room with no idea why.
  useEffect(() => {
    return on('call.ended', (msg) => {
      const payload = msg.payload as any;
      if (!payload?.callId || activeCallIdRef.current !== payload.callId) return;
      const who = payload.declinedBy ? `${payload.declinedBy} ` : '';
      // One person not coming does not end the call for everybody else, so this
      // only tells you. When that was the last person who could have come, the
      // server closes the room, and being disconnected is what takes you out.
      if (payload.reason === 'no_answer') {
        toast.toast(who ? `${who}did not answer.` : 'Nobody answered.');
        return;
      }
      if (payload.reason === 'declined') {
        toast.toast(`${who}declined the call.`);
        return;
      }
      // Not rung at all: they are talking to somebody else, or on leave. Said here when
      // others are still being rung; when they were the only one, the call is
      // over at once, and call.missed below says it.
      if (payload.reason === 'busy' || payload.reason === 'on_leave') {
        sayBusy(payload.callId, payload.declinedBy, payload.reason);
        return;
      }
      // Only the call itself ending takes you out: a ring of yours into it being
      // stopped, as you come in, is not that.
      if (!endsTheCallForYou(payload.reason)) return;
      toast.toast('The call has ended.');
      setActiveCall(null);
    });
  }, [on, toast, sayBusy]);

  // A call that did not happen almost always turns into a message, so whoever
  // was calling is put into that conversation rather than left on an empty
  // call page to go and find the person again.
  useEffect(() => {
    return on('call.missed', (msg) => {
      const payload = msg.payload as any;
      if (!payload?.channelId) return;
      // Only somebody still waiting on this call. An earlier one ringing out is no reason
      // to pull them off another call, off joining one, or off whatever they moved on to.
      if (activeCallIdRef.current && activeCallIdRef.current !== payload.callId) return;
      const waitingOnIt = latestCallIdRef.current === payload.callId || window.location.pathname === `/calls/${payload.callId}`;
      // Kept either way. Waiting on it, the page may still be about to ask to join
      // a call that is already over, and what it is told then is this word.
      missedRef.current.note(payload.callId, payload.channelId);
      if (!waitingOnIt) {
        // Perhaps a call this tab is only now opening; kept for when it does.
        // Busy is decided as the call is made, so it is always about one just placed.
        if (payload.reason === 'busy' || payload.reason === 'on_leave') sayBusy(payload.callId, payload.name, payload.reason);
        return;
      }
      // Busy is known before the call has even opened here, so it is said now.
      if (payload.reason === 'busy' || payload.reason === 'on_leave') sayBusy(payload.callId, payload.name, payload.reason);
      navigate(`/chat/${payload.channelId}`);
    });
  }, [on, navigate, sayBusy]);

  // Whether the phone at the other end is actually ringing. The server says so
  // when the call goes out and again if they come online while it is still
  // going, which is the difference between "calling" and "ringing".
  useEffect(() => {
    return on('call.reach', (msg) => {
      const payload = msg.payload as any;
      if (!payload?.callId) return;
      setReach((current) => ({
        ...current,
        [payload.callId]: payload.busy ? 'busy' : payload.onLeave ? 'on_leave' : !!payload.reachable,
      }));
    });
  }, [on]);

  // The sound of a call ending, however it ended: you left, the last other
  // person did, or the connection went. Decoded ahead, so it is not late.
  useEffect(() => preloadSounds(['ringback', 'call-ended']), []);
  const wasInCallRef = useRef(false);
  useEffect(() => {
    if (activeCall) wasInCallRef.current = true;
    else if (wasInCallRef.current) {
      wasInCallRef.current = false;
      playSound('call-ended');
    }
  }, [activeCall]);

  // Out of the call, however that came about (you left, it ended, you were removed,
  // or going back in failed): a reload now starts afresh.
  useEffect(() => {
    if (!activeCall && !resuming && !isLeavingPage()) forgetCall();
  }, [activeCall, resuming]);

  // Being in a call is observed rather than chosen, so it sets itself and
  // clears when the call ends however it ends.
  useEffect(() => {
    if (!activeCall) return;
    presenceApi.update('in_call').catch(() => {
      // Cosmetic; not worth interrupting the call for.
    });
    return () => {
      presenceApi.update('online').catch(() => {});
    };
  }, [activeCall]);

  // Stable, because LiveKitRoom's effect that connects has this among its
  // dependencies: a new function on each render would connect again, which after
  // the room has closed would quietly start a new room.
  const toastError = useRef(toast.error);
  toastError.current = toast.error;
  const onRoomError = useCallback((err: Error) => {
    toastError.current(err.message || 'Lost connection to the call.');
  }, []);

  // The devices chosen before joining, for the camera and microphone the call turns
  // on and for its sound. Made once per call: LiveKitRoom builds a new room when its
  // options change, and the call object only changes on joining.
  const media = activeCall?.media;
  const roomOptions = useMemo<RoomOptions>(() => {
    // The page says goodbye to the room itself, once it is really going (RememberCall).
    if (!media?.audioInput && !media?.videoInput && !media?.audioOutput) return { ...ROOM_OPTIONS, disconnectOnPageLeave: false };
    return {
      ...ROOM_OPTIONS,
      disconnectOnPageLeave: false,
      ...(media.audioInput && { audioCaptureDefaults: { deviceId: media.audioInput } }),
      ...(media.videoInput && { videoCaptureDefaults: { deviceId: media.videoInput } }),
      ...(media.audioOutput && { audioOutput: { deviceId: media.audioOutput } }),
    };
  }, [media]);

  // Full size on that call's own page; a corner window everywhere else.
  const expanded = !!activeCall && location.pathname === `/calls/${activeCall.callId}`;

  // The microphone captured for the noise cancellation chosen as the call starts;
  // changing it during the call is NoiseCancellation's to do, not a new room. And
  // the camera opened with your background on it before it is sent (NewCameraProcessor).
  const callOptions = useMemo(
    () => withCameraEffects(withNoiseCapture(roomOptions, useAuthStore.getState().user?.id)),
    [roomOptions]
  );

  // Somebody who has a background chosen will want it in their next call: what it
  // needs is fetched into the browser's cache once the page has nothing else to do.
  useEffect(() => (wantsEffects() ? preloadCameraEffects(true) : undefined), []);
  // Noise cancellation's too, for everybody who has it on.
  useEffect(() => preloadNoiseCancellation(user?.id, true), [user?.id]);

  const value = useMemo(
    () => ({ activeCall, join, enter, leave, joining, failure, clearFailure, watchedDoor, watchDoor, resuming, soundOff, setSound }),
    [activeCall, join, enter, leave, joining, failure, clearFailure, watchedDoor, resuming, soundOff, setSound]
  );

  // Another tab of this browser is the same device, and joining from it took the
  // call over (LiveKit lets one connection per identity in): this tab says so,
  // rather than seeming to have dropped. Moved to another of your devices, the
  // same: said, and left without ending anything for anybody.
  const onDisconnected = useCallback(
    (reason?: DisconnectReason) => {
      if (reason === DisconnectReason.DUPLICATE_IDENTITY && !isLeavingPage()) {
        toast.toast('You joined this call in another tab, so it moved there.');
      }
      leave();
    },
    [leave, toast]
  );
  const here = useMemo(() => thisDevice().kind, []);

  return (
    <ActiveCallContext.Provider value={value}>
      {children}
      {activeCall && (
        <LiveKitRoom
          key={activeCall.callId}
          token={activeCall.token}
          serverUrl={liveKitURL()}
          connect
          options={callOptions}
          // Joining a meeting or a video call as chosen on the screen before it,
          // which starts with the camera and microphone off for somebody who has
          // never joined: you turn them on when you are ready, rather than finding
          // out you were already on. A call is a conversation, so its microphone is
          // on from the start; the camera is still yours to turn on.
          video={activeCall.media?.camera ?? false}
          audio={activeCall.media?.mic ?? !!activeCall.voice}
          data-lk-theme="default"
          onDisconnected={onDisconnected}
          onError={onRoomError}
          // The room element is never unmounted by navigation; only its frame
          // changes, so the media session survives moving around the app.
          className="contents"
        >
          <LowConnectionProvider
            storageKey={activeCall.callId}
            say={(identity, reason) => callsApi.setVideoPaused(activeCall.callId, identity, reason)}
            secondCamera={!!activeCall.companion}
            device={here}
            // The corner window has no room for the banner.
            announce={!expanded}
          >
            <CallFrame
              callId={activeCall.callId}
              expanded={expanded}
              onLeave={leave}
              reachable={activeCall.callId in reach ? reach[activeCall.callId] : null}
              resumed={!!activeCall.resumed}
            />
          </LowConnectionProvider>
          {/* A second camera's sound is off until turned on, or the two devices echo. */}
          <RoomAudioRenderer muted={soundOff} volume={soundOff ? 0 : 1} />
          <CameraBackground />
          <StopTracksOnLeave />
          <RememberCall
            userId={user?.id}
            callId={activeCall.callId}
            standing={!!activeCall.standing}
            companion={!!activeCall.companion}
            soundOff={soundOff}
            joiningWith={{ mic: activeCall.media?.mic ?? !!activeCall.voice, camera: activeCall.media?.camera ?? false }}
          />
          <NoiseCancellation />
          <DeviceMoves
            takeOverFrom={activeCall.takeOverFrom}
            here={here}
            onMoved={(to) => {
              toast.toast(movedMessage(to));
              forgetCallHands(tabStorage(), activeCall.callId);
              forgetChoices(tabStorage(), activeCall.callId);
              leave();
            }}
          />
        </LiveKitRoom>
      )}
      <CompanionChoice
        open={!!pending}
        here={here}
        others={pending?.others ?? []}
        onAnswer={answerPending}
        onCancel={cancelPending}
      />
      {resuming && !activeCall && location.pathname !== `/calls/${resuming}` && <ReconnectingNote />}
    </ActiveCallContext.Provider>
  );
}

/** The window the call sits in, and everything that depends on being inside it. */
function CallFrame({
  callId,
  expanded,
  onLeave,
  reachable,
  resumed,
}: {
  callId: string;
  expanded: boolean;
  onLeave: () => void;
  /** Whether the other end has a session open; null until the server says. */
  reachable: Reach | null;
  /** Gone back into after a reload, which says so until it is connected. */
  resumed: boolean;
}) {
  const phone = useMediaQuery('(max-width: 639px)');
  const navigate = useNavigate();
  const toast = useToast();
  const room = useRoomContext();
  // People, not the note-taker: alone with it is alone. Your own other device is
  // you, so alone with your phone is alone too.
  const remote = useOtherPeople();
  const alone = remote.length === 0;
  const people = countPeople(remote.map((p) => p.identity)) + 1;
  // Every other connection, your own devices included: the call is not over for
  // anybody while your phone is still in it.
  const connections = useOtherConnections();
  const { activeCall, soundOff, setSound } = useActiveCall();
  const companion = !!activeCall?.companion;
  const here = useMemo(() => thisDevice().kind, []);
  // Once somebody has been in, being alone again is waiting, not ringing: the
  // ring that started the call is long over.
  // Somebody back after a reload had their call answered long before.
  const [somebodyCame, setSomebodyCame] = useState(resumed);
  useEffect(() => {
    if (!alone) setSomebodyCame(true);
  }, [alone]);
  const reachNow = somebodyCame ? null : reachable;
  const pageLeft = useUIStore((s) => frameLeft(s));
  useJoinAnnouncements();
  const rings = useAddedRings(callId);
  const connection = useConnectionState(room);
  const reconnecting = resumed && connection !== ConnectionState.Connected;
  useBackStaysInApp(expanded && connection === ConnectionState.Connected);

  // A device picked during the call is the one the next call's screen starts on.
  const { user } = useAuth();
  const userId = user?.id;
  useEffect(() => {
    const onDevice = (kind: MediaDeviceKind, deviceId: string) => {
      if (!deviceId || deviceId === 'default') return;
      const field = kind === 'audioinput' ? 'audioInput' : kind === 'videoinput' ? 'videoInput' : 'audioOutput';
      saveJoinChoice(userId, { [field]: deviceId });
    };
    room.on(RoomEvent.ActiveDeviceChanged, onDevice);
    return () => {
      room.off(RoomEvent.ActiveDeviceChanged, onDevice);
    };
  }, [room, userId]);

  const { data: details } = useQuery({
    queryKey: ['call', callId],
    queryFn: () => callsApi.get(callId).then((res) => res.data),
    staleTime: 60_000,
  });
  const title: string | undefined = details?.title?.trim() || undefined;
  // What you call it, worked out by the server: "Call with Bob" in a call
  // between two, "#design call" from a channel, or the name somebody gave it.
  const shownTitle = details ? callName(details) : '';
  const canRename = details?.canRename === true;
  const [renaming, setRenaming] = useState(false);
  useCallRenames(callId);
  // Somebody else coming in can change a name made of people, "Call with Bob"
  // to "Call with Bob and Asha", so it is read again when the room changes.
  const queryClient = useQueryClient();
  useEffect(() => {
    if (details && !title) void queryClient.invalidateQueries({ queryKey: ['call', callId] });
    // Only when who is here changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [people]);
  // The browser tab says which call it is, as a phone's call screen does.
  // The frame keeps the tab's title (useDocumentTitle); the call takes its place while it is open.
  const setTabTitle = useUIStore((s) => s.setTabTitle);
  useEffect(() => {
    if (!shownTitle) return;
    setTabTitle(callTabTitle(shownTitle));
    return () => setTabTitle(null);
  }, [shownTitle, setTabTitle]);
  // The call floating over other tabs and apps, in a window of its own (CallPopout).
  const { supported: canPopOut, popped, popOut, bringBack } = useCallPopout(shownTitle);
  // The phone app keeps a call going while it is out of sight (BackgroundCall).
  const [nativeCall] = useState(hasNativeCall);
  // In its own window the call is the small view, wherever the tab is.
  const big = expanded && !popped;
  // From the floating window, the full call is back in the tab.
  const expandFromPopout = () => {
    bringBack();
    navigate(`/calls/${callId}`);
    window.focus();
  };
  const copyLink = async () => {
    if (await copyCallLink(callId)) toast.success('Link copied. Anybody not on the call will have to ask to join.');
    else toast.error('Could not copy. Your browser did not allow it.');
  };
  // Everybody may be in a standing meeting's room, and most of them may not read its
  // log, so nobody is offered a button whose only answer is a refusal.
  const canReadLog = details?.canReadLog === true;
  const chatTransport = useMemo(() => memberChatTransport(callId), [callId]);

  // Above the bottom navigation on a phone, where the corner would cover it.
  const [frame, setFrame] = useState(() =>
    fitCallWindow(savedSize(), { x: 8, y: window.innerWidth < 1024 ? 72 : 24 }, viewport())
  );
  const { size, position } = frame;
  const [asking, setAsking] = useState(false);
  const [showingLog, setShowingLog] = useState(false);
  const [showingGuests, setShowingGuests] = useState(false);
  // The Meeting info tab beside the people (the Call board).
  const callStartedAt: string | undefined = details?.startedAt ?? details?.createdAt;
  const callInfo = useMemo<CallInfo>(
    () => ({
      title: shownTitle,
      startedAt: callStartedAt,
      onCopyLink: () =>
        void copyCallLink(callId).then((copied) =>
          copied
            ? toast.success('Link copied. Anybody not on the call will have to ask to join.')
            : toast.error('Could not copy. Your browser did not allow it.')
        ),
      onGuests: () => setShowingGuests(true),
      onLog: canReadLog ? () => setShowingLog(true) : undefined,
    }),
    [shownTitle, callStartedAt, callId, toast, canReadLog]
  );
  // What a drag or a resize started from: where the pointer was, and the frame.
  const gesture = useRef<{ kind: 'move' | 'resize'; startX: number; startY: number; from: typeof frame } | null>(null);

  // Toasts appear in the same corner as the minimised window, and covered it: a
  // hand going up, or somebody joining, hid the very call it was about. They sit
  // just above it instead, measured from the bottom of the screen as it is.
  // Only when the window is in their way, and never off the top (toastLift).
  useEffect(() => {
    if (expanded || popped) return;
    const lift = toastLift(position, size, viewport());
    if (lift === null) return;
    const root = document.documentElement;
    root.style.setProperty('--toast-window', `calc(${lift}px - var(--toast-bottom, 0px))`);
    // Toasts arrive from the side meanwhile, never across the window (globals.css).
    root.dataset.callWindow = 'lifted';
    return () => {
      root.style.removeProperty('--toast-window');
      delete root.dataset.callWindow;
    };
  }, [expanded, popped, position, size]);

  // Turning a phone, or narrowing a browser, must not leave the window off screen.
  useEffect(() => {
    const refit = () => setFrame((f) => fitCallWindow(f.size, f.position, viewport()));
    window.addEventListener('resize', refit);
    return () => window.removeEventListener('resize', refit);
  }, []);

  // Leaving is always just leaving. Anybody still in the call carries on, and
  // the call itself is closed only by whoever turns out to be last out - there
  // is deliberately no way to hang up on everybody else.
  const hangUp = useCallback(async () => {
    // Whoever hangs up alone ends the call, even if somebody else dropped out a
    // moment ago and may be reloading: they come back to "This call has ended",
    // which is the truth, rather than to a room the server may never close.
    const lastOut = connections.length === 0;
    try {
      if (lastOut) {
        // Nobody is left, so the call is over rather than merely empty. Left
        // open it would sit "active" in everybody's history until the room
        // timed out.
        // The answer is not waited on for anything: "ended": false means
        // somebody joined a moment ago and the call goes on without us, which
        // is leaving all the same.
        await callsApi.end(callId, thisDevice()).catch(() => {
          // The room's own timeout closes it if this does not.
        });
      }
      await room.disconnect();
    } finally {
      // Leaving on purpose: a raised hand is not to come back on the way in again,
      // nor audio only, nor video turned back on anyway.
      forgetCallHands(tabStorage(), callId);
      forgetChoices(tabStorage(), callId);
      onLeave();
    }
  }, [room, onLeave, connections.length, callId]);

  // While their phone rings, the caller hears it ring, as on a phone: only when
  // it really is ringing ("Ringing\u2026"), and only until somebody comes in.
  // Not on a second camera, whose sound is off: the other device hears it.
  const ringing = alone && reachNow === true && !soundOff;
  useEffect(() => {
    if (!ringing) return;
    const stop = playSound('ringback', { loop: true });
    const giveUp = setTimeout(stop, RINGBACK_FOR_MS);
    return () => {
      clearTimeout(giveUp);
      stop();
    };
  }, [ringing]);

  // Sitting alone is usually a call that is already over. Ask, and if there is
  // no answer, drop it rather than leaving a room open indefinitely.
  useEffect(() => {
    if (!alone) {
      setAsking(false);
      return;
    }
    const ask = setTimeout(() => setAsking(true), ALONE_BEFORE_ASKING_MS);
    return () => clearTimeout(ask);
  }, [alone]);

  useEffect(() => {
    if (!asking) return;
    const drop = setTimeout(() => {
      toast.toast('You were the only one here, so the call was ended.');
      void hangUp();
    }, ANSWER_WINDOW_MS);
    return () => clearTimeout(drop);
  }, [asking, hangUp, toast]);

  // Moving and resizing the minimised window. Pointer events cover mouse and
  // finger alike, and capture keeps it following the pointer outside the window.
  // It moves from anywhere on it that is not a button, which on a phone is
  // what a finger expects; it is resized from the grip in its top left corner,
  // the one away from the corner it is anchored to.
  const startGesture = (kind: 'move' | 'resize') => (e: React.PointerEvent) => {
    if (expanded || e.button > 0) return;
    // Capturing the pointer sends every later event here, so a drag started on
    // top of a button swallowed its click entirely - expand and leave did nothing.
    if (kind === 'move' && (e.target as HTMLElement).closest('button')) return;
    e.stopPropagation();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    gesture.current = { kind, startX: e.clientX, startY: e.clientY, from: frame };
  };

  const onGesture = (e: React.PointerEvent) => {
    const g = gesture.current;
    if (!g) return;
    const dx = e.clientX - g.startX;
    const dy = e.clientY - g.startY;
    setFrame(
      g.kind === 'move'
        ? fitCallWindow(g.from.size, { x: g.from.position.x - dx, y: g.from.position.y - dy }, viewport())
        : fitCallWindow({ width: g.from.size.width - dx, height: g.from.size.height - dy }, g.from.position, viewport())
    );
  };

  const endGesture = (e: React.PointerEvent) => {
    const g = gesture.current;
    if (!g) return;
    gesture.current = null;
    (e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
    if (g.kind === 'resize') keepSize(frame.size);
  };

  // The grip answers the arrow keys too, for whoever is not using a pointer.
  const resizeByKey = (e: React.KeyboardEvent) => {
    const step = { ArrowLeft: [1, 0], ArrowRight: [-1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] }[e.key];
    if (!step) return;
    e.preventDefault();
    const next = fitCallWindow(
      { width: size.width + step[0] * RESIZE_STEP, height: size.height + step[1] * RESIZE_STEP },
      position,
      viewport()
    );
    setFrame(next);
    keepSize(next.size);
  };

  const optionsMenu = (asControl: boolean) => (
                <DropdownMenu modal={false}>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant={asControl ? 'secondary' : 'ghost'}
                      size="icon"
                      className={asControl ? controlClass('normal') : TITLE_BUTTON}
                      aria-label="More call options"
                      title="More"
                    >
                      <EllipsisVertical />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className={CALL_SURFACE}>
                    <DropdownMenuItem className={asControl ? undefined : 'sm:hidden'} onSelect={() => void copyLink()}>
                      <LinkHorizontal className="mr-2 h-4 w-4" aria-hidden="true" />
                      Copy the link to this call
                    </DropdownMenuItem>
                    <DropdownMenuItem className={asControl ? undefined : 'sm:hidden'} onSelect={() => setShowingGuests(true)}>
                      <Globe className="mr-2 h-4 w-4" aria-hidden="true" />
                      Guests from outside the organization
                    </DropdownMenuItem>
                    <DropdownMenuSeparator className={asControl ? undefined : 'sm:hidden'} />
                    {canRename && (
                      <DropdownMenuItem onSelect={() => setRenaming(true)}>
                        <Pencil className="mr-2 h-4 w-4" aria-hidden="true" />
                        Rename the call
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuItem onSelect={() => useCallLayout.getState().setDialogOpen(true)}>
                      <LayoutGrid className="mr-2 h-4 w-4" aria-hidden="true" />
                      Change layout
                    </DropdownMenuItem>
                    <AudioOnlyMenuItem />
                    {asControl && canReadLog && (
                      <DropdownMenuItem onSelect={() => setShowingLog(true)}>
                        <RotateCcwClock className="mr-2 h-4 w-4" aria-hidden="true" />
                        Show the call log
                      </DropdownMenuItem>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
  );

  const content = (
        <div className="flex h-full flex-col">
          <div
            className={cn(
              'flex items-center gap-2',
              // The boards' title bar: 56 px on a laptop; on a phone the minimise
              // button at the left and the People button at the right, 44 px each.
              big ? 'shrink-0 pb-2.5 pl-4 pr-3 pt-[18px] sm:h-14 sm:gap-3 sm:py-0 sm:pl-5 sm:pr-4' : 'border-b border-border px-2 py-1.5',
              !expanded && !popped && 'cursor-grab pl-9 active:cursor-grabbing'
            )}
          >
            {big && phone && (
              <IconButton
                label="Minimise the call"
                className="size-11 shrink-0 rounded-full bg-call-tile text-foreground hover:bg-accent [&_svg]:size-5"
                onClick={() => (popped ? expandFromPopout() : navigate('/chat'))}
              >
                <ChevronDown aria-hidden="true" />
              </IconButton>
            )}
            {big ? (
              <BigHeading
                title={shownTitle}
                canRename={canRename}
                onRename={() => setRenaming(true)}
                people={people}
                startedAt={details?.startedAt ?? details?.createdAt}
                status={reconnecting ? 'Reconnecting to the call\u2026' : alone ? waitingLabel(reachNow) : ''}
              />
            ) : shownTitle ? (
              // The name on a line of its own and how many are in under it, so on a
              // phone, or in the corner, neither is cut short to make room for the other.
              <span className="min-w-0 flex-1 leading-tight" data-testid="call-heading">
                <span className="flex min-w-0 items-center gap-1">
                  {big && canRename ? (
                    <Button
                      type="button"
                      variant="ghost"
                      className="group h-auto min-w-0 max-w-full shrink justify-start gap-1 rounded-sm px-0 py-0 text-left hover:bg-transparent hover:text-foreground/80"
                      onClick={() => setRenaming(true)}
                      title={`${shownTitle}. Rename the call`}
                      aria-label={`${shownTitle}. Rename the call`}
                      data-testid="call-name"
                    >
                      <span className="truncate text-body font-semibold">{shownTitle}</span>
                      <Pencil
                        className="h-3 w-3 shrink-0 text-muted-foreground opacity-60 group-hover:opacity-100 group-focus-visible:opacity-100"
                        aria-hidden="true"
                      />
                    </Button>
                  ) : (
                    <span
                      className={cn('truncate', big ? 'text-body font-semibold' : 'text-xs font-medium')}
                      title={shownTitle}
                      data-testid="call-name"
                    >
                      {shownTitle}
                    </span>
                  )}
                </span>
                <span className={cn('block truncate text-muted-foreground', big ? 'text-small' : 'text-caption')}>
                  {reconnecting
                    ? 'Reconnecting to the call\u2026'
                    : alone
                      ? waitingLabel(reachNow)
                      : compactCount(people, big)}
                </span>
              </span>
            ) : (
              <span className="min-w-0 flex-1 truncate text-sm font-medium" data-testid="call-heading">
                {reconnecting
                  ? 'Reconnecting to the call\u2026'
                  : alone
                    ? waitingLabel(reachNow)
                    : `${compactCount(people, big)}`}
              </span>
            )}
            {big ? (
              <>
                {/* Audio only, rename and the like are under More options in the
                    bar. On a phone that is in More, with the link, the guests and the
                    log: its title bar holds only the name and the People button. */}
                {!phone && <LayoutNote />}
                {!phone && (
                  <span className="flex items-center gap-0.5">
                    <Button
                      variant="ghost"
                      size="icon"
                      className={TITLE_BUTTON}
                      aria-label="Copy the link to this call"
                      title="Copy link"
                      onClick={() => void copyLink()}
                    >
                      <LinkHorizontal />
                    </Button>
                    <AddPeopleButton rings={rings} className={TITLE_BUTTON} />
                    <Button
                      variant="ghost"
                      size="icon"
                      className={TITLE_BUTTON}
                      aria-label="Guests"
                      title="Guests from outside the organization"
                      onClick={() => setShowingGuests(true)}
                    >
                      <Globe />
                    </Button>
                    {canReadLog && (
                      <Button
                        variant="ghost"
                        size="icon"
                        className={TITLE_BUTTON}
                        aria-label="Show the call log"
                        title="Call log"
                        onClick={() => setShowingLog(true)}
                      >
                        <RotateCcwClock />
                      </Button>
                    )}
                  </span>
                )}
                </>
              ) : (
                <>
                  <CompactLowConnectionMark />
                  <CompactCallControls />
                </>
              )}
              {/* The notice does not fit a second camera; the corner and popped-out windows
                  show the mark over the video, since their name needs all the room here. */}
              {big && companion && <RecMark />}
              {/* A second camera's sound, in the corner window too. */}
              {companion && <SoundToggle off={soundOff} onChange={setSound} />}
              {/* Not on a phone, which has no floating window, and where the name
                  needs the room. */}
              {canPopOut && !popped && <PopOutButton className={cn('hidden sm:inline-flex', big && TITLE_BUTTON)} onClick={() => void popOut()} />}
              {big && phone ? (
                <PeopleButton className="h-11 bg-call-tile" />
              ) : (
              <Button
                variant="ghost"
                size="icon"
                className={big ? cn(TITLE_BUTTON, 'relative') : 'relative h-7 w-7'}
                aria-label={big ? 'Minimise the call' : 'Expand the call'}
                onClick={() => (popped ? expandFromPopout() : navigate(expanded ? '/chat' : `/calls/${callId}`))}
              >
                {big ? <Minimize2 /> : <Maximize2 className="h-4 w-4" />}
                {!big && <UnreadChatMark />}
              </Button>
              )}
              {!big && (
                <Button variant="destructive" size="icon" className="h-7 w-7" aria-label="Leave the call" onClick={hangUp}>
                  <PhoneOff className="h-4 w-4" />
                </Button>
              )}
            </div>

            {/* Sound that is off on purpose is not sound the browser blocked. */}
            {!soundOff && <BlockedAudioPrompt compact={!big} />}
            {soundOff && big && <CompanionNote kind={here} />}
            <RingingStrip rings={rings} compact={!big} />

            <div className="relative min-h-0 flex-1">
              {!big && <RecMark overlay />}
              <CallTiles callId={callId} compact={!big} onLeave={() => void hangUp()} options={optionsMenu(true)} />
            </div>
          </div>
  );

  return (
    <MeetingChatProvider transport={chatTransport}>
      <RecordingProvider callId={callId} initial={details?.recording} soundOff={soundOff} onLeave={() => void hangUp()}>
      <HandsProvider callId={callId}>
      <ReactionsProvider callId={callId}>
      <PeoplePanelProvider callId={callId} hostId={details?.createdBy} rings={rings} info={callInfo}>
      {/* Here rather than with the buttons, so the keys work in the corner window too. */}
      <CallShortcuts />
      {/* In the phone app, the call goes on out of sight. */}
      {nativeCall && <BackgroundCall callId={callId} title={shownTitle} onHangUp={() => void hangUp()} />}
      {popped ? (
        <>
          {/* text-foreground for LiveKit's white text, as in the tab. */}
          {createPortal(
            <div className={cn(CALL_SURFACE, 'h-screen overflow-hidden bg-background text-foreground')} data-testid="call-popout">
              {content}
            </div>,
            popped.document.body
          )}
          {expanded ? (
            <div className={cn('fixed inset-0 z-50 bg-background text-foreground', pageLeft)}>
              <PoppedOutNote expanded onBringBack={bringBack} />
            </div>
          ) : (
            <PoppedOutNote expanded={false} onBringBack={bringBack} />
          )}
        </>
      ) : (
      <div
        // text-foreground because LiveKit's theme sets white text on everything
        // inside it, which on a light page made this bar's words and its minimise
        // button invisible.
        className={cn(
          // Always dark, as in every meeting app: faces and shared screens read best on it,
          // in a light app too. Menus, sheets and dialogs it opens are drawn in the same dark.
          CALL_SURFACE, 'z-50 overflow-hidden bg-background text-foreground shadow-dialog',
          expanded
            ? cn('fixed inset-0', pageLeft)
            : // touch-none: a finger on it moves the window rather than scrolling the page.
              'fixed touch-none select-none rounded-xl border border-border'
        )}
        style={
          expanded
            ? undefined
            : {
                right: position.x,
                bottom: position.y,
                width: size.width,
                height: size.height,
              }
        }
        data-testid={expanded ? undefined : 'call-window'}
        onPointerDown={startGesture('move')}
        onPointerMove={onGesture}
        onPointerUp={endGesture}
        onPointerCancel={endGesture}
      >
        {!expanded && (
          <IconButton
            type="button"
            label="Resize the call window"
            title="Drag to resize"
            size="sm"
            className="absolute left-1 top-1.5 z-10 size-7 cursor-nwse-resize text-muted-foreground coarse:size-8 [&_svg]:size-3.5"
            onPointerDown={startGesture('resize')}
            onPointerMove={onGesture}
            onPointerUp={endGesture}
            onPointerCancel={endGesture}
            onKeyDown={resizeByKey}
          >
            <MoveDiagonal2 aria-hidden="true" />
          </IconButton>
        )}
        {content}
      </div>
      )}

        <CallLogDialog callId={callId} open={showingLog} onOpenChange={setShowingLog} live />
        <CallLayoutDialog />
        {canRename && (
          <RenameCallDialog callId={callId} current={shownTitle} open={renaming} onOpenChange={setRenaming} />
        )}

        <Dialog open={showingGuests} onOpenChange={setShowingGuests}>
          <DialogContent className={cn(CALL_SURFACE, 'max-w-md')}>
            <DialogHeader>
              <DialogTitle>Guests</DialogTitle>
              <DialogDescription>People from outside the organization, let in with a link.</DialogDescription>
            </DialogHeader>
            <GuestAccess callId={callId} title={title} />
          </DialogContent>
        </Dialog>


        <Dialog open={asking} onOpenChange={(open) => !open && setAsking(false)}>
          <DialogContent className={cn(CALL_SURFACE, 'max-w-sm')}>
            <DialogHeader>
              <DialogTitle>Still there?</DialogTitle>
              <DialogDescription>
                You have been the only one in this call for a while. It will end shortly
                unless you want to keep waiting.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter className="gap-2 sm:justify-center">
              <Button variant="outline" onClick={hangUp}>
                Leave the call
              </Button>
              <Button onClick={() => setAsking(false)}>Stay</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </PeoplePanelProvider>
      </ReactionsProvider>
      </HandsProvider>
      </RecordingProvider>
    </MeetingChatProvider>
  );
}

/**
 * Where the corner window will be, while a call is gone back into after a reload
 * on some other page than its own.
 */
function ReconnectingNote() {
  return (
    <div
      role="status"
      // Where CallFrame puts the window: above the bottom navigation on a phone.
      className="fixed bottom-[72px] right-2 z-50 flex items-center gap-2 rounded-xl border border-border bg-background px-3 py-2 text-sm text-foreground shadow-2xl lg:bottom-6"
    >
      <LoaderCircle className="h-4 w-4 animate-spin text-muted-foreground" aria-hidden="true" />
      {'Reconnecting to the call\u2026'}
    </div>
  );
}

/** A button in the full call's title bar: 34 px, quiet until the pointer is on it (the Call board). */
const TITLE_BUTTON = 'size-[34px] rounded-lg text-call-icon hover:bg-call-hover hover:text-foreground [&_svg]:size-[17px]';

/**
 * The full call's name, with the recording mark and how long it has been on
 * beside it (the Call board); on a phone those two are a line under the name
 * (PhoneCall). How many are in is at the left of the controls and on the People
 * button, and the heading keeps the number for whoever reads it.
 */
function BigHeading({
  title,
  canRename,
  onRename,
  people,
  startedAt,
  status,
}: {
  title: string;
  canRename: boolean;
  onRename: () => void;
  people: number;
  startedAt: string | undefined;
  status: string;
}) {
  const recording = !!useCallRecording()?.shown;
  const name = 'truncate text-body font-semibold leading-snug sm:text-body';
  return (
    <span
      className="flex min-w-0 flex-1 flex-col items-start leading-tight sm:flex-row sm:items-center sm:gap-3"
      data-testid="call-heading"
      data-people={people}
      aria-label={title ? `${title}, ${people} ${people === 1 ? 'person' : 'people'}` : undefined}
    >
      {title &&
        (canRename ? (
          <Button
            type="button"
            variant="ghost"
            className="group h-auto min-w-0 max-w-full shrink justify-start gap-1 rounded-sm px-0 py-0 text-left hover:bg-transparent hover:text-foreground/80"
            onClick={onRename}
            title={`${title}. Rename the call`}
            aria-label={`${title}. Rename the call`}
            data-testid="call-name"
          >
            <span className={name}>{title}</span>
            <Pencil className="h-3 w-3 shrink-0 text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100" aria-hidden="true" />
          </Button>
        ) : (
          <span className={cn(name, 'min-w-0 max-w-full')} title={title} data-testid="call-name">
            {title}
          </span>
        ))}
      <span className="flex min-w-0 max-w-full items-center gap-1 text-caption text-call-time sm:gap-3 sm:text-small">
        <RecordingNotice />
        {status ? (
          <span className="truncate" data-testid="call-status-line">{status}</span>
        ) : (
          <>
            {recording && <span className="text-call-rec-foreground sm:hidden" aria-hidden="true">{'\u00b7'}</span>}
            <CallTimer startedAt={startedAt} className={cn(recording && 'max-sm:text-call-rec-foreground')} />
          </>
        )}
      </span>
    </span>
  );
}

/** "Layout: Tiled, 16 tiles" in the title bar while you see the call other than Auto (CallGrid). */
function LayoutNote() {
  const layout = useCallLayout();
  if (layout.mode === 'auto') return null;
  return (
    <Button
      variant="ghost"
      size="sm"
      className="h-8 shrink-0 px-2 text-small font-normal text-muted-foreground hover:bg-call-hover hover:text-foreground"
      onClick={() => layout.setDialogOpen(true)}
      data-testid="layout-note"
    >
      Layout: {layoutSummary(layout)}
    </Button>
  );
}

/** The corner window is short of room; the full view can say what it is. */
function compactCount(people: number, expanded: boolean) {
  return expanded ? `In a call \u00b7 ${people}` : `${people} in call`;
}

/** The video itself, plus the controls when there is room for them. */
function CallTiles({
  callId,
  compact,
  onLeave,
  options,
}: {
  callId: string;
  compact: boolean;
  onLeave: () => void;
  /** More call options (rename, audio only, the log and the like), as a round button. */
  options?: ReactNode;
}) {
  const [controls, setControls] = useState<HTMLDivElement | null>(null);
  useToastsAbove(controls, !compact);
  // On a phone People is in the title bar and the chat under More: not here as well.
  const phone = useMediaQuery('(max-width: 639px)');

  return (
    <div className="flex h-full flex-col">
      {/* Mounted in the corner window too, so a failure there is still known when it grows. */}
      <MediaErrorBanner hidden={compact} />
      <LowConnectionBanner hidden={compact} />

      {!compact && <NotesBanner source={memberNotes(callId)} />}

      <div className="min-h-0 flex-1">
        {compact ? (
          <CallStage callId={callId} compact />
        ) : (
          <StageWithChat>
            <CallStage callId={callId} compact={false} />
          </StageWithChat>
        )}
      </div>

      {/* The controls need room; the corner window keeps only leave, which
          lives in its title bar. */}
      {!compact && (
        <div
          ref={setControls}
          className="flex shrink-0 flex-col items-center gap-1 px-[18px] pb-[max(2rem,env(safe-area-inset-bottom))] pt-3 sm:min-h-[88px] sm:justify-center sm:px-5 sm:py-5"
        >
          <CallBar
            status={<BarStatus />}
            leave={
              <>
                {!phone && (
                  <span className="flex items-center gap-2">
                    <PeopleButton />
                    <MeetingChatButton size="sm" />
                  </span>
                )}
                <LeaveCallButton onLeave={onLeave} />
              </>
            }
          >
            <CallControls
              more={
                <>
                  <MoreItem label="Chat">
                    <MeetingChatButton />
                  </MoreItem>
                  <RecordInMore callId={callId} />
                  <MoreItem label="Notes">
                    <NotesButton callId={callId} inMore />
                  </MoreItem>
                  <MoreItem label="Layout">
                    <ChangeLayoutButton />
                  </MoreItem>
                  <MoreItem label="Options">{options}</MoreItem>
                </>
              }
              last={options}
            >
              <NotesButton callId={callId} />
              <RecordInBar callId={callId} />
            </CallControls>
          </CallBar>
          <ShareUnavailableNote />
        </div>
      )}
    </div>
  );
}

/**
 * At the left of the bar on a laptop: how many are here and who is talking
 * ("5 people · You are speaking", the Call board), or the raised hands while
 * any are up.
 */
function BarStatus() {
  const hands = useHands();
  const people = usePeopleCount();
  const speakers = useSpeakingParticipants().filter((p) => !isNotetaker(p));
  if (hands && hands.queue.length > 0) return <HandsInBar />;
  const first = speakers[0];
  const talking = first ? (first.isLocal ? 'You are speaking' : `${first.name || 'Somebody'} is speaking`) : '';
  return (
    <span className="truncate" data-testid="call-people">
      {people} {people === 1 ? 'person' : 'people'}
      {talking && ` \u00b7 ${talking}`}
    </span>
  );
}

/** Recording, in the row on a laptop. */
function RecordInBar({ callId }: { callId: string }) {
  const phone = useMediaQuery('(max-width: 639px)');
  return phone ? null : <RecordButton callId={callId} />;
}

/** Recording, under More on a phone. */
function RecordInMore({ callId }: { callId: string }) {
  const phone = useMediaQuery('(max-width: 639px)');
  return phone ? (
    <MoreItem label="Record">
      <RecordButton callId={callId} />
    </MoreItem>
  ) : null;
}

/**
 * Where LiveKit's signalling socket lives.
 *
 * Over HTTPS it has to be reached through this origin: a secure page cannot
 * open a plain ws:// connection, and LiveKit's own port is not behind the
 * site's certificate. Over plain HTTP - a machine on a local network, say -
 * the port is addressed directly, because there is no proxy in front of it.
 */
export function liveKitURL() {
  if (import.meta.env.VITE_LIVEKIT_URL) return import.meta.env.VITE_LIVEKIT_URL;
  if (window.location.protocol === 'https:') {
    return `wss://${window.location.host}/livekit`;
  }
  return `ws://${window.location.hostname}:7880`;
}
