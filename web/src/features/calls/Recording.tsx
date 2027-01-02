/**
 * Call recording in a call: the button, the notice everybody sees for as long
 * as the call is recorded, the prompt when it starts, the REC mark where the
 * notice does not fit, and the call's list of recordings afterwards
 * (.scratch/call-recording-live/spec.md). The plain logic is in recording.ts.
 */
import { Fragment, createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useRoomContext } from '@livekit/components-react';
import { RoomEvent, type RemoteParticipant } from 'livekit-client';
import { Download, LoaderCircle, Play, Trash, Video } from 'lucide-react';
import { callsApi, type CallRecording, type CallRecordingNow, type RecordingSettings } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { Button } from '@teamup/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@teamup/ui/dialog';
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@teamup/ui/tooltip';
import { useToast } from '@teamup/ui/use-toast';
import { playSound } from '@/shared/sounds';
import { PERMS, can } from '@/shared/permissions';
import { cn, formatDate, formatTime } from '@/shared/utils/cn';
import { CALL_SURFACE, controlClass } from './controlLook';
import { useAuth } from '@/features/auth/AuthProvider';
import {
  afterStartFailed,
  recordingFromPacket,
  recordingLength,
  recordingShown,
  recordingSize,
  roomSaysRecording,
  stoppedText,
} from './recordingModel';

// ── what the call knows about its recording ──────────────────────────────

/** The recording the server says is running, or not. */
interface ServerRecording {
  active: boolean;
  startedByName: string;
  /** When it started, as the server wrote it. */
  at: string;
}

interface RecordingState {
  /** Whether everybody is told the call is being recorded. */
  shown: boolean;
  /** Whether the server says it is: the button's state. */
  active: boolean;
  startedByName: string;
  at: string;
  /** The server's word that it started or stopped; a stop is said to everybody. */
  heard: (next: ServerRecording, stop?: { reason?: string; stoppedByName?: string }) => void;
}

const RecordingContext = createContext<RecordingState | null>(null);

/** The call's recording state, or null outside a call. */
export function useCallRecording(): RecordingState | null {
  return useContext(RecordingContext);
}

const notRecorded: ServerRecording = { active: false, startedByName: '', at: '' };

function fromCall(now: CallRecordingNow | null | undefined): ServerRecording {
  return now?.active ? { active: true, startedByName: now.startedByName, at: now.startedAt } : notRecorded;
}

/**
 * Keeps a call's recording state from the server's word: what the call said
 * when it was opened, then every packet on the recording topic, which reaches
 * guests as well as members. LiveKit's own room.isRecording also shows the
 * notice, so a packet that is lost can only over-announce.
 *
 * When it starts, everybody sees the prompt, with a chime unless this device's
 * sound is off; when it stops, everybody is told who stopped it or why.
 */
export function RecordingProvider({
  callId,
  initial,
  soundOff = false,
  onLeave,
  children,
}: {
  /** The call, for keeping its cached details in step; '' for a guest. */
  callId: string;
  /** What the call said when it was opened. */
  initial: CallRecordingNow | null | undefined;
  soundOff?: boolean;
  /** Leaving the call, from the prompt. */
  onLeave: () => void;
  children: ReactNode;
}) {
  const room = useRoomContext();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [server, setServer] = useState<ServerRecording>(() => fromCall(initial));
  const serverRef = useRef(server);
  // The room's own word, until the server says it stopped: Egress takes a
  // while to finish a file, and the notice goes when the server says so.
  const [roomRecording, setRoomRecording] = useState(() => room.isRecording);
  // When the server last said the recording stopped, or null since it said one started.
  const serverStoppedAt = useRef<number | null>(null);

  const heard = useCallback(
    (next: ServerRecording, stop?: { reason?: string; stoppedByName?: string }) => {
      const was = serverRef.current.active;
      serverRef.current = next;
      serverStoppedAt.current = next.active ? null : Date.now();
      setServer(next);
      if (!next.active) setRoomRecording(false);
      if (was && !next.active) toast.status(stoppedText(stop ?? {}));
      if (callId) {
        queryClient.setQueryData(['call', callId], (d: Record<string, unknown> | undefined) =>
          d
            ? {
                ...d,
                recording: next.active ? { active: true, startedBy: '', startedByName: next.startedByName, startedAt: next.at } : null,
              }
            : d
        );
      }
    },
    [toast, queryClient, callId]
  );

  // What the call said when it was opened, until the room says otherwise.
  const initialKey = initial?.active ? `on:${initial.startedAt}` : 'off';
  useEffect(() => {
    const next = fromCall(initial);
    if (next.active !== serverRef.current.active) heard(next);
    // Only when what the call says changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialKey]);

  useEffect(() => {
    const onData = (payload: Uint8Array, from?: RemoteParticipant, _kind?: unknown, topic?: string) => {
      const p = recordingFromPacket(payload, from, topic);
      if (!p) return;
      heard(
        p.active ? { active: true, startedByName: p.startedByName, at: p.at } : notRecorded,
        p.active ? undefined : { reason: p.reason, stoppedByName: p.stoppedByName }
      );
    };
    const onRoomRecording = (recording: boolean) =>
      setRoomRecording(roomSaysRecording(recording, { stoppedAt: serverStoppedAt.current, now: Date.now() }));
    room.on(RoomEvent.DataReceived, onData);
    room.on(RoomEvent.RecordingStatusChanged, onRoomRecording);
    return () => {
      room.off(RoomEvent.DataReceived, onData);
      room.off(RoomEvent.RecordingStatusChanged, onRoomRecording);
    };
  }, [room, heard]);

  const shown = recordingShown(server.active, roomRecording);

  // The prompt, once for each recording this page sees start, or finds running.
  const [prompting, setPrompting] = useState(false);
  const prompted = useRef(false);
  useEffect(() => {
    if (!shown) {
      prompted.current = false;
      setPrompting(false);
      return;
    }
    if (prompted.current) return;
    prompted.current = true;
    setPrompting(true);
    if (!soundOff) playSound('notification');
  }, [shown, soundOff]);

  const value = useMemo<RecordingState>(
    () => ({ shown, active: server.active, startedByName: server.startedByName, at: server.at, heard }),
    [shown, server, heard]
  );

  return (
    <RecordingContext.Provider value={value}>
      {children}
      <RecordingPrompt
        open={prompting}
        startedByName={server.startedByName}
        onOK={() => setPrompting(false)}
        onLeave={() => {
          setPrompting(false);
          onLeave();
        }}
      />
    </RecordingContext.Provider>
  );
}

/**
 * Says to everybody, in the middle of the call, that it is now being recorded.
 * Not modal: the call goes on behind it, microphones and cameras untouched,
 * and the controls stay where they are.
 */
function RecordingPrompt({
  open,
  startedByName,
  onOK,
  onLeave,
}: {
  open: boolean;
  startedByName: string;
  onOK: () => void;
  onLeave: () => void;
}) {
  return (
    <Dialog open={open} modal={false} onOpenChange={(o) => !o && onOK()}>
      <DialogContent
        className={cn(CALL_SURFACE, 'max-w-sm')}
        data-testid="recording-prompt"
        // OK or Leave call: a click elsewhere in the call is not an answer.
        onInteractOutside={(e) => e.preventDefault()}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <RecDot />
            This call is now being recorded
          </DialogTitle>
          <DialogDescription>
            {startedByName ? `${startedByName} started recording.` : 'Somebody started recording.'} Everybody in the call,
            guests included, is recorded. To stay out of the recording, leave the call.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="gap-2 sm:justify-end">
          <Button variant="outline" onClick={onLeave}>
            Leave call
          </Button>
          <Button onClick={onOK} autoFocus>
            OK
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The red dot that means recording, as on a camera. */
const DOT = 'inline-block h-2.5 w-2.5 shrink-0 rounded-full bg-destructive motion-safe:animate-pulse';

export function RecDot({ className }: { className?: string }) {
  return <span className={cn(DOT, className)} aria-hidden="true" />;
}

/**
 * What somebody agrees to by joining a recorded call, before they join: the
 * same red note for a member and a guest.
 */
export function RecordingConsent({
  children,
  className,
  testId,
}: {
  children: ReactNode;
  className?: string;
  testId?: string;
}) {
  return (
    <p
      role="note"
      data-testid={testId}
      className={cn(
        'flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive-subtle px-3 py-2 text-sm text-destructive-subtle-foreground',
        className
      )}
    >
      <RecDot className="mt-1.5 h-2 w-2" />
      <span>{children}</span>
    </p>
  );
}

/** Whether the screen is a phone's width, where the notice says only "Recording". */
function useNarrow(): boolean {
  const query = '(max-width: 639px)';
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && !!window.matchMedia?.(query).matches);
  useEffect(() => {
    const list = window.matchMedia?.(query);
    if (!list) return;
    const change = () => setNarrow(list.matches);
    list.addEventListener('change', change);
    return () => list.removeEventListener('change', change);
  }, []);
  return narrow;
}

/**
 * At the top of the call, for the whole time it is recorded: a red dot and
 * "This call is being recorded", with who started it and when on a wider
 * screen, and "Recording" alone on a phone.
 */
export function RecordingNotice() {
  const rec = useCallRecording();
  const narrow = useNarrow();
  if (!rec?.shown) return null;
  const since = rec.at && !Number.isNaN(Date.parse(rec.at)) ? formatTime(rec.at) : '';
  const who = rec.startedByName ? `Started by ${rec.startedByName}${since ? ` at ${since}` : ''}` : '';
  // Beside the call's name, as the boards draw it: red words under the name on a
  // phone, a red pill on anything wider. Who started it is a hover away.
  if (narrow) {
    return (
      <span role="status" data-testid="recording-notice" title={who || undefined} className="inline-flex shrink-0 items-center gap-1 text-caption text-call-rec-foreground">
        <span className="h-[7px] w-[7px] rounded-full bg-call-dot motion-safe:animate-pulse" aria-hidden="true" />
        <span className="font-medium">Recording</span>
      </span>
    );
  }
  return (
    <span
      role="status"
      data-testid="recording-notice"
      title={['This call is being recorded', who].filter(Boolean).join('. ')}
      className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-call-rec px-2.5 py-[3px] text-caption font-semibold text-call-rec-foreground"
    >
      <span className="h-2 w-2 rounded-full bg-call-dot motion-safe:animate-pulse" aria-hidden="true" />
      <span aria-hidden="true">Recording</span>
      <span className="sr-only">
        This call is being recorded{who && `. ${who}`}
      </span>
    </span>
  );
}

/** "REC" in a title bar, where the notice does not fit: the corner window, the popped-out one, a second camera. */
export function RecMark({ overlay = false }: { overlay?: boolean }) {
  const rec = useCallRecording();
  if (!rec?.shown) return null;
  return <RecMarkView overlay={overlay} />;
}

/**
 * The mark itself: "REC" in red. In a compact window, where the call's name
 * needs all the title bar, it sits over the top middle of the video instead,
 * where the video always is, however the window is shaped.
 */
export function RecMarkView({ overlay = false }: { overlay?: boolean }) {
  return (
    <span
      data-testid="rec-mark"
      title="This call is being recorded"
      className={cn(
        'inline-flex h-5 shrink-0 items-center gap-1 rounded bg-destructive px-1.5 text-tiny font-bold leading-none tracking-wide text-destructive-foreground',
        overlay && 'pointer-events-none absolute left-1/2 top-2 z-10 -translate-x-1/2 shadow-md'
      )}
    >
      {overlay && <span className="h-1.5 w-1.5 rounded-full bg-destructive-foreground motion-safe:animate-pulse" aria-hidden="true" />}
      REC
    </span>
  );
}

// ── the button ────────────────────────────────────────────────────────────

/** The organization's recording setting and whether this server records, for whoever is signed in. */
export function useRecordingSettings(enabled = true) {
  return useQuery({
    queryKey: ['recording-settings'],
    queryFn: async () => (await callsApi.recordingSettings()).data,
    enabled,
    staleTime: 60_000,
  });
}

/** Why the button is there but cannot be pressed, or '' when it can. */
function whyNot(settings: RecordingSettings): string {
  if (!settings.enabled) return 'Turn on recording in Organization settings';
  if (!settings.available) return 'Recording is not available on this server yet';
  return '';
}

/**
 * Start recording or Stop recording, among the call's controls, for whoever
 * may record calls. While the organization has recording off it is shown, off,
 * only to whoever can turn it on; while this server cannot record, off with
 * why. Starting asks first; stopping does not.
 */
export function RecordButton({ callId }: { callId: string }) {
  const { user } = useAuth();
  const toast = useToast();
  const rec = useCallRecording();
  const mayRecord = can(user, PERMS.callsRecord);
  const { data: settings } = useRecordingSettings(mayRecord);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const describedBy = useId();
  if (!rec || !mayRecord || !settings) return null;
  if (!settings.enabled && !settings.mayChange) return null;

  const why = whyNot(settings);
  const on = rec.active;
  const label = on ? 'Stop recording' : 'Start recording';

  const start = async () => {
    setAsking(false);
    setBusy(true);
    try {
      const res = await callsApi.startRecording(callId);
      rec.heard(fromCall(res.data.recording));
    } catch (err) {
      const outcome = afterStartFailed(err);
      if (outcome.recording) {
        // Somebody else just started it: the call says so, and by whom.
        const res = await callsApi.get(callId).catch(() => null);
        rec.heard(fromCall(res?.data?.recording));
      }
      if (outcome.toast) toast.error(outcome.toast, 'Not recording');
    } finally {
      setBusy(false);
    }
  };

  const stop = async () => {
    setBusy(true);
    try {
      await callsApi.stopRecording(callId);
      rec.heard(notRecorded, { stoppedByName: user?.name });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not stop the recording. Try again.'));
    } finally {
      setBusy(false);
    }
  };

  const button = (
    <Button
      type="button"
      variant="secondary"
      className={cn(controlClass(on ? 'off' : 'normal'), why && 'pointer-events-none')}
      aria-label={label}
      aria-pressed={on}
      aria-describedby={why ? describedBy : undefined}
      title={why ? undefined : label}
      disabled={!!why || busy}
      data-testid="record-button"
      onClick={() => (on ? void stop() : setAsking(true))}
    >
      <span className="relative inline-flex">
        {busy ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <Video aria-hidden="true" />}
        {on && <RecDot className="absolute -right-1 -top-1 h-2 w-2 ring-2 ring-background" />}
      </span>
      {why && (
        <span id={describedBy} className="sr-only">
          {why}
        </span>
      )}
    </Button>
  );

  return (
    <>
      {why ? (
        // A button that is off takes no pointer, so what holds it shows why.
        <TooltipProvider delayDuration={200}>
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="inline-flex" tabIndex={0}>
                {button}
              </span>
            </TooltipTrigger>
            <TooltipContent>{why}</TooltipContent>
          </Tooltip>
        </TooltipProvider>
      ) : (
        button
      )}
      <Dialog open={asking} onOpenChange={setAsking}>
        <DialogContent className={cn(CALL_SURFACE, 'max-w-sm')}>
          <DialogHeader>
            <DialogTitle>Start recording?</DialogTitle>
            <DialogDescription>Everybody in the call, including guests, will be told.</DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button onClick={() => void start()}>Start recording</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

// ── a call's recordings ───────────────────────────────────────────────────

/** "Deleted on 13 Mar 2027", or "Kept until deleted". */
function keptText(r: CallRecording): string {
  return r.expiresAt ? `Deleted on ${formatDate(r.expiresAt)}` : 'Kept until deleted';
}

/**
 * The call's recordings, for whoever may watch them: when, how long, how big
 * and who started it, with Play and Download, and Delete for whoever may. One
 * still being saved says so, and one that failed says why.
 */
export function CallRecordings({ callId, className }: { callId: string; className?: string }) {
  const { data } = useQuery({
    queryKey: ['call-recordings', callId],
    queryFn: async () => (await callsApi.recordings(callId)).data.recordings,
    retry: false,
    // One being saved becomes ready by itself.
    refetchInterval: (q) => (q.state.data?.some((r) => r.status === 'finalising' || r.status === 'starting' || r.status === 'recording') ? 5_000 : false),
  });
  if (!data || data.length === 0) return null;
  return (
    <section aria-labelledby={`recordings-${callId}`} className={cn('min-w-0', className)} data-testid="call-recordings">
      <h3 id={`recordings-${callId}`} className="mb-1 text-sm font-medium">
        Recordings
      </h3>
      <ul className="space-y-2">
        {data.map((r) => (
          <RecordingRow key={r.id} callId={callId} recording={r} />
        ))}
      </ul>
    </section>
  );
}

function RecordingRow({ callId, recording: r }: { callId: string; recording: CallRecording }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [playing, setPlaying] = useState<string | null>(null);
  const [opening, setOpening] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [asking, setAsking] = useState(false);

  const play = async () => {
    setOpening(true);
    try {
      setPlaying((await callsApi.recordingUrl(callId, r.id)).data.url);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not open the recording.'));
    } finally {
      setOpening(false);
    }
  };

  const download = async () => {
    try {
      const { url } = (await callsApi.recordingUrl(callId, r.id, true)).data;
      // The link names the file and says to save it; it works for 15 minutes.
      const a = document.createElement('a');
      a.href = url;
      a.rel = 'noopener';
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not download the recording.'));
    }
  };

  const remove = async () => {
    setDeleting(true);
    try {
      await callsApi.deleteRecording(callId, r.id);
      setAsking(false);
      // The row going is the answer. A toast would also take the next Escape,
      // which is meant to close the call log this list is in.
      queryClient.setQueryData<CallRecording[]>(['call-recordings', callId], (list) => list?.filter((x) => x.id !== r.id));
      void queryClient.invalidateQueries({ queryKey: ['calls'] });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not delete the recording.'));
    } finally {
      setDeleting(false);
    }
  };

  const facts = [
    r.status === 'ready' ? recordingLength(r.durationMs) : '',
    r.status === 'ready' ? recordingSize(r.sizeBytes) : '',
    r.startedByName ? `Started by ${r.startedByName}` : '',
  ].filter(Boolean);

  return (
    <li className="min-w-0 rounded-lg border border-border bg-card p-3 text-sm">
      {/* The words take what room is left, so a long reason wraps beside Delete
          rather than pushing it onto a line of its own. */}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-40 flex-1 basis-0">
          <p className="font-medium tabular-nums">
            {formatDate(r.startedAt)} at {formatTime(r.startedAt)}
          </p>
          {facts.length > 0 && (
            // Each fact whole, so a narrow row breaks between them, not inside a name.
            <p className="break-anywhere text-xs text-muted-foreground tabular-nums">
              {facts.map((f, i) => (
                <Fragment key={f}>
                  {/* The dot stays with the fact before it; the line may break after it. */}
                  {i > 0 && '\u00a0· '}
                  <span className="whitespace-nowrap">{f}</span>
                </Fragment>
              ))}
            </p>
          )}
          {r.status === 'ready' && <p className="text-xs text-muted-foreground">{keptText(r)}</p>}
          {(r.status === 'finalising' || r.status === 'starting' || r.status === 'recording') && (
            <p className="flex items-center gap-1 text-xs text-muted-foreground">
              <LoaderCircle className="h-3 w-3 animate-spin" aria-hidden="true" />
              {r.status === 'finalising' ? 'Saving...' : 'Recording now'}
            </p>
          )}
          {r.status === 'failed' && (
            <p className="break-anywhere text-xs text-destructive">Not saved: {r.error || 'the recorder stopped.'}</p>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap gap-1">
          {r.status === 'ready' && (
            <>
              <Button size="sm" variant="outline" onClick={() => void play()} disabled={opening} aria-label="Play">
                {opening ? <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" /> : <Play className="mr-1 h-4 w-4" aria-hidden="true" />}
                Play
              </Button>
              <Button size="sm" variant="outline" onClick={() => void download()} aria-label="Download">
                <Download className="mr-1 h-4 w-4" aria-hidden="true" />
                Download
              </Button>
            </>
          )}
          {r.mayDelete && r.status !== 'recording' && r.status !== 'starting' && (
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setAsking(true)} aria-label="Delete">
              <Trash className="mr-1 h-4 w-4" aria-hidden="true" />
              Delete
            </Button>
          )}
        </div>
      </div>
      {playing && (
        <video src={playing} controls autoPlay playsInline className="mt-3 aspect-video w-full max-w-full rounded-md bg-black" />
      )}
      <Dialog open={asking} onOpenChange={setAsking}>
        <DialogContent className={cn(CALL_SURFACE, 'max-w-sm')} role="alertdialog">
          <DialogHeader>
            <DialogTitle>Delete this recording?</DialogTitle>
            <DialogDescription>It is deleted for everybody, for good, and cannot be brought back.</DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button variant="destructive" onClick={() => void remove()} disabled={deleting}>
              {deleting && <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" />}
              Delete
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </li>
  );
}
