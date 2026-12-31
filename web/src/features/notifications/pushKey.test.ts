import { describe, expect, it, vi } from 'vitest';
import { decodeKey, madeWithKey, subscriptionForKey } from './pushKey';

// Two real-looking VAPID public keys (65 bytes, uncompressed P-256 points),
// base64url as the server hands them over.
const bytesToB64url = (bytes: number[]) =>
  btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');
const CURRENT = bytesToB64url([4, ...Array.from({ length: 64 }, (_, i) => i)]);
const EARLIER = bytesToB64url([4, ...Array.from({ length: 64 }, (_, i) => 200 - i)]);

type FakeSub = PushSubscription & { unsubscribe: ReturnType<typeof vi.fn> };

function fakeSub(endpoint: string, key: ArrayBuffer | null): FakeSub {
  return {
    endpoint,
    options: { applicationServerKey: key, userVisibleOnly: true },
    unsubscribe: vi.fn(async () => true),
  } as unknown as FakeSub;
}

function fakeManager(existing: FakeSub | null) {
  const created: FakeSub[] = [];
  const manager = {
    getSubscription: vi.fn(async () => existing),
    subscribe: vi.fn(async (opts: PushSubscriptionOptionsInit) => {
      const sub = fakeSub(`https://push.example/new-${created.length}`, opts.applicationServerKey as ArrayBuffer);
      created.push(sub);
      return sub;
    }),
  };
  return { manager: manager as unknown as PushManager, raw: manager, created };
}

describe('telling which key a push subscription was made with', () => {
  it('matches the same key byte for byte', () => {
    expect(madeWithKey(fakeSub('e', decodeKey(CURRENT)), CURRENT)).toBe(true);
  });

  it('tells a subscription made with an earlier key apart', () => {
    expect(madeWithKey(fakeSub('e', decodeKey(EARLIER)), CURRENT)).toBe(false);
  });

  it('accepts a key in standard base64 with padding as the same key', () => {
    const standard = CURRENT.replace(/-/g, '+').replace(/_/g, '/') + '=';
    expect(madeWithKey(fakeSub('e', decodeKey(standard)), CURRENT)).toBe(true);
  });

  it('cannot tell when the browser does not say, and says so', () => {
    expect(madeWithKey(fakeSub('e', null), CURRENT)).toBeNull();
  });
});

describe('getting a subscription for the server key', () => {
  it('subscribes when there is none', async () => {
    const { manager, raw } = fakeManager(null);
    const onReplaced = vi.fn();
    const sub = await subscriptionForKey(manager, CURRENT, onReplaced);
    expect(raw.subscribe).toHaveBeenCalledOnce();
    expect(madeWithKey(sub, CURRENT)).toBe(true);
    expect(onReplaced).not.toHaveBeenCalled();
  });

  it('keeps a subscription made with the current key', async () => {
    const existing = fakeSub('https://push.example/kept', decodeKey(CURRENT));
    const { manager, raw } = fakeManager(existing);
    const sub = await subscriptionForKey(manager, CURRENT, vi.fn());
    expect(sub).toBe(existing);
    expect(raw.subscribe).not.toHaveBeenCalled();
    expect(existing.unsubscribe).not.toHaveBeenCalled();
  });

  it('keeps one whose key the browser does not report, rather than churn it on every load', async () => {
    const existing = fakeSub('https://push.example/kept', null);
    const { manager, raw } = fakeManager(existing);
    expect(await subscriptionForKey(manager, CURRENT, vi.fn())).toBe(existing);
    expect(raw.subscribe).not.toHaveBeenCalled();
  });

  // A subscription made with an earlier key is refused by the push service
  // on every push, for ever: it has to be replaced, and the server told to
  // forget the old address.
  it('replaces one made with an earlier key, and says which endpoint it replaced', async () => {
    const existing = fakeSub('https://push.example/old', decodeKey(EARLIER));
    const { manager, raw, created } = fakeManager(existing);
    const onReplaced = vi.fn(async () => {});
    const sub = await subscriptionForKey(manager, CURRENT, onReplaced);

    expect(existing.unsubscribe).toHaveBeenCalledOnce();
    expect(raw.subscribe).toHaveBeenCalledOnce();
    expect(sub).toBe(created[0]);
    expect(madeWithKey(sub, CURRENT)).toBe(true);
    expect(onReplaced).toHaveBeenCalledWith('https://push.example/old');
    // Unsubscribed before subscribing again: the browser keeps one per
    // registration and refuses a second with another key.
    expect(existing.unsubscribe.mock.invocationCallOrder[0]).toBeLessThan(
      raw.subscribe.mock.invocationCallOrder[0],
    );
  });

  it('still subscribes anew when telling the server about the old one fails', async () => {
    const existing = fakeSub('https://push.example/old', decodeKey(EARLIER));
    const { manager, created } = fakeManager(existing);
    const sub = await subscriptionForKey(manager, CURRENT, async () => {
      throw new Error('offline');
    });
    expect(sub).toBe(created[0]);
  });
});
