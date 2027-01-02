import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import {
  LiveKitRoom,
  RoomAudioRenderer,
  useConnectionState,
  useParticipants,
  useRoomContext,
} from "@livekit/components-react";
import { ConnectionState, DisconnectReason, RoomEvent, type RemoteParticipant } from "livekit-client";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@teamup/ui/dialog";
import { forgetGuestCall, recallGuestCall, type GuestCallMemory } from "./callMemory";
import { RememberGuestCall, isLeavingPage, stayInCall, useBackAsksToLeave } from "./CallContinuity";
import { callTitlePacket } from "./callTitle";
import { CalendarX2, Clock3, LinkHorizontalOff, LoaderCircle, EllipsisVertical } from "lucide-react";
import { Button } from "@teamup/ui/button";
import { BrandMark } from "@/features/branding/BrandMark";
import { useBranding } from "@/features/branding/useBranding";
import { guestApi, type GuestMeeting } from "@/shared/api/client";
import { apiErrorMessage } from "@/shared/api/errors";
import { BlockedAudioPrompt, liveKitURL, useToastsAbove } from "./ActiveCallProvider";
import { CallStage } from "./CallStage";
import { HandsInBar, HandsProvider } from "./Hands";
import { CallBar, GuestLeaveView, MoreItem } from "./CallBar";
import { CALL_SURFACE } from "./controlLook";
import { cn } from "@/shared/utils/cn";
import { CallControls, CallShortcuts, ShareUnavailableNote } from "./CallControls";
import { ShortcutsProvider } from "@/shared/shortcuts/ShortcutsProvider";
import {
  MeetingChatButton,
  MeetingChatProvider,
  StageWithChat,
  type ChatTransport,
} from "./MeetingChat";
import { NotesBanner, guestNotes } from "./notetaker";
import { RecordingNotice, RecordingProvider } from "./Recording";
import { CameraBackground } from "./BackgroundPicker";
import { StopTracksOnLeave } from './StopTracksOnLeave';
import { AudioOnlyMenuItem, LowConnectionBanner, LowConnectionProvider } from "./LowConnection";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@teamup/ui/dropdown-menu";
import { ROOM_OPTIONS } from './roomOptions';
import { currentBackgroundChoice, sameChoice, setBackgroundChoice, withCameraEffects } from './background';
import { paceFrames } from './framePacing';
import { countPeople, thisDevice } from './devices';
import { saveJoin } from './guestSession';
import { GuestPreJoin, type JoinedGuest } from './GuestPreJoin';

type Joined = JoinedGuest;
type Left = { reason: "left" | "removed" | "ended" | "lost" };

const statusOf = (err: unknown) =>
  (err as { response?: { status?: number; data?: { error?: string } } }).response;

/**
 * Back into the meeting after a reload, as the same guest, with the microphone,
 * camera, devices and background as they were. A guest removed meanwhile, or a
 * meeting that ended, is told so; with no answer at all the connection was lost;
 * anything else is the page before the meeting, as without a reload.
 */
async function rejoin(
  token: string,
  memory: GuestCallMemory,
): Promise<{ joined: Joined } | { left?: Left["reason"] }> {
  if (memory.background && !sameChoice(memory.background, currentBackgroundChoice())) {
    setBackgroundChoice(memory.background);
  }
  try {
    const res = await guestApi.join(token, { name: "", rejoinKey: memory.key, returning: true });
    saveJoin(token, { key: res.data.rejoinKey, name: res.data.name });
    return {
      joined: {
        token: res.data.token,
        title: "",
        mic: memory.mic,
        camera: memory.camera,
        audioInput: memory.audioInput,
        videoInput: memory.videoInput,
        audioOutput: memory.audioOutput,
        link: token,
        key: res.data.rejoinKey,
        resumed: true,
      },
    };
  } catch (err) {
    forgetGuestCall();
    const res = statusOf(err);
    if (res?.status === 403) {
      saveJoin(token, null);
      return { left: "removed" };
    }
    if (res?.status === 409 && /ended/i.test(res.data?.error ?? "")) return { left: "ended" };
    if (!res) return { left: "lost" };
    return {};
  }
}

/**
 * A meeting's guest page: somebody from outside the organization, with no
 * account, gives their name and the passcode and joins once the meeting is on.
 */
export function GuestJoinPage() {
  const { token = "" } = useParams();
  const [joined, setJoined] = useState<Joined | null>(null);
  const [left, setLeft] = useState<Left | null>(null);

  const {
    data: meeting,
    error,
    isPending,
  } = useQuery({
    queryKey: ["guest-meeting", token],
    queryFn: async () => (await guestApi.meeting(token)).data,
    retry: false,
    // Waiting for the meeting to start, the page lets them in when it does;
    // once it is on, it keeps up with who is in.
    refetchInterval: (q) =>
      joined ? false : q.state.data?.state === "waiting" ? 5_000 : q.state.data?.state === "open" ? 15_000 : false,
  });

  // A reload moments after being in the meeting goes straight back in, as the
  // same guest, with the microphone and camera as they were (callMemory.ts).
  const [returning] = useState(() => recallGuestCall(token, Date.now()));
  const [reconnecting, setReconnecting] = useState(() => !!returning);
  const [rejoined, setRejoined] = useState<Joined | null>(null);
  useEffect(() => {
    // Not going back in: whatever an earlier visit in this tab wrote down is old now.
    if (!returning) forgetGuestCall();
  }, [returning]);
  const resumedRef = useRef(false);
  useEffect(() => {
    if (!returning || resumedRef.current) return;
    resumedRef.current = true;
    void rejoin(token, returning).then((outcome) => {
      if ("joined" in outcome) {
        setRejoined(outcome.joined);
        return;
      }
      // Told why not; or, with nothing to tell, the page before the meeting.
      if (outcome.left) setLeft({ reason: outcome.left });
      setReconnecting(false);
    });
  }, [returning, token]);
  // In once the meeting is read too: its name for the bar, and whether it is
  // being recorded, which the guest is told as they come in.
  useEffect(() => {
    if (!rejoined) return;
    if (meeting) {
      setJoined({ ...rejoined, title: meeting.title });
      setRejoined(null);
      setReconnecting(false);
    } else if (error) {
      forgetGuestCall();
      setRejoined(null);
      setReconnecting(false);
    }
  }, [rejoined, meeting, error]);

  const onLeft = useCallback(
    (reason: Left["reason"]) => {
      // The page going away closes the room too; that is a reload or a closed
      // tab, not leaving, and the meeting is gone back into from the next page.
      if (isLeavingPage()) return;
      forgetGuestCall();
      // Removed means removed: this browser does not get back in on its own.
      if (reason === "removed") saveJoin(token, null);
      setJoined(null);
      setLeft({ reason });
    },
    [token],
  );

  let body: React.ReactNode;
  let wide = false;
  if (joined) {
    return <GuestRoom joined={joined} meeting={meeting} onLeft={onLeft} />;
  } else if (reconnecting) {
    body = (
      <div role="status" className="flex flex-col items-center gap-3 text-center" data-testid="guest-reconnecting">
        <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-hidden="true" />
        <p className="text-sm text-muted-foreground">{"Reconnecting to the meeting…"}</p>
      </div>
    );
  } else if (isPending) {
    body = (
      <LoaderCircle
        className="mx-auto h-6 w-6 animate-spin text-muted-foreground"
        aria-label="Loading"
      />
    );
  } else if (error || !meeting) {
    body = (
      <Notice title="This link does not work" icon={LinkHorizontalOff}>
        {apiErrorMessage(
          error,
          "The meeting may be over, or the organizer has turned its guest link off.",
        )}{" "}
        Ask whoever sent it for a new one.
      </Notice>
    );
  } else if (left) {
    body = (
      <AfterLeaving
        meeting={meeting}
        left={left}
        onRejoin={() => setLeft(null)}
      />
    );
  } else if (meeting.state === "ended") {
    body = meeting.cancelled ? (
      <Notice title="This meeting was cancelled" icon={CalendarX2} subtitle={meeting.title}>
        {meeting.organizer ? `${meeting.organizer} cancelled it.` : "The organizer cancelled it."} There is nothing more to do; you
        can close this page.
      </Notice>
    ) : (
      <Notice title="This meeting has ended" icon={Clock3} subtitle={meeting.title}>
        It is over, so this link no longer lets anybody in. Ask the organizer if you need a new one.
      </Notice>
    );
  } else {
    wide = true;
    body = (
      <GuestPreJoin
        token={token}
        meeting={meeting}
        onJoined={(j) => {
          setLeft(null);
          setJoined(j);
        }}
      />
    );
  }

  return (
    <div className="flex min-h-viewport flex-col bg-background">
      <header className="flex h-14 shrink-0 items-center border-b border-border px-4">
        <GuestBrand organization={meeting?.organization} />
      </header>
      <main
        className={
          wide
            ? "flex flex-1 justify-center px-4 py-6 sm:px-6 sm:py-10 lg:items-center"
            : "flex flex-1 items-start justify-center px-4 py-8 sm:items-center"
        }
      >
        <div className={wide ? "w-full max-w-5xl" : "w-full max-w-sm"}>{body}</div>
      </main>
    </div>
  );
}

/**
 * Whose meeting this is, at the top of the page: the organization's logo and
 * name, as the invitation email has them. Without a logo the name alone, and
 * TeamUp's own mark only when there is not even a name to show.
 */
function GuestBrand({ organization }: { organization?: string }) {
  const branding = useBranding();
  const name = organization || (branding?.logoUrl ? branding.name : "");
  if (!name) return <BrandMark />;
  return (
    <span className="flex min-w-0 items-center gap-2.5" data-testid="guest-brand">
      {branding?.logoUrl && (
        <img
          src={branding.logoUrl}
          alt=""
          className="h-8 max-w-[8rem] shrink-0 rounded object-contain"
          data-testid="brand-logo"
        />
      )}
      <span className="truncate text-lg font-bold">{name}</span>
    </span>
  );
}

function Notice({
  title,
  subtitle,
  icon: Icon,
  children,
}: {
  title: string;
  /** The meeting it is about. */
  subtitle?: string;
  icon?: React.ComponentType<{ className?: string }>;
  children: React.ReactNode;
}) {
  return (
    <div className="space-y-3 text-center" data-testid="guest-notice">
      {Icon && (
        <span className="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-muted text-muted-foreground">
          <Icon className="h-6 w-6" aria-hidden="true" />
        </span>
      )}
      <div className="space-y-1">
        <h1 className="text-xl font-semibold">{title}</h1>
        {subtitle && <p className="break-anywhere font-medium">{subtitle}</p>}
      </div>
      <p className="text-sm text-muted-foreground">{children}</p>
    </div>
  );
}

function AfterLeaving({
  meeting,
  left,
  onRejoin,
}: {
  meeting: GuestMeeting;
  left: Left;
  onRejoin: () => void;
}) {
  const text = {
    left: "You left the meeting.",
    removed: "The organizer removed you from the meeting.",
    ended: "The meeting has ended.",
    lost: "The connection to the meeting was lost.",
  }[left.reason];
  const canRejoin =
    (left.reason === "left" || left.reason === "lost") &&
    meeting.state !== "ended";
  return (
    <div className="space-y-4 text-center">
      <Notice title={meeting.title}>{text}</Notice>
      {canRejoin && (
        <Button onClick={onRejoin} variant="outline">
          Join again
        </Button>
      )}
    </div>
  );
}

/** The meeting itself, filling the window. */
function GuestRoom({
  joined,
  meeting,
  onLeft,
}: {
  joined: Joined;
  /** The meeting as the guest page last read it, for whether it is being recorded. */
  meeting: GuestMeeting | undefined;
  onLeft: (reason: Left["reason"]) => void;
}) {
  const [problem, setProblem] = useState("");
  // Toasts sit above the controls, as on a member's call page; on a phone they
  // covered them.
  const [controls, setControls] = useState<HTMLDivElement | null>(null);
  useToastsAbove(controls, true);
  const chatTransport = useMemo<ChatTransport>(
    () => ({
      load: async () => (await guestApi.chat(joined.link, joined.key)).data,
      send: async (content, files) =>
        (await guestApi.sendChat(joined.link, joined.key, content, files))
          .data,
      prepareFile: async (file) =>
        (await guestApi.prepareChatFile(joined.link, joined.key, file)).data,
      discardFile: (id) =>
        guestApi.discardChatFile(joined.link, joined.key, id),
      fileLink: async (id, inline) =>
        (await guestApi.chatFileLink(joined.link, joined.key, id, inline))
          .data.url,
    }),
    [joined.link, joined.key],
  );
  const notes = useMemo(() => guestNotes(joined.link, joined.key), [joined.link, joined.key]);
  // A guest's blur, too, is on the camera before it is sent, and leaves the page
  // room between frames while the call starts (framePacing.ts).
  // The page says goodbye to the room itself, once it is really going
  // (RememberGuestCall), so a reload goes back in rather than leaving.
  const audioOutput = joined.audioOutput;
  const options = useMemo(
    () =>
      withCameraEffects({
        ...ROOM_OPTIONS,
        disconnectOnPageLeave: false,
        ...(audioOutput && { audioOutput: { deviceId: audioOutput } }),
      }),
    [audioOutput],
  );
  useEffect(() => paceFrames(), []);
  return (
    <LiveKitRoom
      token={joined.token}
      serverUrl={liveKitURL()}
      connect
      options={options}
      audio={joined.mic && (joined.audioInput ? { deviceId: joined.audioInput } : true)}
      video={joined.camera && (joined.videoInput ? { deviceId: joined.videoInput } : true)}
      data-lk-theme="default"
      onDisconnected={(reason) => {
        if (reason === DisconnectReason.PARTICIPANT_REMOVED) onLeft("removed");
        else if (reason === DisconnectReason.ROOM_DELETED) onLeft("ended");
        else if (reason === DisconnectReason.CLIENT_INITIATED) onLeft("left");
        else onLeft("lost");
      }}
      onError={(err) => setProblem(err.message)}
      className={cn(CALL_SURFACE, "flex h-viewport flex-col bg-background text-foreground")}
    >
      <LowConnectionProvider
        storageKey={`guest.${joined.link}`}
        say={(_identity, reason) => guestApi.setVideoPaused(joined.link, joined.key, reason)}
        device={thisDevice().kind}
      >
      <MeetingChatProvider transport={chatTransport}>
      <GuestRecording meeting={meeting}>
      {/* A guest sees hands go up, but has no account to raise one with. */}
        <HandsProvider callId="" asGuest>
          {/* A guest has the same call keys as everybody else, and nothing more. */}
          <ShortcutsProvider>
            <CallShortcuts />
          </ShortcutsProvider>
          <div className="flex h-14 shrink-0 items-center gap-2 px-3 sm:px-5">
            <span className="min-w-0 flex-1 truncate text-body font-semibold" data-testid="call-heading">
              <GuestTitle link={joined.link} initial={joined.title} />
              <GuestCount />
            </span>
            <span className="hidden rounded bg-muted px-2 py-0.5 text-xs text-muted-foreground sm:inline">
              You are a guest
            </span>
            <DropdownMenu modal={false}>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="More call options" title="More">
                  <EllipsisVertical className="h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className={CALL_SURFACE}>
                <AudioOnlyMenuItem />
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
          {joined.resumed && <GuestReconnecting />}
          <BlockedAudioPrompt compact={false} />
          <LowConnectionBanner />
          <NotesBanner asGuest source={notes} />
          <RecordingNotice />
          {problem && (
            <p className="mx-3 mt-2 rounded-lg border border-destructive/30 bg-destructive-subtle px-3 py-2 text-center text-sm text-destructive-subtle-foreground sm:mx-5">
              {problem}
            </p>
          )}
          <div className="min-h-0 flex-1">
            <StageWithChat>
              <CallStage callId="" compact={false} asGuest />
            </StageWithChat>
          </div>
          <div ref={setControls} className="flex shrink-0 flex-col items-center gap-1 px-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-2 sm:px-5 sm:pb-4">
            <CallBar status={<HandsInBar />} leave={<LeaveButton />}>
              {/* The chat in the row on a laptop, under More on a phone (PhoneCall). */}
              <CallControls
                more={
                  <MoreItem label="Chat">
                    <MeetingChatButton />
                  </MoreItem>
                }
              >
                <MeetingChatButton />
              </CallControls>
            </CallBar>
            <ShareUnavailableNote />
          </div>
        </HandsProvider>
      </GuestRecording>
      </MeetingChatProvider>
      </LowConnectionProvider>
      <RoomAudioRenderer />
      <CameraBackground />
      <StopTracksOnLeave />
      <RememberGuestCall link={joined.link} rejoinKey={joined.key} joiningWith={{ mic: joined.mic, camera: joined.camera }} />
      <LeaveOnBack />
    </LiveKitRoom>
  );
}

/** A guest is told when the meeting is recorded as everybody else is, and may leave from the prompt. */
function GuestRecording({ meeting, children }: { meeting: GuestMeeting | undefined; children: React.ReactNode }) {
  const room = useRoomContext();
  const initial = meeting?.recording
    ? { active: true, startedBy: "", startedByName: meeting.recordingStartedBy ?? "", startedAt: "" }
    : null;
  return (
    <RecordingProvider callId="" initial={initial} onLeave={() => void room.disconnect()}>
      {children}
    </RecordingProvider>
  );
}

/**
 * The meeting's name in the bar. A rename reaches a guest as a packet the
 * server sends into the room (a guest has no socket); after a reconnect the
 * name is read again, so a rename made while the connection was down is caught
 * up. LiveKit can come back from a drop without emitting Reconnected (a browser test, 25
 * December), so the browser coming back online reads it too.
 */
export function GuestTitle({ link, initial }: { link: string; initial: string }) {
  const room = useRoomContext();
  const [title, setTitle] = useState(initial);
  useEffect(() => {
    const onData = (payload: Uint8Array, from?: RemoteParticipant, _kind?: unknown, topic?: string) => {
      const next = callTitlePacket(payload, from, topic);
      if (next) setTitle(next);
    };
    let live = true;
    const onReconnected = () => {
      guestApi
        .meeting(link)
        .then((res) => {
          if (live && res.data.title) setTitle(res.data.title);
        })
        .catch(() => undefined);
    };
    room.on(RoomEvent.DataReceived, onData);
    room.on(RoomEvent.Reconnected, onReconnected);
    window.addEventListener("online", onReconnected);
    return () => {
      live = false;
      room.off(RoomEvent.DataReceived, onData);
      room.off(RoomEvent.Reconnected, onReconnected);
      window.removeEventListener("online", onReconnected);
    };
  }, [room, link]);
  return <>{title}</>;
}

function GuestCount() {
  // Each person once, whatever number of devices they are in from (companion mode).
  const people = countPeople(useParticipants().map((p) => p.identity));
  return <span className="font-normal text-muted-foreground"> · {people}</span>;
}

/** Said under the bar after a reload, until the meeting is connected again. */
function GuestReconnecting() {
  const state = useConnectionState();
  const [back, setBack] = useState(false);
  useEffect(() => {
    if (state === ConnectionState.Connected) setBack(true);
  }, [state]);
  if (back || state === ConnectionState.Connected) return null;
  return (
    <p
      role="status"
      className="flex items-center justify-center gap-2 border-b border-border bg-muted/40 p-2 text-sm text-muted-foreground"
      data-testid="guest-reconnecting"
    >
      <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
      {"Reconnecting to the meeting…"}
    </p>
  );
}

/**
 * Back during the meeting asks first (useBackAsksToLeave): a guest's page has
 * nothing around the meeting to go back to, and on a phone Back is easily made
 * by accident.
 */
function LeaveOnBack() {
  const room = useRoomContext();
  const [asking, setAsking] = useState(false);
  useBackAsksToLeave(true, () => setAsking(true));
  const stay = () => {
    setAsking(false);
    stayInCall();
  };
  return (
    <Dialog open={asking} onOpenChange={(open) => !open && stay()}>
      <DialogContent className={cn(CALL_SURFACE, 'max-w-sm')} data-testid="guest-leave-confirm">
        <DialogHeader>
          <DialogTitle>Leave the meeting?</DialogTitle>
          <DialogDescription>You are still in it. Stay to carry on, or leave the meeting.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={stay} autoFocus>
            Stay
          </Button>
          <Button
            variant="destructive"
            onClick={() => {
              setAsking(false);
              void room.disconnect();
            }}
          >
            Leave the meeting
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Leave, at the end of the control bar, as for a member. */
function LeaveButton() {
  const room = useRoomContext();
  return <GuestLeaveView onLeave={() => void room.disconnect()} />;
}
