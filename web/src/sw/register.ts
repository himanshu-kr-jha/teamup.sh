// Service worker registration, and knowing that a newer version is ready.
//
// A new version never reloads a page by itself, because a reload drops whoever is in a
// call there. The worker waits; the page offers a reload (UpdateOffer), and only once
// nobody is in a call in that tab.
//
// This is the browser's API rather than the plugin's registerSW. Its prompt mode also
// reloads a page when a worker takes over, and accepting in one tab does that to every
// tab, including the one in a call.

/** How often a tab left open asks whether there is a new version. The browser otherwise only asks when a page is opened. */
const CHECK_EVERY_MS = 60 * 60 * 1000;

let registration: ServiceWorkerRegistration | undefined;
let updateReady = false;
const listeners = new Set<() => void>();

function offerUpdate() {
  if (updateReady) return;
  updateReady = true;
  listeners.forEach((listener) => listener());
}

export function subscribeToUpdate(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export const isUpdateReady = () => updateReady;

/**
 * Has the browser look again at whether the waiting worker may take over.
 *
 * A waiting worker that has called skipWaiting() takes over once the old worker
 * has nothing to do: Chrome stops the old one as soon as it is idle, then
 * activates the new one. If another tab sends a request just as the old worker
 * stops, Chrome starts the old worker again to answer it, and does not try
 * again: the new worker stays waiting until the old one has sat idle long
 * enough to be stopped. A tab that keeps asking the server things puts that
 * off, and in a browser driven by tests it never came (CI, 26 and 27 December
 * 2026; reproduced by hand with one tab fetching while another pressed Reload,
 * still waiting after 70 seconds). Asking the worker to skip waiting again
 * changes nothing, as Chrome only acts on the first ask of a worker.
 *
 * Chrome looks again whenever a page in the worker's scope is opened, including
 * in a frame. So this opens one, out of sight: an address the worker passes to
 * the network (it never answers /api/ with the app), small and public, so that
 * nothing loads in it but a few bytes.
 */
function nudgeActivation() {
  const frame = document.createElement('iframe');
  frame.hidden = true;
  frame.setAttribute('aria-hidden', 'true');
  frame.tabIndex = -1;
  const done = () => frame.remove();
  frame.addEventListener('load', done, { once: true });
  frame.addEventListener('error', done, { once: true });
  window.setTimeout(done, 10_000);
  frame.src = '/api/branding';
  document.body.appendChild(frame);
}

/** Moves this tab to the new version. Other tabs stay as they are until they reload for themselves. */
export function applyUpdate() {
  // Checked again each second for a while, against whichever worker is waiting
  // then: one can be replaced by a newer one between the offer and the press.
  let tries = 0;
  let watched: ServiceWorker | undefined;
  const ask = async () => {
    const current = (await navigator.serviceWorker.getRegistration().catch(() => undefined)) ?? registration;
    const waiting = current?.waiting;
    if (!waiting) {
      // Another tab, or the last ask, has already let it take over: all this one needs is to reload.
      window.location.reload();
      return;
    }
    if (waiting !== watched) {
      watched = waiting;
      // Not controllerchange: a page opened before the first worker installed has no
      // controller, and never hears it.
      waiting.addEventListener('statechange', () => {
        if (waiting.state === 'activated') window.location.reload();
      });
    }
    waiting.postMessage({ type: 'SKIP_WAITING' });
    // Still waiting a second after it was asked: the race above, most likely.
    if (tries > 0) nudgeActivation();
    tries += 1;
    if (tries < 10) window.setTimeout(() => void ask(), 1000);
  };
  void ask();
}

async function register() {
  const url = import.meta.env.DEV ? '/dev-sw.js?dev-sw' : '/sw.js';
  try {
    registration = await navigator.serviceWorker.register(url, { scope: '/' });
  } catch (error) {
    console.error('Service worker registration failed:', error);
    return;
  }
  const current = registration;

  // Found waiting: an earlier visit fetched it and has not been replaced yet.
  if (current.waiting) offerUpdate();
  current.addEventListener('updatefound', () => {
    const installing = current.installing;
    installing?.addEventListener('statechange', () => {
      // With nothing active this is the first install, which is not a new version.
      if (installing.state === 'installed' && current.active) offerUpdate();
    });
  });
  // Another tab accepted. The worker has changed under this page, which keeps running what it loaded.
  let controlled = !!navigator.serviceWorker.controller;
  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (controlled) offerUpdate();
    controlled = true;
  });

  window.setInterval(() => {
    current.update().catch(() => {
      // Offline or mid-deploy. The next check will do.
    });
  }, CHECK_EVERY_MS);
}

export function registerServiceWorker() {
  if (!('serviceWorker' in navigator)) return;
  // After load, so fetching the worker's files does not compete with the first paint.
  if (document.readyState === 'complete') void register();
  else window.addEventListener('load', () => void register(), { once: true });
}
