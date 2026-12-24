import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useRoomContext } from '@livekit/components-react';
import {
  ConnectionState,
  ParticipantEvent,
  RoomEvent,
  Track,
  type LocalTrackPublication,
  type Participant,
  type RemoteTrackPublication,
  type Room,
  type TrackPublication,
} from 'livekit-client';
import { AudioLines } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { DropdownMenuCheckboxItem } from '@/shared/components/ui/dropdown-menu';
import { useToast } from '@/shared/hooks/useToast';
import { tabStorage } from './handProofStore';
import {
  STILL_WEAK_TEXT,
  bannerText,
  createLinkWatch,
  judge,
  loadChoices,
  lossBetween,
  pauseReasonOf,
  saveChoices,
  type CallChoices,
  type LinkReading,
  type PauseReason,
  type Quality,
} from './lowConnectionModel';

// Low-connection mode (lowConnection.ts has the rules). While this device's
// connection is weak, or audio only is chosen, its camera is off and the others'
// cameras are not received, so what bandwidth there is goes to the voices.
// Shared screens still come: they are usually what the meeting is looking at,
// a still screen costs very little, and the media server already lowers or
// pauses a video before it lets the sound suffer.

/** How often the connection is read. */
const READ_EVERY_MS = 2_000;
/** How long a failed "why my video is paused" waits before it is said again. */
const RETRY_SAY_MS = 5_000;
/** A camera coming on this soon after connecting is the one the call was joined with. */
const JOIN_GRACE_MS = 4_000;

interface LowConnectionValue {
  /** Why video is paused on this device now, or null while it is not. */
  reason: PauseReason | null;
  /** The connection is weak, whatever is being done about it. */
  weak: boolean;
  /** Video was turned back on anyway, for the rest of this call. */
  override: boolean;
  audioOnly: boolean;
  /** The camera was on when video was paused, and comes back on with it. */
  cameraWasOn: boolean;
  /** This device is a second camera (companion mode). */
  secondCamera: boolean;
  device?: string;
  setAudioOnly: (on: boolean) => void;
  videoAnyway: () => void;
  pauseAgain: () => void;
}

const LowConnectionContext = createContext<LowConnectionValue | null>(null);

export function useLowConnection(): LowConnectionValue | null {
  return useContext(LowConnectionContext);
}

/** Whether this device has stopped receiving other people's cameras, and why. */
export function useReceivingPaused(): PauseReason | null {
  return useContext(LowConnectionContext)?.reason ?? null;
}

/** Why somebody's camera is paused, as their device says (the videoPaused attribute). */
export function usePauseReasonOf(participant: Participant): PauseReason | null {
  const [reason, setReason] = useState(() => pauseReasonOf(participant.attributes));
  useEffect(() => {
    const update = () => setReason(pauseReasonOf(participant.attributes));
    update();
    participant.on(ParticipantEvent.AttributesChanged, update);
    return () => {
      participant.off(ParticipantEvent.AttributesChanged, update);
    };
  }, [participant]);
  return reason;
}

/** What the e2e build lets a test do: say what the connection measures (VITE_E2E_HOOKS only). */
interface TestHooks {
  quality: Quality | null;
  room: Room;
  /** The latest readings and what was made of them, for a test to print when it fails. */
  readings?: string[];
}
declare global {
  interface Window {
    __teamupLink?: TestHooks;
  }
}

/** The browser's figures for this device's connection, from the tracks it sends and receives. */
async function readLink(room: Room, last: Map<string, { lost: number; received: number }>): Promise<LinkReading> {
  const me = room.localParticipant;
  const reading: LinkReading = { quality: me.connectionQuality as Quality };
  const camera = me.getTrackPublication(Track.Source.Camera);
  reading.sendingVideo = !!camera?.track && !camera.isMuted;
  const reports: RTCStatsReport[] = [];
  const mine = [me.getTrackPublication(Track.Source.Microphone), camera].flatMap((p) => (p?.track ? [p.track] : []));
  const theirs: Track[] = [];
  for (const p of room.remoteParticipants.values()) {
    const mic = p.getTrackPublication(Track.Source.Microphone);
    if (mic?.track) theirs.push(mic.track);
    if (theirs.length >= 4) break;
  }
  for (const track of [...mine, ...theirs]) {
    const report = await (track as { getRTCStatsReport?: () => Promise<RTCStatsReport | undefined> }).getRTCStatsReport?.().catch(() => undefined);
    if (report) reports.push(report);
  }
  let worstLoss: number | undefined;
  let jitter = 0;
  const seen = new Set<string>();
  for (const report of reports) {
    report.forEach((s: Record<string, unknown> & { type: string; id: string }) => {
      if (seen.has(s.id)) return;
      seen.add(s.id);
      if (s.type === 'candidate-pair' && s.nominated && s.state === 'succeeded') {
        if (typeof s.currentRoundTripTime === 'number') reading.rttMs = Math.max(reading.rttMs ?? 0, s.currentRoundTripTime * 1000);
        if (typeof s.availableOutgoingBitrate === 'number') reading.outgoingBps = s.availableOutgoingBitrate;
      } else if (s.type === 'remote-inbound-rtp' && typeof s.fractionLost === 'number') {
        worstLoss = Math.max(worstLoss ?? 0, s.fractionLost);
      } else if (s.type === 'inbound-rtp' && s.kind === 'audio') {
        const counts = { lost: Number(s.packetsLost ?? 0), received: Number(s.packetsReceived ?? 0) };
        const loss = lossBetween(last.get(s.id), counts);
        last.set(s.id, counts);
        if (loss !== undefined) worstLoss = Math.max(worstLoss ?? 0, loss);
        if (typeof s.jitter === 'number') jitter = Math.max(jitter, s.jitter * 1000);
      }
    });
  }
  reading.loss = worstLoss;
  reading.jitterMs = jitter || undefined;
  return reading;
}

/**
 * Watches this device's connection, and pauses video while it is weak or audio
 * only is chosen: its own camera, and the cameras it receives. Says why to
 * everybody else through the media server (say), so their tile of this device
 * can say it. Mounted once inside the room, by a member's call and by a guest's.
 */
export function LowConnectionProvider({
  storageKey,
  say,
  secondCamera = false,
  device,
  announce = false,
  children,
}: {
  /** What the choices for this call are kept under through a reload. */
  storageKey: string;
  /** Tells the server why this connection's video is paused ('' for not). */
  say: (identity: string, reason: PauseReason | '') => Promise<unknown>;
  secondCamera?: boolean;
  device?: string;
  /** Whether to say going weak in a toast too, as where there is no room for the banner. */
  announce?: boolean;
  children: ReactNode;
}) {
  const room = useRoomContext();
  const toast = useToast();
  const [choices, setChoicesState] = useState<CallChoices & { weak?: boolean }>(() => loadChoices(tabStorage(), storageKey));
  const choicesRef = useRef(choices);
  const setChoices = useCallback(
    (change: (now: CallChoices) => CallChoices) => {
      setChoicesState((now) => {
        const next = { ...now, ...change(now) };
        choicesRef.current = next;
        saveChoices(tabStorage(), storageKey, next);
        return next;
      });
    },
    [storageKey]
  );
  const [weak, setWeak] = useState(false);
  const { audioOnly = false, override = false, cameraWasOn = false } = choices;
  const reason: PauseReason | null = audioOnly ? 'audioOnly' : weak && !override ? 'weak' : null;
  const reasonRef = useRef(reason);
  reasonRef.current = reason;

  // Reading the connection, and deciding.
  const toastRef = useRef(toast);
  toastRef.current = toast;
  const announceRef = useRef(announce);
  announceRef.current = announce;
  useEffect(() => {
    // Gone weak just before a reload, the camera stays paused rather than flickering on and off.
    const watch = createLinkWatch({ startWeak: !!choicesRef.current.cameraWasOn && !choicesRef.current.audioOnly });
    if (watch.weak) setWeak(true);
    const last = new Map<string, { lost: number; received: number }>();
    let stopped = false;
    let busy = false;
    let wasWeak = watch.weak;
    // A test can say what the connection measures before the call opens, to join on a weak one.
    if (import.meta.env.VITE_E2E_HOOKS) window.__teamupLink = { quality: window.__teamupLink?.quality ?? null, room };
    const read = async () => {
      if (busy || stopped) return;
      busy = true;
      try {
        if (room.state !== ConnectionState.Connected) {
          watch.forget();
          return;
        }
        const forced = import.meta.env.VITE_E2E_HOOKS ? window.__teamupLink?.quality : null;
        const reading = forced ? { quality: forced } : await readLink(room, last);
        if (stopped) return;
        const verdict = judge(reading);
        if (import.meta.env.VITE_E2E_HOOKS && window.__teamupLink) {
          const log = (window.__teamupLink.readings ??= []);
          log.push(`${new Date().toISOString().slice(11, 19)} ${verdict} ${JSON.stringify(reading)}`);
          if (log.length > 40) log.shift();
        }
        const now = watch.take(verdict, Date.now());
        if (now !== wasWeak) {
          wasWeak = now;
          setWeak(now);
          const { override: anyway, audioOnly: chosen } = choicesRef.current;
          if (!chosen && !anyway) {
            if (now && announceRef.current) toastRef.current.toast('Your connection is weak, so video is paused to keep voice clear.');
            if (!now) toastRef.current.toast('Your connection is better, so video is back on.');
          }
        }
      } finally {
        busy = false;
      }
    };
    const timer = setInterval(() => void read(), READ_EVERY_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
      if (import.meta.env.VITE_E2E_HOOKS && window.__teamupLink?.room === room) delete window.__teamupLink;
    };
  }, [room]);

  // Not receiving other people's cameras while paused, including ones turned on later.
  useEffect(() => {
    const paused = reason !== null;
    const apply = (pub: TrackPublication) => {
      if (pub.source !== Track.Source.Camera) return;
      const remote = pub as RemoteTrackPublication;
      if (remote.isDesired === !paused) return;
      remote.setSubscribed(!paused);
    };
    const all = () => {
      for (const p of room.remoteParticipants.values()) for (const pub of p.trackPublications.values()) apply(pub);
    };
    all();
    room.on(RoomEvent.TrackPublished, apply);
    room.on(RoomEvent.Connected, all);
    room.on(RoomEvent.Reconnected, all);
    const onSubscribed = (_t: unknown, pub: RemoteTrackPublication) => apply(pub);
    room.on(RoomEvent.TrackSubscribed, onSubscribed);
    return () => {
      room.off(RoomEvent.TrackPublished, apply);
      room.off(RoomEvent.TrackSubscribed, onSubscribed);
      room.off(RoomEvent.Connected, all);
      room.off(RoomEvent.Reconnected, all);
    };
  }, [room, reason]);

  // This device's own camera: off while paused, and back on afterwards if it was on before.
  const selfChange = useRef(false);
  const setCamera = useCallback(
    async (on: boolean) => {
      selfChange.current = true;
      try {
        await room.localParticipant.setCameraEnabled(on);
      } catch {
        // The camera not coming back is said by MediaErrorBanner, as when turned on by hand.
      } finally {
        selfChange.current = false;
      }
    },
    [room]
  );
  useEffect(() => {
    const me = room.localParticipant;
    if (reason !== null) {
      if (room.state !== ConnectionState.Connected && !me.isCameraEnabled) return;
      if (me.isCameraEnabled) {
        setChoices(() => ({ cameraWasOn: true }));
        void setCamera(false);
      }
      return;
    }
    if (choicesRef.current.cameraWasOn) {
      setChoices(() => ({ cameraWasOn: false }));
      if (!me.isCameraEnabled) void setCamera(true);
    }
  }, [room, reason, setCamera, setChoices]);

  // Somebody turning their camera on while video is paused means they want video.
  // Not the camera the call was joined with, coming on as it connects.
  useEffect(() => {
    const me = room.localParticipant;
    let connectedAt = room.state === ConnectionState.Connected ? 0 : Infinity;
    const onConnected = () => {
      connectedAt = Date.now();
    };
    room.on(RoomEvent.Connected, onConnected);
    const onOn = (pub: TrackPublication) => {
      if (pub.source !== Track.Source.Camera || selfChange.current || reasonRef.current === null) return;
      if (!me.isCameraEnabled) return;
      if (Date.now() - connectedAt < JOIN_GRACE_MS) {
        setChoices(() => ({ cameraWasOn: true }));
        void setCamera(false);
        return;
      }
      if (reasonRef.current === 'audioOnly') {
        setChoices(() => ({ audioOnly: false, cameraWasOn: false }));
        toastRef.current.toast('Audio only is off.');
      } else {
        setChoices(() => ({ override: true, cameraWasOn: false }));
      }
    };
    const onPublished = (pub: LocalTrackPublication) => onOn(pub);
    const onUnmuted = (pub: TrackPublication, participant: Participant) => {
      if (participant === me) onOn(pub);
    };
    room.on(RoomEvent.LocalTrackPublished, onPublished);
    room.on(RoomEvent.TrackUnmuted, onUnmuted);
    return () => {
      room.off(RoomEvent.Connected, onConnected);
      room.off(RoomEvent.LocalTrackPublished, onPublished);
      room.off(RoomEvent.TrackUnmuted, onUnmuted);
    };
  }, [room, setChoices, setCamera]);

  // Telling everybody else why, until what the media server has on this device says it.
  // One request at a time, in order, so "weak" sent just before "" cannot land after it.
  // What this page last had accepted counts as well as the attribute it reads back: the
  // media server does not always tell a connection about a change to its own attributes,
  // and a reason it never saw arrive must still be taken back.
  const sayRef = useRef(say);
  sayRef.current = say;
  const said = useRef('');
  const queue = useRef<Promise<void>>(Promise.resolve());
  useEffect(() => {
    const me = room.localParticipant;
    const want = reason ?? '';
    let retry: ReturnType<typeof setTimeout> | undefined;
    let queued = false;
    let stopped = false;
    const sync = () => {
      if (stopped || queued || room.state !== ConnectionState.Connected) return;
      if ((pauseReasonOf(me.attributes) ?? '') === want && said.current === want) return;
      queued = true;
      queue.current = queue.current
        .then(async () => {
          // A newer wish has replaced this one, and queues its own.
          if (stopped) return;
          try {
            await sayRef.current(me.identity, want);
            said.current = want;
          } catch {
            clearTimeout(retry);
            retry = setTimeout(sync, RETRY_SAY_MS);
          }
        })
        .finally(() => {
          queued = false;
        });
    };
    sync();
    const onAttributes = () => sync();
    me.on(ParticipantEvent.AttributesChanged, onAttributes);
    room.on(RoomEvent.Connected, sync);
    room.on(RoomEvent.Reconnected, sync);
    return () => {
      stopped = true;
      clearTimeout(retry);
      me.off(ParticipantEvent.AttributesChanged, onAttributes);
      room.off(RoomEvent.Connected, sync);
      room.off(RoomEvent.Reconnected, sync);
    };
  }, [room, reason]);

  const value = useMemo<LowConnectionValue>(
    () => ({
      reason,
      weak,
      override,
      audioOnly,
      cameraWasOn,
      secondCamera,
      device,
      setAudioOnly: (on) => setChoices(() => ({ audioOnly: on })),
      videoAnyway: () => setChoices(() => ({ override: true })),
      pauseAgain: () => setChoices(() => ({ override: false })),
    }),
    [reason, weak, override, audioOnly, cameraWasOn, secondCamera, device, setChoices]
  );
  return <LowConnectionContext.Provider value={value}>{children}</LowConnectionContext.Provider>;
}

/**
 * Over the call, while video is paused: why, calmly, and how to have it back.
 * After "Turn video back on anyway" while the connection is still weak, a
 * quieter line says so, with the way back to pausing.
 */
export function LowConnectionBanner({ hidden = false }: { hidden?: boolean }) {
  const low = useLowConnection();
  if (!low || hidden) return null;
  if (low.reason) {
    const Icon = low.reason === 'weak' ? WeakSignal : AudioLines;
    return (
      <div
        role="status"
        data-testid="low-connection-banner"
        data-reason={low.reason}
        className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-amber-300/60 bg-amber-50 px-3 py-2.5 text-sm text-amber-950 dark:border-amber-400/25 dark:bg-amber-400/10 dark:text-amber-100"
      >
        <Icon className="h-4 w-4 shrink-0 text-amber-700 dark:text-amber-300" aria-hidden="true" />
        <p className="min-w-0 flex-1 basis-56 leading-snug">
          {bannerText(low.reason, { cameraWasOn: low.cameraWasOn, secondCamera: low.secondCamera, device: low.device })}
        </p>
        <Button
          size="sm"
          variant="outline"
          className="h-8 shrink-0 border-amber-400/70 bg-transparent text-amber-950 hover:bg-amber-100 dark:border-amber-300/40 dark:text-amber-100 dark:hover:bg-amber-300/15"
          onClick={() => (low.reason === 'audioOnly' ? low.setAudioOnly(false) : low.videoAnyway())}
        >
          {low.reason === 'audioOnly' ? 'Turn audio only off' : 'Turn video back on anyway'}
        </Button>
      </div>
    );
  }
  if (low.weak && low.override) {
    return (
      <div
        role="status"
        data-testid="low-connection-note"
        className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-border bg-muted/60 px-3 py-1.5 text-xs text-muted-foreground"
      >
        <WeakSignal className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <p className="min-w-0 flex-1">{STILL_WEAK_TEXT}</p>
        <button
          type="button"
          className="shrink-0 rounded font-medium text-foreground underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          onClick={low.pauseAgain}
        >
          Pause video again
        </button>
      </div>
    );
  }
  return null;
}

/** The corner window's title bar has room for a mark and nothing more. */
export function CompactLowConnectionMark() {
  const low = useLowConnection();
  if (!low?.reason) return null;
  const text = low.reason === 'weak' ? 'Video paused: your connection is weak' : 'Audio only is on';
  const Icon = low.reason === 'weak' ? WeakSignal : AudioLines;
  return (
    <span
      role="img"
      aria-label={text}
      title={text}
      data-testid="low-connection-mark"
      className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-amber-600 dark:text-amber-300"
    >
      <Icon className="h-4 w-4" aria-hidden="true" />
    </span>
  );
}

/** "Audio only", in a call's More menu. */
export function AudioOnlyMenuItem() {
  const low = useLowConnection();
  if (!low) return null;
  return (
    <DropdownMenuCheckboxItem checked={low.audioOnly} onCheckedChange={(on) => low.setAudioOnly(on === true)}>
      <AudioLines className="mr-2 h-4 w-4" aria-hidden="true" />
      <span className="flex flex-col">
        <span>Audio only</span>
        <span className="text-xs text-muted-foreground">No video either way, to save data</span>
      </span>
    </DropdownMenuCheckboxItem>
  );
}

/**
 * One bar of three: a weak signal. lucide's SignalLow draws only its lowest bar,
 * which at this size reads as a speck.
 */
export function WeakSignal({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 16 16" className={className} fill="currentColor" aria-hidden="true">
      <rect x="1.5" y="10" width="3" height="4.5" rx="1" />
      <rect x="6.5" y="6.5" width="3" height="8" rx="1" opacity="0.3" />
      <rect x="11.5" y="2" width="3" height="12.5" rx="1" opacity="0.3" />
    </svg>
  );
}

/**
 * A tile's note: its words under the picture where the tile has room, and on a
 * tile too small for them, as in the corner window, a mark that says them.
 */
export function TileNote({ text, reason, compact }: { text: string; reason: PauseReason; compact: boolean }) {
  const Icon = reason === 'weak' ? WeakSignal : AudioLines;
  if (!compact) {
    return (
      <span
        data-testid="tile-pause-note"
        title={text}
        className="mt-2 max-w-[90%] truncate rounded-full bg-black/55 px-2.5 py-1 text-center text-xs font-medium text-white/90 ring-1 ring-white/10"
      >
        {text}
      </span>
    );
  }
  return (
    <>
      <span
        data-testid="tile-pause-note"
        role="img"
        aria-label={text}
        title={text}
        className="absolute left-1 top-1 flex h-5 w-5 items-center justify-center rounded-full bg-black/60 text-amber-300 ring-1 ring-white/10 [@container(min-height:8rem)]:hidden"
      >
        <Icon className="h-3 w-3" />
      </span>
      <span
        aria-hidden="true"
        className="mt-1 hidden max-w-[90%] truncate rounded-full bg-black/55 px-2 py-0.5 text-center text-[11px] font-medium text-white/90 ring-1 ring-white/10 [@container(min-height:8rem)]:block"
      >
        {text}
      </span>
    </>
  );
}
