// Keeping a call going while the TeamUp phone app (mobile/) is out of sight.
//
// Android stops an app nobody is looking at, its microphone included, unless it
// runs a foreground service with a notification; the app has one for calls
// (CallService.java), started and stopped from here through the app's own
// "TeamUpCall" plugin. Only the phone app has it: in a browser, and in an older
// build of the app without the plugin, every function here does nothing.
//
// The app injects window.Capacitor into the page; this web app does not bundle
// @capacitor/core, so the injected bridge is used as it is.

const PLUGIN = 'TeamUpCall';

export type NativeCallEvent =
  /** The notification's Hang up button. */
  | 'hangUp'
  /** The notification itself, tapped. */
  | 'open';

interface Bridge {
  isNativePlatform?: () => boolean;
  PluginHeaders?: { name: string }[];
  nativePromise?: (plugin: string, method: string, options?: unknown) => Promise<unknown>;
  addListener?: (plugin: string, event: string, callback: () => void) => { remove: () => Promise<void> | void };
}

function bridge(): Required<Pick<Bridge, 'nativePromise' | 'addListener'>> | null {
  try {
    const cap = (globalThis as { Capacitor?: Bridge }).Capacitor;
    if (!cap?.isNativePlatform?.()) return null;
    if (!cap.PluginHeaders?.some((p) => p.name === PLUGIN)) return null;
    if (typeof cap.nativePromise !== 'function' || typeof cap.addListener !== 'function') return null;
    return cap as Required<Pick<Bridge, 'nativePromise' | 'addListener'>>;
  } catch {
    return null;
  }
}

/** Whether this is the phone app, with a call service to keep calls going in the background. */
export function hasNativeCall(): boolean {
  return bridge() !== null;
}

/**
 * Starts the service for a call, or updates it: the call's name for the
 * notification, and whether the camera is on, which Android wants told.
 */
export function startNativeCall(title: string, camera: boolean): void {
  send('start', { title, camera });
}

/** Stops the service: the call is over. */
export function stopNativeCall(): void {
  send('stop', {});
}

function send(method: string, options: object) {
  const cap = bridge();
  if (!cap) return;
  // Refused (Android does not allow it right now): the call goes on regardless,
  // only not out of sight.
  try {
    cap.nativePromise(PLUGIN, method, options).catch(() => {});
  } catch {
    // As refused.
  }
}

/** Listens for the notification's buttons. Returns how to stop listening. */
export function onNativeCall(event: NativeCallEvent, callback: () => void): () => void {
  const cap = bridge();
  if (!cap) return () => {};
  try {
    const handle = cap.addListener(PLUGIN, event, callback);
    return () => {
      void Promise.resolve(handle.remove()).catch(() => {});
    };
  } catch {
    return () => {};
  }
}
