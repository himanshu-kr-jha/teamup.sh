import { useRef, useState, type ComponentType, type ReactNode } from 'react';
import { MediaDeviceMenu, useConnectionState, useIsSpeaking, useLocalParticipant, useRoomContext, useTrackToggle } from '@livekit/components-react';
import { ConnectionState, Track } from 'livekit-client';
import { ChevronUp, Mic, MicOff, MonitorOff, MonitorUp, Settings2, SwitchCamera, Video, VideoOff } from 'lucide-react';
import { useToast } from '@teamup/ui/use-toast';
import { Button } from '@teamup/ui/button';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { MoreItem, PhoneMoreControls } from './CallBar';
import { DEVICE_MENU_CLASS, controlClass, type ControlTone } from './controlLook';
import { BackgroundPicker } from './BackgroundPicker';
import { MicrophoneMenu } from './NoiseControls';
import { useMeetingChatPanel } from './MeetingChat';
import { cn } from '@/shared/utils/cn';
import { shortcutHint, type ShortcutId } from '@/shared/shortcuts/catalogue';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { HandButton, useHands } from './Hands';
import { ReactionButton } from './Reactions';
import { SpeakingBars } from './SpeakingBars';
import { deviceProblem, inCallText, wasReported, type InputDevice } from './mediaErrors';

/** Whether this browser can capture a screen at all. Most phone browsers cannot. */
export function canShareScreen(): boolean {
  return typeof navigator !== 'undefined' && !!navigator.mediaDevices && !!navigator.mediaDevices.getDisplayMedia;
}

type ToggleSource = Track.Source.Microphone | Track.Source.Camera | Track.Source.ScreenShare;

const CONTROLS: Record<
  ToggleSource,
  {
    on: string;
    off: string;
    IconOn: ComponentType<{ className?: string }>;
    IconOff: ComponentType<{ className?: string }>;
    shortcut: ShortcutId;
  }
> = {
  [Track.Source.Microphone]: { on: 'Turn your microphone off', off: 'Turn your microphone on', IconOn: Mic, IconOff: MicOff, shortcut: 'call.mic' },
  [Track.Source.Camera]: { on: 'Turn your camera off', off: 'Turn your camera on', IconOn: Video, IconOff: VideoOff, shortcut: 'call.camera' },
  [Track.Source.ScreenShare]: { on: 'Stop sharing your screen', off: 'Share your screen', IconOn: MonitorOff, IconOff: MonitorUp, shortcut: 'call.share' },
};

/**
 * A camera or microphone that would not come on. The first time it is turned on
 * the banner over the call says why (MediaErrorBanner); turning it back on after
 * it was off fails only here, so that is a toast in the same words.
 */
function deviceFailed(say: (text: string) => void, error: unknown, device: InputDevice) {
  if (!wasReported(error)) say(inCallText(deviceProblem(error), device));
}

function useToggle(source: ToggleSource) {
  const toast = useToast();
  return useTrackToggle({
    source,
    onDeviceError: (error: Error) => {
      if (source === Track.Source.ScreenShare) {
        // Closing the browser's picker is changing your mind, not a failure.
        if (error.name !== 'NotAllowedError') toast.error('Could not share your screen.');
        return;
      }
      deviceFailed(toast.error, error, source === Track.Source.Camera ? 'camera' : 'microphone');
    },
  });
}

/**
 * Whether the call has connected, so the camera, microphone and screen can be
 * turned on and off. Until then LiveKit is still to turn them on or off as you
 * joined, once it is signed in to the room: anything pressed before that was
 * undone a moment later, a camera turned on going off again by itself.
 */
function useCanToggle(): boolean {
  const room = useRoomContext();
  return useConnectionState(room) === ConnectionState.Connected;
}

/** The state of one toggle, read once and shared by its button and the pill around it. */
type ToggleState = ReturnType<typeof useToggle>;

function toneOf(source: ToggleSource, enabled: boolean): ControlTone {
  if (source === Track.Source.ScreenShare) return enabled ? 'active' : 'normal';
  // A microphone or camera that is off: nobody hears or sees you.
  return enabled ? 'normal' : 'off';
}

function Toggle({ source, compact, className }: { source: ToggleSource; compact?: boolean; className?: string }) {
  return <ToggleView source={source} compact={compact} state={useToggle(source)} className={className} />;
}

function ToggleView({ source, compact, state, className }: { source: ToggleSource; compact?: boolean; state: ToggleState; className?: string }) {
  const { buttonProps, enabled } = state;
  const ready = useCanToggle();
  const { on, off, IconOn, IconOff, shortcut } = CONTROLS[source];
  const Icon = enabled ? IconOn : IconOff;
  const label = enabled ? on : off;
  // LiveKit's own class would bring its own look; the bar has one look for every button.
  const { className: _lk, ...props } = buttonProps;
  return (
    <Button
      {...props}
      variant={compact ? 'ghost' : 'secondary'}
      disabled={buttonProps.disabled || !ready}
      type="button"
      aria-label={label}
      {...shortcutHint(shortcut, label)}
      className={cn(
        compact
          ? cn(
              'size-7 rounded-md p-0 [&_svg]:size-4',
              enabled && source === Track.Source.ScreenShare && 'bg-primary text-primary-foreground hover:bg-primary/90'
            )
          : controlClass(toneOf(source, enabled)),
        className
      )}
    >
      <Icon aria-hidden="true" />
      {/* Your voice going out, beside the microphone that carries it. */}
      {!compact && source === Track.Source.Microphone && enabled && <OwnVoice />}
    </Button>
  );
}

/** Moving bars for whatever your own microphone hears. */
function OwnVoice() {
  const { localParticipant } = useLocalParticipant();
  const speaking = useIsSpeaking(localParticipant);
  return <SpeakingBars participant={localParticipant} speaking={speaking} muted={false} bare always size="md" className="-ml-1 h-5" />;
}

/**
 * A microphone or camera with the list of devices beside it, as one pill: the
 * toggle, then a narrow chevron. The pill takes the toggle's colour, so a camera
 * that is off is red from end to end.
 */
function WithDeviceMenu({ source, kind, label, menu }: { source: ToggleSource; kind: MediaDeviceKind; label: string; menu?: ReactNode }) {
  const state = useToggle(source);
  const tone = toneOf(source, state.enabled);
  return (
    <div
      className={cn(
        'inline-flex h-12 items-center rounded-full',
        tone === 'off' ? 'bg-destructive-subtle text-destructive-subtle-foreground' : 'bg-secondary text-foreground'
      )}
      data-testid={`device-pill-${kind}`}
    >
      <ToggleView source={source} state={state} className="rounded-r-none bg-transparent hover:bg-foreground/10 dark:hover:bg-foreground/10" />
      <span className="h-full w-px bg-current opacity-20" aria-hidden="true" />
      {menu ?? (
        <MediaDeviceMenu kind={kind} aria-label={label} title={label} className={DEVICE_MENU_CLASS}>
          <ChevronUp aria-hidden="true" />
        </MediaDeviceMenu>
      )}
    </div>
  );
}

/**
 * The call's controls, the same round buttons in one row, for the middle of
 * the control bar (CallBar). Anybody in a call can share (decision 20).
 *
 * On a phone only what fits one row is here: the microphone, the camera, your
 * hand and whatever the caller adds; the rest (which device, background,
 * sharing, recording) is under More, in a sheet (PhoneMoreControls).
 */
export function CallControls({ children, more, last }: { children?: ReactNode; more?: ReactNode; last?: ReactNode }) {
  const [shareable] = useState(canShareScreen);
  const phone = useMediaQuery(PHONE);
  if (phone) {
    // Five in a row on a phone, as PhoneCall draws it: the microphone, the
    // camera, your hand, More and Leave. The chat and the rest are under More.
    return (
      <>
        <Toggle source={Track.Source.Microphone} />
        <Toggle source={Track.Source.Camera} />
        <HandButton />
        <PhoneMoreControls>
          <MoreItem label="Microphone">
            <MicrophoneMenu label="Choose a microphone" className={SHEET_MENU_CLASS} icon={<Settings2 aria-hidden="true" />} />
          </MoreItem>
          <MoreItem label="Camera">
            <MediaDeviceMenu kind="videoinput" aria-label="Choose a camera" title="Choose a camera" className={SHEET_MENU_CLASS}>
              <SwitchCamera aria-hidden="true" />
            </MediaDeviceMenu>
          </MoreItem>
          <MoreItem label="React">
            <ReactionButton className="!size-12" />
          </MoreItem>
          <MoreItem label="Background">
            <BackgroundPicker />
          </MoreItem>
          {shareable && (
            <MoreItem label="Share screen">
              <Toggle source={Track.Source.ScreenShare} />
            </MoreItem>
          )}
          {more}
        </PhoneMoreControls>
      </>
    );
  }
  return (
    <>
      {/* Which microphone, and noise cancellation. */}
      <WithDeviceMenu
        source={Track.Source.Microphone}
        kind="audioinput"
        label="Choose a microphone"
        menu={<MicrophoneMenu label="Choose a microphone" className={DEVICE_MENU_CLASS} />}
      />
      <WithDeviceMenu source={Track.Source.Camera} kind="videoinput" label="Choose a camera" />
      {/* In the boards' order: share, hand, background, then the rest and More. */}
      {shareable && <Toggle source={Track.Source.ScreenShare} />}
      <HandButton />
      <ReactionButton />
      <BackgroundPicker />
      {children}
      {last}
    </>
  );
}

/** A device menu as a whole round button of its own, in the More sheet. */
// A whole circle there, so not the chevron's wider width under a finger.
const SHEET_MENU_CLASS = `${DEVICE_MENU_CLASS.replace('coarse:!w-11 ', '')} !size-12 !rounded-full !bg-secondary [&_svg]:!size-5`;

/** A phone, where the controls have one row: below Tailwind's sm. */
const PHONE = '(max-width: 639px)';

/** The same three in the title bar of the corner window, where there is no room for more. */
export function CompactCallControls() {
  const [shareable] = useState(canShareScreen);
  return (
    <div className="flex items-center gap-0.5" role="group" aria-label="Call controls">
      <Toggle source={Track.Source.Microphone} compact />
      <Toggle source={Track.Source.Camera} compact />
      {shareable && <Toggle source={Track.Source.ScreenShare} compact />}
    </div>
  );
}

/** Says why there is no share button, since nothing else would (decision 21). */
export function ShareUnavailableNote() {
  const [shareable] = useState(canShareScreen);
  if (shareable) return null;
  return <p className="text-center text-xs text-muted-foreground">This browser cannot share a screen. A computer can.</p>;
}

/**
 * The call's keys: Ctrl+D for the microphone and Ctrl+E for the camera, as in
 * other meeting apps, Ctrl+Shift+S to share, Ctrl+Alt+C for the chat (as in Google
 * Meet; the browser keeps Ctrl+Shift+C for inspecting the page), Ctrl+Shift+H
 * to raise or lower your hand, and
 * Space held to talk while muted. Bound only while a call is open, so the
 * browser keeps Ctrl+D for bookmarks the rest of the time.
 */
export function CallShortcuts() {
  const room = useRoomContext();
  const chat = useMeetingChatPanel();
  const hands = useHands();
  const toast = useToast();
  // Space turned the microphone on, so letting go of it turns it off again.
  const talking = useRef(false);

  const micFailed = (error: unknown) => deviceFailed(toast.error, error, 'microphone');
  const me = () => room.localParticipant;
  // As the buttons: not until the call has connected (useCanToggle).
  const ready = useCanToggle();

  useShortcut('call.mic', () => {
    if (!ready) return false;
    void me().setMicrophoneEnabled(!me().isMicrophoneEnabled).catch(micFailed);
  });
  useShortcut('call.camera', () => {
    if (!ready) return false;
    void me()
      .setCameraEnabled(!me().isCameraEnabled)
      .catch((error: unknown) => deviceFailed(toast.error, error, 'camera'));
  });
  useShortcut('call.share', () => {
    if (!ready || !canShareScreen()) return false;
    void me()
      .setScreenShareEnabled(!me().isScreenShareEnabled)
      .catch((error: Error) => {
        // Closing the browser's picker is changing your mind, not a failure.
        if (error.name !== 'NotAllowedError') toast.error('Could not share your screen.');
      });
  });
  useShortcut('call.chat', () => {
    if (!chat) return false;
    chat.setOpen(!chat.open);
  });
  useShortcut('call.hand', () => {
    if (!hands?.canRaise) return false;
    hands.toggle();
  });
  useShortcut(
    'call.talk',
    () => {
      if (!ready || me().isMicrophoneEnabled) return false;
      talking.current = true;
      void me().setMicrophoneEnabled(true).catch(micFailed);
    },
    {
      release: () => {
        if (!talking.current) return;
        talking.current = false;
        void me().setMicrophoneEnabled(false);
      },
    }
  );
  return null;
}
