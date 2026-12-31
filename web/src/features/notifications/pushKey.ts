/**
 * A push key arrives base64url-encoded and has to be handed over as bytes.
 */
export function decodeKey(base64: string): ArrayBuffer {
  // Either alphabet, padded or not.
  const bare = base64.replace(/=+$/, '').replace(/-/g, '+').replace(/_/g, '/');
  const raw = atob(bare + '='.repeat((4 - (bare.length % 4)) % 4));
  // An ArrayBuffer rather than a view over one: a Uint8Array may sit on shared
  // memory, which is not what subscribe accepts.
  const buffer = new ArrayBuffer(raw.length);
  const bytes = new Uint8Array(buffer);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return buffer;
}

/**
 * Whether a subscription was made with the server's current public key: true,
 * false, or null when the browser does not say (options.applicationServerKey
 * is null on some older engines).
 *
 * A push service ties a subscription to the key it was made with and refuses
 * a push signed with any other (FCM answers 403). Production carried such
 * subscriptions from before its keys were last generated, refused on every
 * message, and the device never heard a thing.
 */
export function madeWithKey(sub: PushSubscription, publicKey: string): boolean | null {
  const made = sub.options?.applicationServerKey;
  if (!made) return null;
  const a = new Uint8Array(made);
  const b = new Uint8Array(decodeKey(publicKey));
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

/**
 * The browser's push subscription for the server's current key.
 *
 * An existing one made with that key is reused: the browser keeps one per
 * registration, and replacing it on every load would only churn endpoints. One
 * made with another key is unsubscribed (the browser refuses a second with a
 * different key while it lives) and made again; onReplaced is then given the
 * old endpoint, so the server can forget it. Failing to tell the server does
 * not stop the new subscription: the server removes a dead one by itself.
 */
export async function subscriptionForKey(
  pushManager: PushManager,
  publicKey: string,
  onReplaced: (oldEndpoint: string) => Promise<unknown> | void,
): Promise<PushSubscription> {
  const existing = await pushManager.getSubscription();
  if (existing && madeWithKey(existing, publicKey) !== false) return existing;

  if (existing) {
    const oldEndpoint = existing.endpoint;
    await existing.unsubscribe();
    try {
      await onReplaced(oldEndpoint);
    } catch {
      // The server prunes it on its own once the push service says it is gone.
    }
  }
  return pushManager.subscribe({
    // Without this Chrome refuses to subscribe at all, and it means every
    // push must carry a payload, which ours do.
    userVisibleOnly: true,
    applicationServerKey: decodeKey(publicKey),
  });
}
