import { afterEach, describe, expect, it, vi } from 'vitest';
import { hasNativeCall, onNativeCall, startNativeCall, stopNativeCall } from './nativeCall';

/** window.Capacitor as the phone app injects it, with or without the call plugin. */
function phoneApp({ plugin = true, native = true } = {}) {
  const remove = vi.fn();
  const cap = {
    isNativePlatform: () => native,
    PluginHeaders: plugin ? [{ name: 'App' }, { name: 'TeamUpCall' }] : [{ name: 'App' }],
    nativePromise: vi.fn(() => Promise.resolve()),
    addListener: vi.fn(() => ({ remove })),
  };
  vi.stubGlobal('Capacitor', cap);
  return { cap, remove };
}

describe('the call service in the phone app', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('does nothing in a browser', () => {
    expect(hasNativeCall()).toBe(false);
    expect(() => {
      startNativeCall('Call with Bob', true);
      stopNativeCall();
      onNativeCall('hangUp', () => {})();
    }).not.toThrow();
  });

  it('does nothing in an older build of the app, without the plugin', () => {
    const { cap } = phoneApp({ plugin: false });
    expect(hasNativeCall()).toBe(false);
    startNativeCall('Call with Bob', false);
    stopNativeCall();
    onNativeCall('hangUp', () => {});
    expect(cap.nativePromise).not.toHaveBeenCalled();
    expect(cap.addListener).not.toHaveBeenCalled();
  });

  it('does nothing where Capacitor is loaded but not native', () => {
    const { cap } = phoneApp({ native: false });
    expect(hasNativeCall()).toBe(false);
    startNativeCall('Call with Bob', false);
    expect(cap.nativePromise).not.toHaveBeenCalled();
  });

  it('starts the service with the call name and the camera, and stops it', () => {
    const { cap } = phoneApp();
    expect(hasNativeCall()).toBe(true);
    startNativeCall('Call with Bob', true);
    expect(cap.nativePromise).toHaveBeenLastCalledWith('TeamUpCall', 'start', { title: 'Call with Bob', camera: true });
    stopNativeCall();
    expect(cap.nativePromise).toHaveBeenLastCalledWith('TeamUpCall', 'stop', {});
  });

  it('carries on when Android refuses, as the call does', async () => {
    const { cap } = phoneApp();
    cap.nativePromise.mockImplementation(() => Promise.reject(new Error('not allowed')));
    expect(() => startNativeCall('Call', false)).not.toThrow();
    // The rejection is handled, so nothing is left unhandled.
    await Promise.resolve();
    cap.nativePromise.mockImplementation(() => {
      throw new Error('bridge gone');
    });
    expect(() => stopNativeCall()).not.toThrow();
  });

  it('hears the notification buttons, and stops listening', () => {
    const { cap, remove } = phoneApp();
    const hangUp = vi.fn();
    const stop = onNativeCall('hangUp', hangUp);
    expect(cap.addListener).toHaveBeenCalledWith('TeamUpCall', 'hangUp', hangUp);
    stop();
    expect(remove).toHaveBeenCalled();
  });
});
