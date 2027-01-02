import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  ConnectionQualityIndicator,
  useConnectionQualityIndicator,
  TrackRefContext,
  VideoTrack,
  isTrackReference,
  useIsSpeaking,
  useParticipants,
  useSpeakingParticipants,
  useTracks,
} from '@livekit/components-react';
import { ConnectionQuality, Track, type Participant } from 'livekit-client';
import type { TrackReferenceOrPlaceholder } from '@livekit/components-react';
import { ChevronLeft, ChevronRight, LoaderCircle, MicOff, MonitorUp, NotebookPen, Pin, PinOff, UserX } from 'lucide-react';
import { useStartingBackground } from './background';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { usePeoplePanel } from './PeoplePanel';
import { stageChoice, tilePeople, useCallLayout } from './callLayout';
import { isNotetaker, useNotesPaused } from './notetaker';
import { HandBadge, HandsStrip } from './Hands';
import { TileReactions } from './Reactions';
import { SpeakingBars } from './SpeakingBars';
import { PresentingCard } from './PresentingCard';
import { Button, IconButton } from '@teamup/ui/button';
import { NAME_CHIP, avatarTint, tileFrameClass } from './controlLook';
import { callsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { PersonAvatar, useJobTitles } from '@/shared/components/UserAvatar';
import {
  MAX_TILES_COMPACT,
  MAX_TILES_PER_PAGE,
  MAX_TILES_PHONE,
  TILE_GAP,
  bestGrid,
  clampPage,
  pageCount,
  pageOf,
  promoteSpeakers,
  speakerPage,
  reconcileOrder,
  stageShare,
} from './tileLayout';
import { firstNameOf } from './callTitle';
import { deviceLabel, kindOf, personOf } from './devices';
import { TileNote, useLowConnection, usePauseReasonOf, useReceivingPaused } from './LowConnection';
import { notReceivingText, tileReason } from './lowConnectionModel';

/** The narrowest a tile in the corner window gets before its row wraps. */
const CORNER_TILE_MIN_WIDTH = 72;

/**
 * The people in a call.
 *
 * One panel is large when there is a reason for it to be: somebody sharing their
 * screen, or somebody pinned by hand. Otherwise everybody gets the largest equal
 * tile the space allows. A shared screen wins over a pin, because it is the thing
 * everyone joined to look at, and the pin is remembered underneath so it comes back
 * when the sharing stops. Several people can share at once: one is on stage and the
 * others wait in the strip, a click away.
 */
/** The guest identity prefix (internal/calls). */
export const GUEST_PREFIX = 'guest-';

export function isGuest(p: { identity: string }): boolean {
  return p.identity.startsWith(GUEST_PREFIX);
}

/** Who is looking at the stage: a guest has no account to mute or remove with. */
const ViewerContext = createContext<{ asGuest: boolean; canRemoveGuests: boolean }>({ asGuest: false, canRemoveGuests: false });

/**
 * How many devices each person is in the call from (companion mode), so the
 * tiles of somebody on a laptop and a phone say which is which.
 */
const DevicesContext = createContext<ReadonlyMap<string, number>>(new Map());

function useDevicesPerPerson(): ReadonlyMap<string, number> {
  const key = useParticipants()
    .map((p) => p.identity)
    .join('|');
  return useMemo(() => {
    const count = new Map<string, number>();
    for (const identity of key ? key.split('|') : []) {
      const who = personOf(identity);
      if (who) count.set(who, (count.get(who) ?? 0) + 1);
    }
    return count;
  }, [key]);
}

export function CallStage({ callId, compact, asGuest = false }: { callId: string; compact: boolean; asGuest?: boolean }) {
  const { data: guestLink } = useQuery({
    queryKey: ['guest-link', callId],
    queryFn: async () => (await callsApi.guestLink(callId)).data,
    enabled: !asGuest,
  });
  const viewer = useMemo(() => ({ asGuest, canRemoveGuests: !asGuest && !!guestLink?.canManage }), [asGuest, guestLink?.canManage]);
  const devices = useDevicesPerPerson();
  return (
    <ViewerContext.Provider value={viewer}>
      <DevicesContext.Provider value={devices}>
        <div className="flex h-full flex-col">
          {/* A row of its own above the people, only while hands are up: laid over
              them it covered a tile and its buttons when there was no room to spare. */}
          {!compact && <HandsStrip />}
          <div className="min-h-0 flex-1">
            <Stage callId={callId} compact={compact} />
          </div>
        </div>
      </DevicesContext.Provider>
    </ViewerContext.Provider>
  );
}

function Stage({ callId, compact }: { callId: string; compact: boolean }) {
  const [pinnedIdentity, setPinnedIdentity] = useState<string | null>(null);
  const [chosenShare, setChosenShare] = useState<string | null>(null);

  const tracks = useTracks(
    [
      { source: Track.Source.Camera, withPlaceholder: true },
      { source: Track.Source.ScreenShare, withPlaceholder: false },
    ],
    { onlySubscribed: false }
  );

  const shares = tracks.filter((t) => t.source === Track.Source.ScreenShare);
  const cameras = tracks.filter((t) => t.source === Track.Source.Camera);

  // How you chose to see the call (Change layout). The corner window has room
  // for one way only.
  const layout = useCallLayout();
  const mode = compact ? 'auto' : layout.mode;
  const phone = useMediaQuery('(max-width: 639px)');
  const lastSpeaker = useLastSpeaker();

  const shareOnStageKey = stageShare(shares.map(trackKey), chosenShare);
  const shareOnStage = shares.find((t) => trackKey(t) === shareOnStageKey) ?? null;
  const pinnedCamera = pinnedIdentity
    ? cameras.find((t) => t.participant.identity === pinnedIdentity) ?? null
    : null;
  const speakerCamera = lastSpeaker ? cameras.find((t) => t.participant.identity === lastSpeaker) ?? null : null;
  const stage = stageChoice(mode, { share: shareOnStage, pinned: pinnedCamera, speaker: speakerCamera, first: cameras[0] ?? null });

  // Who gets a tile: less your own, or those without video, when you ask.
  const tiled = compact
    ? cameras
    : tilePeople(
        cameras.map((track) => ({
          track,
          self: track.participant.isLocal,
          hasVideo: isTrackReference(track) && !track.publication.isMuted,
          speaking: track.participant.isSpeaking,
        })),
        layout
      ).map((t) => t.track);

  // A pin on somebody who has left means nothing.
  useEffect(() => {
    if (!pinnedIdentity) return;
    if (!cameras.some((t) => t.participant.identity === pinnedIdentity)) {
      setPinnedIdentity(null);
    }
  }, [cameras, pinnedIdentity]);

  if (cameras.length === 0) {
    return (
      <div className="flex h-full items-center justify-center text-small text-muted-foreground">
        Waiting for someone to join…
      </div>
    );
  }

  if (!stage) {
    // A phone shows you small in the corner, over the others (PhoneCall), once
    // somebody else is here.
    const self = phone && !compact && tiled.length > 1 ? tiled.find((t) => t.participant.isLocal) ?? null : null;
    const gridTracks = self ? tiled.filter((t) => t !== self) : tiled;
    return (
      <div className="relative h-full">
        <TileGrid
          // Tiled: a shared screen is one of the tiles.
          cameras={mode === 'tiled' ? [...shares, ...gridTracks] : gridTracks}
          callId={callId}
          compact={compact}
          maxTiles={layout.maxTiles}
          onPin={(identity) => setPinnedIdentity(identity)}
        />
        {self && (
          <div className="absolute bottom-3 right-[22px] z-10 h-32 w-24 overflow-hidden rounded-[14px] border-2 border-background" data-testid="self-view">
            <ParticipantPanel track={self} callId={callId} compact pinned={false} />
          </div>
        )}
      </div>
    );
  }

  const stageIsShare = stage.source === Track.Source.ScreenShare;

  // The corner window has room for the stage and nothing else.
  if (compact) {
    return (
      <div className="h-full p-1">
        <ParticipantPanel track={stage} callId={callId} compact pinned presenting={stageIsShare} />
      </div>
    );
  }

  // Spotlight: the stage and nothing beside it.
  const otherShares = mode === 'spotlight' ? [] : shares.filter((t) => t !== stage);
  const otherCameras = mode === 'spotlight' ? [] : tiled.filter((t) => stageIsShare || t.participant.identity !== stage.participant.identity);

  return (
    <div className="flex h-full flex-col gap-3 px-3 py-2 sm:px-5 lg:flex-row">
      <div className="min-h-0 flex-1">
        <ParticipantPanel
          track={stage}
          callId={callId}
          compact={false}
          pinned
          presenting={stageIsShare}
          // A shared screen is not something to unpin; it stops when the person
          // stops sharing. Nor is the speaker Spotlight and Sidebar put there.
          onTogglePin={stageIsShare || stage !== pinnedCamera ? undefined : () => setPinnedIdentity(null)}
        />
      </div>

      {(otherShares.length > 0 || otherCameras.length > 0) && (
        <div className="flex shrink-0 gap-2 overflow-x-auto lg:h-full lg:w-60 lg:flex-col lg:overflow-y-auto lg:overflow-x-visible" data-testid="camera-strip">
          {otherShares.map((track) => (
            <div key={trackKey(track)} className="relative h-24 w-40 shrink-0 lg:h-36 lg:w-full">
              <ParticipantPanel track={track} callId={callId} compact pinned={false} presenting />
              <Button
                type="button"
                variant="ghost"
                className="absolute inset-0 h-full w-full rounded-xl p-0 hover:bg-foreground/5"
                aria-label={`Show ${nameOf(track)}'s screen on stage`}
                title="Show on stage"
                onClick={() => setChosenShare(trackKey(track))}
              />
            </div>
          ))}
          {otherCameras.map((track) => (
            <div key={trackKey(track)} className="h-24 w-40 shrink-0 lg:h-36 lg:w-full">
              <ParticipantPanel
                track={track}
                callId={callId}
                compact
                pinned={false}
                onTogglePin={() => setPinnedIdentity(track.participant.identity)}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** How much room an element really has, kept up to date as it changes. */
function useMeasured() {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const measure = () => setSize({ width: element.clientWidth, height: element.clientHeight });
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return { ref, ...size };
}

function TileGrid({
  cameras,
  callId,
  compact,
  maxTiles = MAX_TILES_PER_PAGE,
  onPin,
}: {
  cameras: TrackReferenceOrPlaceholder[];
  callId: string;
  /** The most tiles a laptop shows at once (Change layout). */
  maxTiles?: number;
  compact: boolean;
  onPin: (identity: string) => void;
}) {
  const { ref, width, height } = useMeasured();
  const phone = useMediaQuery('(max-width: 639px)');
  const people = usePeoplePanel();
  // On a laptop with more people than fit, the last tile is "23 others", which
  // opens the people list (CallGrid), in place of pages.
  const others = !compact && !phone && !!people && cameras.length > maxTiles;
  const pageSize = compact ? MAX_TILES_COMPACT : phone ? MAX_TILES_PHONE : others ? maxTiles - 1 : maxTiles;
  // A phone pages with a swipe across the people (PhoneCallGrid).
  const swipeFrom = useRef<number | null>(null);

  const identities = cameras.map(tileId);
  const [storedOrder, setStoredOrder] = useState<string[]>(identities);
  const order = reconcileOrder(storedOrder, identities);

  const [requestedPage, setPage] = useState(0);
  const page = clampPage(requestedPage, order.length, pageSize);
  const pages = pageCount(order.length, pageSize);

  const speakers = useSpeakingParticipants().map((p) => p.identity);
  const speakersKey = speakers.join('|');
  const orderKey = order.join('|');
  useEffect(() => {
    const next = promoteSpeakers(order, speakerPage(page, phone), pageSize, speakers);
    if (next !== order || order !== storedOrder) setStoredOrder(next);
    // The joined keys stand for the arrays, which are new on every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [speakersKey, orderKey, page, pageSize, phone]);

  const byIdentity = useMemo(() => new Map(cameras.map((t) => [tileId(t), t])), [cameras]);
  const visible = pageOf(order, page, pageSize)
    .map((identity) => byIdentity.get(identity))
    .filter((t): t is TrackReferenceOrPlaceholder => !!t);

  const grid = bestGrid(visible.length + (others ? 1 : 0), width, height, TILE_GAP, compact ? CORNER_TILE_MIN_WIDTH : undefined);
  const rowWidth = grid.columns * grid.tileWidth + (grid.columns - 1) * TILE_GAP;
  // A tile too small for a big circle and for hover controls is drawn as a small one.
  const small = compact || grid.tileHeight < 130;

  return (
    <div className={cn('flex h-full flex-col', compact ? 'p-1' : 'px-3 py-2 sm:px-5')}>
      <div
        ref={ref}
        className="flex min-h-0 flex-1 items-center justify-center overflow-hidden"
        onTouchStart={phone ? (e) => (swipeFrom.current = e.touches[0]?.clientX ?? null) : undefined}
        onTouchEnd={
          phone
            ? (e) => {
                const from = swipeFrom.current;
                swipeFrom.current = null;
                const to = e.changedTouches[0]?.clientX;
                if (from === null || to === undefined || Math.abs(to - from) < 48) return;
                setPage(clampPage(page + (to < from ? 1 : -1), order.length, pageSize));
              }
            : undefined
        }
      >
        {grid.tileWidth > 0 && (
          <div className="flex flex-wrap content-center justify-center" style={{ width: rowWidth, gap: TILE_GAP }}>
            {visible.map((track) => (
              <div key={trackKey(track)} style={{ width: grid.tileWidth, height: grid.tileHeight }}>
                <ParticipantPanel
                  track={track}
                  callId={callId}
                  compact={small}
                  pinned={false}
                  presenting={track.source === Track.Source.ScreenShare}
                  onTogglePin={
                    compact || order.length < 2 || track.source === Track.Source.ScreenShare ? undefined : () => onPin(track.participant.identity)
                  }
                />
              </div>
            ))}
            {others && people && (
              <div style={{ width: grid.tileWidth, height: grid.tileHeight }}>
                <OthersTile count={order.length - visible.length} names={order.slice(visible.length, visible.length + 3).map((id) => byIdentity.get(id)).filter((t): t is TrackReferenceOrPlaceholder => !!t).map(nameOf)} onOpen={() => people.setOpen(true)} />
              </div>
            )}
          </div>
        )}
      </div>
      {pages > 1 && !compact && phone && (
        <nav className="mt-2.5 flex shrink-0 flex-col items-center gap-1.5" aria-label="Pages of people" data-testid="people-pages">
          <span className="flex gap-1.5">
            {Array.from({ length: pages }, (_, i) => (
              <IconButton
                key={i}
                label={`Page ${i + 1} of ${pages}`}
                aria-current={i === page ? 'page' : undefined}
                className={cn('size-2 min-h-0 min-w-0 rounded-full p-0', i === page ? 'bg-foreground' : 'bg-muted-foreground/50')}
                onClick={() => setPage(i)}
              >
                <span className="sr-only">{i + 1}</span>
              </IconButton>
            ))}
          </span>
          <span className="text-center text-caption text-muted-foreground">
            {`Swipe for the next ${MAX_TILES_PHONE} \u00b7 the speaker always moves to page 1`}
          </span>
        </nav>
      )}
      {pages > 1 && !compact && !phone && !others && (
        <nav className="mt-2 flex shrink-0 items-center justify-center gap-3 text-small" aria-label="Pages of people">
          <IconButton
            label="Previous page of people"
            variant="secondary"
            size="sm"
            className="rounded-full"
            disabled={page === 0}
            onClick={() => setPage(page - 1)}
          >
            <ChevronLeft aria-hidden="true" />
          </IconButton>
          <span className="tabular-nums text-muted-foreground">
            Page {page + 1} of {pages}
          </span>
          <IconButton
            label="Next page of people"
            variant="secondary"
            size="sm"
            className="rounded-full"
            disabled={page >= pages - 1}
            onClick={() => setPage(page + 1)}
          >
            <ChevronRight aria-hidden="true" />
          </IconButton>
        </nav>
      )}
    </div>
  );
}

// A small tile's picture and initials, in proportion to the tile (cqmin is a
// share of its shorter side) between the old fixed size and the full one.
const SMALL_PICTURE = 'h-[clamp(2rem,38cqmin,5rem)] w-[clamp(2rem,38cqmin,5rem)]';
const SMALL_INITIALS = 'text-[clamp(0.75rem,13cqmin,1.5rem)]';

/** One person, or one shared screen. */
function ParticipantPanel({
  track,
  callId,
  compact,
  pinned,
  presenting,
  onTogglePin,
}: {
  track: TrackReferenceOrPlaceholder;
  callId: string;
  compact: boolean;
  pinned: boolean;
  presenting?: boolean;
  onTogglePin?: () => void;
}) {
  const toast = useToast();
  const participant = track.participant;
  const speaking = useIsSpeaking(participant);
  const [muting, setMuting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const viewer = useContext(ViewerContext);
  const guest = isGuest(participant);
  const jobTitleOf = useJobTitles();
  const notesPaused = useNotesPaused();

  // "Asha (phone)" while Asha is in from more than one device.
  const devices = useContext(DevicesContext);
  const person = personOf(participant.identity);
  const deviceCount = devices.get(person) ?? 1;
  const name = presenting ? nameOf(track) : deviceLabel(nameOf(track), kindOf(participant), deviceCount);
  const isLocal = participant.isLocal;
  // Your camera, held back until your background is ready, says so where it will show.
  const startingBackground = useStartingBackground() && isLocal && !presenting;
  // Your own shared screen is never shown to you: shown live, a whole screen or
  // the tab TeamUp is in captures itself, over and over. A card says so instead.
  const ownShare = !!presenting && isLocal;
  // A placeholder track has no publication at all, which is the same thing as
  // the camera being off. The guard is what lets VideoTrack be given a
  // reference it can actually render.
  const cameraOn = isTrackReference(track) && (presenting || !track.publication.isMuted);
  // Low-connection mode: this device not receiving their camera (useReceivingPaused),
  // or their own device having paused it, and why (the videoPaused attribute).
  const receivingPaused = useReceivingPaused();
  const ownReason = useLowConnection()?.reason ?? null;
  const theirReason = usePauseReasonOf(participant);
  const pausedHere = !presenting && !isLocal && cameraOn && receivingPaused !== null;
  const hasVideo = cameraOn && !pausedHere;
  const ownPause = isLocal ? ownReason : theirReason;
  const pauseNote = presenting
    ? null
    : !cameraOn && ownPause
      ? { text: tileReason(ownPause), reason: ownPause }
      : pausedHere && receivingPaused
        ? { text: notReceivingText(receivingPaused), reason: receivingPaused }
        : null;
  const microphoneOff = !participant.isMicrophoneEnabled;
  const notes = isNotetaker(participant);
  // What they do at the company, beside their name; a guest has none.
  // A small tile has no room for it.
  const jobTitle = notes || guest || presenting || compact ? '' : jobTitleOf(person);
  // A small tile, as in the corner window, says first names, which fit, and still
  // which device it is.
  const shownName = compact ? deviceLabel(firstNameOf(nameOf(track)), kindOf(participant), deviceCount) : name;

  const fullCaption = notes
    ? notesPaused
      ? 'Notes, paused'
      : 'Notes, taking the minutes'
    : presenting
    ? isLocal
      ? 'You are presenting'
      : `${name} is presenting`
    : `${name}${guest ? ' (guest)' : ''}${isLocal ? ' (you)' : ''}`;
  const caption =
    notes || presenting
      ? fullCaption
      : compact && isLocal
        ? deviceLabel('You', kindOf(participant), deviceCount)
        : `${shownName}${guest ? ' (guest)' : ''}${isLocal ? ' (you)' : ''}`;

  const remove = async () => {
    setRemoving(true);
    try {
      await callsApi.removeGuest(callId, participant.identity.slice(GUEST_PREFIX.length));
      toast.success(`${name} was removed from the meeting.`);
    } catch (err) {
      toast.error(apiErrorMessage(err, `Could not remove ${name}.`));
      setRemoving(false);
    }
  };

  const mute = async () => {
    setMuting(true);
    try {
      await callsApi.muteParticipant(callId, participant.identity);
      toast.success(`${name} was muted.`);
    } catch (err) {
      toast.error(apiErrorMessage(err, `Could not mute ${name}.`));
    } finally {
      setMuting(false);
    }
  };

  return (
    <TrackRefContext.Provider value={track}>
      <div
        className={cn(
          tileFrameClass({ speaking, presenting: !!presenting }),
          // A size container, so a small tile's picture grows with the tile:
          // the minimised call window can be made bigger.
          '[container-type:size]'
        )}
        data-testid={presenting ? 'screen-tile' : 'participant-tile'}
        data-identity={participant.identity}
        data-person={person || undefined}
        data-device={kindOf(participant)}
        data-video-paused={(isLocal ? ownReason : theirReason) ?? undefined}
      >
        {ownShare ? (
          <PresentingCard size={!compact ? 'stage' : pinned ? 'corner' : 'strip'} />
        ) : isTrackReference(track) && hasVideo ? (
          <VideoTrack
            trackRef={track}
            // A grid tile is 16:9 already, so covering it crops little. The stage
            // takes whatever shape the window leaves, and covering it would cut
            // the sides off: a company background's name, top right, with them.
            // So a screen or a camera on stage is shown whole, letterboxed. It
            // has to be important: LiveKit's own stylesheet covers any landscape
            // video with a more specific rule.
            className={cn('h-full w-full', presenting || pinned ? '!object-contain' : 'object-cover')}          />
        ) : (
          // A camera that is off should show the person, not a black rectangle.
          // On a small tile the picture sits above the name rather than under it.
          <div className={cn('flex h-full w-full flex-col items-center justify-center', compact && 'pb-6')}>
            {notes ? (
              <span
                className={cn(
                  'flex items-center justify-center rounded-full bg-primary-subtle font-semibold text-primary-subtle-foreground',
                  compact ? cn(SMALL_PICTURE, SMALL_INITIALS) : 'h-[88px] w-[88px] text-title'
                )}
              >
                <NotebookPen className={compact ? 'h-1/2 w-1/2' : 'h-9 w-9'} aria-label="Notes" />
              </span>
            ) : (
              <span className="contents" style={{ '--tint': avatarTint(nameOf(track)) } as React.CSSProperties}>
              <PersonAvatar
                // A member's identity is their id, and the device they are in from;
                // a guest has none to look up.
                userId={guest ? null : person}
                // Initials from the name, not from "Alice Archer (laptop)".
                name={nameOf(track)}
                className={compact ? SMALL_PICTURE : 'h-[88px] w-[88px]'}
                // A soft colour of their own with dark letters, as the boards draw a face.
                fallbackClassName={cn('bg-[var(--tint)] font-semibold text-call-ink', compact ? SMALL_INITIALS : 'text-title')}
              />
              </span>
            )}
            {startingBackground && (
              <p role="status" data-testid="starting-background" className="mt-2 flex items-center gap-1.5 px-2 text-center text-xs text-muted-foreground">
                <LoaderCircle className="h-3.5 w-3.5 shrink-0 animate-spin" aria-hidden="true" />
                <span className={cn(compact && 'sr-only')}>Starting your background…</span>
              </p>
            )}
            {pauseNote && <TileNote text={pauseNote.text} reason={pauseNote.reason} compact={compact} />}
          </div>
        )}

        {!presenting && !notes && <HandBadge identity={participant.identity} small={compact} />}
        {!notes && <TileReactions identity={participant.identity} small={compact} />}

        {/* The name, and whether they can be heard. Your own share's card says it already. */}
        {!ownShare && (
        <div className={cn('absolute inset-x-0 bottom-0 flex items-end gap-1.5', compact ? 'p-1' : 'p-3')}>
          <span className={cn(NAME_CHIP, compact && 'px-1.5 py-0.5')}>
            {!presenting && !notes && !microphoneOff && (
              <SpeakingBars participant={participant} speaking={speaking} muted={false} size={compact ? 'sm' : 'md'} />
            )}
            {presenting && <MonitorUp className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
            <span className="truncate">
              {/* The name on its own, so it reads (and is found) as the name. */}
              <span title={fullCaption}>{caption}</span>
              {jobTitle && <span className="font-normal text-muted-foreground"> · {jobTitle}</span>}
              {/* Muted in words, as the boards say it, beside the name; said as "Microphone off". */}
              {!presenting && !notes && microphoneOff && (
                <span role="img" aria-label="Microphone off" className="font-normal text-muted-foreground" data-testid="tile-muted">
                  {' \u00b7 muted'}
                </span>
              )}
            </span>
          </span>
          {/* A small tile keeps its width for the name. */}
          {/* Only a weak connection is worth a mark; a good one is the usual case. */}
          {!compact && <WeakConnectionMark participant={participant} />}
        </div>
        )}

        {/* Controls, out of the way until wanted. A touch screen has no hover, so
            there they simply stay. */}
        {!compact && !notes && (
          <div className="absolute left-3 top-3 flex gap-1 opacity-0 transition-opacity focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100">
            {onTogglePin && (
              <Button
                size="icon-sm"
                variant="secondary"
                className="rounded-full bg-background/80 hover:bg-background"
                onClick={onTogglePin}
                aria-label={pinned ? `Unpin ${name}` : `Pin ${name}`}
                title={pinned ? 'Unpin' : 'Pin'}
              >
                {pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
              </Button>
            )}
            {/* Muting is one way: anybody can quieten a forgotten microphone,
                but only its owner can turn it back on. */}
            {guest && !isLocal && viewer.canRemoveGuests && (
              <Button
                size="icon-sm"
                variant="secondary"
                className="rounded-full bg-background/80 hover:bg-background"
                disabled={removing}
                onClick={remove}
                aria-label={`Remove ${name} from the meeting`}
                title={`Remove ${name}`}
              >
                <UserX className="h-3.5 w-3.5" />
              </Button>
            )}
            {!isLocal && !microphoneOff && !viewer.asGuest && (
              <Button
                size="icon-sm"
                variant="secondary"
                className="rounded-full bg-background/80 hover:bg-background"
                disabled={muting}
                onClick={mute}
                aria-label={`Mute ${name}`}
                title={`Mute ${name}`}
              >
                <MicOff className="h-3.5 w-3.5" />
              </Button>
            )}
          </div>
        )}
      </div>
    </TrackRefContext.Provider>
  );
}

function trackKey(track: TrackReferenceOrPlaceholder) {
  return `${track.participant.identity}-${track.source}-${track.publication?.trackSid ?? 'none'}`;
}

/** A tile's own key in the grid: a person's camera, or their shared screen beside it. */
function tileId(track: TrackReferenceOrPlaceholder) {
  return track.source === Track.Source.ScreenShare ? `${track.participant.identity}#screen` : track.participant.identity;
}

/** Who spoke last, somebody else before you, kept while everyone is quiet. */
function useLastSpeaker(): string | null {
  const speakers = useSpeakingParticipants();
  const now = (speakers.find((p) => !p.isLocal) ?? speakers[0])?.identity ?? null;
  const [last, setLast] = useState<string | null>(null);
  useEffect(() => {
    if (now) setLast(now);
  }, [now]);
  return now ?? last;
}

function nameOf(track: TrackReferenceOrPlaceholder) {
  return track.participant.name || track.participant.identity;
}

/** The bars for a connection, on a tile only while it is poor or lost. */
function WeakConnectionMark({ participant }: { participant: Participant }) {
  const { quality } = useConnectionQualityIndicator({ participant });
  if (quality !== ConnectionQuality.Poor && quality !== ConnectionQuality.Lost) return null;
  return (
    <span className="ml-auto shrink-0 rounded-lg bg-call-chip/70 p-1" data-testid="weak-connection">
      <ConnectionQualityIndicator participant={participant} />
    </span>
  );
}

/** The last tile when more are here than fit: three faces, "23 others", and the people list behind it. */
function OthersTile({ count, names, onOpen }: { count: number; names: string[]; onOpen: () => void }) {
  return (
    <Button
      type="button"
      variant="ghost"
      className="flex h-full w-full flex-col items-center justify-center gap-2.5 rounded-[14px] bg-call-raised p-0 text-foreground hover:bg-accent"
      onClick={onOpen}
      data-testid="others-tile"
    >
      <span className="flex" aria-hidden="true">
        {names.map((name, i) => (
          <span
            key={name + i}
            className={cn('size-10 rounded-full border-[3px] border-call-raised bg-[var(--tint)]', i > 0 && '-ml-3')}
            style={{ '--tint': avatarTint(name) } as React.CSSProperties}
          />
        ))}
      </span>
      <b className="text-body font-semibold">{count} others</b>
      <span className="text-caption font-normal text-muted-foreground">Open the people list</span>
    </Button>
  );
}
