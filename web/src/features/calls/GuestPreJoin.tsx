import { useCallback, useEffect, useRef, useState } from 'react';
import { format } from 'date-fns';
import { CalendarClock, Clock, FileText, LoaderCircle, Mic, MicOff, Repeat, UserRound, Users, Video, VideoOff } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { guestApi, type GuestMeeting } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { BackgroundPicker, previewButtonClass, useCameraEffects } from './BackgroundPicker';
import { useBackgroundChoice, useLook, warmCameraEffects } from './background';
import { paceFrames } from './framePacing';
import { facesAndRest, problemText, type DeviceProblem } from './prejoin';
import {
  DevicePicker,
  MicMeter,
  PreviewVideo,
  Problem,
  useBlockedPermissions,
  useCameraPreview,
  useDevices,
  useMicrophone,
} from './PreJoinScreen';
import { rememberName, rememberedName, saveJoin, savedJoin } from './guestSession';
import { RecordingConsent } from './Recording';
import { consentLine, countdown, invitedItems, zoneName, type Countdown } from './guestWaiting';

/** What a guest goes into the meeting with. */
export type JoinedGuest = {
  token: string;
  title: string;
  mic: boolean;
  camera: boolean;
  audioInput?: string;
  videoInput?: string;
  /** The speaker chosen in the meeting, when it is gone back into after a reload. */
  audioOutput?: string;
  /** The guest link's token and this guest's key: how the meeting's chat knows them. */
  link: string;
  key: string;
  /** Gone back into after a reload, rather than joined from the page before it. */
  resumed?: boolean;
};

/** The time now, again every few seconds, for a countdown. */
function useNow(every = 5_000): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), every);
    return () => window.clearInterval(id);
  }, [every]);
  return now;
}

const statusOf = (err: unknown) => (err as { response?: { status?: number; data?: { error?: string } } }).response;

/**
 * A guest's screen before the meeting: what it is, when in their own time zone
 * and how long until it starts, who organizes it and who is invited, what
 * joining agrees to, and their camera and microphone to get ready with. Asked
 * to, it lets them in by itself the moment somebody from the organization
 * starts the meeting.
 */
export function GuestPreJoin({
  token,
  meeting,
  onJoined,
}: {
  token: string;
  meeting: GuestMeeting;
  onJoined: (j: JoinedGuest) => void;
}) {
  const [saved, setSaved] = useState(() => savedJoin(token));
  const [name, setName] = useState(rememberedName);
  const [passcode, setPasscode] = useState('');
  const [mic, setMic] = useState(true);
  const [camera, setCamera] = useState(false);
  const [audioInput, setAudioInput] = useState<string>();
  const [videoInput, setVideoInput] = useState<string>();
  const [busy, setBusy] = useState(false);
  // Ready to go in, and waiting for the meeting to start to do so.
  const [armed, setArmed] = useState(false);
  const [problem, setProblem] = useState('');
  const [releasing, setReleasing] = useState(false);
  const [camProblem, setCamProblem] = useState<DeviceProblem | null>(null);
  const [micProblem, setMicProblem] = useState<DeviceProblem | null>(null);
  useBlockedPermissions(setCamProblem, setMicProblem);

  useEffect(() => {
    paceFrames();
    warmCameraEffects();
  }, []);
  const background = useBackgroundChoice();
  const look = useLook();
  const effects = background.kind !== 'none' || look !== 'natural';

  const preview = useCameraPreview(camera && !releasing, videoInput, (p) => {
    setCamProblem(p);
    setCamera(false);
  });
  const microphone = useMicrophone(mic && !releasing, audioInput, false, (p) => {
    setMicProblem(p);
    setMic(false);
  });
  const { devices, known, refresh } = useDevices();
  useEffect(() => {
    if (preview.track || microphone.stream) void refresh();
  }, [preview.track, microphone.stream, refresh]);
  useCameraEffects(preview.track);
  const cameras = devices.filter((d) => d.kind === 'videoinput');
  const microphones = devices.filter((d) => d.kind === 'audioinput');
  const camNote = camProblem ?? (known && cameras.length === 0 ? 'missing' : null);
  const micNote = micProblem ?? (known && microphones.length === 0 ? 'missing' : null);

  const now = useNow();
  const waiting = meeting.state === 'waiting';
  const ready = !!saved || (name.trim() !== '' && (!meeting.passcodeRequired || passcode.trim() !== ''));

  // What the latest render knows, for a join started by the meeting opening.
  const latest = useRef({ saved, name, passcode, mic, camera, audioInput, videoInput });
  latest.current = { saved, name, passcode, mic, camera, audioInput, videoInput };

  const stopPreview = preview.stop;
  const stopMicrophone = microphone.stop;
  const inFlight = useRef(false);
  const join = useCallback(async () => {
    if (inFlight.current) return;
    inFlight.current = true;
    const at = latest.current;
    setBusy(true);
    setProblem('');
    try {
      const res = at.saved
        ? await guestApi.join(token, { name: at.saved.name, rejoinKey: at.saved.key })
        : await guestApi.join(token, { name: at.name, passcode: at.passcode });
      rememberName(res.data.name);
      saveJoin(token, { key: res.data.rejoinKey, name: res.data.name });
      // The camera and microphone are let go before the call opens them again.
      stopPreview();
      stopMicrophone();
      setReleasing(true);
      onJoined({
        token: res.data.token,
        title: meeting.title,
        mic: at.mic,
        camera: at.camera,
        audioInput: at.audioInput,
        videoInput: at.videoInput,
        link: token,
        key: res.data.rejoinKey,
      });
    } catch (err) {
      const res = statusOf(err);
      if (res?.status === 409 && /not started/i.test(res.data?.error ?? '')) {
        // Everything was right; it is only early. In it goes once it starts.
        setArmed(true);
      } else if (at.saved && res?.status === 401) {
        // The way back in no longer works; the passcode does.
        saveJoin(token, null);
        setSaved(null);
        setName(at.saved.name);
        setArmed(false);
        setProblem('Enter the passcode to join again.');
      } else {
        setArmed(false);
        setProblem(apiErrorMessage(err, 'Could not join the meeting.'));
      }
      setBusy(false);
    } finally {
      inFlight.current = false;
    }
  }, [token, meeting.title, onJoined, stopPreview, stopMicrophone]);

  // Ready and waiting: in, as soon as the meeting is on.
  useEffect(() => {
    if (armed && meeting.state === 'open' && !busy) void join();
  }, [armed, meeting.state, busy, join]);

  const toggleMic = () => {
    setMicProblem(null);
    setMic((v) => !v);
  };
  const toggleCamera = () => {
    setCamProblem(null);
    setCamera((v) => !v);
  };
  const micLabel = mic ? 'Turn your microphone off' : 'Turn your microphone on';
  const camLabel = camera ? 'Turn your camera off' : 'Turn your camera on';

  return (
    <div className="mx-auto grid w-full max-w-5xl gap-x-10 gap-y-6 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)]">
      <MeetingDetails meeting={meeting} now={now} />

      {/* Your camera, as the others will see it, and your microphone's level. */}
      <section aria-label="Your camera and microphone" className="min-w-0 lg:col-start-1 lg:row-span-2 lg:row-start-1">
        <div className="dark relative aspect-video w-full overflow-hidden rounded-2xl bg-secondary text-foreground shadow-raised ring-1 ring-border">
          {preview.track ? (
            <PreviewVideo track={preview.track} />
          ) : (
            <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 px-4 pb-16 text-center text-muted-foreground">
              {camera ? (
                <>
                  <LoaderCircle className="h-7 w-7 animate-spin" aria-hidden="true" />
                  <p className="text-sm">{effects ? 'Starting your background…' : 'Starting your camera…'}</p>
                </>
              ) : (
                <>
                  {(saved?.name ?? name).trim() ? (
                    <UserAvatar
                      name={saved?.name ?? name}
                      className="h-16 w-16 sm:h-20 sm:w-20"
                      fallbackClassName="bg-primary-subtle text-lg text-primary-subtle-foreground sm:text-xl"
                      decorative
                    />
                  ) : (
                    <span className="flex h-16 w-16 items-center justify-center rounded-full bg-primary-subtle sm:h-20 sm:w-20" aria-hidden="true">
                      <UserRound className="h-8 w-8 text-primary-subtle-foreground sm:h-9 sm:w-9" />
                    </span>
                  )}
                  <p className="text-sm">Your camera is off</p>
                </>
              )}
            </div>
          )}
          <div className="absolute inset-x-0 bottom-0 flex items-center justify-center gap-3 px-3 pb-3 pt-8">
            <Button type="button" variant="ghost" onClick={toggleMic} aria-label={micLabel} title={micLabel} aria-pressed={mic} className={previewButtonClass(false, !mic)}>
              {mic ? <Mic className="h-5 w-5" aria-hidden="true" /> : <MicOff className="h-5 w-5" aria-hidden="true" />}
            </Button>
            <Button type="button" variant="ghost" onClick={toggleCamera} aria-label={camLabel} title={camLabel} aria-pressed={camera} className={previewButtonClass(false, !camera)}>
              {camera ? <Video className="h-5 w-5" aria-hidden="true" /> : <VideoOff className="h-5 w-5" aria-hidden="true" />}
            </Button>
            <BackgroundPicker variant="preview" />
          </div>
        </div>
        {(camNote || micNote) && (
          <div className="mt-3 space-y-2">
            {camNote && <Problem text={problemText(camNote, 'camera')} />}
            {micNote && <Problem text={problemText(micNote, 'microphone')} />}
          </div>
        )}
        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <div className="min-w-0">
            <DevicePicker kind="audioinput" label="Microphone" devices={microphones} value={audioInput} onChange={setAudioInput} />
            <MicMeter stream={microphone.stream} />
          </div>
          <DevicePicker kind="videoinput" label="Camera" devices={cameras} value={videoInput} onChange={setVideoInput} />
        </div>
      </section>

      {/* Who you are, and the way in. */}
      <form
        aria-label="Join the meeting"
        className="min-w-0 space-y-4 lg:col-start-2 lg:row-start-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (!busy && !armed && ready) void join();
        }}
      >
        {saved ? (
          <p className="text-sm" data-testid="guest-rejoin">
            You joined from this browser as <span className="font-medium">{saved.name}</span>.{' '}
            <Button
              type="button"
              variant="link"
              className="underline"
              onClick={() => {
                saveJoin(token, null);
                setSaved(null);
                setArmed(false);
              }}
            >
              Not you?
            </Button>
          </p>
        ) : (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="guestName">Your name</Label>
              <Input
                id="guestName"
                value={name}
                onChange={(e) => setName(e.target.value)}
                maxLength={60}
                autoComplete="name"
                required
                disabled={armed}
                autoFocus={!name}
              />
              <p className="text-xs text-muted-foreground">Everybody in the meeting sees it, marked as a guest.</p>
            </div>
            {meeting.passcodeRequired && (
              <div className="space-y-1.5">
                <Label htmlFor="guestPasscode">Passcode</Label>
                <Input
                  id="guestPasscode"
                  value={passcode}
                  onChange={(e) => setPasscode(e.target.value)}
                  autoComplete="off"
                  inputMode="text"
                  required
                  disabled={armed}
                  autoFocus={!!name}
                  className="font-mono tracking-wider"
                />
              </div>
            )}
          </>
        )}

        {problem && (
          <p className="text-sm text-destructive" role="alert">
            {problem}
          </p>
        )}

        {armed && waiting ? (
          <div
            className="flex items-center gap-3 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2.5"
            role="status"
            data-testid="guest-armed"
          >
            <LoaderCircle className="h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden="true" />
            <p className="min-w-0 flex-1 text-sm">You are ready. You join by yourself as soon as the meeting starts.</p>
            <Button type="button" variant="ghost" size="sm" className="shrink-0" onClick={() => setArmed(false)}>
              Cancel
            </Button>
          </div>
        ) : (
          <Button type="submit" size="lg" className="w-full" disabled={busy || releasing || !ready}>
            {busy || releasing ? (
              <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
            ) : (
              <Video className="mr-2 h-4 w-4" aria-hidden="true" />
            )}
            {waiting ? (saved ? 'Join again when it starts' : 'Join when it starts') : saved ? 'Join again' : 'Join the meeting'}
          </Button>
        )}
        {waiting && !armed && (
          <p className="text-xs text-muted-foreground">
            The meeting has not started. Get ready here, and you join by yourself when somebody from {meeting.organization || 'the organization'}{' '}
            starts it.
          </p>
        )}
        <p className="text-xs text-muted-foreground">No account or download needed.</p>
      </form>
    </div>
  );
}

/** The meeting: whose, what, when in the guest's zone, how long to go, and who. */
function MeetingDetails({ meeting, now }: { meeting: GuestMeeting; now: Date }) {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const start = meeting.startsAt ? new Date(meeting.startsAt) : undefined;
  const end = meeting.endsAt ? new Date(meeting.endsAt) : undefined;
  const sameDay = start && end && start.toDateString() === end.toDateString();
  const status: Countdown | { text: string; tone: 'open' } | null =
    meeting.state === 'open' ? { text: 'In progress', tone: 'open' } : countdown(meeting.startsAt, now);
  const invited = meeting.invited ?? [];
  const present = meeting.present ?? [];
  const items = invitedItems(
    invited.map((p) => p.name),
    meeting.invitedMore ?? 0,
    meeting.guestsInvited ?? 0
  );

  return (
    <section aria-label="The meeting" className="min-w-0 lg:col-start-2 lg:row-start-1">
      <p className="text-sm font-medium text-muted-foreground">
        {meeting.organization ? `Join ${meeting.organization}'s meeting` : 'You are invited to a meeting'}
      </p>
      <h1 className="mt-1 break-anywhere text-2xl font-semibold tracking-tight sm:text-3xl">{meeting.title}</h1>

      {status && (
        <p
          role="status"
          aria-live="polite"
          data-testid="guest-countdown"
          className={cn(
            'mt-3 inline-flex items-center gap-2 rounded-full px-3 py-1 text-sm font-medium tabular-nums',
            status.tone === 'open' || status.tone === 'now'
              ? 'bg-success-subtle text-success-subtle-foreground'
              : status.tone === 'late'
                ? 'bg-warning-subtle text-warning-subtle-foreground'
                : 'bg-primary-subtle text-primary-subtle-foreground'
          )}
        >
          {status.tone === 'open' || status.tone === 'now' ? (
            <span className="relative flex h-2 w-2" aria-hidden="true">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-success opacity-60" />
              <span className="relative inline-flex h-2 w-2 rounded-full bg-success" />
            </span>
          ) : (
            <Clock className="h-3.5 w-3.5" aria-hidden="true" />
          )}
          {status.text}
        </p>
      )}
      {meeting.state === 'waiting' && status?.tone === 'late' && (
        <p className="mt-2 text-sm text-muted-foreground">
          {meeting.organizer ? `${meeting.organizer} has` : 'The host has'} not started it yet.
        </p>
      )}

      <dl className="mt-5 space-y-4 text-sm">
        {start && (
          <Row icon={CalendarClock} label="When">
            <span className="font-medium">{format(start, 'EEEE d MMMM yyyy')}</span>
            <span className="block tabular-nums">
              {format(start, 'h:mm a')}
              {end && ` - ${sameDay ? format(end, 'h:mm a') : format(end, 'EEE d MMM, h:mm a')}`}
            </span>
            <span className="block text-muted-foreground" data-testid="guest-zone">
              {zoneName(start, zone)}
            </span>
          </Row>
        )}
        {meeting.repeats && (
          <Row icon={Repeat} label="Repeats">
            <span className="font-medium" data-testid="guest-repeats">
              {meeting.repeats}
            </span>
            <span className="block text-muted-foreground">This link opens whichever meeting in the series is on or next.</span>
          </Row>
        )}
        {meeting.organizer && (
          <Row icon={UserRound} label="Organizer" faces>
            <span className="flex items-center gap-2">
              <UserAvatar name={meeting.organizer} className="h-7 w-7" fallbackClassName="text-tiny" decorative />
              <span className="font-medium">{meeting.organizer}</span>
            </span>
          </Row>
        )}
        {items.length > 0 && (
          <Row icon={Users} label="Invited" faces>
            <div className="flex items-start gap-2">
              <Faces names={invited.map((p) => p.name)} />
              <PeopleList items={items} testId="guest-invited" />
            </div>
          </Row>
        )}
        {meeting.state === 'open' && present.length > 0 && (
          <Row icon={Users} label="In the meeting now" faces>
            <div className="flex items-start gap-2">
              <Faces names={present.map((p) => p.name)} />
              <PeopleList items={invitedItems(present.map((p) => p.name), 0, 0)} testId="guest-present" />
            </div>
          </Row>
        )}
      </dl>

      <GuestConsent notes={meeting.notes} recording={meeting.recording} className="mt-5" />
    </section>
  );
}

/**
 * What a guest agrees to by joining: in the same red note a member is shown
 * when the meeting is recorded, and a quiet one when it is only transcribed.
 */
export function GuestConsent({ notes, recording, className }: { notes: boolean; recording: boolean; className?: string }) {
  const consent = consentLine(notes, recording);
  if (!consent) return null;
  if (recording) {
    return (
      <RecordingConsent className={className} testId="guest-consent">
        {consent}
      </RecordingConsent>
    );
  }
  return (
    <p
      className={cn('flex items-start gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2.5 text-sm text-muted-foreground', className)}
      data-testid="guest-consent"
    >
      <FileText className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <span>{consent}</span>
    </p>
  );
}

/** People one to a line, so a name with a comma in it reads as one person. */
function PeopleList({ items, testId }: { items: string[]; testId: string }) {
  return (
    <ul className="min-w-0 break-anywhere pt-1" data-testid={testId}>
      {items.map((item, i) => (
        <li key={`${i}-${item}`}>{item}</li>
      ))}
    </ul>
  );
}

function Row({
  icon: Icon,
  label,
  faces,
  children,
}: {
  icon: React.ComponentType<{ className?: string }>;
  label: string;
  /** A row of pictures, which the icon lines up with. */
  faces?: boolean;
  children: React.ReactNode;
}) {
  return (
    <div className="flex gap-3">
      <Icon className={cn('h-4 w-4 shrink-0 text-muted-foreground', faces ? 'mt-1.5' : 'mt-0.5')} aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <dt className="sr-only">{label}</dt>
        <dd>{children}</dd>
      </div>
    </div>
  );
}

/** A few faces, overlapping, and how many more. */
function Faces({ names }: { names: string[] }) {
  const { faces, rest } = facesAndRest(names);
  if (faces.length === 0) return null;
  return (
    <span className="flex shrink-0 -space-x-1" aria-hidden="true">
      {faces.map((n, i) => (
        <UserAvatar key={`${n}-${i}`} name={n} className="h-7 w-7 ring-2 ring-background" fallbackClassName="text-tiny" decorative />
      ))}
      {rest > 0 && (
        <span className="flex h-7 min-w-7 items-center justify-center rounded-full bg-muted px-1 text-caption font-medium text-muted-foreground ring-2 ring-background">
          +{rest}
        </span>
      )}
    </span>
  );
}
