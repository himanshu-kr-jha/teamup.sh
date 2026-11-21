/**
 * Low-connection mode: telling a connection too weak for video from a blip, and
 * the words for it.
 *
 * Every couple of seconds the call takes a reading of this device's connection
 * (LowConnection.tsx): LiveKit's own judgement of it (ConnectionQuality, which
 * the media server works out from the packets it gets and loses), and the
 * browser's figures for the same connection (loss, round trip, jitter, and the
 * bandwidth it thinks it has to send with). judge() makes each reading bad, fair
 * or good, and createLinkWatch() decides from a run of them:
 *
 * - The connection is weak once readings have been bad for ENTER_AFTER_MS, with
 *   no more than one reading in between that was not. One bad reading, or a
 *   few seconds of them, is a blip and changes nothing.
 * - It is good again only after RECOVER_AFTER_MS of nothing but good readings,
 *   much longer than going in, so it does not flap at the edge.
 * - Turning video back on uses more of the connection, and can make it weak
 *   again. Each time it goes weak again within RELAPSE_WINDOW_MS of coming
 *   back, the next recovery waits twice as long, up to MAX_RECOVER_MS.
 */

/** LiveKit's ConnectionQuality, by value. */
export type Quality = 'excellent' | 'good' | 'poor' | 'lost' | 'unknown';

export interface LinkReading {
  quality: Quality;
  /** The share of packets lost, 0 to 1, in whichever direction is worse, since the last reading. */
  loss?: number;
  /** Round trip to the media server, in milliseconds. */
  rttMs?: number;
  /** Jitter of what arrives, in milliseconds. */
  jitterMs?: number;
  /** What the browser thinks it can send, in bits a second; only telling while it sends video. */
  outgoingBps?: number;
  sendingVideo?: boolean;
}

export type Verdict = 'bad' | 'fair' | 'good';

export const LIMITS = {
  /** At or above this much loss voice starts to break up, even with redundant audio. */
  badLoss: 0.08,
  goodLoss: 0.03,
  badRttMs: 700,
  goodRttMs: 400,
  badJitterMs: 80,
  goodJitterMs: 40,
  /** Less than this to send with cannot carry a camera beside the voice. */
  badOutgoingBps: 150_000,
} as const;

/**
 * One reading, on its own.
 *
 * Loss or delay the browser measures that are bad enough to break up a voice
 * make a reading bad by themselves. LiveKit saying "poor" does too, but only when
 * the browser's own figures show the connection under some strain, or there are
 * none to look at: LiveKit also says poor when a busy computer sends its
 * packets late (a background effect on a slow laptop, say), and pausing
 * everybody's video and blaming the connection would be wrong then. Jitter and
 * the sending estimate are the same: a busy computer moves them, so they only
 * back LiveKit up. "Lost" is always bad.
 */
export function judge(r: LinkReading): Verdict {
  const loss = r.loss ?? 0;
  const rtt = r.rttMs ?? 0;
  const jitter = r.jitterMs ?? 0;
  const hasFigures = r.loss !== undefined || r.rttMs !== undefined;
  const figuresBad = loss >= LIMITS.badLoss || rtt >= LIMITS.badRttMs;
  const strained =
    loss >= LIMITS.goodLoss ||
    rtt >= LIMITS.goodRttMs ||
    jitter >= LIMITS.badJitterMs ||
    (!!r.sendingVideo && r.outgoingBps !== undefined && r.outgoingBps > 0 && r.outgoingBps < LIMITS.badOutgoingBps);
  if (r.quality === 'lost' || figuresBad || (r.quality === 'poor' && (!hasFigures || strained))) return 'bad';
  if (
    (r.quality === 'excellent' || r.quality === 'good') &&
    loss < LIMITS.goodLoss &&
    rtt < LIMITS.goodRttMs &&
    jitter < LIMITS.goodJitterMs
  ) {
    return 'good';
  }
  return 'fair';
}

export const ENTER_AFTER_MS = 6_000;
/** How long a reading that is not bad may sit inside a bad run without ending it. */
export const TOLERATED_GAP_MS = 4_500;
export const RECOVER_AFTER_MS = 20_000;
export const MAX_RECOVER_MS = 120_000;
export const RELAPSE_WINDOW_MS = 60_000;

export interface LinkWatch {
  /** Takes a reading's verdict at a time, and says whether the connection is weak now. */
  take(verdict: Verdict, now: number): boolean;
  readonly weak: boolean;
  /** How long the next recovery waits. */
  readonly recoverAfterMs: number;
  /** Forgets the runs so far, as after reconnecting; whether it is weak stays. */
  forget(): void;
}

export function createLinkWatch(options: { enterAfterMs?: number; recoverAfterMs?: number; startWeak?: boolean } = {}): LinkWatch {
  const enterAfter = options.enterAfterMs ?? ENTER_AFTER_MS;
  const baseRecover = options.recoverAfterMs ?? RECOVER_AFTER_MS;
  let weak = !!options.startWeak;
  let badSince: number | null = null;
  let lastBad: number | null = null;
  let goodSince: number | null = null;
  let relapses = 0;
  let recoveredAt: number | null = null;
  const recoverAfter = () => Math.min(MAX_RECOVER_MS, baseRecover * 2 ** relapses);

  return {
    take(verdict, now) {
      if (!weak) {
        if (verdict === 'bad') {
          if (badSince === null || lastBad === null || now - lastBad > TOLERATED_GAP_MS) badSince = now;
          lastBad = now;
          if (now - badSince >= enterAfter) {
            weak = true;
            goodSince = null;
            relapses = recoveredAt !== null && now - recoveredAt <= RELAPSE_WINDOW_MS ? relapses + 1 : 0;
          }
        } else if (lastBad !== null && now - lastBad > TOLERATED_GAP_MS) {
          badSince = null;
          lastBad = null;
        }
        return weak;
      }
      if (verdict !== 'good') {
        goodSince = null;
        return weak;
      }
      goodSince ??= now;
      if (now - goodSince >= recoverAfter()) {
        weak = false;
        recoveredAt = now;
        badSince = null;
        lastBad = null;
        goodSince = null;
      }
      return weak;
    },
    get weak() {
      return weak;
    },
    get recoverAfterMs() {
      return recoverAfter();
    },
    forget() {
      badSince = null;
      lastBad = null;
      goodSince = null;
    },
  };
}

/**
 * Loss between two readings of cumulative counters: lost over all that was
 * meant to arrive. Counters that went backwards (a new connection) say nothing.
 */
export function lossBetween(prev: { lost: number; received: number } | undefined, now: { lost: number; received: number }): number | undefined {
  if (!prev) return undefined;
  const lost = now.lost - prev.lost;
  const received = now.received - prev.received;
  if (lost < 0 || received < 0 || lost + received === 0) return undefined;
  return lost / (lost + received);
}

/**
 * Why this device's video is paused: the connection is weak, or its person chose
 * audio only. The same words are the participant attribute others read
 * (VideoPausedAttribute in internal/calls/video_paused.go).
 */
export type PauseReason = 'weak' | 'audioOnly';

export const VIDEO_PAUSED_ATTRIBUTE = 'videoPaused';

export function pauseReasonOf(attributes: Readonly<Record<string, string>> | undefined): PauseReason | null {
  const v = attributes?.[VIDEO_PAUSED_ATTRIBUTE];
  return v === 'weak' || v === 'audioOnly' ? v : null;
}

/** What a tile of somebody whose camera is paused says, to everybody else. */
export function tileReason(reason: PauseReason): string {
  return reason === 'weak' ? 'Camera paused: weak connection' : 'Audio only, to save data';
}

/** What a tile says whose video this device is not receiving. */
export function notReceivingText(reason: PauseReason): string {
  return reason === 'weak' ? 'Video paused to save your connection' : 'Video off: audio only';
}

/** The banner over the call, for whoever's device it is. */
export function bannerText(reason: PauseReason, opts: { cameraWasOn: boolean; secondCamera: boolean; device?: string }): string {
  if (reason === 'audioOnly') {
    return 'Audio only is on. Your camera is off and other people’s videos are paused, to save data.';
  }
  if (opts.secondCamera) {
    const thisOne = opts.device ? `this ${opts.device}` : 'this device';
    return `The connection on ${thisOne} is weak, so its camera is paused. Your other device carries your voice.`;
  }
  return opts.cameraWasOn
    ? 'Your connection is weak, so your camera is off and other people’s videos are paused to keep voice clear.'
    : 'Your connection is weak, so other people’s videos are paused to keep voice clear.';
}

/** Said under the banner's words while video is back on by choice and the connection is still weak. */
export const STILL_WEAK_TEXT = 'Your connection is still weak. Video may freeze and voice may break up.';

// The choices made for one call, kept in this tab through a reload.

export interface CallChoices {
  /** Audio only, chosen. */
  audioOnly?: boolean;
  /** Video back on anyway, for the rest of this call. */
  override?: boolean;
  /** The camera was on when it was paused, so it comes back on with the video. */
  cameraWasOn?: boolean;
}

const PREFIX = 'teamup.lowConnection.';

export function loadChoices(storage: Storage | null, callKey: string): CallChoices {
  if (!storage || !callKey) return {};
  try {
    const raw = storage.getItem(PREFIX + callKey);
    const parsed = raw ? (JSON.parse(raw) as unknown) : null;
    if (!parsed || typeof parsed !== 'object') return {};
    const c = parsed as Record<string, unknown>;
    return { audioOnly: c.audioOnly === true, override: c.override === true, cameraWasOn: c.cameraWasOn === true };
  } catch {
    return {};
  }
}

export function saveChoices(storage: Storage | null, callKey: string, choices: CallChoices) {
  if (!storage || !callKey) return;
  try {
    if (!choices.audioOnly && !choices.override && !choices.cameraWasOn) storage.removeItem(PREFIX + callKey);
    else storage.setItem(PREFIX + callKey, JSON.stringify(choices));
  } catch {
    // Full or refused: a reload simply starts afresh.
  }
}

export function forgetChoices(storage: Storage | null, callKey: string) {
  saveChoices(storage, callKey, {});
}
